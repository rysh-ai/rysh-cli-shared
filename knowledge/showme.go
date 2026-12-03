// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"regexp"
	"strings"

	sharedtools "github.com/rysh-ai/rysh-cli-shared/tools"
)

// hm-order-018: pictures for the other packs. show_picture puts one AI-made
// illustration under the reply (a plant, a pet, a breed or its daily care, a
// parenting topic, a book or film genre); show_me puts the step-by-step card
// of a plant's step_by_step (mode "steps") or the illustrated card of a
// bedtime story (mode "story", its paragraphs in StoryScenes scenes) or of
// one of Nell's picture books (a page per picture); Fern's, Max's and Nell's
// care guides (careGuideDirs) open as guide cards at <pack>/steps/<id>/. Every
// URL, alt and step comes from the embedded pack; the pictures are
// heymates-web's apps/web/public/k/<pack>/... (gen_pack.py makes them under
// the same keys). They are illustrations, never photos: the image credit says
// so and has no link, and a genre picture is a mood scene, never a cover or a
// poster. A show_me story carries pack and item_id instead of recipe_id, so a
// client that knows only cook stories ignores it and shows the reply text.

// KBase is where every knowledge picture is served.
const KBase = "https://heymates.app/k/"

// IllustrationCredit is the credit line of an AI-made knowledge picture.
const IllustrationCredit = "Illustration (AI-made)"

// StoryScenes is how many pictures a bedtime story has (gen_pack.SCENES).
const StoryScenes = 5

// Story modes besides cook_with_me's (whose Mode is empty).
const (
	ModeSteps = "steps" // a plant's step_by_step: "Show me"
	ModeStory = "story" // a bedtime story: "Read it with me"
)

var pictureKeyRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// storyScenes is a story's paragraphs in at most StoryScenes groups, as even
// as can be, the first groups the longer ones (gen_pack.scenes: the same
// split, so scene n is picture n).
func storyScenes(text string) []string {
	var paras []string
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			paras = append(paras, p)
		}
	}
	k := min(StoryScenes, len(paras))
	out := make([]string, 0, k)
	for g, i := 0, 0; g < k; g++ {
		n := len(paras) / k
		if g < len(paras)%k {
			n++
		}
		out = append(out, strings.Join(paras[i:i+n], "\n\n"))
		i += n
	}
	return out
}

func illustration(key, alt string) Part {
	return Part{Type: "image", URL: KBase + key + ".webp", Alt: alt, Credit: IllustrationCredit}
}

// buildIllustrations is every show_picture part by URL (CheckPart), keyed as
// gen_pack.py names the files; an item whose key is not a plain slug has none.
func buildIllustrations(kb *knowledgeBase) map[string]Part {
	m := map[string]Part{}
	add := func(alt string, key ...string) {
		for _, k := range key {
			for _, seg := range strings.Split(strings.ReplaceAll(k, "--", "/"), "/") {
				if !pictureKeyRE.MatchString(seg) {
					return
				}
			}
		}
		p := illustration(path.Join(key...), alt)
		m[p.URL] = p
	}
	for _, p := range kb.plants {
		add(p.Name, "garden", p.ID)
	}
	for _, p := range kb.pets {
		add(p.Species, "pets", p.ID)
		add("Caring for a "+strings.ToLower(p.Species), "pets", "care", p.ID)
		for _, b := range p.Breeds {
			add(b.Name+" ("+strings.ToLower(p.Species)+")", "pets", "breeds", p.ID+"--"+slugify(b.Name))
		}
	}
	for _, s := range kb.stages {
		add(s.Stage, "parenting", "topics", s.slug)
	}
	for _, t := range parentingTopics {
		add(t.alt, "parenting", "topics", t.key)
	}
	for kind, gs := range kb.genres {
		what := " books"
		if kind == KindFilms {
			what = " films and series"
		}
		for _, g := range gs {
			add(g.Genre+what, kind, genreKey(g))
		}
	}
	return m
}

var parentingTopics = []struct{ key, alt string }{
	{"activities", "Things to do together"}, {"clothing", "Kids' clothes"}, {"food", "Food for kids"},
}

func genreKey(g titleGenre) string {
	if g.Slug != "" {
		return g.Slug
	}
	return g.ID
}

var showPictureSpec = func(desc string) sharedtools.ToolSpec {
	return sharedtools.ToolSpec{
		Name:        "show_picture",
		Description: "Put one illustration under your reply (AI-made, labelled so): " + desc,
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"id": {"type": "string", "description": "What to show: its name or id from your notes."},
				"breed": {"type": "string", "description": "Pets only: a breed of that species, optional."},
				"care": {"type": "boolean", "description": "Pets only: true for the daily care picture of that species."}
			},
			"required": ["id"]
		}`),
	}
}

var showPictureDesc = map[string]string{
	KindGarden:    "a plant (id or name from plant_care).",
	KindPets:      "a pet species, one of its breeds (breed), or its daily care (care: true).",
	KindBooks:     "the mood of a book genre (never a book cover).",
	KindFilms:     "the mood of a film or series genre (never a poster).",
	KindParenting: "an age stage (like 3-5 years) or one of: activities, clothing, food.",
}

// pictureFor finds the illustration a show_picture call names in kind's pack.
func pictureFor(kb *knowledgeBase, kind, id, breed string, care bool) (Part, string, bool) {
	var key string
	switch kind {
	case KindGarden:
		p, ok := kb.plant(id)
		if !ok {
			return Part{}, fmt.Sprintf("No plant %q in your notes; use plant_care to find it.", id), false
		}
		key = "garden/" + p.ID
	case KindPets:
		p, ok := kb.pet(id)
		if !ok {
			return Part{}, fmt.Sprintf("No pet %q in your notes; use pet_care to find it.", id), false
		}
		switch {
		case strings.TrimSpace(breed) != "":
			b, ok := petBreedByName(p, breed)
			if !ok {
				return Part{}, fmt.Sprintf("No %s breed %q in your notes. Breeds: %s.", strings.ToLower(p.Species), breed, strings.Join(breedNames(p), ", ")), false
			}
			key = "pets/breeds/" + p.ID + "--" + slugify(b.Name)
		case care:
			key = "pets/care/" + p.ID
		default:
			key = "pets/" + p.ID
		}
	case KindBooks, KindFilms:
		g, ok := kb.genre(kind, id)
		if !ok {
			return Part{}, fmt.Sprintf("No genre %q in your notes; use suggest_titles to find it.", id), false
		}
		key = kind + "/" + genreKey(g)
	case KindParenting:
		s := slugify(id)
		for _, t := range parentingTopics {
			if s == t.key {
				key = "parenting/topics/" + t.key
			}
		}
		for _, st := range kb.stages {
			if key == "" && st.slug == s {
				key = "parenting/topics/" + st.slug
			}
		}
		if months, ok := parseAgeMonths(id); key == "" && ok {
			labels := make([]string, len(kb.stages))
			for i, st := range kb.stages {
				labels[i] = st.Stage
			}
			if i := pickAgeLabel(labels, months); i >= 0 {
				key = "parenting/topics/" + kb.stages[i].slug
			}
		}
		if key == "" {
			return Part{}, fmt.Sprintf("No topic %q: give an age (like 3 years) or one of activities, clothing, food.", id), false
		}
	default:
		return Part{}, "No pictures for this mate.", false
	}
	p, ok := kb.illus[KBase+key+".webp"]
	if !ok {
		return Part{}, "There is no picture of that.", false
	}
	return p, "", true
}

func showPicture(kb *knowledgeBase, kind string, params json.RawMessage, sink Sink) (string, error) {
	var in struct {
		ID    string `json:"id"`
		Breed string `json:"breed"`
		Care  bool   `json:"care"`
	}
	if err := decodeParams(params, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.ID) == "" {
		return "", errors.New("id is required")
	}
	if sink == nil {
		return "", errors.New("pictures cannot be shown here; describe it in your reply")
	}
	if sink.SiblingAsk() {
		return "You are answering another mate, so no picture can be shown here: it appears only in your own chat with the user.", nil
	}
	part, why, ok := pictureFor(kb, kind, in.ID, in.Breed, in.Care)
	if !ok {
		return why, nil
	}
	switch sink.AddPart(part) {
	case PartDuplicate:
		return "That picture is already under your reply.", nil
	case PartFull:
		return fmt.Sprintf("This reply already has %d parts; no more can be added.", MaxPartsPerReply), nil
	case PartFailed:
		return "The picture cannot be shown right now; describe it in your reply.", nil
	}
	return fmt.Sprintf("An illustration of %s appears under your reply, labelled as an illustration. Do not call it a photo.", part.Alt), nil
}

var showMeSpec = map[string]sharedtools.ToolSpec{
	KindGarden: {
		Name:        "show_me",
		Description: "Open the step-by-step \"Show me\" card of a plant's how-to (the edibles to grow) or of a care guide: each step with an illustration, Next and Back.",
		Parameters:  json.RawMessage(`{"type": "object", "properties": {"id": {"type": "string", "description": "The plant's id or name (plant_care), or a guide id from find_guide."}}, "required": ["id"]}`),
	},
	KindParenting: {
		Name:        "show_me",
		Description: "Open an illustrated card: a library bedtime story or picture book (\"Read it with me\", a few scenes or pages, each with an illustration) or a parenting guide (\"Show me\", each step with an illustration).",
		Parameters:  json.RawMessage(`{"type": "object", "properties": {"id": {"type": "string", "description": "The story id bedtime_story gave you, or a guide id from find_guide."}}, "required": ["id"]}`),
	},
	KindPets: {
		Name:        "show_me",
		Description: "Open the step-by-step \"Show me\" card of a pet care guide: each step with an illustration, Next and Back.",
		Parameters:  json.RawMessage(`{"type": "object", "properties": {"id": {"type": "string", "description": "The guide id from find_guide."}}, "required": ["id"]}`),
	},
}

// showMePart is the story part of a show_me item, all from the pack.
func showMePart(kb *knowledgeBase, pack, id string) (Part, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if isGuideKind(pack) {
		return guidePart(kb, pack, id)
	}
	if p, ok := guidePart(kb, pack, id); ok { // an exact care guide id, before a plant name could match it
		return p, true
	}
	switch pack {
	case KindGarden:
		p, ok := kb.plant(id)
		if ok && len(p.StepByStep) > 0 && pictureKeyRE.MatchString(p.ID) {
			st := &Story{Pack: KindGarden, ItemID: p.ID, Title: p.Name, Kind: "illustration", Mode: ModeSteps}
			for i, s := range p.StepByStep {
				st.Steps = append(st.Steps, StoryStep{N: i + 1, Text: s})
			}
			return Part{Type: "story", URL: KBase + "garden/steps/" + p.ID + "/", Alt: p.Name, Story: st}, true
		}
	case KindParenting:
		for _, s := range kb.stories {
			if s.ID != id || !pictureKeyRE.MatchString(s.ID) {
				continue
			}
			st := &Story{Pack: KindParenting, ItemID: s.ID, Title: s.Title, Kind: "illustration", Mode: ModeStory}
			for i, sc := range storyScenes(s.Text) {
				st.Steps = append(st.Steps, StoryStep{N: i + 1, Text: sc})
			}
			return Part{Type: "story", URL: KBase + "parenting/stories/" + s.ID + "/", Alt: s.Title, Story: st}, true
		}
		for _, s := range kb.pictureStories {
			if s.ID != id || !pictureKeyRE.MatchString(s.ID) || len(s.Pages) == 0 {
				continue
			}
			st := &Story{Pack: KindParenting, ItemID: s.ID, Title: s.Title, Kind: "illustration", Mode: ModeStory}
			for i, pg := range s.Pages {
				if pg.N != i+1 || strings.TrimSpace(pg.Text) == "" { // picture n is page n (gen_pack.py)
					return Part{}, false
				}
				st.Steps = append(st.Steps, StoryStep{N: pg.N, Text: pg.Text})
			}
			return Part{Type: "story", URL: KBase + "parenting/stories/" + s.ID + "/", Alt: s.Title, Story: st}, true
		}
	}
	return Part{}, false
}

// hasGuides is true for a mate with a guide pack (find_guide, get_guide).
func hasGuides(kb *knowledgeBase, kind string) bool { return len(kb.guides[kind].guides) > 0 }

func showMe(kb *knowledgeBase, kind string, params json.RawMessage, sink Sink) (string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeParams(params, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.ID) == "" {
		return "", errors.New("id is required")
	}
	if sink == nil {
		return "", errors.New("the card cannot be shown here; give it in your reply")
	}
	if sink.SiblingAsk() {
		return "You are answering another mate, so no card can be shown here: it appears only in your own chat with the user.", nil
	}
	part, ok := showMePart(kb, kind, in.ID)
	p, plant := kb.plant(in.ID)
	if !ok && kind == KindGarden && plant { // a plant with no how-to: its own care guide
		for _, pre := range []string{"outdoor-care-", "houseplant-care-", "grow-edibles-"} {
			if part, ok = guidePart(kb, kind, pre+p.ID); ok {
				break
			}
		}
	}
	// a guide by its title or near words, never for a plant's name: a houseplant is not its propagation guide
	if !ok && hasGuides(kb, kind) && !(kind == KindGarden && plant) {
		if g, found := kb.guide(kind, in.ID); found {
			part, ok = guidePart(kb, kind, g.ID)
		}
	}
	if !ok {
		if isGuideKind(kind) {
			return fmt.Sprintf("No guide with id %q; use find_guide to find ids.", in.ID), nil
		}
		switch kind {
		case KindGarden:
			return fmt.Sprintf("No step-by-step guide for %q; every plant in plant_care has one, and the care guides (find_guide).", in.ID), nil
		case KindPets:
			return fmt.Sprintf("No guide with id %q; use find_guide to find ids.", in.ID), nil
		}
		return fmt.Sprintf("No library story or guide with id %q; use bedtime_story or find_guide to get one.", in.ID), nil
	}
	switch sink.AddPart(part) {
	case PartDuplicate:
		return "That card is already under your reply.", nil
	case PartFull:
		return fmt.Sprintf("This reply already has %d parts; no more can be added.", MaxPartsPerReply), nil
	case PartFailed:
		return "The card cannot be shown right now; give it in your reply.", nil
	}
	if part.Story.Mode == ModeSteps {
		out := fmt.Sprintf("The \"Show me\" card for %s (%d steps, with illustrations) appears under your reply. Mention it in one short line; do not paste the steps again.", part.Alt, len(part.Story.Steps))
		if part.Story.Credit != "" {
			out += " End your reply with this line, word for word: " + part.Story.Credit
		}
		return out, nil
	}
	if strings.HasPrefix(part.Story.ItemID, "ps") {
		return fmt.Sprintf("The picture book %s (%d pages, an illustration on each) appears under your reply. Mention it in one short line; do not paste the pages.", part.Alt, len(part.Story.Steps)), nil
	}
	return fmt.Sprintf("The illustrated card of %s (%d scenes) appears under your reply. Still write the story into your reply as the bedtime_story notes say.", part.Alt, len(part.Story.Steps)), nil
}

// checkPackStoryPart passes a show_me story only as showMePart makes it.
func checkPackStoryPart(p Part) (Part, bool) {
	kb, err := loadKnowledge()
	if err != nil || p.Story.RecipeID != "" {
		return Part{}, false
	}
	want, ok := showMePart(kb, p.Story.Pack, p.Story.ItemID)
	if !ok || !reflect.DeepEqual(want, p) {
		return Part{}, false
	}
	return want, true
}

// checkIllustration passes an image part only as show_picture builds it.
func checkIllustration(p Part) (Part, bool) {
	kb, err := loadKnowledge()
	if err != nil {
		return Part{}, false
	}
	want, ok := kb.illus[p.URL]
	if !ok || want != p {
		return Part{}, false
	}
	return want, true
}
