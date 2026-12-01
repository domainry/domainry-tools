package businesstools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	agent "github.com/domainry/domainry-agent-sdk"
	sdk "github.com/domainry/domainry-tools-sdk"
	tools "github.com/domainry/domainry-tools/internal/application/tool"
)

type sourceFixture struct {
	identity    string
	allowed     bool
	readCalls   int
	read        sdk.ConversationBusinessRead
	revalidated int
	invalidPage bool
}

func (s *sourceFixture) BusinessSourceIdentity() string { return s.identity }

func (s *sourceFixture) ReadConversationBusiness(_ context.Context, request sdk.ConversationBusinessRead, authority sdk.Authority) (sdk.ConversationBusinessEvidence, error) {
	s.readCalls++
	s.read = request
	var data []byte
	switch request.Operation {
	case "business_catalog":
		data = []byte(`{"items":[{"key":"account","version":"1","readable":true}],"complete":true}`)
	case "query_records":
		pageSize := 20
		if s.invalidPage {
			pageSize = 19
		}
		data, _ = json.Marshal(agent.ConversationBusinessRecordPage{
			ObjectKey: "account", Page: 1, PageSize: pageSize,
			Items: []agent.ConversationBusinessRecord{{ID: "account-1", Data: map[string]json.RawMessage{"name": json.RawMessage(`"Acme"`)}}},
		})
	default:
		return sdk.ConversationBusinessEvidence{}, errors.New("unexpected operation")
	}
	return sdk.ConversationBusinessEvidence{
		Version: 1, Source: s.identity, ScopeSHA256: scopeDigest(s.identity, authority),
		Operation: request.Operation, Input: append(json.RawMessage(nil), request.Input...), Data: data, HostProof: "proof",
	}, nil
}

func (s *sourceFixture) RevalidateConversationBusiness(_ context.Context, evidence sdk.ConversationBusinessEvidence, _ sdk.Authority) error {
	s.revalidated++
	if !s.allowed || evidence.Source != s.identity {
		return errors.New("denied")
	}
	return nil
}

func queryDefinition(t *testing.T) sdk.Definition {
	t.Helper()
	definition, ok := definition("query_records")
	if !ok {
		t.Fatal("query_records definition missing")
	}
	return definition
}

func TestBusinessReadAdapterBindsEvidenceAndRevalidates(t *testing.T) {
	source := &sourceFixture{identity: "runtime-business:test", allowed: true}
	adapter := &Adapter{Source: func() sdk.ConversationBusinessSource { return source }, Authorize: func(context.Context, sdk.Request) (sdk.Authorization, error) {
		return sdk.Authorization{Granted: true}, nil
	}}
	registry := tools.NewRegistry()
	if err := adapter.Register(registry); err != nil {
		t.Fatal(err)
	}
	definitions := Definitions()
	keys := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		keys = append(keys, definition.Key)
		if definition.Parallelism != sdk.ToolParallelismIndependentRead {
			t.Fatalf("%s is not an independent read", definition.Key)
		}
	}
	host, err := registry.Select(keys)
	if err != nil {
		t.Fatal(err)
	}
	authority := sdk.Authority{Known: true, RuntimeID: "runtime", WorkspaceID: "workspace", UserID: "user"}
	definition := queryDefinition(t)
	request := sdk.Request{Authority: authority, Definition: definition, Call: sdk.Call{ID: "call", Name: definition.Key, Arguments: `{"object_key":"account","fields":["name"]}`}}
	result, err := host.InvokeConversationTool(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || source.readCalls != 1 || source.read.Operation != "query_records" || len(result.Citations) != 1 || result.Citations[0].RecordID != "account-1" {
		t.Fatalf("result=%+v source=%+v", result, source)
	}
	if err := host.AuthorizeConversationToolResult(t.Context(), request, result); err != nil {
		t.Fatal(err)
	}
	if err := host.AuthorizeConversationToolResultRead(t.Context(), request, result); err != nil {
		t.Fatal(err)
	}
	if source.revalidated != 2 {
		t.Fatalf("revalidation calls=%d", source.revalidated)
	}

	tampered := result
	var evidence sdk.ConversationBusinessEvidence
	if json.Unmarshal(result.Content, &evidence) != nil {
		t.Fatal("result evidence is invalid")
	}
	evidence.Data = json.RawMessage(`{"object_key":"account","items":[],"page":1,"page_size":20,"has_next":false}`)
	tampered.Content, _ = json.Marshal(evidence)
	if err := host.AuthorizeConversationToolResultRead(t.Context(), request, tampered); err == nil {
		t.Fatal("tampered business result was readable")
	}

	source.allowed = false
	if err := host.AuthorizeConversationToolResultRead(t.Context(), request, result); err == nil {
		t.Fatal("revoked business result was readable")
	}
}

func TestBusinessReadAdapterRejectsSourceAndResponseChanges(t *testing.T) {
	source := &sourceFixture{identity: "runtime-business:test", allowed: true, invalidPage: true}
	adapter := &Adapter{Source: func() sdk.ConversationBusinessSource { return source }, Authorize: func(context.Context, sdk.Request) (sdk.Authorization, error) {
		return sdk.Authorization{Granted: true}, nil
	}}
	registry := tools.NewRegistry()
	if err := adapter.Register(registry); err != nil {
		t.Fatal(err)
	}
	definition := queryDefinition(t)
	host, _ := registry.Select([]string{definition.Key})
	request := sdk.Request{
		Authority:  sdk.Authority{Known: true, RuntimeID: "runtime", WorkspaceID: "workspace", UserID: "user"},
		Definition: definition, Call: sdk.Call{Name: definition.Key, Arguments: `{"object_key":"account","fields":["name"]}`},
	}
	if _, err := host.InvokeConversationTool(t.Context(), request); err == nil {
		t.Fatal("invalid page metadata was accepted")
	}
	source.invalidPage = false
	source.identity = " changed "
	authorization, err := host.AuthorizeConversationTool(t.Context(), request)
	if err != nil || authorization.Granted {
		t.Fatalf("invalid source identity authorization=%+v err=%v", authorization, err)
	}
}

func TestBusinessReadAdapterRejectsOpenFilterValuesBeforeSource(t *testing.T) {
	source := &sourceFixture{identity: "runtime-business:test", allowed: true}
	adapter := &Adapter{Source: func() sdk.ConversationBusinessSource { return source }, Authorize: func(context.Context, sdk.Request) (sdk.Authorization, error) {
		return sdk.Authorization{Granted: true}, nil
	}}
	registry := tools.NewRegistry()
	if err := adapter.Register(registry); err != nil {
		t.Fatal(err)
	}
	definition := queryDefinition(t)
	if definition.Version != "2" {
		t.Fatalf("query_records version=%s, want 2", definition.Version)
	}
	host, err := registry.Select([]string{definition.Key})
	if err != nil {
		t.Fatal(err)
	}
	authority := sdk.Authority{Known: true, RuntimeID: "runtime", WorkspaceID: "workspace", UserID: "user"}
	for _, arguments := range []string{
		`{"object_key":"account","filters":[{"field":"name","operator":"eq","value":null}]}`,
		`{"object_key":"account","filters":[{"field":"name","operator":"eq","value":{"untyped":true}}]}`,
		`{"object_key":"account","filters":[{"field":"name","operator":"contains","value":1}]}`,
		`{"object_key":"account","filters":[{"field":"status","operator":"in","value":"open"}]}`,
		`{"object_key":"account","filters":[{"field":"owner","operator":"is_null","value":"null"}]}`,
	} {
		request := sdk.Request{Authority: authority, Definition: definition, Call: sdk.Call{Name: definition.Key, Arguments: arguments}}
		if _, err := host.InvokeConversationTool(t.Context(), request); err == nil {
			t.Errorf("open filter value was accepted: %s", arguments)
		}
	}
	if source.readCalls != 0 {
		t.Fatalf("source was called %d times for schema-invalid filters", source.readCalls)
	}

	request := sdk.Request{Authority: authority, Definition: definition, Call: sdk.Call{Name: definition.Key, Arguments: `{"object_key":"account","fields":["name"],"filters":[{"field":"name","operator":"eq","value":"Acme"}]}`}}
	if _, err := host.InvokeConversationTool(t.Context(), request); err != nil {
		t.Fatalf("typed filter was rejected: %v", err)
	}
	if source.readCalls != 1 {
		t.Fatalf("typed filter source calls=%d, want 1", source.readCalls)
	}
}

func TestBusinessCatalogUsesRuntimeEvidence(t *testing.T) {
	source := &sourceFixture{identity: "runtime-business:test", allowed: true}
	adapter := &Adapter{Source: func() sdk.ConversationBusinessSource { return source }, Authorize: func(context.Context, sdk.Request) (sdk.Authorization, error) {
		return sdk.Authorization{Granted: true}, nil
	}}
	registry := tools.NewRegistry()
	if err := adapter.Register(registry); err != nil {
		t.Fatal(err)
	}
	definition, _ := definition("business_catalog")
	host, _ := registry.Select([]string{definition.Key})
	request := sdk.Request{
		Authority:  sdk.Authority{Known: true, RuntimeID: "runtime", WorkspaceID: "workspace", UserID: "user"},
		Definition: definition, Call: sdk.Call{Name: definition.Key, Arguments: `{}`},
	}
	result, err := host.InvokeConversationTool(t.Context(), request)
	if err != nil || len(result.Citations) != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if err := host.AuthorizeConversationToolResult(t.Context(), request, result); err != nil {
		t.Fatal(err)
	}
}
