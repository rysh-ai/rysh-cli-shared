// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	sharedtools "github.com/rysh-ai/rysh-cli-shared/tools"
)

// hm-order-018 phase B: the step-by-step guide packs (out/heymates-knowledge/
// <pack>/, heymates-content-guides-a/b/c). Each pack is topic files of guides;
// a guide has an id, a title, an about line, its steps and fields of its own
// (tools, safety, stop_if, call_a_pro_if, ...), all shown by get_guide as the
// pack wrote them; a translator step is a phrase with its translations, their
// romanisation and a note. find_guide finds ids; show_me opens a guide's "Show me"
// card, one AI-made illustration per step at KBase <pack>/steps/<id>/<n>.webp
// (gen_pack.py's GUIDES). Travel (Atlas) is not here: its pictures are real
// photos, never made by AI.

// The guide kinds (heymates catalog kinds) and their packs.
const (
	KindDiy        = "diy"
	KindFitness    = "fitness"
	KindHomework   = "homework"
	KindParty      = "party"
	KindSleep      = "sleep"
	KindStyle      = "style"
	KindWeekend    = "weekend"
	KindWellbeing  = "wellbeing"
	KindTranslator = "translator"
)

var guideKinds = []string{KindDiy, KindFitness, KindHomework, KindParty, KindSleep, KindStyle, KindWeekend, KindWellbeing, KindTranslator}

func isGuideKind(kind string) bool { return hasStr(guideKinds, kind) }

type guideStep struct {
	N            int               `json:"n"`
	Text         string            `json:"text"`
	Translations map[string]string `json:"translations"` // translator: by language code
	Roman        map[string]string `json:"roman"`
	Note         string            `json:"note"`
}

type guide struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	About     string      `json:"about"`
	Steps     []guideStep `json:"steps"`
	Credit    string      `json:"credit"`     // its attribution line, also listed by get_guide
	CreditURL string      `json:"credit_url"` // the licence page of that line
	topic     string
	extra     []guideField // every other field, in the file's order
}

type guideField struct {
	key   string
	items []string
}

type guideTopic struct {
	name, slug, about string
	n                 int
}

type guidePack struct {
	guides []guide
	topics []guideTopic
	safety []string    // the index's pack-wide safety lines
	langs  []guideLang // translator: the index's languages, in its order
}

type guideLang struct{ code, name string }

// lang is the pack language a get_guide call names, by code or name.
func (gp guidePack) lang(s string) (guideLang, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, l := range gp.langs {
		if s == l.code || s == strings.ToLower(l.name) || strings.HasPrefix(strings.ToLower(l.name), s+" ") {
			return l, true
		}
	}
	return guideLang{}, false
}

// guideSkip are the fields get_guide does not list as fields: its head and
// its steps (a step's "picture" line is gen_pack's prompt, never shown).
var guideSkip = map[string]bool{"id": true, "title": true, "about": true, "steps": true}

func parseGuides(fsys fs.FS, files []string) (guidePack, error) {
	var gp guidePack
	for _, f := range files {
		raw, err := fs.ReadFile(fsys, f)
		if err != nil {
			return gp, err
		}
		var t struct {
			Topic  string            `json:"topic"`
			Slug   string            `json:"slug"`
			About  string            `json:"about"`
			Guides []json.RawMessage `json:"guides"`
		}
		if err := json.Unmarshal(raw, &t); err != nil {
			return gp, fmt.Errorf("%s: %v", f, err)
		}
		if t.Slug == "" {
			t.Slug = strings.TrimSuffix(path.Base(f), ".json")
		}
		for _, gr := range t.Guides {
			var g guide
			if err := json.Unmarshal(gr, &g); err != nil {
				return gp, fmt.Errorf("%s: %v", f, err)
			}
			fields, err := orderedFields(gr)
			if err != nil {
				return gp, fmt.Errorf("%s %s: %v", f, g.ID, err)
			}
			for _, kv := range fields {
				if !guideSkip[kv.key] {
					if items := fieldItems(kv.raw); len(items) > 0 {
						g.extra = append(g.extra, guideField{kv.key, items})
					}
				}
			}
			g.topic = t.Topic
			gp.guides = append(gp.guides, g)
		}
		gp.topics = append(gp.topics, guideTopic{name: t.Topic, slug: t.Slug, about: t.About, n: len(t.Guides)})
	}
	return gp, nil
}

type rawField struct {
	key string
	raw json.RawMessage
}

// orderedFields is a JSON object's fields in their order.
func orderedFields(raw json.RawMessage) ([]rawField, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	var out []rawField
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, rawField{k, v})
	}
	return out, nil
}

// fieldItems is a field as lines: a string, a number, yes/no, or a list of
// them; an object is its values joined in order ("6 weeks before: Send the
// invitations").
func fieldItems(raw json.RawMessage) []string {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil {
			return nil
		}
		var out []string
		for _, it := range list {
			if s := fieldText(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	if s := fieldText(raw); s != "" {
		return []string{s}
	}
	return nil
}

func fieldText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return strings.TrimSpace(s)
	case 't', 'f':
		if string(raw) == "true" {
			return "yes"
		}
		return "no"
	case '{':
		fields, err := orderedFields(raw)
		if err != nil {
			return ""
		}
		var parts []string
		for _, kv := range fields {
			if s := fieldText(kv.raw); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ": ")
	case 'n':
		return ""
	}
	if _, err := strconv.ParseFloat(string(raw), 64); err == nil {
		return string(raw)
	}
	return ""
}

var guideLabels = map[string]string{
	"time_min": "Time (minutes)", "minutes": "Minutes", "call_a_pro_if": "Call a professional if", "stop_if": "Stop if",
	"you_need": "You need", "what_to_bring": "What to bring", "check_question": "Check question", "parent_tip": "Tip for the parent",
	"age_band": "Ages", "age_range": "Ages", "key_stage": "Key stage", "shopping_list": "Shopping list", "budget_tips": "Budget tips",
	"packing_list": "Packing list", "confirm": "Check before you go",
}

func guideLabel(key string) string {
	if l, ok := guideLabels[key]; ok {
		return l
	}
	s := strings.ReplaceAll(key, "_", " ")
	if s == "" { // security LOW-1 (15130): an empty key has no first letter
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// guideBrief are the fields find_guide shows beside a title.
var guideBrief = []string{"difficulty", "level", "time_min", "minutes", "ages", "age_band", "age_range", "subject", "occasion", "cost"}

func (g guide) brief() string {
	var parts []string
	for _, k := range guideBrief {
		for _, f := range g.extra {
			if f.key == k && len(f.items) == 1 {
				v := f.items[0]
				if k == "time_min" || k == "minutes" {
					v += " min"
				}
				parts = append(parts, v)
			}
		}
	}
	return strings.Join(parts, ", ")
}

func (kb *knowledgeBase) guide(kind, id string) (guide, bool) {
	gp := kb.guides[kind]
	s := slugify(id)
	keys := make([]string, len(gp.guides))
	for i, g := range gp.guides {
		if g.ID == s {
			return g, true
		}
		keys[i] = g.Title
	}
	if i := matchAll(id, keys); i >= 0 {
		return gp.guides[i], true
	}
	return guide{}, false
}

var findGuideSpec = sharedtools.ToolSpec{
	Name:        "find_guide",
	Description: "Find step-by-step guides in your notes: by words (query), or the guides of one topic; with neither, the topics. Returns ids for get_guide and show_me.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "A few words of what the user wants to do, optional."},
			"topic": {"type": "string", "description": "A topic name from the topic list, optional."}
		}
	}`),
}

var getGuideSpec = sharedtools.ToolSpec{
	Name:        "get_guide",
	Description: "Get one guide in full: what it is for, what is needed, its steps and its safety lines.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"id": {"type": "string", "description": "The guide id from find_guide."},
			"language": {"type": "string", "description": "Phrase guides only: one language (name or code) instead of all, optional."}
		},
		"required": ["id"]
	}`),
}

const maxGuideMatches = 8

func guideLine(g guide) string {
	if b := g.brief(); b != "" {
		return fmt.Sprintf("%s: %s (%s)", g.ID, g.Title, b)
	}
	return fmt.Sprintf("%s: %s", g.ID, g.Title)
}

func findGuide(kb *knowledgeBase, kind string, params json.RawMessage) (string, error) {
	var in struct {
		Query string `json:"query"`
		Topic string `json:"topic"`
	}
	if err := decodeParams(params, &in); err != nil {
		return "", err
	}
	gp, ok := kb.guides[kind]
	if !ok {
		return "No guides for this mate.", nil
	}
	var b strings.Builder
	topics := func() {
		b.WriteString("Topics:\n")
		for _, t := range gp.topics {
			fmt.Fprintf(&b, "- %s (%d guides): %s\n", t.name, t.n, cutRunes(t.about, 160))
		}
	}
	var topic *guideTopic
	if s := slugify(in.Topic); s != "" {
		for i, t := range gp.topics {
			if t.slug == s || slugify(t.name) == s {
				topic = &gp.topics[i]
			}
		}
		if topic == nil {
			fmt.Fprintf(&b, "No topic %q.\n", in.Topic)
			topics()
			return b.String(), nil
		}
	}
	q := stems(in.Query)
	if len(q) == 0 && topic == nil {
		topics()
		return b.String(), nil
	}
	type hit struct {
		g     guide
		score int
	}
	var hits []hit
	for _, g := range gp.guides {
		if topic != nil && g.topic != topic.name {
			continue
		}
		score := 1
		if len(q) > 0 {
			hay := g.Title + " " + g.About + " " + g.topic
			for _, f := range g.extra {
				if f.key == "tags" {
					hay += " " + strings.Join(f.items, " ")
				}
			}
			score = overlap(q, g.Title)*2 + overlap(q, hay)
		}
		if score > 0 {
			hits = append(hits, hit{g, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) == 0 {
		fmt.Fprintf(&b, "No guide matches %q.\n", in.Query)
		topics()
		return b.String(), nil
	}
	if topic != nil && len(q) == 0 {
		fmt.Fprintf(&b, "%s: %s\n", topic.name, topic.about)
	} else {
		fmt.Fprintf(&b, "Guides for %q:\n", strings.TrimSpace(in.Query+" "+in.Topic))
	}
	limit := maxGuideMatches
	if topic != nil && len(q) == 0 {
		limit = len(hits)
	}
	for i, h := range hits {
		if i == limit {
			fmt.Fprintf(&b, "(%d more; ask with other words)\n", len(hits)-limit)
			break
		}
		fmt.Fprintf(&b, "- %s\n", guideLine(h.g))
	}
	b.WriteString("Use get_guide with an id for the whole guide.")
	return b.String(), nil
}

func getGuide(kb *knowledgeBase, kind string, params json.RawMessage) (string, error) {
	var in struct {
		ID       string `json:"id"`
		Language string `json:"language"`
	}
	if err := decodeParams(params, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.ID) == "" {
		return "", errors.New("id is required (from find_guide)")
	}
	gp := kb.guides[kind]
	langs := gp.langs
	if strings.TrimSpace(in.Language) != "" && len(langs) > 0 {
		l, ok := gp.lang(in.Language)
		if !ok {
			names := make([]string, len(langs))
			for i, l := range langs {
				names[i] = l.name
			}
			return fmt.Sprintf("No phrases in %q; the languages are %s.", in.Language, strings.Join(names, ", ")), nil
		}
		langs = []guideLang{l}
	}
	g, ok := kb.guide(kind, in.ID)
	if !ok {
		return fmt.Sprintf("No guide %q in your notes; use find_guide to find ids.", in.ID), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (id %s, topic %s)\n%s\n", g.Title, g.ID, g.topic, g.About)
	for _, f := range g.extra {
		if len(f.items) == 1 && !strings.Contains(f.key, "list") && f.key != "tags" {
			writeField(&b, guideLabel(f.key), f.items[0])
		} else {
			writeList(&b, guideLabel(f.key), f.items, 0)
		}
	}
	b.WriteString("Steps:\n")
	for _, s := range g.Steps {
		fmt.Fprintf(&b, "%d. %s\n", s.N, s.Text)
		for _, l := range langs {
			if tr := strings.TrimSpace(s.Translations[l.code]); tr != "" {
				if r := strings.TrimSpace(s.Roman[l.code]); r != "" {
					tr += " (" + r + ")"
				}
				fmt.Fprintf(&b, "   %s: %s\n", l.name, tr)
			}
		}
		if n := strings.TrimSpace(s.Note); n != "" {
			fmt.Fprintf(&b, "   Note: %s\n", n)
		}
	}
	writeList(&b, "Always", gp.safety, 0)
	if _, ok := guidePart(kb, kind, g.ID); ok && textCardKinds[kind] {
		fmt.Fprintf(&b, "Call show_me with id %s for its step-by-step card.", g.ID)
	} else if ok {
		fmt.Fprintf(&b, "Call show_me with id %s in this same reply for its illustrated step-by-step card; do not ask first.", g.ID)
	}
	return b.String(), nil
}

// guidePart is the "Show me" card of a guide, all from the pack; a guide
// whose id is not a plain slug or whose steps are not numbered 1..n has none
// (its pictures could not be named).
func guidePart(kb *knowledgeBase, kind, id string) (Part, bool) {
	for _, g := range kb.guides[kind].guides {
		if g.ID != id {
			continue
		}
		if !pictureKeyRE.MatchString(g.ID) || len(g.Steps) == 0 {
			return Part{}, false
		}
		st := &Story{Pack: kind, ItemID: g.ID, Title: g.Title, Kind: "illustration", Mode: ModeSteps, Credit: g.Credit, CreditURL: g.CreditURL}
		if textCardKinds[kind] {
			st.Kind = "text"
		}
		circle := (kind == KindWellbeing || kind == KindSleep) && (strings.Contains(g.ID, "breathing") || strings.Contains(g.ID, "grounding"))
		for i, s := range g.Steps {
			if s.N != i+1 || strings.TrimSpace(s.Text) == "" {
				return Part{}, false
			}
			step := StoryStep{N: s.N, Text: s.Text}
			if circle {
				step.Breath = breathOf(s.Text)
			}
			st.Steps = append(st.Steps, step)
		}
		return Part{Type: "story", URL: KBase + kind + "/steps/" + g.ID + "/", Alt: g.Title, Story: st}, true
	}
	return Part{}, false
}

// textCardKinds have no step pictures (heymates-roadmap 2026-11-28 22:51Z,
// 22:52Z): Sunny and Hazel's steps are plain cards or a breathing circle, and
// Lingo's phrases are plain cards (its one situation picture per guide is
// parked with the founder's 22:57Z scope; gen_pack.py can make it later).
var textCardKinds = map[string]bool{KindWellbeing: true, KindSleep: true, KindTranslator: true}

var (
	breathCountRE = regexp.MustCompile(`\bcount(?:ing)? (?:of|1 to) (\d+)\b`)
	breathPhaseRE = regexp.MustCompile(`\b(breathe in|breathe out|hold your breath|hold gently|gently hold)\b`) // never "hold it in your hands"
)

// breathOf is the breathing circle of a step, from its words: the phase it
// names first and its count; a step about the breath that names no phase is a
// slow cycle, and any other step has none (a plain card).
func breathOf(text string) *Breath {
	t := strings.ToLower(text)
	b := &Breath{}
	switch breathPhaseRE.FindString(t) {
	case "breathe in":
		b.Phase = "in"
	case "breathe out":
		b.Phase = "out"
	case "hold your breath", "hold gently", "gently hold":
		b.Phase = "hold"
	default:
		if !strings.Contains(t, "breath") {
			return nil
		}
		return &Breath{Phase: "cycle"}
	}
	if m := breathCountRE.FindStringSubmatch(t); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 && n <= 12 {
			b.Count = n
		}
	}
	return b
}

var showMeGuideSpec = sharedtools.ToolSpec{
	Name:        "show_me",
	Description: "Open the step-by-step \"Show me\" card of a guide in your notes: each step on its own card (with an illustration where the guide has them), Next and Back.",
	Parameters:  json.RawMessage(`{"type": "object", "properties": {"id": {"type": "string", "description": "The guide id from find_guide."}}, "required": ["id"]}`),
}

// guidePromptLine is a guide kind's PromptLine, from its pack.
func guidePromptLine(kind string) string {
	kb, err := loadKnowledge()
	if err != nil {
		return ""
	}
	gp := kb.guides[kind]
	names := make([]string, len(gp.topics))
	for i, t := range gp.topics {
		names[i] = strings.ToLower(t.name)
	}
	card := "the step-by-step card with an illustration per step appears under your reply (illustrations, never call them photos)."
	switch kind {
	case KindTranslator:
		card = "the step-by-step card of its phrases appears under your reply (no pictures)."
	case KindWellbeing, KindSleep:
		card = "the step-by-step card appears under your reply (no pictures: its breathing steps show a calm breathing circle)."
	}
	line := fmt.Sprintf("You have %d step-by-step guides in %d topics (%s). Use find_guide and get_guide before answering from memory, "+
		"and keep to what the guide says, with its safety lines. When the user wants to do one, give a short overview and call show_me "+
		"with its id so %s", len(gp.guides), len(gp.topics), strings.Join(names, ", "), card)
	if picturedGuideKinds[kind] {
		line += " " + picturesLine
	}
	return line
}

// picturedGuideKinds are the guide mates whose cards have an illustration on
// every step (gen_pack.py); the others' pictures are not made yet.
var picturedGuideKinds = map[string]bool{KindDiy: true, KindFitness: true, KindStyle: true}

// picturesLine is for a mate that can show pictures (FIX-PICS, founder 11-29: a
// fresh Fix said "I can't show you pictures").
const picturesLine = "You can show pictures: when the user asks for a picture, or whether you can show pictures or images, say yes and " +
	"open the matching illustrated card with show_me; never say you cannot show pictures or images. Say a card is under your " +
	"reply only after show_me said it appears."

func cutRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return strings.TrimSpace(string(r[:max-1])) + "…"
	}
	return s
}
