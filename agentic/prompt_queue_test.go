// SPDX-License-Identifier: Apache-2.0

package agentic

import (
	"testing"

	"github.com/asynkron/protoactor-go/actor"
	"github.com/rysh-ai/rysh-cli-shared/msg"
)

// QA-36: a delivery to a busy agent (the courier, `rysh family serve`) must
// wait for the run in flight, never cancel it. A Queue prompt waits in order
// behind the active run; only an ordinary prompt keeps last-prompt-wins.

func TestHandlePrompt_QueuedPromptNeverCancelsTheActiveRun(t *testing.T) {
	cancelled := false
	a := &LLMPromptExecutionActor{
		paneID:     "pane-1",
		activeOrch: &actor.PID{},
		cancelFn:   func() { cancelled = true },
	}
	first := &msg.MsgAgenticPrompt{RequestID: "c1", Prompt: "courier delivery", Queue: true}
	second := &msg.MsgAgenticPrompt{RequestID: "c2", Prompt: "another delivery", Queue: true}
	a.handlePrompt(nil, first)
	a.handlePrompt(nil, second)

	if cancelled || a.cancelFn == nil {
		t.Fatal("a Queue prompt cancelled the run in flight")
	}
	if a.pendingPrompt != nil {
		t.Fatalf("a Queue prompt took the last-prompt-wins slot: %+v", a.pendingPrompt)
	}
	if len(a.queuedPrompts) != 2 || a.queuedPrompts[0] != first || a.queuedPrompts[1] != second {
		t.Fatalf("queued = %+v, want both in arrival order", a.queuedPrompts)
	}
}

// When the run ends, a superseding (ordinary) prompt still goes first, then
// the queue in order.
func TestNextPrompt_SupersedingFirstThenQueueInOrder(t *testing.T) {
	q1 := &msg.MsgAgenticPrompt{RequestID: "q1", Queue: true}
	q2 := &msg.MsgAgenticPrompt{RequestID: "q2", Queue: true}
	user := &msg.MsgAgenticPrompt{RequestID: "u"}
	a := &LLMPromptExecutionActor{pendingPrompt: user, queuedPrompts: []*msg.MsgAgenticPrompt{q1, q2}}
	for _, want := range []*msg.MsgAgenticPrompt{user, q1, q2, nil} {
		if got := a.nextPrompt(); got != want {
			t.Fatalf("nextPrompt = %+v, want %+v", got, want)
		}
	}
}

// The queue is bounded: past the cap a Queue prompt is refused, never
// silently dropped and never allowed to cancel the run.
func TestHandlePrompt_QueueIsBounded(t *testing.T) {
	a := &LLMPromptExecutionActor{paneID: "pane-1", activeOrch: &actor.PID{}, cancelFn: func() {}}
	for i := 0; i < maxQueuedPrompts+3; i++ {
		a.handlePrompt(nil, &msg.MsgAgenticPrompt{Queue: true})
	}
	if len(a.queuedPrompts) != maxQueuedPrompts {
		t.Fatalf("queued %d, want the cap %d", len(a.queuedPrompts), maxQueuedPrompts)
	}
	if a.cancelFn == nil {
		t.Fatal("an overflowing Queue prompt cancelled the run")
	}
}

// The run's first status names the prompt it runs, so a caller that sent a
// RequestID can tell its own run from one queued ahead of it.
func TestPlanningStatusCarriesTheRequestID(t *testing.T) {
	st := runStatus("orch-1", "req-7", "planning", 0, 10)
	if st.RequestID != "req-7" || st.OrchestratorID != "orch-1" || st.Phase != "planning" {
		t.Fatalf("status = %+v", st)
	}
}

// C6 (qa B9 step 10): an interrupt stops the agent. A steer queued behind the
// interrupted run must not start a new turn when that run's Done arrives,
// or that turn asks for the same approval again and needs_you never clears.
// The interrupt drops the queued deliveries and any superseding prompt.
func TestHandleCancel_DropsQueuedAndPendingPrompts(t *testing.T) {
	cancelled := false
	a := &LLMPromptExecutionActor{
		paneID:        "pane-1",
		activeOrch:    &actor.PID{},
		cancelFn:      func() { cancelled = true },
		pendingPrompt: &msg.MsgAgenticPrompt{RequestID: "u"},
		queuedPrompts: []*msg.MsgAgenticPrompt{{RequestID: "steer", Queue: true}, {RequestID: "q2", Queue: true}},
	}
	a.handleCancel()

	if !cancelled || a.cancelFn != nil {
		t.Fatal("the interrupt did not cancel the run in flight")
	}
	if a.pendingPrompt != nil || len(a.queuedPrompts) != 0 {
		t.Fatalf("after an interrupt: pending %+v, queued %d; want none", a.pendingPrompt, len(a.queuedPrompts))
	}
	if p := a.nextPrompt(); p != nil {
		t.Fatalf("the interrupted run's Done would start %+v", p)
	}
}

// An interrupt with nothing queued still cancels and leaves nothing behind.
func TestHandleCancel_NothingQueued(t *testing.T) {
	cancelled := false
	a := &LLMPromptExecutionActor{paneID: "pane-1", activeOrch: &actor.PID{}, cancelFn: func() { cancelled = true }}
	a.handleCancel()
	if !cancelled || a.nextPrompt() != nil {
		t.Fatalf("cancelled %v, next %+v", cancelled, a.nextPrompt())
	}
}

// A delivery sent AFTER the interrupt is a new instruction: it still waits
// for the interrupted run to end and then starts.
func TestHandleCancel_DeliveryAfterTheInterruptStillRuns(t *testing.T) {
	a := &LLMPromptExecutionActor{paneID: "pane-1", activeOrch: &actor.PID{}, cancelFn: func() {}}
	a.handleCancel()
	later := &msg.MsgAgenticPrompt{RequestID: "later", Queue: true}
	a.handlePrompt(nil, later)
	if p := a.nextPrompt(); p != later {
		t.Fatalf("next = %+v, want the delivery sent after the interrupt", p)
	}
}
