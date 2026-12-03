// SPDX-License-Identifier: Apache-2.0

package msg

import "time"

// ---------------------------------------------------------------------------
// Usage ledger messages (roadmap design 003).
//
// One usage schema, multiple producers: rysh's own agentic orchestrator today,
// the governance proxy (design 001) and CI/eval runners (design 009) later.
// All flow to rysh.pane.{paneID}.usage where the UsageActor aggregates them.
// ---------------------------------------------------------------------------

// Usage record source discriminators. Source disambiguates producers so
// records are never double-counted (rysh's own direct calls never route
// through the proxy; the field says which producer emitted the record).
const (
	UsageSourceAgent = "agent" // rysh's own agentic orchestrator
	UsageSourceProxy = "proxy" // governance proxy (wrapped third-party CLI)
	UsageSourceEval  = "eval"  // eval harness
	UsageSourceCI    = "ci"    // headless CI run
)

// MsgUsageRecord is a single token/cost accounting record for one LLM call.
// Token counts are the provider's own reported numbers (never estimates when
// a usage block exists). CostMicroUSD is computed at record time from the
// pricing table; 0 (with a set model) means the model was not priced.
type MsgUsageRecord struct {
	PaneID    string `json:"pane_id"`
	AgentName string `json:"agent_name,omitempty"`
	// Tenant attributes this record to a customer as well as a pane
	// (design 022 §4.3). It is a SECOND INDEX over the same record, never a
	// second record: session totals are summed from the pane rollup only, so
	// tenant accounting cannot double-count `##cost`. Empty ⇒ untenanted.
	Tenant string `json:"tenant,omitempty"`
	// Task attributes this record to a task (CF, R19): a third index of the
	// same kind as Tenant, never a second record. Empty ⇒ the ledger labels it
	// from the pane (its task meta, else its Claude session), else none.
	Task string `json:"task,omitempty"`
	// Seat is the role of the call inside its task (G14 planner/worker
	// routing): one of the Seat* values, else ignored by the ledger. Split
	// of a task's cost, never a second record.
	Seat         string    `json:"seat,omitempty"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model,omitempty"`
	Source       string    `json:"source"`
	InTokens     int       `json:"in_tokens"`
	OutTokens    int       `json:"out_tokens"`
	CacheRead    int       `json:"cache_read,omitempty"`
	CacheWrite   int       `json:"cache_write,omitempty"`
	CostMicroUSD int64     `json:"cost_micro_usd"`
	TS           time.Time `json:"ts"`
}

// MsgUsageCheck is a hot-path budget query answered by the UsageActor on the
// usage.check request/reply subject. Callers cache the reply ~2s.
type MsgUsageCheck struct {
	PaneID string `json:"pane_id"`
	// Tenant, when set, asks the ledger to check the TENANT's ceiling as well
	// as the pane's (design 022 §4.3). The stricter of the two binds: a pane
	// with headroom under a tenant that is out of budget must still be refused.
	Tenant string `json:"tenant,omitempty"`
}

// MsgUsageCheckReply reports the pane's spend against its ceiling. CeilingTokens
// == 0 means no ceiling is set (Ok is then always true).
type MsgUsageCheckReply struct {
	PaneID        string `json:"pane_id"`
	SpentTokens   int64  `json:"spent_tokens"`
	CeilingTokens int64  `json:"ceiling_tokens"`
	Ok            bool   `json:"ok"`
	// Scope names which ceiling the figures above describe: "" or "pane" for
	// the pane's own, "tenant" when the tenant's ceiling is the binding one.
	// Without it the refusal message would name the wrong budget and point the
	// operator at the wrong command.
	Scope string `json:"scope,omitempty"`
	// Tenant echoes the tenant the check was made for, when Scope == "tenant".
	Tenant string `json:"tenant,omitempty"`
	// SpentMicroUSD / CeilingMicroUSD are the pane's estimated cost today and
	// its daily cost ceiling, when Scope == "pane_usd" (E6-B).
	SpentMicroUSD   int64 `json:"spent_micro_usd,omitempty"`
	CeilingMicroUSD int64 `json:"ceiling_micro_usd,omitempty"`
}

// Usage check scopes.
const (
	UsageScopePane   = "pane"
	UsageScopeTenant = "tenant"
	// UsageScopePaneUSD: the pane's daily estimated-cost ceiling bound (E6-B).
	UsageScopePaneUSD = "pane_usd"
)

// MsgUsageSnapshotRequest asks the UsageActor for aggregates. Window is
// "today" (default) or "week".
type MsgUsageSnapshotRequest struct {
	Window string `json:"window"`
}

// UsageAgg is a rolled-up aggregate for one key (pane ID or agent name).
type UsageAgg struct {
	Key          string `json:"key"`
	Label        string `json:"label,omitempty"`
	InTokens     int64  `json:"in_tokens"`
	OutTokens    int64  `json:"out_tokens"`
	CacheRead    int64  `json:"cache_read"`
	CacheWrite   int64  `json:"cache_write"`
	CostMicroUSD int64  `json:"cost_micro_usd"`
	Calls        int64  `json:"calls"`
	// UnknownCost is set when at least one record folded into this aggregate
	// had a model with no pricing entry — cost is then a lower bound and the
	// UI flags it with a tilde rather than inventing a dollar figure.
	UnknownCost bool `json:"unknown_cost,omitempty"`
}

// UsageCeiling reports a pane's configured token ceiling and current spend.
type UsageCeiling struct {
	PaneID        string `json:"pane_id"`
	CeilingTokens int64  `json:"ceiling_tokens"`
	SpentTokens   int64  `json:"spent_tokens"`
	// The pane's daily estimated-cost ceiling and today's estimate (E6-B).
	CeilingMicroUSD int64 `json:"ceiling_micro_usd,omitempty"`
	SpentMicroUSD   int64 `json:"spent_micro_usd,omitempty"`
}

// MsgUsageSnapshotReply carries the aggregates for a window.
type MsgUsageSnapshotReply struct {
	Window              string     `json:"window"`
	SessionCostMicroUSD int64      `json:"session_cost_micro_usd"`
	SessionTokens       int64      `json:"session_tokens"`
	ByPane              []UsageAgg `json:"by_pane"`
	ByAgent             []UsageAgg `json:"by_agent"`
	// ByTask (CF): spend by task, a second index like ByAgent (never part of
	// the session total).
	ByTask []UsageAgg `json:"by_task,omitempty"`
	// ByTaskSeat splits ByTask by seat: Key "<task>/<seat>", Label the seat.
	ByTaskSeat []UsageAgg     `json:"by_task_seat,omitempty"`
	Ceilings   []UsageCeiling `json:"ceilings,omitempty"`
}

// MsgUsageBudgetSet sets (or clears, with CeilingTokens == 0) a pane's soft
// alarm + hard token ceiling used by the usage.check endpoint.
//
// With USD set it is the pane's daily estimated-cost ceiling instead (E6-B):
// CeilingMicroUSD sets it, 0 clears it, and the token ceiling is untouched.
// An old sender never sets USD, so its message keeps its old meaning.
type MsgUsageBudgetSet struct {
	PaneID          string `json:"pane_id"`
	CeilingTokens   int64  `json:"ceiling_tokens"`
	USD             bool   `json:"usd,omitempty"`
	CeilingMicroUSD int64  `json:"ceiling_micro_usd,omitempty"`
}

// Seats a usage record may name (G14). Anything else is not indexed.
const (
	SeatPlanner = "planner"
	SeatWorker  = "worker"
	SeatJudge   = "judge"
)

// ValidUsageSeat says whether s is one of the Seat* values.
func ValidUsageSeat(s string) bool { return s == SeatPlanner || s == SeatWorker || s == SeatJudge }

// MsgUsagePaneLabels (CF, R19) is what the ledger attributes a pane's spend
// to: its agent (agent.kind) and its task (task meta, else its Claude
// session). A pane sends it on its own usage subject when either changes; an
// empty field clears it. Labels only, never content.
type MsgUsagePaneLabels struct {
	PaneID string `json:"pane_id"`
	Agent  string `json:"agent,omitempty"`
	Task   string `json:"task,omitempty"`
}

// TypeTags for usage messages.
const (
	TagUsageRecord          = "MsgUsageRecord"
	TagUsageCheck           = "MsgUsageCheck"
	TagUsageCheckReply      = "MsgUsageCheckReply"
	TagUsageSnapshotRequest = "MsgUsageSnapshotRequest"
	TagUsageSnapshotReply   = "MsgUsageSnapshotReply"
	TagUsageBudgetSet       = "MsgUsageBudgetSet"
	TagUsagePaneLabels      = "MsgUsagePaneLabels"
)

// UsageSubject is the per-pane usage record subject.
func UsageSubject(paneID string) string { return T("pane", paneID, "usage") }

// UsageWildcardSubject matches every pane's usage subject (UsageActor sub).
func UsageWildcardSubject() string { return T("pane", "*", "usage") }

// UsageCheckSubject is the request/reply budget-check subject.
func UsageCheckSubject() string { return T("usage", "check") }

// UsageInboxSubject is the UsageActor control/snapshot inbox subject.
func UsageInboxSubject() string { return T("usage", "inbox") }

// SendUsageRecord publishes a usage record to the producing pane's usage
// subject (data-plane publish — no mailbox hop).
func (p *NATSPublisher) SendUsageRecord(rec *MsgUsageRecord) error {
	return p.Send(UsageSubject(rec.PaneID), rec)
}

// SendUsagePaneLabels publishes a pane's attribution labels to its usage
// subject, where the ledger listens.
func (p *NATSPublisher) SendUsagePaneLabels(l *MsgUsagePaneLabels) error {
	return p.Send(UsageSubject(l.PaneID), l)
}

// RegisterUsageCodecs registers all usage message codecs on r.
func RegisterUsageCodecs(r *CodecRegistry) {
	r.Register(TagUsageRecord, "*msg.MsgUsageRecord", jsonDecoder[MsgUsageRecord]())
	r.Register(TagUsageCheck, "*msg.MsgUsageCheck", jsonDecoder[MsgUsageCheck]())
	r.Register(TagUsageCheckReply, "*msg.MsgUsageCheckReply", jsonDecoder[MsgUsageCheckReply]())
	r.Register(TagUsageSnapshotRequest, "*msg.MsgUsageSnapshotRequest", jsonDecoder[MsgUsageSnapshotRequest]())
	r.Register(TagUsageSnapshotReply, "*msg.MsgUsageSnapshotReply", jsonDecoder[MsgUsageSnapshotReply]())
	r.Register(TagUsageBudgetSet, "*msg.MsgUsageBudgetSet", jsonDecoder[MsgUsageBudgetSet]())
	r.Register(TagUsagePaneLabels, "*msg.MsgUsagePaneLabels", jsonDecoder[MsgUsagePaneLabels]())
}
