package turso

import (
	"context"
	"testing"

	"github.com/dickymuliafiqri/firefly/internal/config"
)

// The health check interval is written and read per upstream. An absent value
// becomes the 5-minute default; an explicit 0 (disable) must survive the
// round trip instead of being defaulted back to 300000.
func TestSaveSettings_HealthCheckIntervalRoundTrip(t *testing.T) {
	ctx := context.Background()
	store, _ := setupTestDB(t)

	absent, short, off := 300000, 60000, 0
	seed := config.SettingsDTO{
		ManageUpstreams: true,
		Upstreams: []config.UpstreamDTO{
			{Name: "absent", Protocol: "openai", BaseURL: "https://a/v1"},
			{Name: "short", Protocol: "openai", BaseURL: "https://b/v1", HealthCheckIntervalMs: &short},
			{Name: "off", Protocol: "openai", BaseURL: "https://c/v1", HealthCheckIntervalMs: &off},
		},
	}
	if err := store.SaveSettings(ctx, seed); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	loaded, err := store.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}

	got := map[string]int{}
	for i := range loaded.Upstreams {
		u := &loaded.Upstreams[i]
		if u.HealthCheckIntervalMs != nil {
			got[u.Name] = *u.HealthCheckIntervalMs
		}
	}
	for name, want := range map[string]int{"absent": absent, "short": short, "off": off} {
		v, ok := got[name]
		if !ok {
			t.Errorf("upstream %q has no health_check_interval_ms: %+v", name, loaded.Upstreams)
		} else if v != want {
			t.Errorf("upstream %q interval = %d, want %d", name, v, want)
		}
	}
}