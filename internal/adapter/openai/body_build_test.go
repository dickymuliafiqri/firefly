package openai

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dickymuliafiqri/firefly/internal/domain"
	"github.com/dickymuliafiqri/firefly/internal/ports"
	"github.com/tidwall/gjson"
)

// TestBuildBodyPreservesVerbatimFields proves the adapter no longer round-trips
// the whole payload through map[string]json.RawMessage + json.Marshal. Fields it
// does not touch must survive byte-for-byte, including their original spacing.
func TestBuildBodyPreservesVerbatimFields(t *testing.T) {
	const preserved = `"odd_field" : { "keep" : 1 }`
	raw := []byte(`{"model":"old","messages":[{"role":"user","content":"hi"}],` + preserved + `,"max_completion_tokens":16}`)
	a := &Adapter{cfg: Config{DefaultMaxTokens: 4096, MinMaxTokens: 1000}}
	target := &domain.Target{UpstreamModel: "new-model"}

	out, err := a.buildBody(ports.ForwardRequest{BodyBytes: raw}, target)
	if err != nil {
		t.Fatalf("buildBody: %v", err)
	}
	if got := gjson.GetBytes(out, "model").String(); got != "new-model" {
		t.Fatalf("model = %q, want new-model", got)
	}
	if got := gjson.GetBytes(out, "max_completion_tokens").Int(); got != 1000 {
		t.Fatalf("max_completion_tokens = %d, want 1000", got)
	}
	if !bytes.Contains(out, []byte(preserved)) {
		t.Fatalf("untouched field was re-serialized:\n%s", out)
	}
}

// TestBuildBodyTokenPolicy covers the remaining policy branches after the
// rewrite: default injection when absent, floor when too small, and a bad
// client value treated as absent.
func TestBuildBodyTokenPolicy(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int64
	}{
		{"absent", `{"model":"m","messages":[]}`, 4096},
		{"too-small", `{"model":"m","messages":[],"max_tokens":8}`, 1000},
		{"null-value", `{"model":"m","messages":[],"max_tokens":null}`, 1000},
		{"string-value", `{"model":"m","messages":[],"max_tokens":"tiny"}`, 4096},
		{"already-large", `{"model":"m","messages":[],"max_tokens":20000}`, 20000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &Adapter{cfg: Config{DefaultMaxTokens: 4096, MinMaxTokens: 1000}}
			out, err := a.buildBody(ports.ForwardRequest{BodyBytes: []byte(tc.body)}, &domain.Target{})
			if err != nil {
				t.Fatalf("buildBody: %v", err)
			}
			got := gjson.GetBytes(out, "max_tokens").Int()
			if got != tc.want {
				t.Fatalf("max_tokens = %d, want %d (body=%s)", got, tc.want, out)
			}
		})
	}
}

// TestBuildBodyRejectsNonObjectJSON keeps the old decode contract: the body is
// an OpenAI chat object, not an array, scalar or malformed fragment.
func TestBuildBodyRejectsNonObjectJSON(t *testing.T) {
	a := &Adapter{}
	for _, body := range []string{`[]`, `"hello"`, `123`, `{"model":`, `{not json`} {
		if _, err := a.buildBody(ports.ForwardRequest{BodyBytes: []byte(body)}, &domain.Target{}); err == nil {
			t.Fatalf("buildBody(%q) succeeded, want invalid JSON body error", body)
		}
	}
}

// TestBuildBodyLargeContextDoesNotDoubleCopy is the allocation regression for
// the ~500 KB contexts this gateway actually serves. A full decode+marshal
// round trip costs about 2x the body; a targeted edit stays near 1x.
func TestBuildBodyLargeContextDoesNotDoubleCopy(t *testing.T) {
	payload, err := json.Marshal(map[string]any{
		"model":    "m",
		"messages": []any{map[string]any{"role": "user", "content": strings.Repeat("a", 500000)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{}
	target := &domain.Target{UpstreamModel: "upstream-model"}
	req := ports.ForwardRequest{BodyBytes: payload}

	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := a.buildBody(req, target); err != nil {
				b.Fatal(err)
			}
		}
	})
	limit := int64(len(payload)) * 6 / 5
	if res.AllocedBytesPerOp() > limit {
		t.Fatalf("alloc = %d B/op for a %d B body, want <= %d", res.AllocedBytesPerOp(), len(payload), limit)
	}
}
