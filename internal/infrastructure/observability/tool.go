package observability

import (
	"context"
	"errors"
	"strings"

	"github.com/domainry/domainry-foundation/apperror"
	"github.com/domainry/domainry-foundation/telemetry"
	sdk "github.com/domainry/domainry-tools-sdk"
	tools "github.com/domainry/domainry-tools/internal/application/tool"
)

type toolOperationObserver struct{}

func NewToolOperationObserver() tools.OperationObserver { return toolOperationObserver{} }

func (toolOperationObserver) Start(ctx context.Context, operation string) (context.Context, func(sdk.Result, error)) {
	ctx, finish := telemetry.StartLibraryOperation(ctx, telemetry.LibraryTools, operation)
	return ctx, func(result sdk.Result, err error) { finish(toolLibraryOutcome(result, err)) }
}

func toolLibraryOutcome(result sdk.Result, err error) string {
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return telemetry.LibraryOutcomeTimeout
		}
		switch apperror.KindOf(err) {
		case apperror.KindBadRequest, apperror.KindNotFound:
			return telemetry.LibraryOutcomeInvalid
		case apperror.KindForbidden:
			return telemetry.LibraryOutcomeDenied
		case apperror.KindConflict:
			return telemetry.LibraryOutcomeConflict
		case apperror.KindRateLimited:
			return telemetry.LibraryOutcomeRateLimited
		case apperror.KindUnavailable:
			return telemetry.LibraryOutcomeUnavailable
		default:
			return telemetry.LibraryOutcomeError
		}
	}
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "completed", "pending":
		return telemetry.LibraryOutcomeSuccess
	case "uncertain":
		return telemetry.LibraryOutcomeUncertain
	default:
		return telemetry.LibraryOutcomeError
	}
}
