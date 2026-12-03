// SPDX-License-Identifier: Apache-2.0

package msg

import (
	"encoding/json"
	"testing"
)

// CF (R19): a record's task, a snapshot's by-task rollup, and the pane labels
// a pane sends the ledger all round-trip through the default registry.
func TestUsageTaskAndPaneLabelsRoundTrip(t *testing.T) {
	r := DefaultCodecRegistry()
	rec := MsgUsageRecord{PaneID: "p1", Task: "fix-login", Seat: SeatPlanner, Model: "claude-sonnet-4-6", InTokens: 10}
	b, _ := json.Marshal(rec)
	got, err := r.Decode(TagUsageRecord, b)
	if err != nil || got.(*MsgUsageRecord).Task != "fix-login" || got.(*MsgUsageRecord).Seat != "planner" {
		t.Fatalf("record: %#v %v", got, err)
	}
	snap := MsgUsageSnapshotReply{ByTask: []UsageAgg{{Key: "fix-login", CostMicroUSD: 42}},
		ByTaskSeat: []UsageAgg{{Key: "fix-login/planner", Label: "planner", CostMicroUSD: 40}}}
	b, _ = json.Marshal(snap)
	got, err = r.Decode(TagUsageSnapshotReply, b)
	if err != nil || len(got.(*MsgUsageSnapshotReply).ByTask) != 1 || len(got.(*MsgUsageSnapshotReply).ByTaskSeat) != 1 {
		t.Fatalf("snapshot: %#v %v", got, err)
	}
	lab := MsgUsagePaneLabels{PaneID: "p1", Agent: "claude", Task: "fix-login"}
	b, _ = json.Marshal(lab)
	got, err = r.Decode(TagUsagePaneLabels, b)
	if err != nil || *got.(*MsgUsagePaneLabels) != lab {
		t.Fatalf("labels: %#v %v", got, err)
	}
	// An old record (no task) still decodes, with no task.
	got, err = r.Decode(TagUsageRecord, []byte(`{"pane_id":"p1","provider":"anthropic","source":"proxy","in_tokens":1,"out_tokens":1,"cost_micro_usd":0,"ts":"2026-11-13T00:00:00Z"}`))
	if err != nil || got.(*MsgUsageRecord).Task != "" {
		t.Fatalf("old record: %#v %v", got, err)
	}
}

func TestUsageSeats(t *testing.T) {
	for s, want := range map[string]bool{SeatPlanner: true, SeatWorker: true, SeatJudge: true, "": false, "Planner": false, "boss": false} {
		if ValidUsageSeat(s) != want {
			t.Errorf("ValidUsageSeat(%q) = %v", s, !want)
		}
	}
}

// TC: a gateway rollup carries the CF labels (agent, task, seat) so the server
// can show cost per agent, task and member; an old batch (no labels) decodes
// with none.
func TestGatewayRollupLabelsRoundTrip(t *testing.T) {
	r := DefaultCodecRegistry()
	b, _ := json.Marshal(MsgGatewayUsageBatch{DaemonID: "d1", Seq: 1, WorkspaceID: "w",
		Rollups: []GatewayUsageRollup{{UsageDate: "2026-11-20", Agent: "claude", Task: "run-42", Seat: SeatWorker, CostMicroUSD: 7, Calls: 1}}})
	got, err := r.Decode(TagGatewayUsageBatch, b)
	if err != nil {
		t.Fatal(err)
	}
	ro := got.(*MsgGatewayUsageBatch).Rollups[0]
	if ro.Agent != "claude" || ro.Task != "run-42" || ro.Seat != "worker" {
		t.Fatalf("rollup = %+v", ro)
	}
	got, err = r.Decode(TagGatewayUsageBatch, []byte(`{"daemon_id":"d","seq":1,"workspace_id":"w","rollups":[{"usage_date":"2026-11-20","in_tokens":1,"out_tokens":1,"cost_micro_usd":0,"calls":1}]}`))
	if err != nil || got.(*MsgGatewayUsageBatch).Rollups[0].Agent != "" {
		t.Fatalf("old batch: %#v %v", got, err)
	}
}
