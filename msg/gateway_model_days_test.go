// SPDX-License-Identifier: Apache-2.0

package msg

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// E6-HIST T-1 (design 096): a usage batch carries day totals per harness and
// model. They round-trip through the codec, and a batch without them (an old
// client) encodes and decodes exactly as before.
func TestGatewayModelDaysRoundTrip(t *testing.T) {
	r := DefaultCodecRegistry()
	day := GatewayModelDay{Date: "2026-11-21", Harness: "claude", Model: "claude-opus-5-5", Source: ModelDaySourceHarness,
		In: 10, Out: 20, CacheRead: 30, CacheWrite: 40, Replies: 2, CostMicroUSD: 1234}
	b, _ := json.Marshal(MsgGatewayUsageBatch{DaemonID: "d1", Seq: 1, WorkspaceID: "w", ModelDays: []GatewayModelDay{day}})
	got, err := r.Decode(TagGatewayUsageBatch, b)
	if err != nil {
		t.Fatal(err)
	}
	batch := got.(*MsgGatewayUsageBatch)
	if len(batch.ModelDays) != 1 || batch.ModelDays[0] != day {
		t.Fatalf("model days %+v, want [%+v]", batch.ModelDays, day)
	}

	old, _ := json.Marshal(MsgGatewayUsageBatch{DaemonID: "d1", Seq: 2, WorkspaceID: "w"})
	if strings.Contains(string(old), "model_days") {
		t.Errorf("a batch without model days must not carry the key: %s", old)
	}
}

// UH-5 / T-1: the upload carries model names and numbers per day only. No
// field may name a workspace, path, pane, session or any text, so a later
// field cannot add one without failing here.
func TestGatewayModelDayCarriesNoPathOrText(t *testing.T) {
	want := map[string]reflect.Kind{
		"Date": reflect.String, "Harness": reflect.String, "Model": reflect.String, "Source": reflect.String,
		"In": reflect.Int64, "Out": reflect.Int64, "CacheRead": reflect.Int64, "CacheWrite": reflect.Int64,
		"Replies": reflect.Int64, "CostMicroUSD": reflect.Int64,
	}
	typ := reflect.TypeOf(GatewayModelDay{})
	if typ.NumField() != len(want) {
		t.Fatalf("GatewayModelDay has %d fields, want exactly %d: decide each new field with security-lead (design 096 T-1)", typ.NumField(), len(want))
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		kind, ok := want[f.Name]
		if !ok || f.Type.Kind() != kind {
			t.Errorf("field %s %s is not on the allowed list", f.Name, f.Type)
		}
		low := strings.ToLower(f.Name + " " + f.Tag.Get("json"))
		for _, bad := range []string{"workspace", "path", "cwd", "dir", "pane", "session", "text", "prompt", "repo"} {
			if strings.Contains(low, bad) {
				t.Errorf("field %s names %q", f.Name, bad)
			}
		}
	}
}

// UH-2: model, harness and source names are untrusted text. Anything outside
// the set becomes "other", the same rule on the client and the server.
func TestModelDayLabel(t *testing.T) {
	cases := map[string]string{
		"claude-opus-5-5":              "claude-opus-5-5",
		"gpt-5.1-codex":                "gpt-5.1-codex",
		"anthropic/claude-sonnet:beta": "anthropic/claude-sonnet:beta",
		"model@2026-11-01":             "model@2026-11-01",
		ModelDayModelLedger:            ModelDayModelLedger,
		"(ledger)":                     "other",
		"":                             "other",
		"has space":                    "other",
		"=HYPERLINK(\"x\")":            "other",
		"new\nline":                    "other",
		"é-model":                      "other",
		strings.Repeat("a", 64):        strings.Repeat("a", 64),
		strings.Repeat("a", 65):        "other",
	}
	for in, want := range cases {
		if got := ModelDayLabel(in); got != want {
			t.Errorf("ModelDayLabel(%q) = %q, want %q", in, got, want)
		}
	}
}
