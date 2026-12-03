// SPDX-License-Identifier: Apache-2.0

package msg

import (
	"encoding/json"
	"testing"
)

// E6-B: a pane's daily estimated-cost ceiling (micro-USD) beside its token
// ceiling. Additive: an old message decodes exactly as before.
func TestUsageUSDBudgetRoundTrip(t *testing.T) {
	r := DefaultCodecRegistry()
	set := MsgUsageBudgetSet{PaneID: "p1", USD: true, CeilingMicroUSD: 5_000_000}
	b, _ := json.Marshal(set)
	got, err := r.Decode(TagUsageBudgetSet, b)
	if err != nil || *got.(*MsgUsageBudgetSet) != set {
		t.Fatalf("budget set: %#v %v", got, err)
	}
	reply := MsgUsageCheckReply{PaneID: "p1", Ok: false, Scope: UsageScopePaneUSD, SpentMicroUSD: 5_100_000, CeilingMicroUSD: 5_000_000}
	b, _ = json.Marshal(reply)
	got, err = r.Decode(TagUsageCheckReply, b)
	if err != nil || *got.(*MsgUsageCheckReply) != reply {
		t.Fatalf("check reply: %#v %v", got, err)
	}
	snap := MsgUsageSnapshotReply{Ceilings: []UsageCeiling{{PaneID: "p1", CeilingMicroUSD: 5_000_000, SpentMicroUSD: 1}}}
	b, _ = json.Marshal(snap)
	got, err = r.Decode(TagUsageSnapshotReply, b)
	if err != nil || got.(*MsgUsageSnapshotReply).Ceilings[0].CeilingMicroUSD != 5_000_000 {
		t.Fatalf("snapshot: %#v %v", got, err)
	}
	// An old token-only message is a token message: USD false, no dollar figures.
	got, err = r.Decode(TagUsageBudgetSet, []byte(`{"pane_id":"p1","ceiling_tokens":1000}`))
	if err != nil || got.(*MsgUsageBudgetSet).USD || got.(*MsgUsageBudgetSet).CeilingTokens != 1000 {
		t.Fatalf("old budget set: %#v %v", got, err)
	}
	// The new fields are omitted when unset, so an old reader sees the old shape.
	b, _ = json.Marshal(MsgUsageCheckReply{PaneID: "p1", Ok: true})
	if string(b) != `{"pane_id":"p1","spent_tokens":0,"ceiling_tokens":0,"ok":true}` {
		t.Errorf("token-only reply grew fields: %s", b)
	}
}
