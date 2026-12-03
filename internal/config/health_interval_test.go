package config

import (
	"strings"
	"testing"
)

func buildHealthInterval(t *testing.T, upstreamJSON string) (int, error) {
	t.Helper()
	res, err := Build(FileSet{
		Upstreams: []byte(`{"upstreams":[` + upstreamJSON + `]}`),
		Models:    []byte(`{"models":[]}`),
		Tenants:   []byte(`{"tenants":[]}`),
	}, fakeEnv(nil))
	if err != nil {
		return 0, err
	}
	for _, u := range res.Upstreams {
		return u.HealthCheckIntervalMs, nil
	}
	t.Fatal("no upstream built")
	return 0, nil
}

// The per-upstream setting defaults to 5 minutes, not the old process-wide 15s.
func TestBuild_HealthCheckIntervalDefaultsToFiveMinutes(t *testing.T) {
	got, err := buildHealthInterval(t, `{"name":"oa","protocol":"openai","base_url":"https://a/v1"}`)
	if err != nil {
		t.Fatalf("unexpected build error: %v", err)
	}
	if got != 300000 {
		t.Fatalf("default health check interval = %d ms, want 300000 (5m)", got)
	}
}

// Every upstream carries its own resolved value; 0 is a deliberate per-upstream off switch.
func TestBuild_HealthCheckIntervalPerUpstreamOverride(t *testing.T) {
	fast, err := buildHealthInterval(t, `{"name":"fast","protocol":"openai","base_url":"https://a/v1","health_check_interval_ms":10000}`)
	if err != nil {
		t.Fatalf("unexpected build error: %v", err)
	}
	if fast != 10000 {
		t.Fatalf("explicit interval = %d ms, want 10000", fast)
	}
	off, err := buildHealthInterval(t, `{"name":"off","protocol":"openai","base_url":"https://b/v1","health_check_interval_ms":0}`)
	if err != nil {
		t.Fatalf("unexpected build error: %v", err)
	}
	if off != 0 {
		t.Fatalf("disabled interval = %d ms, want 0", off)
	}
}

func TestBuild_HealthCheckIntervalRejectsNegative(t *testing.T) {
	_, err := buildHealthInterval(t, `{"name":"bad","protocol":"openai","base_url":"https://a/v1","health_check_interval_ms":-1}`)
	if err == nil {
		t.Fatal("expected a validation error for a negative interval")
	}
	if !strings.Contains(err.Error(), "health_check_interval_ms") {
		t.Fatalf("error must name the field, got: %v", err)
	}
}