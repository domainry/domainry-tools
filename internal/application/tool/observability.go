package tools

import (
	"context"

	sdk "github.com/domainry/domainry-tools-sdk"
)

// OperationObserver is a deployment-owned execution boundary. Application
// policy reports only code-owned operation kinds and closed SDK results; it
// never depends on a metrics or tracing implementation.
type OperationObserver interface {
	Start(context.Context, string) (context.Context, func(sdk.Result, error))
}

type noopOperationObserver struct{}

func (noopOperationObserver) Start(ctx context.Context, _ string) (context.Context, func(sdk.Result, error)) {
	return ctx, func(sdk.Result, error) {}
}
