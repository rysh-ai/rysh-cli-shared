// SPDX-License-Identifier: Apache-2.0

package msg

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// T3-6: a usage batch names the machine its history and limit readings come
// from (an opaque per-workspace key), so two machines of one member no longer
// replace each other's day totals, and carries the newest limit readings.
func TestGatewayBatchMachineAndLimitsRoundTrip(t *testing.T) {
	r := DefaultCodecRegistry()
	at := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	lim := GatewayLimitReading{Harness: "codex", Window: "primary", WindowMinutes: 300, UsedPercent: 42.5, ResetsAt: at.Add(time.Hour), ObservedAt: at}
	b, _ := json.Marshal(MsgGatewayUsageBatch{DaemonID: "d1", Seq: 1, WorkspaceID: "w", MachineKey: strings.Repeat("ab", 16), Limits: []GatewayLimitReading{lim}})
	got, err := r.Decode(TagGatewayUsageBatch, b)
	if err != nil {
		t.Fatal(err)
	}
	batch := got.(*MsgGatewayUsageBatch)
	if batch.MachineKey != strings.Repeat("ab", 16) || len(batch.Limits) != 1 || batch.Limits[0] != lim {
		t.Fatalf("batch = %+v", batch)
	}
	old, _ := json.Marshal(MsgGatewayUsageBatch{DaemonID: "d1", Seq: 2, WorkspaceID: "w"})
	if strings.Contains(string(old), "machine_key") || strings.Contains(string(old), "limits") {
		t.Errorf("a batch without them must not carry the keys: %s", old)
	}
}

// A limit reading is a harness, a window and numbers: no account, key, path or text.
func TestGatewayLimitReadingCarriesNoAccountPathOrText(t *testing.T) {
	want := map[string]string{
		"Harness": "string", "Window": "string", "WindowMinutes": "int64", "UsedPercent": "float64",
		"ResetsAt": "time.Time", "ObservedAt": "time.Time",
	}
	typ := reflect.TypeOf(GatewayLimitReading{})
	if typ.NumField() != len(want) {
		t.Fatalf("GatewayLimitReading has %d fields, want exactly %d: decide each new field with security-lead (T3-6)", typ.NumField(), len(want))
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if want[f.Name] != f.Type.String() {
			t.Errorf("field %s %s is not on the allowed list", f.Name, f.Type)
		}
		low := strings.ToLower(f.Name + " " + f.Tag.Get("json"))
		for _, bad := range []string{"account", "email", "key", "token", "workspace", "path", "pane", "session", "text"} {
			if strings.Contains(low, bad) {
				t.Errorf("field %s names %q", f.Name, bad)
			}
		}
	}
}

// The machine key is exactly 32 lowercase hex: anything else is no key.
func TestMachineKeyValid(t *testing.T) {
	for in, want := range map[string]bool{
		strings.Repeat("0a", 16): true,
		strings.Repeat("0A", 16): false,
		strings.Repeat("a", 31):  false,
		strings.Repeat("a", 33):  false,
		"":                       false,
		"host.local":             false,
	} {
		if got := MachineKeyValid(in); got != want {
			t.Errorf("MachineKeyValid(%q) = %v, want %v", in, got, want)
		}
	}
}
