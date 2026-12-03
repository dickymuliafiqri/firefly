package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dickymuliafiqri/firefly/internal/domain"
)

func TestHealthChecker_IntervalFor(t *testing.T) {
	h := &HealthChecker{cfg: HealthCheckConfig{Interval: 15 * time.Second}}
	if got := h.intervalFor(&domain.Upstream{}); got != 0 {
		t.Fatalf("a zero field disables background probing, got %v", got)
	}
	if got := h.intervalFor(&domain.Upstream{HealthCheckIntervalMs: 300000}); got != 5*time.Minute {
		t.Fatalf("per-upstream interval = %v, want 5m", got)
	}
	if got := h.intervalFor(&domain.Upstream{HealthCheckIntervalMs: -1}); got != 0 {
		t.Fatalf("negative interval must disable probing, got %v", got)
	}
}

// One supervised loop must honor three different per-upstream cadences at once:
// a fast upstream is probed repeatedly, a slow one only on first sight, and a
// disabled one never. The legacy global ticker would have probed all three.
func TestHealthChecker_RunHonorsPerUpstreamIntervals(t *testing.T) {
	defer verifyNoLeaks(t)

	var fast, slow, disabled atomic.Int32
	srv := func(counter *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
	}
	fastSrv, slowSrv, disabledSrv := srv(&fast), srv(&slow), srv(&disabled)
	defer fastSrv.Close()
	defer slowSrv.Close()
	defer disabledSrv.Close()

	h := NewHealthCheckerWithStaticUpstreams(
		HealthCheckConfig{Interval: 15 * time.Second, Timeout: 100 * time.Millisecond, Concurrency: 3},
		[]*domain.Upstream{
			{Name: "fast", BaseURL: fastSrv.URL, HealthCheckIntervalMs: 20},
			{Name: "slow", BaseURL: slowSrv.URL, HealthCheckIntervalMs: 5000},
			{Name: "disabled", BaseURL: disabledSrv.URL, HealthCheckIntervalMs: 0},
		},
		nil, newMockBreakerReporter(), nil,
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("Run returned %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on cancellation")
	}

	if fast.Load() < 3 {
		t.Fatalf("fast upstream probed %d times, want >= 3", fast.Load())
	}
	if got := slow.Load(); got != 1 {
		t.Fatalf("slow upstream probed %d times, want only the first-sight probe", got)
	}
	if got := disabled.Load(); got != 0 {
		t.Fatalf("disabled upstream probed %d times, want 0", got)
	}
}