// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	sharedtools "github.com/rysh-ai/rysh-cli-shared/tools"
)

// hm-order-015: Basil's chat with choices and a cooking story. ask_choice
// puts one question with 2-6 tappable options under the reply (a dish
// option shows as a card with its pack photo and credit); cook_with_me puts
// the "Cook it with me" card of one recipe under it: every step word for
// word from the pack, with its minutes, and one illustration per step under
// ImageBase steps/<recipe-id>/<n>.webp (AI-made illustrations, never
// called photos: Kind "illustration"). The model writes only the question,
// the labels and the notes; every URL, credit and step comes from the pack.
// Old clients ignore both part types and show the reply text.

const (
	minChoiceOptions = 2
	maxChoiceOptions = 6
	maxQuestionRunes = 200
	maxLabelRunes    = 60
	maxNoteRunes     = 100
)

// Choices is a question with tappable options (a "choices" part).
type Choices struct {
	Question   string         `json:"question"`
	Options    []ChoiceOption `json:"options"`
	AllowOther bool           `json:"allow_other,omitempty"` // the client offers "something else" (free text)
}

// ChoiceOption is one option: a chip, or a dish card when it names a
// recipe (Image and its credit then come from images.json; a dish without a
// free photo is a card without a picture).
type ChoiceOption struct {
	Label     string `json:"label"`
	Note      string `json:"note,omitempty"`
	RecipeID  string `json:"recipe_id,omitempty"`
	Image     string `json:"image,omitempty"`
	Credit    string `json:"credit,omitempty"`
	CreditURL string `json:"credit_url,omitempty"`
}

// Story is the "Cook it with me" card of one recipe, or a show_me card of
// another pack (Pack, ItemID and Mode set, no RecipeID; showme.go); the
// part's URL is the base of its step illustrations.
type Story struct {
	RecipeID string      `json:"recipe_id,omitempty"`
	Pack     string      `json:"pack,omitempty"`
	ItemID   string      `json:"item_id,omitempty"`
	Title    string      `json:"title"`
	Kind     string      `json:"kind"`           // "illustration" (AI-made step pictures, never photos) or "text" (no step pictures)
	Mode     string      `json:"mode,omitempty"` // "" cook, ModeSteps or ModeStory
	Steps    []StoryStep `json:"steps"`
	// Credit and CreditURL are a guide's own attribution from the pack (Nell's
	// NHS-based guides: the OGL v3.0 line and its licence page), shown on the card.
	Credit    string `json:"credit,omitempty"`
	CreditURL string `json:"credit_url,omitempty"`
}

// StoryStep is one recipe step; its picture is <part URL><N>.webp (on an
// "illustration" story).
type StoryStep struct {
	N       int     `json:"n"`
	Text    string  `json:"text"`
	Minutes int     `json:"minutes,omitempty"` // a timer, when the step has a time
	Breath  *Breath `json:"breath,omitempty"`  // the breathing circle of a breathing or grounding step
}

// Breath is what a breathing circle does on a step: grow ("in"), stay
// ("hold"), shrink ("out") for Count seconds, or a slow in-and-out "cycle".
// Count is 0 when the step gives none.
type Breath struct {
	Phase string `json:"phase"`
	Count int    `json:"count,omitempty"`
}

var askChoiceSpec = sharedtools.ToolSpec{
	Name: "ask_choice",
	Description: "Ask the user one question with 2 to 6 short options they tap (they appear as buttons under your reply). " +
		"Give an option the recipe_id of a library dish to show it as a card with its photo. One question per reply.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"question": {"type": "string", "description": "The question, short (for example: How much time do you have?)."},
			"options": {
				"type": "array",
				"description": "2 to 6 options, each a few words.",
				"items": {
					"type": "object",
					"properties": {
						"label": {"type": "string", "description": "The option, a few words (for example: 30 minutes)."},
						"note": {"type": "string", "description": "One short line under the label, optional."},
						"recipe_id": {"type": "string", "description": "A recipe id from find_recipe when the option is a dish, optional."}
					},
					"required": ["label"]
				}
			},
			"allow_other": {"type": "boolean", "description": "True to also let the user type their own answer."}
		},
		"required": ["question", "options"]
	}`),
}

var cookWithMeSpec = sharedtools.ToolSpec{
	Name: "cook_with_me",
	Description: "Open the step-by-step \"Cook it with me\" card of a library recipe under your reply: " +
		"each step with an illustration, Next and Back, and a timer where the step has a time.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"recipe_id": {"type": "string", "description": "The recipe id from find_recipe."}},
		"required": ["recipe_id"]
	}`),
}

// cleanText is model text for a chip or a question: format characters
// (bidi overrides and isolates, zero-width) are dropped, control characters
// and runs of space become one space, cut to max runes.
func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max-1])) + "…"
	}
	return s
}

type choiceInput struct {
	Question string `json:"question"`
	Options  []struct {
		Label    string `json:"label"`
		Note     string `json:"note"`
		RecipeID string `json:"recipe_id"`
	} `json:"options"`
	AllowOther bool `json:"allow_other"`
}

// buildChoices is the choices part of a question: the model's words
// cleaned, every picture and credit from the pack.
func buildChoices(kb *knowledgeBase, in choiceInput) (Part, error) {
	c := &Choices{Question: cleanText(in.Question, maxQuestionRunes), AllowOther: in.AllowOther}
	if c.Question == "" {
		return Part{}, errors.New("question is required")
	}
	if n := len(in.Options); n < minChoiceOptions || n > maxChoiceOptions {
		return Part{}, fmt.Errorf("give %d to %d options (got %d)", minChoiceOptions, maxChoiceOptions, n)
	}
	seen := map[string]bool{}
	for _, o := range in.Options {
		opt := ChoiceOption{Label: cleanText(o.Label, maxLabelRunes), Note: cleanText(o.Note, maxNoteRunes)}
		if opt.Label == "" {
			return Part{}, errors.New("every option needs a label")
		}
		if k := strings.ToLower(opt.Label); seen[k] {
			return Part{}, fmt.Errorf("two options are both %q", opt.Label)
		} else {
			seen[k] = true
		}
		if id := strings.ToLower(strings.TrimSpace(o.RecipeID)); id != "" {
			if _, ok := kb.recipes[id]; !ok {
				return Part{}, fmt.Errorf("no recipe with id %q; use find_recipe to find ids", o.RecipeID)
			}
			opt.RecipeID = id
			if im, ok := kb.imageFor[id]; ok {
				if ip, ok := imagePart(im); ok {
					opt.Image, opt.Credit, opt.CreditURL = ip.URL, ip.Credit, ip.CreditURL
				}
			}
		}
		c.Options = append(c.Options, opt)
	}
	return Part{Type: "choices", Choices: c}, nil
}

func askChoice(kb *knowledgeBase, params json.RawMessage, sink Sink) (string, error) {
	var in choiceInput
	if err := decodeParams(params, &in); err != nil {
		return "", err
	}
	part, err := buildChoices(kb, in)
	if err != nil {
		return "", err
	}
	if sink == nil {
		return "", errors.New("options cannot be shown here; ask in your reply text")
	}
	if sink.SiblingAsk() {
		return "You are answering another mate, so no options can be shown here: they appear only in your own chat with the user.", nil
	}
	switch sink.AddPart(part) {
	case PartDuplicate:
		return "This reply already has its one question; ask one question at a time.", nil
	case PartFull:
		return "This reply is full; ask in your reply text.", nil
	case PartFailed:
		return "The options cannot be shown right now; ask in your reply text and list the options there.", nil
	}
	return fmt.Sprintf("The question and its %d options appear as buttons under your reply. Ask the question in one short line and do not list the options again. The user's tap comes back as their next message.", len(part.Choices.Options)), nil
}

// storyPart is the "Cook it with me" part of a recipe, all from the pack.
func storyPart(kb *knowledgeBase, id string) (Part, bool) {
	r, ok := kb.recipes[id]
	if !ok || len(r.Steps) == 0 || !imageFileRE.MatchString(id+".jpg") {
		return Part{}, false
	}
	st := &Story{RecipeID: r.ID, Title: r.Name, Kind: "illustration"}
	for _, s := range r.Steps {
		step := StoryStep{N: s.N, Text: s.Text}
		if s.Minutes != nil {
			step.Minutes = *s.Minutes
		}
		st.Steps = append(st.Steps, step)
	}
	return Part{Type: "story", URL: ImageBase + "steps/" + r.ID + "/", Alt: r.Name, Story: st}, true
}

func cookWithMe(kb *knowledgeBase, params json.RawMessage, sink Sink) (string, error) {
	var p struct {
		RecipeID string `json:"recipe_id"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	id := strings.ToLower(strings.TrimSpace(p.RecipeID))
	if id == "" {
		return "", errors.New("recipe_id is required (from find_recipe)")
	}
	if sink == nil {
		return "", errors.New("the cooking card cannot be shown here; give the steps in your reply")
	}
	if sink.SiblingAsk() {
		return "You are answering another mate, so no cooking card can be shown here: it appears only in your own chat with the user.", nil
	}
	part, ok := storyPart(kb, id)
	if !ok {
		return fmt.Sprintf("No recipe with id %q. Use find_recipe to find ids.", p.RecipeID), nil
	}
	switch sink.AddPart(part) {
	case PartDuplicate:
		return "That cooking card is already under your reply.", nil
	case PartFull:
		return fmt.Sprintf("This reply already has %d parts; no more can be added.", MaxPartsPerReply), nil
	case PartFailed:
		return "The cooking card cannot be shown right now; give the steps in your reply.", nil
	}
	return fmt.Sprintf("The \"Cook it with me\" card for %s (%d steps, with illustrations and timers) appears under your reply. Mention it in one short line; do not paste the steps again.", part.Alt, len(part.Story.Steps)), nil
}

// checkChoicesPart passes a choices part only as buildChoices makes it from
// its own question and labels.
func checkChoicesPart(p Part) (Part, bool) {
	if p.Choices == nil || p.Story != nil || p.URL != "" || p.Alt != "" || p.Credit != "" || p.CreditURL != "" {
		return Part{}, false
	}
	kb, err := loadKnowledge()
	if err != nil {
		return Part{}, false
	}
	in := choiceInput{Question: p.Choices.Question, AllowOther: p.Choices.AllowOther}
	for _, o := range p.Choices.Options {
		in.Options = append(in.Options, struct {
			Label    string `json:"label"`
			Note     string `json:"note"`
			RecipeID string `json:"recipe_id"`
		}{o.Label, o.Note, o.RecipeID})
	}
	want, err := buildChoices(kb, in)
	if err != nil || !reflect.DeepEqual(want, p) {
		return Part{}, false
	}
	return want, true
}

// checkStoryPart passes a story only as storyPart makes it for its recipe.
func checkStoryPart(p Part) (Part, bool) {
	if p.Story == nil || p.Choices != nil {
		return Part{}, false
	}
	if p.Story.Pack != "" {
		return checkPackStoryPart(p)
	}
	kb, err := loadKnowledge()
	if err != nil {
		return Part{}, false
	}
	want, ok := storyPart(kb, p.Story.RecipeID)
	if !ok || !reflect.DeepEqual(want, p) {
		return Part{}, false
	}
	return want, true
}
