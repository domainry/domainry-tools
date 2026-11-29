// Package businesstools adapts Runtime-owned business reads to the neutral
// conversation tool port. It never selects a principal, database or source.
package businesstools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	agent "github.com/domainry/domainry-agent-sdk"
	sdk "github.com/domainry/domainry-tools-sdk"
	tools "github.com/domainry/domainry-tools/internal/application/tool"
)

type Adapter struct {
	Source    func() sdk.ConversationBusinessSource
	Authorize tools.Authorizer
}

func Definitions() []sdk.Definition {
	definitions := append(agent.BusinessConversationTools(), agent.BusinessRelationConversationTools()...)
	for index := range definitions {
		definitions[index].Parallelism = sdk.ToolParallelismIndependentRead
	}
	return definitions
}

func definition(key string) (sdk.Definition, bool) {
	for _, candidate := range Definitions() {
		if candidate.Key == key {
			return candidate, true
		}
	}
	return sdk.Definition{}, false
}

func (a *Adapter) source() sdk.ConversationBusinessSource {
	if a == nil || a.Source == nil {
		return nil
	}
	source := a.Source()
	if source == nil {
		return nil
	}
	value := reflect.ValueOf(source)
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return nil
	}
	identity := strings.TrimSpace(source.BusinessSourceIdentity())
	if identity == "" || identity != source.BusinessSourceIdentity() || len(identity) > 2048 {
		return nil
	}
	return source
}

func (a *Adapter) Register(registry *tools.Registry) error {
	if a == nil || a.Source == nil || a.Authorize == nil {
		return fmt.Errorf("business tool host configuration is incomplete")
	}
	for _, candidate := range Definitions() {
		if err := registry.Register(tools.Registration{
			Definition: candidate, Authorize: a.authorize, Invoke: a.Invoke,
			Reconcile: a.Invoke, AuthorizeResult: a.AuthorizeResult,
			AuthorizeResultRead: a.AuthorizeResultRead,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Adapter) authorize(ctx context.Context, request sdk.Request) (sdk.Authorization, error) {
	authorization, err := a.Authorize(ctx, request)
	if err != nil || !authorization.Granted {
		return authorization, err
	}
	_, known := definition(request.Definition.Key)
	authorization.Granted = known && request.Authority.Known &&
		strings.TrimSpace(request.Authority.RuntimeID) != "" &&
		strings.TrimSpace(request.Authority.WorkspaceID) != "" &&
		strings.TrimSpace(request.Authority.UserID) != "" && a.source() != nil
	return authorization, nil
}

func failure(class sdk.ErrorClass, code string) error {
	return &sdk.Error{Class: class, Code: "business." + code}
}

func scopeDigest(source string, authority sdk.Authority) string {
	raw, _ := json.Marshal([]string{source, authority.RuntimeID, authority.WorkspaceID, authority.UserID})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func jsonDigest(raw json.RawMessage) [32]byte {
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return [32]byte{}
	}
	return sha256.Sum256(compact.Bytes())
}

func validEvidence(evidence sdk.ConversationBusinessEvidence, request sdk.Request, source string) bool {
	return evidence.Version == 1 && evidence.Source == source &&
		evidence.ScopeSHA256 == scopeDigest(source, request.Authority) &&
		evidence.Operation == request.Definition.Key && evidence.Operation == request.Call.Name &&
		json.Valid(evidence.Input) && jsonDigest(evidence.Input) == jsonDigest(json.RawMessage(request.Call.Arguments)) &&
		json.Valid(evidence.Data) && len(evidence.HostProof) <= 4096
}

func validRecords(records []agent.ConversationBusinessRecord, fields ...[]string) bool {
	selected := map[string]bool{}
	for _, group := range fields {
		for _, field := range group {
			selected[field] = true
		}
	}
	ids := map[string]bool{}
	for _, record := range records {
		if strings.TrimSpace(record.ID) == "" || len(record.ID) > 256 || ids[record.ID] || record.Data == nil {
			return false
		}
		ids[record.ID] = true
		for field, value := range record.Data {
			if len(selected) > 0 && !selected[field] || !json.Valid(value) {
				return false
			}
		}
	}
	return true
}

func validateData(evidence sdk.ConversationBusinessEvidence) error {
	switch evidence.Operation {
	case "business_catalog":
		var input agent.ConversationBusinessCatalogQuery
		var page agent.ConversationBusinessCatalogPage
		if json.Unmarshal(evidence.Input, &input) != nil || json.Unmarshal(evidence.Data, &page) != nil {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		if input.Limit == 0 {
			input.Limit = 10
		}
		if input.Kind == "" {
			input.Kind = "objects"
		}
		count := len(page.Items) + len(page.Actions) + len(page.Workflows) + len(page.Relations)
		if !input.ValidSelector() || count > input.Limit || len(page.NextCursor) > 2048 ||
			page.Complete == (page.NextCursor != "") ||
			(input.Kind == "workflows" || input.Kind == "actions" || input.Kind == "relations") && len(page.Items) > 0 ||
			input.Kind != "workflows" && len(page.Workflows) > 0 ||
			input.Kind != "actions" && len(page.Actions) > 0 ||
			input.Kind != "relations" && len(page.Relations) > 0 ||
			(input.Kind == "objects" && input.ObjectKey != "" && (len(page.Items) != 1 || page.Items[0].Key != input.ObjectKey)) ||
			(input.ActionKey != "" && (len(page.Actions) != 1 || page.Actions[0].Key != input.ActionKey)) ||
			(input.WorkflowKey != "" && (len(page.Workflows) != 1 || page.Workflows[0].Key != input.WorkflowKey)) {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
	case "query_records":
		var input agent.ConversationBusinessQuery
		var page agent.ConversationBusinessRecordPage
		if json.Unmarshal(evidence.Input, &input) != nil || json.Unmarshal(evidence.Data, &page) != nil {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		if input.Page == 0 && input.Cursor == "" {
			input.Page = 1
		}
		if input.PageSize == 0 {
			input.PageSize = 20
		}
		if page.ObjectKey != input.ObjectKey || input.Page != 0 && page.Page != input.Page || page.Page < 1 || page.Page > 1000000 ||
			page.PageSize != input.PageSize || len(page.Items) > input.PageSize || len(page.NextCursor) > 16384 ||
			!page.HasNext && page.NextCursor != "" || page.Total != nil && *page.Total < 0 ||
			!validRecords(page.Items, input.Fields, input.OptionalFields) {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
	case "query_related_records":
		var input agent.ConversationBusinessRelatedQuery
		var page agent.ConversationBusinessRelatedPage
		if json.Unmarshal(evidence.Input, &input) != nil || json.Unmarshal(evidence.Data, &page) != nil {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		if input.PageSize == 0 {
			input.PageSize = 20
		}
		if page.SourceObjectKey != input.ObjectKey || page.SourceRecordID != input.RecordID || page.RelationKey != input.RelationKey ||
			strings.TrimSpace(page.ObjectKey) == "" || page.Page < 1 || page.Page > 1000000 || page.PageSize != input.PageSize ||
			len(page.Items) > input.PageSize || len(page.NextCursor) > 16384 || !page.HasNext && page.NextCursor != "" ||
			page.HasNext && (page.NextCursor == "" || len(page.Items) == 0) || page.Total != nil && *page.Total < 0 ||
			!validRecords(page.Items, input.Fields, input.OptionalFields) {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
	case "get_record":
		var input agent.ConversationBusinessGet
		var record agent.ConversationBusinessRecord
		if json.Unmarshal(evidence.Input, &input) != nil || json.Unmarshal(evidence.Data, &record) != nil ||
			record.ID != input.RecordID || !validRecords([]agent.ConversationBusinessRecord{record}, input.Fields, input.OptionalFields) {
			return failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
	default:
		return failure(sdk.ErrorClassBadRequest, "operation_invalid")
	}
	return nil
}

func evidenceCitations(evidence sdk.ConversationBusinessEvidence) ([]sdk.Citation, error) {
	var input struct {
		ObjectKey string `json:"object_key"`
	}
	if json.Unmarshal(evidence.Input, &input) != nil {
		return nil, failure(sdk.ErrorClassUnavailable, "response_invalid")
	}
	switch evidence.Operation {
	case "business_catalog":
		return nil, nil
	case "get_record":
		var record agent.ConversationBusinessRecord
		if json.Unmarshal(evidence.Data, &record) != nil {
			return nil, failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		return agent.ConversationBusinessRecordCitations(evidence.Source, evidence.Operation, input.ObjectKey, []agent.ConversationBusinessRecord{record}, 0), nil
	case "query_records":
		var page agent.ConversationBusinessRecordPage
		if json.Unmarshal(evidence.Data, &page) != nil {
			return nil, failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		return agent.ConversationBusinessRecordCitations(evidence.Source, evidence.Operation, input.ObjectKey, page.Items, 0), nil
	case "query_related_records":
		var page agent.ConversationBusinessRelatedPage
		if json.Unmarshal(evidence.Data, &page) != nil {
			return nil, failure(sdk.ErrorClassUnavailable, "response_invalid")
		}
		return agent.ConversationBusinessRecordCitations(evidence.Source, evidence.Operation, page.ObjectKey, page.Items, 0), nil
	default:
		return nil, failure(sdk.ErrorClassBadRequest, "operation_invalid")
	}
}

func (a *Adapter) Invoke(ctx context.Context, request sdk.Request) (sdk.Result, error) {
	source := a.source()
	if source == nil {
		return sdk.Result{}, failure(sdk.ErrorClassUnavailable, "host_unavailable")
	}
	identity := source.BusinessSourceIdentity()
	evidence, err := source.ReadConversationBusiness(ctx, sdk.ConversationBusinessRead{
		Operation: request.Definition.Key, Input: json.RawMessage(request.Call.Arguments),
	}, request.Authority)
	if err != nil {
		return sdk.Result{}, err
	}
	current := a.source()
	if current == nil || current.BusinessSourceIdentity() != identity || !validEvidence(evidence, request, identity) {
		return sdk.Result{}, failure(sdk.ErrorClassConflict, "source_changed")
	}
	if err := validateData(evidence); err != nil {
		return sdk.Result{}, err
	}
	content, err := json.Marshal(evidence)
	if err != nil {
		return sdk.Result{}, err
	}
	definition, _ := definition(request.Definition.Key)
	if len(content) > definition.MaxOutputBytes {
		return sdk.Result{}, failure(sdk.ErrorClassBadRequest, "result_too_large_narrow_query")
	}
	citations, err := evidenceCitations(evidence)
	if err != nil {
		return sdk.Result{}, err
	}
	return sdk.Result{Status: "completed", Content: content, Citations: citations}, nil
}

func (a *Adapter) AuthorizeResult(ctx context.Context, request sdk.Request, result sdk.Result) error {
	return a.authorizeResult(ctx, request, result)
}

func (a *Adapter) AuthorizeResultRead(ctx context.Context, request sdk.Request, result sdk.Result) error {
	return a.authorizeResult(ctx, request, result)
}

func (a *Adapter) authorizeResult(ctx context.Context, request sdk.Request, result sdk.Result) error {
	definition, known := definition(request.Definition.Key)
	if !known || result.Status != "completed" || result.Completion != "" || result.ErrorCode != "" || result.ResourceID != "" || len(result.Content) > definition.MaxOutputBytes {
		return failure(sdk.ErrorClassForbidden, "result_invalid")
	}
	var evidence sdk.ConversationBusinessEvidence
	if json.Unmarshal(result.Content, &evidence) != nil {
		return failure(sdk.ErrorClassForbidden, "result_invalid")
	}
	source := a.source()
	if source == nil || !validEvidence(evidence, request, source.BusinessSourceIdentity()) {
		return failure(sdk.ErrorClassForbidden, "source_changed")
	}
	if err := validateData(evidence); err != nil {
		return failure(sdk.ErrorClassForbidden, "result_invalid")
	}
	citations, err := evidenceCitations(evidence)
	if err != nil || !agent.ConversationCitationsEqual(result.Citations, citations) {
		return failure(sdk.ErrorClassForbidden, "result_invalid")
	}
	if err := source.RevalidateConversationBusiness(ctx, evidence, request.Authority); err != nil {
		return failure(sdk.ErrorClassForbidden, "result_access_denied")
	}
	return nil
}
