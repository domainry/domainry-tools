package observability

import (
	"context"
	"strings"
	"testing"

	"github.com/domainry/domainry-foundation/telemetry"
	sdk "github.com/domainry/domainry-tools-sdk"
)

func TestToolOperationObserverRecordsBoundedProcessMetrics(t *testing.T) {
	observer := NewToolOperationObserver()
	tests := []struct {
		operation string
		result    sdk.Result
		err       error
		outcome   string
	}{
		{operation: "invoke", result: sdk.Result{Status: "completed"}, outcome: telemetry.LibraryOutcomeSuccess},
		{operation: "reconcile", result: sdk.Result{Status: "uncertain"}, outcome: telemetry.LibraryOutcomeUncertain},
		{operation: "inspect_outcome", err: &sdk.Error{Class: sdk.ErrorClassUnavailable, Code: "tool.upstream_unavailable"}, outcome: telemetry.LibraryOutcomeUnavailable},
	}
	for _, test := range tests {
		ctx, finish := observer.Start(t.Context(), test.operation)
		if ctx == nil {
			t.Fatal("observer returned a nil execution context")
		}
		finish(test.result, test.err)
		metric := `domainry_library_operation_duration_seconds_count{library="tools",operation="` + test.operation + `",outcome="` + test.outcome + `"}`
		if output := telemetry.LibraryOpenMetrics(context.Background()); !strings.Contains(output, metric) {
			t.Fatalf("tool metric missing %q:\n%s", metric, output)
		}
	}
}
