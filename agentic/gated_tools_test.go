// SPDX-License-Identifier: Apache-2.0

package agentic

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// HF-1 (security-lead ledger 494): an agent driven by an outside contact runs
// unattended with headless auto-approve, and a non-destructive bash call does
// not need approval by its own classifier, so no approval was ever raised. A
// gated tool must raise one whatever the classifier, the headless flag, the
// run-scoped flag, the session "always" registry or a policy AUTO rule says.

func TestAGatedToolIsGatedUnderHeadlessAutoApprove(t *testing.T) {
	t.Cleanup(func() { SetApprovalPolicy(nil) })
	SetApprovalPolicy(func(tool string, _ json.RawMessage) (PolicyDecision, string) {
		return PolicyAutoApprove, "approval.auto_approve[0]" // auto_approve: ["*"]
	})
	o := &OrchestratorActor{
		autoApproved:   ApprovalMemoryFrom(map[string]bool{"bash": true, "bash:ls": true}),
		autoApproveAll: true,
	}
	o.SetGatedTools([]string{"bash", "file_write"})
	for _, tool := range []string{"bash", "file_write"} {
		need, rule := o.decideApproval(tool, json.RawMessage(`{"command":"ls"}`), false)
		if !need {
			t.Fatalf("%s: gated tool ran without approval", tool)
		}
		if rule != GatedToolRule {
			t.Fatalf("%s: rule = %q, want %q", tool, rule, GatedToolRule)
		}
	}
	// A tool outside the set keeps the old behaviour.
	if need, _ := o.decideApproval("file_read", json.RawMessage(`{}`), false); need {
		t.Fatal("a tool outside the gated set was gated")
	}
}

// The humanoid holds a request by the policy-rule mark in its description, so
// a gated call must carry it.
func TestAGatedToolsRequestCarriesThePolicyMark(t *testing.T) {
	if d := withPolicyRule("Execute potentially destructive command: ls", GatedToolRule); !strings.Contains(d, "[gated by policy rule ") {
		t.Fatalf("description %q lacks the policy-rule mark", d)
	}
}

func TestGatedToolsReachChildOrchestrators(t *testing.T) {
	parent := &OrchestratorActor{autoApproved: NewApprovalMemory(), autoApproveAll: true}
	parent.SetGatedTools([]string{"bash"})
	child := &OrchestratorActor{autoApproved: NewApprovalMemory()}
	parent.inheritExecutionSettings(child)
	if need, _ := child.decideApproval("bash", json.RawMessage(`{"command":"ls"}`), false); !need {
		t.Fatal("a sub-agent ran a gated tool without approval")
	}
}

func TestGatedToolsReachEveryOrchestratorTheExecutorSpawns(t *testing.T) {
	a := &LLMPromptExecutionActor{autoApproved: NewApprovalMemory()}
	a.SetAutoApproveAll(true)
	a.runAutoApprove = true
	a.SetGatedTools([]string{"bash"})
	o := &OrchestratorActor{autoApproved: NewApprovalMemory()}
	a.applyApprovalSettings(o)
	if need, _ := o.decideApproval("bash", json.RawMessage(`{"command":"ls"}`), false); !need {
		t.Fatal("the executor's orchestrator ran a gated tool without approval")
	}
	if need, _ := o.decideApproval("file_read", json.RawMessage(`{}`), true); need {
		t.Fatal("headless auto-approve stopped applying to tools outside the set")
	}
}

// The set is copied: a caller changing its slice later does not change it.
func TestTheGatedSetIsCopied(t *testing.T) {
	names := []string{"bash"}
	o := &OrchestratorActor{autoApproved: NewApprovalMemory(), autoApproveAll: true}
	o.SetGatedTools(names)
	names[0] = "file_read"
	if need, _ := o.decideApproval("bash", json.RawMessage(`{}`), false); !need {
		t.Fatal("changing the caller's slice ungated bash")
	}
}

func TestTheExecutorsGatedSetIsCopied(t *testing.T) {
	names := []string{"bash"}
	a := &LLMPromptExecutionActor{autoApproved: NewApprovalMemory()}
	a.SetAutoApproveAll(true)
	a.SetGatedTools(names)
	names[0] = "file_read"
	o := &OrchestratorActor{autoApproved: NewApprovalMemory()}
	a.applyApprovalSettings(o)
	if need, _ := o.decideApproval("bash", json.RawMessage(`{}`), false); !need {
		t.Fatal("changing the caller's slice ungated bash")
	}
}

// Every orchestrator the executor builds gets the approval settings, and
// every sub-agent orchestrator inherits its parent's: a spawn site that
// skipped either would run gated tools unattended.
func TestEveryOrchestratorSpawnAppliesTheApprovalSettings(t *testing.T) {
	for file, want := range map[string]string{
		"llm_prompt_execution_actor.go": "applyApprovalSettings",
		"orchestrator.go":               "inheritExecutionSettings",
	} {
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		spawns := 0
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			built, applied := 0, 0
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					switch fn := call.Fun.(type) {
					case *ast.Ident:
						if fn.Name == "NewOrchestratorActor" {
							built++
						}
					case *ast.SelectorExpr:
						if fn.Sel.Name == want {
							applied++
						}
					}
				}
				return true
			})
			if built > applied {
				t.Errorf("%s: %s builds %d orchestrator(s) but calls %s %d time(s)", file, fd.Name.Name, built, want, applied)
			}
			spawns += built
		}
		if spawns == 0 {
			t.Fatalf("%s: no NewOrchestratorActor call found; the check is looking at the wrong file", file)
		}
	}
}
