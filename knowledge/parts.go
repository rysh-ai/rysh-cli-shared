// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Part is one part under a reply (hm-order-011 wire format, the
// family_messages.parts row and the API's "parts" key): an "image" (a dish
// photo, show_image), a "choices" question with tappable options (ask_choice)
// or a "story", the step-by-step "Cook it with me" card (cook_with_me,
// hm-order-015). The tools build every URL, credit and step from the
// embedded pack, never from model text; a part that arrives from anywhere
// else is re-checked with CheckPart. A reply has at most one choices part
// (its URL is empty, and a reply holds each URL once). Choices and Story are
// pointers so a Part stays comparable.
type Part struct {
	Type      string   `json:"type"` // "image", "choices" or "story"
	URL       string   `json:"url,omitempty"`
	Alt       string   `json:"alt,omitempty"`
	Credit    string   `json:"credit,omitempty"`
	CreditURL string   `json:"credit_url,omitempty"`
	Choices   *Choices `json:"choices,omitempty"`
	Story     *Story   `json:"story,omitempty"`
}

// AddResult is what a Sink did with a part.
type AddResult int

const (
	PartAdded     AddResult = iota
	PartDuplicate           // that photo is already under the reply
	PartFull                // the reply has MaxPartsPerReply photos
	PartFailed              // the host could not take it (nothing is shown)
)

// Sink is where show_image, ask_choice and cook_with_me put their part for
// the reply being written.
// The host binds it to its own per-turn state (the server engine's slot, a
// hosted pane's link to `rysh family serve`).
type Sink interface {
	// SiblingAsk reports that this turn answers another mate, not the user:
	// no photo may be shown (it would never reach the user's chat).
	SiblingAsk() bool
	// AddPart adds a part to this turn's reply: the same URL once, at most
	// MaxPartsPerReply.
	AddPart(Part) AddResult
}

// Collector holds one reply's parts: the same URL once, at most
// MaxPartsPerReply. Safe for concurrent use; the zero value is empty.
type Collector struct {
	mu    sync.Mutex
	parts []Part
}

// Add adds p unless its URL is already there or the reply is full.
func (c *Collector) Add(p Part) AddResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.parts {
		if x.URL == p.URL {
			return PartDuplicate
		}
	}
	if len(c.parts) >= MaxPartsPerReply {
		return PartFull
	}
	c.parts = append(c.parts, p)
	return PartAdded
}

// Take returns the parts and empties the collector.
func (c *Collector) Take() []Part {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.parts
	c.parts = nil
	return p
}

// Reset empties the collector.
func (c *Collector) Reset() { c.Take() }

// CheckPart re-checks a part that came from outside this process (a hosted
// avatar's container): it passes only when it is exactly the part a tool
// builds. An image must be the part show_image builds for a row of the
// embedded images.json, found by the file name in its URL — the URL fixed
// to ImageBase + a plain .jpg name, the alt, credit and credit_url all from
// that row; a choices part must be what ask_choice builds from its own
// question and labels (every picture and credit from the pack); a story
// must be cook_with_me's for its recipe, word for word. Any other image must
// be a show_picture illustration and any story with a pack show_me's
// (showme.go), both rebuilt from the pack. The returned part is the rebuilt
// one.
func CheckPart(p Part) (Part, bool) {
	switch p.Type {
	case "image":
	case "choices":
		return checkChoicesPart(p)
	case "story":
		return checkStoryPart(p)
	default:
		return Part{}, false
	}
	if p.Choices != nil || p.Story != nil {
		return Part{}, false
	}
	file, ok := strings.CutPrefix(p.URL, ImageBase)
	if !ok || !imageFileRE.MatchString(file) {
		return checkIllustration(p)
	}
	kb, err := loadKnowledge()
	if err != nil {
		return Part{}, false
	}
	im, ok := kb.byFile[file]
	if !ok {
		return Part{}, false
	}
	want, ok := imagePart(im)
	if !ok || want != p {
		return Part{}, false
	}
	return want, true
}

// CheckParts is CheckPart over a reply's parts: the ones that pass, the same
// URL once and at most MaxPartsPerReply, and how many were refused.
func CheckParts(in []Part) ([]Part, int) {
	var c Collector
	refused := 0
	for _, p := range in {
		good, ok := CheckPart(p)
		if !ok {
			refused++
			continue
		}
		c.Add(good)
	}
	return c.Take(), refused
}

func decodeParams(params json.RawMessage, v any) error {
	if len(params) == 0 {
		return nil
	}
	if err := json.Unmarshal(params, v); err != nil {
		return fmt.Errorf("invalid parameters: %v", err)
	}
	return nil
}
