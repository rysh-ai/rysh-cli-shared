// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// KP-1 (claims + heymates 2026-11-30: the packs are not public): the open-source
// build embeds no pack. It must still build and serve every tool by name, and
// each tool must answer "not available" instead of failing or panicking.
func TestOSSBuildHasNoPacksAndEveryToolStillAnswers(t *testing.T) {
	if HasPacks() {
		t.Fatal("HasPacks() = true in a rysh_oss build: the packs are embedded")
	}
	if ents, _ := knowledgeFS.ReadDir("."); len(ents) != 0 {
		t.Fatalf("the rysh_oss knowledge FS holds %d entries, want none", len(ents))
	}
	kb, err := loadKnowledge()
	if err != nil || kb == nil {
		t.Fatalf("loadKnowledge() = %v, %v; want an empty knowledge base", kb, err)
	}
	tools := OptInTools(nil, nil)
	if len(tools) != len(AllToolNames()) {
		t.Fatalf("OptInTools = %d tools, want %d (every name)", len(tools), len(AllToolNames()))
	}
	for _, tl := range tools {
		out, err := tl.Execute(context.Background(), json.RawMessage(`{}`))
		if err != nil || out == nil {
			t.Fatalf("%s: Execute = %v, %v", tl.Spec().Name, out, err)
		}
		if strings.Contains(out.Error, "internal error") {
			t.Fatalf("%s panicked on the empty knowledge base: %q", tl.Spec().Name, out.Error)
		}
	}
}
