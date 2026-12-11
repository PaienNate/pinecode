package contractimpl

import (
	"context"
	"strings"
	"testing"

	"auth/api/contract"
)

func TestServerMetricsAndDiagnostics(t *testing.T) {
	t.Parallel()

	call := New(Deps{Directory: t.TempDir()})
	ctx := context.Background()

	rawMetrics, err := call(ctx, "server.metrics", nil)
	if err != nil {
		t.Fatalf("server.metrics error: %v", err)
	}
	metrics := rawMetrics.(*contract.ServerMetricsResponse).Body
	if metrics.Process.PID <= 0 || metrics.Process.Goroutines <= 0 {
		t.Fatalf("unexpected process metrics: %+v", metrics.Process)
	}
	if len(metrics.History) == 0 {
		t.Fatalf("expected at least 1 history sample")
	}

	rawGC, err := call(ctx, "server.gc", nil)
	if err != nil {
		t.Fatalf("server.gc error: %v", err)
	}
	gc := rawGC.(*contract.ServerGCResponse).Body
	if gc.DurationMS < 0 {
		t.Fatalf("unexpected gc duration: %+v", gc)
	}

	rawGoroutines, err := call(ctx, "server.goroutines", nil)
	if err != nil {
		t.Fatalf("server.goroutines error: %v", err)
	}
	goroutines := rawGoroutines.(*contract.ServerGoroutinesResponse).Body
	if goroutines.Count <= 0 || !strings.Contains(goroutines.Dump, "goroutine") {
		t.Fatalf("unexpected goroutines dump: count=%d len=%d", goroutines.Count, len(goroutines.Dump))
	}
}
