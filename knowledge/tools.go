// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	sharedtools "github.com/rysh-ai/rysh-cli-shared/tools"
)

// The knowledge tools (hm-order-011/012, WIRING.md). Each is offered only to
// the agent kind that owns its pack (Tools); every answer goes through
// capAnswer. They read only the embedded packs, never a database, a file or
// the network, and show_image only ever builds an image part from
// images.json.

// Agent kinds that own a pack (the heymates catalog kinds).
const (
	KindCook      = "cook"
	KindPets      = "pets"
	KindBooks     = "books"
	KindFilms     = "films"
	KindGarden    = "garden"
	KindParenting = "parenting"
)

type knowledgeRun func(kb *knowledgeBase, params json.RawMessage) (string, error)

// tool is one knowledge tool: never an approval, a panic is an internal
// error (the pane keeps running), every answer capped.
type tool struct {
	spec sharedtools.ToolSpec
	run  func(params json.RawMessage) (string, error)
}

func (t *tool) Spec() sharedtools.ToolSpec            { return t.spec }
func (t *tool) RequiresApproval(json.RawMessage) bool { return false }
func (t *tool) Execute(_ context.Context, params json.RawMessage) (out *sharedtools.ToolOutput, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("knowledge: tool panicked", "tool", t.spec.Name, "panic", r)
			out, err = &sharedtools.ToolOutput{Error: "internal error", ErrorKind: sharedtools.ErrKindInternal}, nil
		}
	}()
	content, rerr := t.run(params)
	if rerr != nil {
		return &sharedtools.ToolOutput{Error: rerr.Error(), ErrorKind: sharedtools.ErrKindValidation}, nil
	}
	return &sharedtools.ToolOutput{Content: content}, nil
}

func mk(spec sharedtools.ToolSpec, run knowledgeRun) sharedtools.ToolExecutor {
	return &tool{spec: spec, run: func(params json.RawMessage) (string, error) {
		kb, err := loadKnowledge()
		if err != nil {
			return "", errors.New("the knowledge pack is not available right now; answer from what you know and say so")
		}
		out, err := run(kb, params)
		if err != nil {
			return "", errors.New(capAnswer(err.Error()))
		}
		return capAnswer(out), nil
	}}
}

// titleDefault is the books/films default for suggest_titles and trends: the
// asking agent's own kind, "" when it is neither (the call must then say).
func titleDefault(kind string) string {
	if kind == KindBooks || kind == KindFilms {
		return kind
	}
	return ""
}

// builders makes every knowledge tool by name. kindOf is read when a books
// or films tool runs; sink takes show_image's parts (nil: none can be shown).
func builders(kindOf func() string, sink Sink) map[string]func() sharedtools.ToolExecutor {
	return map[string]func() sharedtools.ToolExecutor{
		"find_recipe": func() sharedtools.ToolExecutor { return mk(findRecipeSpec, findRecipe) },
		"get_recipe":  func() sharedtools.ToolExecutor { return mk(getRecipeSpec, getRecipe) },
		"show_image": func() sharedtools.ToolExecutor {
			return mk(showImageSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return showImage(kb, p, sink) })
		},
		"ask_choice": func() sharedtools.ToolExecutor {
			return mk(askChoiceSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return askChoice(kb, p, sink) })
		},
		"cook_with_me": func() sharedtools.ToolExecutor {
			return mk(cookWithMeSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return cookWithMe(kb, p, sink) })
		},
		"show_picture": func() sharedtools.ToolExecutor {
			return mk(showPictureSpec(orDefault(showPictureDesc[kindOf()], "something from your notes.")), func(kb *knowledgeBase, p json.RawMessage) (string, error) {
				return showPicture(kb, kindOf(), p, sink)
			})
		},
		"show_me": func() sharedtools.ToolExecutor {
			spec, ok := showMeSpec[kindOf()]
			if isGuideKind(kindOf()) {
				spec, ok = showMeGuideSpec, true
			}
			if !ok {
				spec = showMeSpec[KindGarden]
				spec.Description = "Open the illustrated step-by-step card of an item in your notes (a plant's how-to, or a library bedtime story)."
			}
			return mk(spec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return showMe(kb, kindOf(), p, sink) })
		},
		"find_guide": func() sharedtools.ToolExecutor {
			return mk(findGuideSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return findGuide(kb, kindOf(), p) })
		},
		"get_guide": func() sharedtools.ToolExecutor {
			return mk(getGuideSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) { return getGuide(kb, kindOf(), p) })
		},
		"pet_care": func() sharedtools.ToolExecutor { return mk(petCareSpec, petCare) },
		"suggest_titles": func() sharedtools.ToolExecutor {
			return mk(suggestTitlesSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) {
				return suggestTitles(kb, p, titleDefault(kindOf()))
			})
		},
		"trends": func() sharedtools.ToolExecutor {
			return mk(trendsSpec, func(kb *knowledgeBase, p json.RawMessage) (string, error) {
				return titleTrends(kb, p, titleDefault(kindOf()))
			})
		},
		"plant_care":      func() sharedtools.ToolExecutor { return mk(plantCareSpec, plantCare) },
		"diagnose_plant":  func() sharedtools.ToolExecutor { return mk(diagnosePlantSpec, diagnosePlant) },
		"garden_jobs":     func() sharedtools.ToolExecutor { return mk(gardenJobsSpec, gardenJobs) },
		"parenting_stage": func() sharedtools.ToolExecutor { return mk(parentingStageSpec, parentingStageTool) },
		"bedtime_story":   func() sharedtools.ToolExecutor { return mk(bedtimeStorySpec, bedtimeStoryTool) },
		"kids_food":       func() sharedtools.ToolExecutor { return mk(kidsFoodSpec, kidsFoodTool) },
		"kids_clothing":   func() sharedtools.ToolExecutor { return mk(kidsClothingSpec, kidsClothingTool) },
		"kids_activity":   func() sharedtools.ToolExecutor { return mk(kidsActivitySpec, kidsActivityTool) },
		"transit_guide":   func() sharedtools.ToolExecutor { return mk(transitGuideSpec, transitGuide) },
		"city_plan":       func() sharedtools.ToolExecutor { return mk(cityPlanSpec, cityPlanTool) },
	}
}

// kindToolNames is which kind owns which tool, in the order they are offered.
var kindToolNames = map[string][]string{
	KindCook:       {"find_recipe", "get_recipe", "show_image", "ask_choice", "cook_with_me"},
	KindPets:       {"pet_care", "show_picture", "find_guide", "get_guide", "show_me"},
	KindBooks:      {"suggest_titles", "trends", "show_picture"},
	KindFilms:      {"suggest_titles", "trends", "show_picture"},
	KindGarden:     {"plant_care", "diagnose_plant", "garden_jobs", "show_picture", "show_me", "find_guide", "get_guide"},
	KindParenting:  {"parenting_stage", "bedtime_story", "kids_food", "kids_clothing", "kids_activity", "show_picture", "show_me", "find_guide", "get_guide"},
	KindDiy:        guideTools,
	KindFitness:    guideTools,
	KindHomework:   guideTools,
	KindParty:      guideTools,
	KindSleep:      guideTools,
	KindStyle:      guideTools,
	KindWeekend:    guideTools,
	KindWellbeing:  guideTools,
	KindTranslator: guideTools,
	KindRoutes:     {"transit_guide"},
	KindTravel:     {"city_plan"},
}

var guideTools = []string{"find_guide", "get_guide", "show_me"}

// allToolNames is every knowledge tool once, in a stable order.
var allToolNames = []string{"find_recipe", "get_recipe", "show_image", "ask_choice", "cook_with_me", "pet_care", "suggest_titles", "trends",
	"plant_care", "diagnose_plant", "garden_jobs", "parenting_stage", "bedtime_story", "kids_food", "kids_clothing", "kids_activity",
	"show_picture", "show_me", "find_guide", "get_guide", "transit_guide", "city_plan"}

// ToolNames are the names of the knowledge tools of one agent kind (nil for a
// kind without a pack). The slice is the caller's own copy.
func ToolNames(kind string) []string { return append([]string(nil), kindToolNames[kind]...) }

// AllToolNames is every knowledge tool name once (a copy).
func AllToolNames() []string { return append([]string(nil), allToolNames...) }

// Tools are the knowledge tools of one agent kind (nil for the others). sink
// takes show_image's parts for the reply being written; nil means images
// cannot be shown.
func Tools(kind string, sink Sink) []sharedtools.ToolExecutor {
	names := kindToolNames[kind]
	if len(names) == 0 {
		return nil
	}
	b := builders(func() string { return kind }, sink)
	out := make([]sharedtools.ToolExecutor, 0, len(names))
	for _, n := range names {
		out = append(out, b[n]())
	}
	return out
}

// OptInTools is every knowledge tool, for a host that registers them by name
// and offers each only to an agent profile that names it (rysh-cli's opt-in
// registry for hosted avatars). kindOf returns the agent's kind when a books
// or films tool runs, for its default; with neither, the call must name one.
func OptInTools(kindOf func() string, sink Sink) []sharedtools.ToolExecutor {
	if kindOf == nil {
		kindOf = func() string { return "" }
	}
	b := builders(kindOf, sink)
	out := make([]sharedtools.ToolExecutor, 0, len(allToolNames))
	for _, n := range allToolNames {
		out = append(out, b[n]())
	}
	return out
}

// PromptLine is the line an engine adds after an owner's persona: look it
// up first ("" for a kind without a pack).
func PromptLine(kind string) string {
	switch kind {
	case KindCook:
		return "You have a recipe library: 480 recipes from 24 world cuisines, each with its allergens (the UK 14) and safe cooking temperatures, most with a photo. Use find_recipe and get_recipe before answering from memory. " +
			"When you name one dish from the library, call show_image so its photo appears under your reply with its credit. " +
			"When the user has a choice to make (a cuisine, how much time, allergies or diet, which dish), use ask_choice: one short question with 2 to 6 short options the user taps, and give a dish option its recipe_id so it shows as a card with its photo; ask one thing at a time, and the tap comes back as the user's next message. " +
			"When the user wants to cook a dish, give a short overview and call cook_with_me so they can cook it step by step with illustrations and timers. If a dish is not in the library, say so and keep your own version simple."
	case KindPets:
		return "You have care notes for 20 common pets and their breeds: feeding, housing, daily care, toxic foods and plants, and when to see a vet now. Use pet_care before answering from memory. The notes are general guidance, not veterinary advice. When you talk about one pet, one breed or its daily care, call show_picture so its illustration appears under your reply (an illustration, never call it a photo). " +
			"You also have step-by-step care guides (settling in, feeding, cleaning, handling, health checks): use find_guide and get_guide, and when the user wants to do one, call show_me with its id for the illustrated card." + " " + picturesLine
	case KindBooks:
		return "You have notes on 25 book genres (classics, the best modern titles, first picks for beginners) and this season's reading trends with their sources. Use suggest_titles and trends before answering from memory; never invent a title, an award or a sales number. When you talk about one genre, you may call show_picture for an illustration of its mood (never a book cover)."
	case KindFilms:
		return "You have notes on 25 film and series genres (classics, the best modern titles, first picks for beginners) and this season's trends with their sources. Use suggest_titles and trends before answering from memory; never invent a title or an award, and never claim where a title streams. When you talk about one genre, you may call show_picture for an illustration of its mood (never a poster)."
	case KindGarden:
		return "You have care notes for 130 plants (houseplants, outdoor plants and edibles, each with its pet and child safety), a plant problem guide and a UK month-by-month garden calendar. Use plant_care, diagnose_plant and garden_jobs before answering from memory. When you talk about one plant, call show_picture so its illustration appears under your reply (an illustration, never call it a photo); when the user asks how to plant, grow or care for one plant, call show_me with its id or name for its illustrated step-by-step card (an edible's how-to, or the plant's own care guide). " +
			"You also have step-by-step care guides (basics, houseplant and outdoor care, edibles, propagation, pests and problems, seasonal jobs): use find_guide and get_guide, and call show_me with a guide id for its illustrated card." + " " + picturesLine
	case KindRoutes:
		return "You have notes on how to ride public transport in the 50 most visited cities: the operators, the official journey planner, how to pay, passes, how to ride, etiquette, late night, the airport link, accessibility and safety. Use transit_guide before answering from memory. " +
			"You have no timetables and no journey tool: never give a departure time, a journey time, a frequency or a price, and never say a line links two stops unless your tools show it. Send the user to the city's official journey planner for the route and its times. " +
			"Government travel advice in your notes is that government's, as of its date, and may have changed: say whose it is and when, and tell the user to check the latest before they travel."
	case KindTravel:
		return "You have city notes for the 100 most visited cities: what each is like, its main areas with their highlights, how they group into a day of sightseeing, tips and a travel advice line. Use city_plan before answering from memory, and plan one area group a day with free time. " +
			"You have no opening hours, prices or times: never make them up, and tell the user to check opening hours with the place before they go. Name only real places from your tools or the city notes. " +
			"Government travel advice in your notes is that government's, as of its date, and may have changed: say whose it is and when, and tell the user to check the latest before they travel."
	case KindDiy, KindFitness, KindHomework, KindParty, KindSleep, KindStyle, KindWeekend, KindWellbeing, KindTranslator:
		return guidePromptLine(kind)
	case KindParenting:
		return "You have notes on nine age stages from 0 to 16 years, 60 calm bedtime stories and a story maker, and ideas for kids' food, clothes and activities with their safety lines. Use parenting_stage, bedtime_story, kids_food, kids_clothing and kids_activity before answering from memory. When you tell a library story, also call show_me with its id so the illustrated card appears under your reply; for an age stage or for food, clothes or activities you may call show_picture (an illustration, never call it a photo). " +
			"bedtime_story also names picture books (an illustration on every page): call show_me with one's id to open it. " +
			"You also have step-by-step guides (routines, cooking together, fussy eaters, kitchen safety): use find_guide and get_guide, and when one matches what the parent asks, call show_me with its id in the same reply so its illustrated card appears under it; never ask first whether they want it. A guide with a credit line keeps that line in your reply." + " " + picturesLine
	}
	return ""
}

// stringList is a JSON string or list of strings ("milk, eggs" splits too).
type stringList []string

func (s *stringList) UnmarshalJSON(raw []byte) error {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		*s = nil
		for _, p := range strings.Split(one, ",") {
			if p = strings.TrimSpace(p); p != "" {
				*s = append(*s, p)
			}
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return errors.New("must be a string or a list of strings")
	}
	*s = many
	return nil
}

// ================================================================= cook

var findRecipeSpec = sharedtools.ToolSpec{
	Name: "find_recipe",
	Description: "Search your recipe library (480 recipes, 24 world cuisines). Returns short matches with their ids, " +
		"diets and allergens. With no filters it lists the cuisines. Then use get_recipe for the full recipe.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"cuisine": {"type": "string", "description": "A cuisine, for example italian, japanese, nigerian, mexican."},
			"query": {"type": "string", "description": "Words to match in the dish name, description or ingredients, for example chicken curry."},
			"diet": {"type": "string", "description": "vegetarian, vegan, pescatarian, halal-friendly, gluten-free or dairy-free."},
			"allergen_free": {"type": "array", "items": {"type": "string"}, "description": "Allergens the dish must not contain (UK 14 names, or milk, gluten, nuts, egg, shellfish...)."}
		}
	}`),
}

var getRecipeSpec = sharedtools.ToolSpec{
	Name:        "get_recipe",
	Description: "Get one recipe in full: ingredients, steps with times, allergens, tips and safe cooking temperatures.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"id": {"type": "string", "description": "The recipe id from find_recipe."}},
		"required": ["id"]
	}`),
}

var showImageSpec = sharedtools.ToolSpec{
	Name: "show_image",
	Description: "Show the user a photo of a dish from your library: it appears under your reply with its credit. " +
		"At most 4 per reply. Do not paste a link yourself.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"recipe_id": {"type": "string", "description": "The recipe id from find_recipe."}},
		"required": ["recipe_id"]
	}`),
}

// uk14 are the UK's 14 allergens, the names the recipes use.
var uk14 = []string{"celery", "cereals with gluten", "crustaceans", "eggs", "fish", "lupin", "milk", "molluscs",
	"mustard", "tree nuts", "peanuts", "sesame", "soya", "sulphites"}

var allergenAliases = map[string][]string{
	"gluten": {"cereals with gluten"}, "wheat": {"cereals with gluten"}, "cereals": {"cereals with gluten"},
	"dairy": {"milk"}, "lactose": {"milk"}, "egg": {"eggs"}, "nuts": {"tree nuts", "peanuts"}, "nut": {"tree nuts", "peanuts"},
	"tree nut": {"tree nuts"}, "peanut": {"peanuts"}, "shellfish": {"crustaceans", "molluscs"}, "crustacean": {"crustaceans"},
	"prawns": {"crustaceans"}, "shrimp": {"crustaceans"}, "mollusc": {"molluscs"}, "mollusk": {"molluscs"}, "mollusks": {"molluscs"},
	"soy": {"soya"}, "soybean": {"soya"}, "soybeans": {"soya"}, "sulphite": {"sulphites"}, "sulfite": {"sulphites"},
	"sulfites": {"sulphites"}, "sesame seeds": {"sesame"}, "lupine": {"lupin"},
}

func normalizeAllergens(in []string) ([]string, error) {
	var out []string
	for _, a := range in {
		a = strings.ToLower(strings.TrimSpace(a))
		a = strings.TrimSuffix(strings.TrimSuffix(a, "-free"), " free")
		if a == "" {
			continue
		}
		if hasStr(uk14, a) {
			out = append(out, a)
			continue
		}
		if al, ok := allergenAliases[a]; ok {
			out = append(out, al...)
			continue
		}
		return nil, fmt.Errorf("unknown allergen %q: use the UK 14 (%s)", a, strings.Join(uk14, ", "))
	}
	return out, nil
}

var dietAliases = map[string]string{"vegetarian": "vegetarian", "veggie": "vegetarian", "vegan": "vegan",
	"pescatarian": "pescatarian", "pescetarian": "pescatarian", "halal": "halal-friendly", "halal-friendly": "halal-friendly",
	"gluten-free": "gluten-free", "coeliac": "gluten-free", "celiac": "gluten-free", "dairy-free": "dairy-free"}

var cuisineAliases = map[string]string{"english": "british", "uk": "british", "scottish": "british", "welsh": "british",
	"usa": "american", "us": "american", "japan": "japanese", "china": "chinese", "india": "indian", "italy": "italian",
	"france": "french", "spain": "spanish", "greece": "greek", "turkey": "turkish", "mexico": "mexican", "korea": "korean",
	"thailand": "thai", "vietnam": "vietnamese", "lebanon": "lebanese", "morocco": "moroccan", "ethiopia": "ethiopian",
	"nigeria": "nigerian", "pakistan": "pakistani", "peru": "peruvian", "indonesia": "indonesian",
	"philippines": "filipino", "brazil": "brazilian", "jamaican": "caribbean"}

func (kb *knowledgeBase) cuisine(name string) (cookCuisine, bool) {
	s := slugify(name)
	s = strings.TrimSuffix(strings.TrimSuffix(s, "-food"), "-cuisine")
	if a, ok := cuisineAliases[s]; ok {
		s = a
	}
	for _, c := range kb.cuisines {
		if c.slug == s || slugify(c.Cuisine) == s {
			return c, true
		}
	}
	return cookCuisine{}, false
}

func (kb *knowledgeBase) cuisineList() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d cuisines, %d recipes. Search one with cuisine (and query, diet, allergen_free):\n", len(kb.cuisines), len(kb.recipes))
	for _, c := range kb.cuisines {
		fmt.Fprintf(&b, "- %s: %d recipes\n", c.slug, len(c.Recipes))
	}
	return b.String()
}

func minutesLine(r recipe) string {
	return fmt.Sprintf("prep %d min, cook %d min", r.PrepMin, r.CookMin)
}

func allergenText(a []string) string {
	if len(a) == 0 {
		return "none of the UK 14 listed"
	}
	return strings.Join(a, ", ")
}

func findRecipe(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Cuisine      string     `json:"cuisine"`
		Query        string     `json:"query"`
		Diet         string     `json:"diet"`
		AllergenFree stringList `json:"allergen_free"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	free, err := normalizeAllergens(p.AllergenFree)
	if err != nil {
		return "", err
	}
	diet := ""
	if d := slugify(p.Diet); d != "" {
		var ok bool
		if diet, ok = dietAliases[d]; !ok {
			return "", fmt.Errorf("unknown diet %q: use vegetarian, vegan, pescatarian, halal-friendly, gluten-free or dairy-free (allergens go in allergen_free)", p.Diet)
		}
	}
	if strings.TrimSpace(p.Cuisine) == "" && strings.TrimSpace(p.Query) == "" && diet == "" && len(free) == 0 {
		return kb.cuisineList(), nil
	}
	pool := kb.cuisines
	if strings.TrimSpace(p.Cuisine) != "" {
		c, ok := kb.cuisine(p.Cuisine)
		if !ok {
			return fmt.Sprintf("No cuisine %q in the library.\n", p.Cuisine) + kb.cuisineList(), nil
		}
		pool = []cookCuisine{c}
	}
	q := stems(p.Query)
	type hit struct {
		r     recipe
		score int
	}
	var hits []hit
	for _, c := range pool {
		for _, r := range c.Recipes {
			if diet != "" && !hasStr(r.Diet, diet) {
				continue
			}
			bad := false
			for _, a := range free {
				if hasStr(r.Allergens, a) {
					bad = true
				}
			}
			if bad {
				continue
			}
			score := 1
			if len(q) > 0 {
				hay := r.Name + " " + r.LocalName + " " + r.Description + " " + r.Region + " " + r.Course + " " + r.Cuisine
				for _, in := range r.Ingredients {
					hay += " " + in.Item
				}
				if score = overlap(q, hay); score == 0 {
					continue
				}
				if overlap(q, r.Name+" "+r.LocalName) > 0 {
					score += 10 // the dish itself beats an ingredient mention
				}
			}
			hits = append(hits, hit{r, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) == 0 {
		return "No recipe in the library matches that. Try fewer words, another cuisine or no diet filter; or give your own simple version and say it is not from the library.", nil
	}
	const maxHits = 12
	var b strings.Builder
	fmt.Fprintf(&b, "%d match(es). Use get_recipe with an id for the full recipe; show_image shows a photo when image is yes.\n", len(hits))
	for i, h := range hits {
		if i == maxHits {
			fmt.Fprintf(&b, "(%d more: narrow with query, cuisine or diet)\n", len(hits)-maxHits)
			break
		}
		r := h.r
		name := r.Name
		if r.LocalName != "" && !strings.EqualFold(r.LocalName, r.Name) {
			name += " (" + r.LocalName + ")"
		}
		img := "no"
		if _, ok := kb.imageFor[r.ID]; ok {
			img = "yes"
		}
		fmt.Fprintf(&b, "- %s | %s | %s | %s | %s | serves %d | %s | diet: %s | allergens: %s | image: %s\n",
			r.ID, name, r.Cuisine, r.Course, r.Difficulty, r.Serves, minutesLine(r), orNone(r.Diet), allergenText(r.Allergens), img)
	}
	b.WriteString("Allergens are from the recipe data: remind the user to check every label.\n")
	return b.String(), nil
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

func formatQty(q *float64) string {
	if q == nil {
		return ""
	}
	return strconv.FormatFloat(*q, 'f', -1, 64)
}

func getRecipe(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		ID string `json:"id"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return "", errors.New("id is required (from find_recipe)")
	}
	r, ok := kb.recipes[id]
	if !ok {
		for _, rr := range kb.recipes {
			if strings.EqualFold(rr.Name, strings.TrimSpace(p.ID)) {
				r, ok = rr, true
				break
			}
		}
	}
	if !ok {
		return fmt.Sprintf("No recipe with id %q. Use find_recipe to find ids.", p.ID), nil
	}
	var b strings.Builder
	name := r.Name
	if r.LocalName != "" && !strings.EqualFold(r.LocalName, r.Name) {
		name += " (" + r.LocalName + ")"
	}
	where := r.Cuisine
	if r.Region != "" {
		where += ", " + r.Region
	}
	fmt.Fprintf(&b, "%s [%s]: %s. %s, %s. Serves %d; %s.\n", name, r.ID, where, r.Course, r.Difficulty, r.Serves, minutesLine(r))
	writeField(&b, "About", r.Description)
	writeField(&b, "Diet", orNone(r.Diet))
	fmt.Fprintf(&b, "Allergens: %s (UK 14; remind the user to check every label)\n", allergenText(r.Allergens))
	writeList(&b, "Safe temperatures", r.SafeTemps, 0)
	b.WriteString("Ingredients:\n")
	for _, in := range r.Ingredients {
		line := strings.TrimSpace(strings.Join(nonEmpty(formatQty(in.Qty), in.Unit, in.Item), " "))
		if in.Note != "" {
			line += " (" + in.Note + ")"
		}
		fmt.Fprintf(&b, "- %s\n", line)
	}
	b.WriteString("Steps:\n")
	for i, s := range r.Steps {
		n := s.N
		if n == 0 {
			n = i + 1
		}
		mins := ""
		if s.Minutes != nil && *s.Minutes > 0 {
			mins = fmt.Sprintf(" (%d min)", *s.Minutes)
		}
		fmt.Fprintf(&b, "%d. %s%s\n", n, s.Text, mins)
	}
	writeList(&b, "Tips", r.Tips, 0)
	if _, ok := kb.imageFor[r.ID]; ok {
		b.WriteString("Photo: yes, show_image can show it.\n")
	} else {
		b.WriteString("Photo: none free for this dish.\n")
	}
	return b.String(), nil
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
	}
	return out
}

var imageFileRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.jpg$`)

// imagePart is the wire image part of a dish photo, built only from its
// images.json row: a plain file name under ImageBase, the dish as
// alt text and the author and licence as the credit.
func imagePart(im cookImage) (Part, bool) {
	if !imageFileRE.MatchString(im.File) || strings.TrimSpace(im.Dish) == "" || strings.TrimSpace(im.Author) == "" ||
		strings.TrimSpace(im.Licence) == "" || !strings.HasPrefix(im.SourcePage, "https://") {
		return Part{}, false
	}
	return Part{Type: "image", URL: ImageBase + im.File, Alt: strings.TrimSpace(im.Dish),
		Credit: strings.TrimSpace(im.Author) + " · " + strings.TrimSpace(im.Licence), CreditURL: im.SourcePage}, true
}

func showImage(kb *knowledgeBase, params json.RawMessage, sink Sink) (string, error) {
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
		return "", errors.New("images cannot be shown here")
	}
	if sink.SiblingAsk() {
		return "You are answering another mate, so no photo can be shown here: photos appear only in your own chat with the user.", nil
	}
	im, ok := kb.imageFor[id]
	if !ok {
		if _, known := kb.recipes[id]; known {
			return "There is no free image of this dish, so none is shown. Do not describe or link one.", nil
		}
		return fmt.Sprintf("No recipe with id %q. Use find_recipe to find ids.", p.RecipeID), nil
	}
	part, ok := imagePart(im)
	if !ok {
		return "There is no free image of this dish, so none is shown. Do not describe or link one.", nil
	}
	switch sink.AddPart(part) {
	case PartFull:
		return fmt.Sprintf("This reply already has %d photos; no more can be added.", MaxPartsPerReply), nil
	case PartDuplicate:
		return "That photo is already under your reply.", nil
	case PartFailed:
		return "The photo cannot be shown right now, so none is shown. Do not describe or link one.", nil
	}
	return fmt.Sprintf("The photo of %s will appear under your reply, credited to %s. Do not paste a link; just mention it.", part.Alt, part.Credit), nil
}

// ================================================================= pets

var petCareSpec = sharedtools.ToolSpec{
	Name: "pet_care",
	Description: "Look up care notes for a pet (20 common species and their breeds): feeding, housing, daily care, " +
		"toxic foods and plants, and when to see a vet now. General guidance, not veterinary advice.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"species": {"type": "string", "description": "For example dog, cat, rabbit, guinea pig, hamster, budgie, bearded dragon."},
			"breed": {"type": "string", "description": "A breed, optional (for example labrador)."},
			"topic": {"type": "string", "enum": ["overview", "breeds", "housing", "daily_care", "feeding", "toxic", "vaccinations", "costs", "law", "all"], "description": "What to look up, optional (default overview)."}
		},
		"required": ["species"]
	}`),
}

var petAliases = map[string]string{"puppy": "dog", "puppies": "dog", "kitten": "cat", "kittens": "cat", "bunny": "rabbit",
	"parakeet": "budgie", "hen": "chicken", "hens": "chicken", "pony": "horse-pony", "horse": "horse-pony", "fish": "tropical-fish",
	"gecko": "leopard-gecko", "snake": "corn-snake", "lizard": "bearded-dragon", "beardie": "bearded-dragon"}

// matchAll is the best entry whose words hold every query word (by stem).
func matchAll(query string, keys []string) int {
	q := stems(query)
	if len(q) == 0 {
		return -1
	}
	best, bestLen := -1, 0
	for i, k := range keys {
		if overlap(q, k) == len(q) && (best < 0 || len(k) < bestLen) {
			best, bestLen = i, len(k)
		}
	}
	return best
}

func (kb *knowledgeBase) pet(name string) (petFile, bool) {
	s := slugify(name)
	if a, ok := petAliases[s]; ok {
		s = a
	}
	keys := make([]string, len(kb.pets))
	for i, p := range kb.pets {
		if p.ID == s || slugify(p.Species) == s {
			return p, true
		}
		keys[i] = strings.ReplaceAll(p.ID, "-", " ") + " " + p.Species
	}
	if i := matchAll(strings.ReplaceAll(s, "-", " "), keys); i >= 0 {
		return kb.pets[i], true
	}
	return petFile{}, false
}

func petBreedByName(p petFile, name string) (petBreed, bool) {
	keys := make([]string, len(p.Breeds))
	for i, b := range p.Breeds {
		if strings.EqualFold(b.Name, strings.TrimSpace(name)) {
			return b, true
		}
		keys[i] = b.Name
	}
	if i := matchAll(name, keys); i >= 0 {
		return p.Breeds[i], true
	}
	return petBreed{}, false
}

func breedNames(p petFile) []string {
	out := make([]string, len(p.Breeds))
	for i, b := range p.Breeds {
		out[i] = b.Name
	}
	return out
}

func petCare(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Species string `json:"species"`
		Breed   string `json:"breed"`
		Topic   string `json:"topic"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Species) == "" {
		return "", errors.New("species is required")
	}
	pet, ok := kb.pet(p.Species)
	if !ok && p.Breed == "" { // a breed given as the species ("labrador")
		for _, cand := range kb.pets {
			if _, ok2 := petBreedByName(cand, p.Species); ok2 {
				pet, ok, p.Breed = cand, true, p.Species
				break
			}
		}
	}
	if !ok {
		ids := make([]string, len(kb.pets))
		for i, x := range kb.pets {
			ids[i] = x.ID
		}
		return fmt.Sprintf("No care notes for %q. Species: %s.", p.Species, strings.Join(ids, ", ")), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: lifespan %s years; size %s.\n", pet.Species, pet.LifespanYears, pet.Size)
	disc := pet.Disclaimer
	if disc == "" {
		disc = "General guidance, not veterinary advice. If you are worried about your pet, call your vet."
	}
	b.WriteString(disc + "\n")
	writeList(&b, "See a vet now if", pet.VetNowIf, 0)
	if strings.TrimSpace(p.Breed) != "" {
		br, ok := petBreedByName(pet, p.Breed)
		if !ok {
			fmt.Fprintf(&b, "No breed %q in the notes. Breeds: %s.\n", p.Breed, strings.Join(breedNames(pet), "; "))
		} else {
			fmt.Fprintf(&b, "Breed: %s\n", br.Name)
			writeField(&b, "Size", br.Size)
			writeField(&b, "Temperament", br.Temperament)
			writeField(&b, "Exercise", br.Exercise)
			writeField(&b, "Grooming", br.Grooming)
			writeList(&b, "Health watch", br.HealthWatch, 0)
		}
	}
	feeding := func(n int) {
		b.WriteString("Feeding:\n")
		writeField(&b, "- What", clipText(pet.Feeding.What, n))
		writeField(&b, "- How much", clipText(pet.Feeding.HowMuch, n))
		writeField(&b, "- How often", clipText(pet.Feeding.HowOften, n))
		writeField(&b, "- Treats", clipText(pet.Feeding.Treats, n))
	}
	topic := strings.ReplaceAll(slugify(p.Topic), "-", "_")
	switch topic {
	case "breeds", "breed":
		writeList(&b, "Breeds", breedNames(pet), 0)
	case "housing", "home", "cage", "hutch", "tank":
		writeField(&b, "Housing", pet.Housing)
	case "daily_care", "care", "daily", "grooming", "exercise":
		writeField(&b, "Daily care", pet.DailyCare)
	case "feeding", "food", "feed", "diet":
		feeding(0)
	case "toxic", "poison", "poisonous", "dangerous":
		writeList(&b, "Toxic (keep away)", pet.Toxic, 0)
	case "vaccinations", "vaccination", "vet", "checks", "health":
		writeField(&b, "Vaccinations and checks", pet.Vaccination)
	case "costs", "cost", "money":
		writeField(&b, "Costs", pet.CostsNote)
	case "law", "legal":
		writeField(&b, "UK law", pet.UKLawNote)
	case "all":
		writeField(&b, "About", pet.About)
		feeding(0)
		writeList(&b, "Toxic (keep away)", pet.Toxic, 0)
		writeField(&b, "Housing", pet.Housing)
		writeField(&b, "Daily care", pet.DailyCare)
		writeField(&b, "Vaccinations and checks", pet.Vaccination)
		writeField(&b, "Costs", pet.CostsNote)
		writeField(&b, "UK law", pet.UKLawNote)
		writeList(&b, "Breeds", breedNames(pet), 0)
	default:
		if p.Breed != "" {
			break
		}
		// the overview is short: the names of what is toxic (the details
		// come with topic toxic), the start of each feeding line
		names := make([]string, len(pet.Toxic))
		for i, x := range pet.Toxic {
			names[i] = clipText(strings.SplitN(x, " - ", 2)[0], 60)
		}
		writeField(&b, "Toxic (keep away; details with topic toxic)", strings.Join(names, "; "))
		writeField(&b, "About", clipText(pet.About, 300))
		fmt.Fprintf(&b, "Breeds: %s\n", strings.Join(breedNames(pet), "; "))
		feeding(200)
		b.WriteString("More with topic: breeds, housing, daily_care, feeding, toxic, vaccinations, costs, law, all.\n")
	}
	return b.String(), nil
}

// ================================================================= books and films

var suggestTitlesSpec = sharedtools.ToolSpec{
	Name: "suggest_titles",
	Description: "Suggest books or films and series from your genre notes (25 genres each: classics, the best modern " +
		"titles, first picks for beginners). With no genre and no mood it lists the genres.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"kind": {"type": "string", "enum": ["books", "films"], "description": "books, or films (films and series). Default: your own."},
			"genre": {"type": "string", "description": "A genre, for example fantasy, crime, sci-fi, romance, anime."},
			"mood": {"type": "string", "description": "A mood, for example funny, cosy, tense, uplifting, dark, thoughtful."},
			"era": {"type": "string", "description": "classic, modern, or a decade such as 1990s."},
			"for_beginner": {"type": "boolean", "description": "true for first picks for someone new to the genre."}
		}
	}`),
}

var trendsSpec = sharedtools.ToolSpec{
	Name:        "trends",
	Description: "This season's trends in books or in films and series, each with its source.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"kind": {"type": "string", "enum": ["books", "films"], "description": "Default: your own."}}
	}`),
}

func titleKind(in, def string) (string, error) {
	switch slugify(in) {
	case "":
		if def == "" {
			return "", errors.New("kind must be books or films here: say which")
		}
		return def, nil
	case "books", "book", "reading", "novels":
		return "books", nil
	case "films", "film", "movies", "movie", "series", "tv", "shows":
		return "films", nil
	}
	return "", fmt.Errorf("kind must be books or films, not %q", in)
}

var genreAliases = map[string]map[string]string{
	"books": {"sci-fi": "science-fiction", "scifi": "science-fiction", "sf": "science-fiction", "kids": "childrens",
		"children": "childrens", "children-s": "childrens", "crime": "crime-mystery", "mystery": "crime-mystery",
		"detective": "crime-mystery", "manga": "graphic-novels-manga", "comics": "graphic-novels-manga", "graphic-novels": "graphic-novels-manga",
		"cosy": "cosy-fiction-romantasy", "cozy": "cosy-fiction-romantasy", "romantasy": "cosy-fiction-romantasy",
		"memoir": "biography-memoir", "biography": "biography-memoir", "ya": "young-adult", "teen": "young-adult",
		"science": "popular-science", "funny": "humour", "humor": "humour", "comedy": "humour", "cookery": "food-writing",
		"food": "food-writing", "literary": "literary-fiction", "historical": "historical-fiction", "romcom": "romance"},
	"films": {"sci-fi": "science-fiction", "scifi": "science-fiction", "sf": "science-fiction", "kids": "family",
		"children": "family", "rom-com": "romcom", "romantic-comedy": "romcom", "korean": "k-drama", "kdrama": "k-drama",
		"period": "historical-period", "costume": "historical-period", "reality": "reality-unscripted", "docs": "documentary",
		"documentaries": "documentary", "cartoon": "animation", "cartoons": "animation", "superheroes": "superhero",
		"marvel": "superhero", "british": "british-tv-drama", "miniseries": "limited-series", "mini-series": "limited-series"},
}

func (kb *knowledgeBase) genre(kind, name string) (titleGenre, bool) {
	s := slugify(name)
	s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, "-books"), "-films"), "-movies")
	if a, ok := genreAliases[kind][s]; ok {
		s = a
	}
	gs := kb.genres[kind]
	keys := make([]string, len(gs))
	for i, g := range gs {
		if g.Slug == s || slugify(g.Genre) == s {
			return g, true
		}
		keys[i] = strings.ReplaceAll(g.Slug, "-", " ") + " " + g.Genre
	}
	if i := matchAll(strings.ReplaceAll(s, "-", " "), keys); i >= 0 {
		return gs[i], true
	}
	return titleGenre{}, false
}

var moodWords = map[string][]string{
	"funny":      {"funny", "comic", "comedy", "laugh", "humour", "humor", "witty", "hilarious", "joke"},
	"cosy":       {"cosy", "cozy", "warm", "gentle", "comfort", "heartwarming", "charming"},
	"scary":      {"scary", "terrify", "terrifying", "horror", "dread", "chilling", "frightening", "creepy"},
	"sad":        {"sad", "moving", "grief", "heartbreaking", "tearjerker", "tender"},
	"happy":      {"uplifting", "hopeful", "joy", "joyful", "feel-good", "warm", "heartwarming"},
	"tense":      {"tense", "thrilling", "gripping", "suspense", "suspenseful", "edge", "propulsive"},
	"dark":       {"dark", "bleak", "brutal", "noir", "grim", "disturbing"},
	"romantic":   {"romantic", "romance", "love"},
	"thoughtful": {"thoughtful", "philosophical", "ideas", "reflective", "profound", "meditative"},
	"exciting":   {"exciting", "thrilling", "adventure", "action", "fast"},
}

func init() {
	moodWords["cozy"] = moodWords["cosy"]
	moodWords["uplifting"] = moodWords["happy"]
	moodWords["feel-good"] = moodWords["happy"]
	moodWords["exciting"] = append(moodWords["exciting"], moodWords["tense"]...)
	moodWords["thrilling"] = moodWords["tense"]
	moodWords["light"] = append(append([]string{}, moodWords["funny"]...), moodWords["cosy"]...)
}

// moodStems are the stems a mood stands for.
func moodStems(mood string) []string {
	var out []string
	for _, w := range words(mood) {
		if syn, ok := moodWords[w]; ok {
			for _, s := range syn {
				out = append(out, stems(s)...)
			}
			continue
		}
		out = append(out, stem(w))
	}
	return out
}

func titleLine(t titleEntry) string {
	who := t.Creator
	if t.Year != 0 {
		who = strings.TrimSpace(fmt.Sprintf("%s, %d", t.Creator, t.Year))
	}
	return fmt.Sprintf("%s (%s): %s", t.Title, strings.TrimPrefix(who, ", "), t.Why)
}

var decadeRE = regexp.MustCompile(`^(\d{2}|\d{4})s?$`)

// eraFilter picks titles by era: classic, modern, or a decade.
func eraFilter(g titleGenre, era string) ([]titleEntry, string, bool) {
	e := strings.ToLower(strings.TrimSpace(era))
	switch e {
	case "":
		return append(append([]titleEntry{}, g.Classics...), g.ModernBest...), "classics and modern best", true
	case "classic", "classics", "old", "older", "timeless", "golden age":
		return g.Classics, "classics", true
	case "modern", "new", "recent", "latest", "contemporary", "current", "now":
		return g.ModernBest, "modern best", true
	}
	m := decadeRE.FindStringSubmatch(strings.TrimPrefix(strings.TrimPrefix(e, "the "), "'"))
	if m == nil {
		return nil, "", false
	}
	y, _ := strconv.Atoi(m[1])
	if len(m[1]) == 2 {
		if y < 30 {
			y += 2000
		} else {
			y += 1900
		}
	}
	y -= y % 10
	var out []titleEntry
	seen := map[string]bool{}
	for _, t := range append(append(append([]titleEntry{}, g.Classics...), g.ModernBest...), g.ForBeginners...) {
		if t.Year >= y && t.Year <= y+9 && !seen[t.Title] {
			seen[t.Title] = true
			out = append(out, t)
		}
	}
	return out, fmt.Sprintf("from the %ds", y), true
}

func suggestTitles(kb *knowledgeBase, params json.RawMessage, def string) (string, error) {
	var p struct {
		Kind        string `json:"kind"`
		Genre       string `json:"genre"`
		Mood        string `json:"mood"`
		Era         string `json:"era"`
		ForBeginner bool   `json:"for_beginner"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	kind, err := titleKind(p.Kind, def)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if kind == "films" && kb.streamingRule != "" {
		b.WriteString(kb.streamingRule + "\n")
	}
	mood := moodStems(p.Mood)
	moodHit := func(t titleEntry) bool { return len(mood) > 0 && overlap(mood, t.Title+" "+t.Why) > 0 }

	if strings.TrimSpace(p.Genre) == "" {
		if len(mood) == 0 {
			fmt.Fprintf(&b, "%d %s genres; ask with genre (and mood, era or for_beginner):\n", len(kb.genres[kind]), kind)
			for _, g := range kb.genres[kind] {
				fmt.Fprintf(&b, "- %s: %s\n", g.Slug, g.Genre)
			}
			return b.String(), nil
		}
		fmt.Fprintf(&b, "%s for the mood %q, across every genre:\n", strings.ToUpper(kind[:1])+kind[1:], p.Mood)
		n := 0
		seen := map[string]bool{}
		for _, g := range kb.genres[kind] {
			for _, t := range append(append(append([]titleEntry{}, g.ForBeginners...), g.ModernBest...), g.Classics...) {
				if n < 14 && moodHit(t) && !seen[t.Title] {
					seen[t.Title] = true
					fmt.Fprintf(&b, "- [%s] %s\n", g.Genre, titleLine(t))
					n++
				}
			}
		}
		if n < 3 { // few titles name the mood: the genres whose notes do
			for _, g := range kb.genres[kind] {
				if overlap(mood, g.About) > 0 && len(g.ForBeginners) > 0 && n < 14 {
					fmt.Fprintf(&b, "- [%s] %s\n", g.Genre, titleLine(g.ForBeginners[0]))
					n++
				}
			}
		}
		if n == 0 {
			b.WriteString("Nothing in the notes names that mood; ask with a genre instead.\n")
		}
		return b.String(), nil
	}

	g, ok := kb.genre(kind, p.Genre)
	if !ok {
		var slugs []string
		for _, x := range kb.genres[kind] {
			slugs = append(slugs, x.Slug)
		}
		fmt.Fprintf(&b, "No %s genre %q in the notes. Genres: %s.\n", kind, p.Genre, strings.Join(slugs, ", "))
		return b.String(), nil
	}
	fmt.Fprintf(&b, "%s (%s): %s\n", g.Genre, kind, g.About)
	var list []titleEntry
	label := ""
	if p.ForBeginner {
		list, label = g.ForBeginners, "first picks for a beginner"
	} else {
		var ok bool
		if list, label, ok = eraFilter(g, p.Era); !ok {
			fmt.Fprintf(&b, "(era %q not understood: use classic, modern or a decade)\n", p.Era)
			list, label, _ = eraFilter(g, "")
		}
	}
	if len(mood) > 0 {
		var hits []titleEntry
		for _, t := range list {
			if moodHit(t) {
				hits = append(hits, t)
			}
		}
		if len(hits) == 0 {
			fmt.Fprintf(&b, "(no title here names the mood %q; these are the genre's best)\n", p.Mood)
		} else {
			list = hits
		}
	}
	if len(list) == 0 {
		fmt.Fprintf(&b, "No titles %s in the notes for this genre.\n", label)
	} else {
		fmt.Fprintf(&b, "%s:\n", strings.ToUpper(label[:1])+label[1:])
		for _, t := range list {
			fmt.Fprintf(&b, "- %s\n", titleLine(t))
		}
	}
	writeField(&b, "Similar genres", strings.Join(g.SimilarGenres, ", "))
	return b.String(), nil
}

func titleTrends(kb *knowledgeBase, params json.RawMessage, def string) (string, error) {
	var p struct {
		Kind string `json:"kind"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	kind, err := titleKind(p.Kind, def)
	if err != nil {
		return "", err
	}
	tr := kb.trends[kind]
	var b strings.Builder
	fmt.Fprintf(&b, "Trends in %s as of %s (say \"as of %s\" and name the source when you use one):\n", kind, tr.AsOf, tr.AsOf)
	if tr.Note != "" {
		b.WriteString(tr.Note + "\n")
	}
	for _, t := range tr.Trends {
		fmt.Fprintf(&b, "- %s: %s", t.Trend, t.What)
		if len(t.Examples) > 0 {
			fmt.Fprintf(&b, " Examples: %s.", strings.Join(t.Examples, "; "))
		}
		fmt.Fprintf(&b, " Source: %s\n", t.SourceURL)
	}
	return b.String(), nil
}

// ================================================================= plants

var plantCareSpec = sharedtools.ToolSpec{
	Name: "plant_care",
	Description: "Care notes for one plant (130 houseplants, outdoor plants and edibles, UK conditions): light, water, " +
		"feeding, problems, and whether it is safe for pets and children.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"name": {"type": "string", "description": "The plant's common or Latin name, for example monstera, peace lily, lavender, basil."}},
		"required": ["name"]
	}`),
}

var diagnosePlantSpec = sharedtools.ToolSpec{
	Name:        "diagnose_plant",
	Description: "What is wrong with a plant: the likely causes of a sign, what to check and how to fix it.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"sign": {"type": "string", "description": "What the user sees, for example yellow leaves, brown tips, tiny flies, white powder."}},
		"required": ["sign"]
	}`),
}

var gardenJobsSpec = sharedtools.ToolSpec{
	Name:        "garden_jobs",
	Description: "The UK garden and houseplant jobs for a month: what to sow, plant, prune, protect and harvest.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"month": {"type": "string", "description": "A month name or number (1-12); empty for this month."}}
	}`),
}

func (kb *knowledgeBase) plant(name string) (plantEntry, bool) {
	s := slugify(name)
	keys := make([]string, len(kb.plants))
	for i, p := range kb.plants {
		if p.ID == s || slugify(p.Name) == s || slugify(p.LatinName) == s {
			return p, true
		}
		for _, a := range p.AlsoCalled {
			if slugify(a) == s {
				return p, true
			}
		}
		keys[i] = strings.ReplaceAll(p.ID, "-", " ") + " " + p.Name + " " + p.LatinName + " " + strings.Join(p.AlsoCalled, " ")
	}
	if i := matchAll(name, keys); i >= 0 {
		return kb.plants[i], true
	}
	return plantEntry{}, false
}

var plantKindLabel = map[string]string{"houseplants": "houseplant", "outdoor": "outdoor plant", "edibles": "edible to grow"}

func petSafeText(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "non-toxic per the source"
		}
		return "TOXIC or harmful to cats or dogs"
	}
	return "could not confirm it is pet-safe: keep pets away to be careful"
}

func waterText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		var parts []string
		for _, k := range []string{"when", "how_much", "winter"} {
			if s, ok := x[k].(string); ok && s != "" {
				parts = append(parts, strings.ReplaceAll(k, "_", " ")+": "+s)
			}
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func plantCare(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Name string `json:"name"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Name) == "" {
		return "", errors.New("name is required")
	}
	pl, ok := kb.plant(p.Name)
	if !ok {
		names := make([]string, len(kb.plants))
		for i, x := range kb.plants {
			names[i] = x.Name
		}
		return fmt.Sprintf("No notes for %q. Plants in the notes: %s.", p.Name, strings.Join(names, ", ")), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s): %s", pl.Name, pl.LatinName, plantKindLabel[pl.kind])
	for _, x := range nonEmpty(pl.Difficulty, pl.Size, pl.Where) {
		b.WriteString("; " + strings.TrimRight(x, "."))
	}
	b.WriteString(".\n")
	writeField(&b, "Also called", strings.Join(pl.AlsoCalled, ", "))
	fmt.Fprintf(&b, "Pets: %s. %s", petSafeText(pl.PetSafe), pl.PetNote)
	if pl.PetSource != "" {
		fmt.Fprintf(&b, " (source: %s)", pl.PetSource)
	}
	b.WriteString("\n")
	writeField(&b, "Children", pl.ChildNote)
	writeField(&b, "Light", pl.Light)
	writeField(&b, "Water", waterText(pl.Water))
	writeField(&b, "Humidity", pl.Humidity)
	writeField(&b, "Temperature", pl.Temp)
	if pl.Hardiness != nil {
		writeField(&b, "Hardiness", strings.TrimSpace("RHS "+pl.Hardiness.RHS+". "+pl.Hardiness.Note))
	}
	writeField(&b, "Soil and pot", pl.SoilAndPot)
	writeField(&b, "Container", pl.ContainerSize)
	writeField(&b, "Feeding", pl.Feeding)
	writeField(&b, "Repotting", pl.Repotting)
	writeField(&b, "Prune", pl.Prune)
	writeField(&b, "Sow (UK)", strings.Join(pl.SowMonths, ", "))
	writeField(&b, "Harvest (UK)", strings.Join(pl.HarvestMonths, ", "))
	if pl.DaysToHarvest != nil {
		d := fmt.Sprintf("%v-%v days", pl.DaysToHarvest["min"], pl.DaysToHarvest["max"])
		if n, ok := pl.DaysToHarvest["note"].(string); ok && n != "" {
			d += " (" + n + ")"
		}
		writeField(&b, "Days to harvest", d)
	}
	writeList(&b, "Step by step", pl.StepByStep, 0)
	if len(pl.CommonProblems) > 0 {
		b.WriteString("Common problems:\n")
		for _, cp := range pl.CommonProblems {
			fmt.Fprintf(&b, "- %s: %s. Fix: %s\n", cp.Sign, cp.Cause, cp.Fix)
		}
	}
	writeField(&b, "Pests", strings.Join(pl.Pests, ", "))
	writeList(&b, "Propagation", pl.Propagation, 0)
	writeField(&b, "Varieties", strings.Join(pl.Varieties, ", "))
	writeList(&b, "Tips", pl.Tips, 0)
	return b.String(), nil
}

func diagnosePlant(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Sign string `json:"sign"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	q := stems(p.Sign)
	if len(q) == 0 {
		return "", errors.New("sign is required: what does the user see?")
	}
	best, bestScore, second, secondScore := -1, 0, -1, 0
	for i, pr := range kb.problems.Problems {
		s := overlap(q, strings.ReplaceAll(pr.ID, "-", " ")+" "+pr.Sign)*2 + overlap(q, pr.AppliesTo)
		switch {
		case s > bestScore:
			second, secondScore = best, bestScore
			best, bestScore = i, s
		case s > secondScore:
			second, secondScore = i, s
		}
	}
	if best < 0 {
		var b strings.Builder
		b.WriteString("No problem in the guide matches that sign. Problems it covers:\n")
		for _, pr := range kb.problems.Problems {
			fmt.Fprintf(&b, "- %s: %s\n", pr.ID, pr.Sign)
		}
		return b.String(), nil
	}
	pr := kb.problems.Problems[best]
	var b strings.Builder
	fmt.Fprintf(&b, "Most likely: %s: %s (applies to: %s)\n", pr.ID, pr.Sign, pr.AppliesTo)
	for _, c := range pr.LikelyCauses {
		fmt.Fprintf(&b, "Cause: %s\n  Check: %s\n  Fix: %s\n", c.Cause, strings.Join(c.Checks, "; "), strings.Join(c.Fix, "; "))
	}
	writeField(&b, "Prevent", strings.Join(pr.Prevent, "; "))
	writeField(&b, "See also", strings.Join(pr.SeeAlso, ", "))
	if second >= 0 {
		s := kb.problems.Problems[second]
		fmt.Fprintf(&b, "Also possible: %s: %s\n", s.ID, s.Sign)
	}
	return b.String(), nil
}

var monthNames = []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}

// parseMonth is a month name, its first three letters or 1-12; empty or
// "now" is this month.
func parseMonth(s string, now time.Time) (int, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "now", "this month", "today":
		return int(now.Month()), true
	case "next month":
		return int(now.Month())%12 + 1, true
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, n >= 1 && n <= 12
	}
	for i, m := range monthNames {
		if s == m || (len(s) >= 3 && strings.HasPrefix(m, s)) {
			return i + 1, true
		}
	}
	return 0, false
}

var knowledgeNow = time.Now

func gardenJobs(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Month string `json:"month"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	m, ok := parseMonth(p.Month, knowledgeNow())
	if !ok {
		return "", fmt.Errorf("month must be a month name or 1-12, not %q", p.Month)
	}
	want := monthNames[m-1]
	for _, mo := range kb.calendar.Months {
		if strings.ToLower(mo.Month) != want {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Garden and houseplant jobs for %s (%s):\n", mo.Month, kb.calendar.Region)
		for _, j := range mo.Jobs {
			fmt.Fprintf(&b, "- [%s, %s] %s\n", j.Type, j.Where, j.What)
		}
		writeField(&b, "Note", kb.calendar.Note)
		return b.String(), nil
	}
	return "No calendar notes for that month.", nil
}

// ================================================================= parenting

var parentingStageSpec = sharedtools.ToolSpec{
	Name: "parenting_stage",
	Description: "Everyday parenting ideas for a child's age (0-16 years): daily rhythm, play and learning, feelings, " +
		"behaviour, independence, screen time, and when to talk to a professional.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {"age": {"type": "string", "description": "The child's age, for example 8 months, 3, 10 years, toddler, teen."}},
		"required": ["age"]
	}`),
}

var bedtimeStorySpec = sharedtools.ToolSpec{
	Name: "bedtime_story",
	Description: "A calm bedtime story: one from your library of 60 for the age band, or, with the child's name, the " +
		"building blocks to make a new one with the child in it.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"age_band": {"type": "string", "description": "2-4, 4-7 or 7-10 (or the child's age)."},
			"theme": {"type": "string", "description": "A theme, optional, for example sharing, the seaside, a missing sock."},
			"child_name": {"type": "string", "description": "The child's first name, optional: then you make a new story with them in it."}
		},
		"required": ["age_band"]
	}`),
}

var kidsFoodSpec = sharedtools.ToolSpec{
	Name:        "kids_food",
	Description: "Family meal, lunchbox and snack ideas for a child's age, fussy-eater ideas and cooking together, with the NHS safety lines.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"age": {"type": "string", "description": "The child's age, optional."},
			"topic": {"type": "string", "enum": ["meals", "fussy", "cooking"], "description": "Optional; default meals."}
		}
	}`),
}

var kidsClothingSpec = sharedtools.ToolSpec{
	Name:        "kids_clothing",
	Description: "What children can wear for their age, the season and school, with the safety lines.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"age": {"type": "string", "description": "The child's age, optional."},
			"season": {"type": "string", "description": "winter, spring, summer or autumn, optional."},
			"topic": {"type": "string", "enum": ["layering", "school", "shoes", "nightwear", "growing"], "description": "Optional."}
		}
	}`),
}

var kidsActivitySpec = sharedtools.ToolSpec{
	Name:        "kids_activity",
	Description: "Cheap or free things to do with children by age: rainy-day ideas and outdoor ideas.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"age": {"type": "string", "description": "The child's age, optional."},
			"where": {"type": "string", "enum": ["rainy", "outdoor"], "description": "Optional; default both."}
		}
	}`),
}

var ageNumRE = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*(months?|mos?|m|weeks?|wks?|w|years?|yrs?|y|yo)?\b`)

// parseAgeMonths reads a child's age in months.
func parseAgeMonths(s string) (float64, bool) {
	l := strings.ToLower(strings.TrimSpace(s))
	for word, m := range map[string]float64{"newborn": 0, "baby": 3, "infant": 3, "toddler": 24, "preschool": 48,
		"tween": 132, "teenager": 168, "teen": 168} {
		if strings.Contains(l, word) {
			return m, true
		}
	}
	mm := ageNumRE.FindStringSubmatch(l)
	if mm == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(mm[1], 64)
	if err != nil {
		return 0, false
	}
	switch u := mm[2]; {
	case strings.HasPrefix(u, "m"):
		return n, true
	case strings.HasPrefix(u, "w"):
		return n / 4.345, true
	}
	if strings.Contains(l, "half") {
		n += 0.5
	}
	return n * 12, true
}

var ageLabelRE = regexp.MustCompile(`^(\d+)-(\d+) (months|years)$`)

// pickAgeLabel is the label ("1-3 years", "6-12 months") an age falls in:
// lo <= age < hi first, else the whole-unit match (7.5 years is "4-7 years").
func pickAgeLabel(labels []string, months float64) int {
	type rng struct{ lo, hi, unit float64 }
	rs := make([]*rng, len(labels))
	for i, l := range labels {
		if m := ageLabelRE.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			lo, _ := strconv.ParseFloat(m[1], 64)
			hi, _ := strconv.ParseFloat(m[2], 64)
			u := 1.0
			if m[3] == "years" {
				u = 12
			}
			rs[i] = &rng{lo, hi, u}
		}
	}
	for i, r := range rs {
		if r != nil && months >= r.lo*r.unit && months < r.hi*r.unit {
			return i
		}
	}
	for i, r := range rs {
		if r != nil {
			whole := float64(int(months / r.unit))
			if whole >= r.lo && whole <= r.hi {
				return i
			}
		}
	}
	return -1
}

const parentingHealthLine = "Everyday ideas, not medical advice: for health, growth, development or feeding worries, your GP, health visitor or NHS 111."

func parentingStageTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Age string `json:"age"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	months, ok := parseAgeMonths(p.Age)
	if !ok {
		return "", fmt.Errorf("age %q not understood: give it like 8 months, 3 or 10 years", p.Age)
	}
	labels := make([]string, len(kb.stages))
	for i, s := range kb.stages {
		labels[i] = s.Stage
	}
	i := pickAgeLabel(labels, months)
	if i < 0 {
		return "", fmt.Errorf("the stage notes cover 0-16 years, not %q", p.Age)
	}
	st := kb.stages[i]
	var b strings.Builder
	fmt.Fprintf(&b, "Stage: %s\n%s\n", st.Stage, parentingHealthLine)
	writeList(&b, "Talk to your GP or health visitor if", st.SeeAProfessionalIf, 0)
	writeField(&b, "About", st.About)
	writeField(&b, "Daily rhythm", st.DailyRhythm)
	writeList(&b, "Play and learning", st.PlayAndLearning, 0)
	writeList(&b, "Talking and feelings", st.TalkingAndFeelings, 0)
	writeList(&b, "Behaviour", st.BehaviourTips, 0)
	writeList(&b, "Independence", st.Independence, 0)
	writeField(&b, "Screen time", st.ScreenTimeNote)
	return b.String(), nil
}

var bandRE = regexp.MustCompile(`(\d+)\s*[-–to ]+\s*(\d+)`)

// storyBand is "2-4", "4-7" or "7-10" from a band or an age.
func storyBand(s string) (string, string) {
	if m := bandRE.FindStringSubmatch(s); m != nil {
		if b := m[1] + "-" + m[2]; b == "2-4" || b == "4-7" || b == "7-10" {
			return b, ""
		}
	}
	months, ok := parseAgeMonths(s)
	if !ok {
		return "4-7", fmt.Sprintf("(age band %q not understood; using 4-7)\n", s)
	}
	years := months / 12
	switch {
	case years < 2:
		return "2-4", "(for under-2s keep it very short and soothing)\n"
	case years < 4:
		return "2-4", ""
	case years < 7:
		return "4-7", ""
	case years > 10:
		return "7-10", "(the stories go up to age 10)\n"
	}
	return "7-10", ""
}

// cleanChildName keeps a first name only: letters, spaces, '-' and ”' from
// the first line, at most 3 words and 24 characters.
func cleanChildName(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || r == ' ' || r == '-' || r == '\'' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	f := strings.Fields(b.String())
	if len(f) > 3 {
		f = f[:3]
	}
	name := strings.Join(f, " ")
	if r := []rune(name); len(r) > 24 {
		name = strings.TrimSpace(string(r[:24]))
	}
	return name
}

// storyPick chooses among n stories (a variable so tests can fix it).
var storyPick = func(n int) int { return rand.IntN(n) }

func bedtimeStoryTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		AgeBand   string `json:"age_band"`
		Theme     string `json:"theme"`
		ChildName string `json:"child_name"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	band, note := storyBand(p.AgeBand)
	name := cleanChildName(p.ChildName)
	theme := strings.TrimSpace(p.Theme)
	if r := []rune(theme); len(r) > 80 {
		theme = string(r[:80])
	}
	var pool []bedtimeStory
	for _, s := range kb.stories {
		if s.AgeBand == band {
			pool = append(pool, s)
		}
	}
	if name == "" && len(pool) > 0 {
		cands := pool
		if q := storyThemeStems(theme); len(q) > 0 {
			// every theme word must match: one shared word ("sleepy") picked a
			// dough story for a sleepy fox (heymates-mobile live run 2, 11-27)
			cands = nil
			for _, s := range pool {
				if overlap(q, s.Theme+" "+s.Title+" "+strings.Join(s.Characters, " ")) == len(q) {
					cands = append(cands, s)
				}
			}
		}
		if len(cands) > 0 {
			s := cands[storyPick(len(cands))]
			var b strings.Builder
			b.WriteString(note)
			fmt.Fprintf(&b, "A story from your library (id %s, ages %s, about %d min to read): %s\nTheme: %s\n\n%s\n\n", s.ID, band, s.MinutesToRead, s.Title, s.Theme, s.Text)
			b.WriteString("Write the whole story below into your reply word for word, title first, as plain text with no markdown; do not summarise it (it is an original heymates story).\n")
			fmt.Fprintf(&b, "Also call show_me with id %s so its illustrated card appears under your reply.\n", s.ID)
			b.WriteString(pictureBooks(kb, band))
			return b.String(), nil
		}
	}
	// a new story: the story maker's building blocks
	sm := kb.storyMaker
	var b strings.Builder
	b.WriteString(note)
	who := name
	if who == "" {
		who = "the child"
	}
	fmt.Fprintf(&b, "Make a new bedtime story for %s (ages %s, about %d words). Theme: %s.\n", who, band, sm.LengthTargets[band], orDefault(theme, "your choice"))
	if name != "" {
		fmt.Fprintf(&b, "Put %s in as the main character.\n", name)
	}
	b.WriteString("Write the whole story into your reply as plain text with no markdown.\n")
	writeList(&b, "Rules", sm.Rules, 0)
	writeList(&b, "How to build it", sm.HowToBuild, 0)
	b.WriteString("Pick one of each:\n")
	for _, x := range []struct {
		label string
		list  []string
	}{{"Characters", sm.Characters}, {"Places", sm.Places}, {"Gentle problems", sm.GentleProblems},
		{"Kind helpers", sm.KindHelpers}, {"Cosy endings", sm.CosyEndings}, {"Sleepy phrases", sm.SleepyPhrases}} {
		fmt.Fprintf(&b, "- %s: %s\n", x.label, strings.Join(x.list, "; "))
	}
	b.WriteString(pictureBooks(kb, band))
	return b.String(), nil
}

// pictureBand is the bedtime band a picture book band is read in.
var pictureBand = map[string]string{"2-4": "2-4", "5-7": "4-7", "8-10": "7-10"}

// pictureBooks names Nell's picture books for a bedtime band ("" when none).
func pictureBooks(kb *knowledgeBase, band string) string {
	var names []string
	for _, s := range kb.pictureStories {
		if pictureBand[s.AgeBand] == band {
			names = append(names, fmt.Sprintf("%s (id %s)", s.Title, s.ID))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "Picture books for this age (an illustration on every page; call show_me with the id to open one instead): " + strings.Join(names, "; ") + ".\n"
}

// genericStoryStems are bedtime words every story shares; they never pick a
// library story on their own.
var genericStoryStems = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range stems("sleep sleepy bedtime story night calm cosy quiet dream little nice") {
		m[w] = true
	}
	return m
}()

// storyThemeStems are a theme's stems without the generic bedtime words,
// each once.
func storyThemeStems(theme string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range stems(theme) {
		if !genericStoryStems[w] && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// clipText shortens s to n runes (0 = no limit) with an ellipsis.
func clipText(s string, n int) string {
	if r := []rune(s); n > 0 && len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// oglAttribution is the statement the Open Government Licence v3.0 asks for:
// the parenting SAFETY lines adapt NHS and legislation.gov.uk pages under it.
// The NHS terms (3.6(b)) forbid citing the NHS as the source of adapted
// content, so each line links as "read more" (heymates-content, 11-28).
const oglAttribution = "Contains public sector information licensed under the Open Government Licence v3.0."

func writeSafety(b *strings.Builder, lines []safetyLine) {
	ogl := false
	for _, s := range lines {
		fmt.Fprintf(b, "%s (read more: %s)\n", s.Line, s.Source)
		ogl = ogl || oglSource(s.Source)
	}
	if ogl {
		b.WriteString(oglAttribution + "\n")
	}
}

// oglSource reports whether a link is on nhs.uk or gov.uk (OGL content).
func oglSource(link string) bool {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "nhs.uk" || strings.HasSuffix(h, ".nhs.uk") || h == "gov.uk" || strings.HasSuffix(h, ".gov.uk")
}

func ageIndex(ageText string, labels []string) (int, string, error) {
	if strings.TrimSpace(ageText) == "" {
		return -1, "", nil
	}
	months, ok := parseAgeMonths(ageText)
	if !ok {
		return -1, "", fmt.Errorf("age %q not understood: give it like 8 months, 3 or 10 years", ageText)
	}
	i := pickAgeLabel(labels, months)
	if i < 0 {
		return -1, fmt.Sprintf("(no ideas for age %q; the ages here are %s)\n", ageText, strings.Join(labels, ", ")), nil
	}
	return i, "", nil
}

func kidsFoodTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Age   string `json:"age"`
		Topic string `json:"topic"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	f := kb.food
	var b strings.Builder
	b.WriteString(f.HealthLine + "\n")
	writeSafety(&b, f.Safety)
	labels := make([]string, len(f.ByAge))
	for i, a := range f.ByAge {
		labels[i] = a.Age
	}
	if months, ok := parseAgeMonths(p.Age); ok && strings.TrimSpace(p.Age) != "" && months < 6 {
		b.WriteString("These ideas start at 6 months: for a baby under 6 months, follow the health visitor and the NHS (nhs.uk/start-for-life).\n")
		return b.String(), nil
	}
	i, note, err := ageIndex(p.Age, labels)
	if err != nil {
		return "", err
	}
	b.WriteString(note)
	switch slugify(p.Topic) {
	case "fussy", "fussy-eaters", "picky":
		writeList(&b, "Fussy eaters", f.FussyEaters, 0)
		return b.String(), nil
	case "cooking", "cooking-together", "cook":
		for _, c := range f.CookingTogether {
			fmt.Fprintf(&b, "Cooking together, %s: %s\n", c.Age, strings.Join(c.Jobs, "; "))
		}
		writeList(&b, "Kitchen safety", f.KitchenSafety, 0)
		return b.String(), nil
	}
	if i < 0 {
		fmt.Fprintf(&b, "Ask with an age for meal ideas (%s).\n", strings.Join(labels, ", "))
		writeList(&b, "Fussy eaters", f.FussyEaters, 0)
		return b.String(), nil
	}
	a := f.ByAge[i]
	fmt.Fprintf(&b, "Ideas for %s:\n", a.Age)
	writeField(&b, "Note", a.Note)
	writeField(&b, "Breakfasts", strings.Join(a.Breakfasts, "; "))
	writeField(&b, "Lunches", strings.Join(a.Lunches, "; "))
	writeField(&b, "Dinners", strings.Join(a.Dinners, "; "))
	writeField(&b, "Snacks", strings.Join(a.Snacks, "; "))
	writeField(&b, "Portions", a.PortionIdeas)
	return b.String(), nil
}

var seasonOfMonth = []string{"winter", "winter", "spring", "spring", "spring", "summer", "summer", "summer", "autumn", "autumn", "autumn", "winter"}

func kidsClothingTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Age    string `json:"age"`
		Season string `json:"season"`
		Topic  string `json:"topic"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	c := kb.clothing
	var b strings.Builder
	writeSafety(&b, c.Safety)
	switch slugify(p.Topic) {
	case "school", "uniform", "school-uniform":
		writeList(&b, "School uniform", c.SchoolUniform, 0)
	case "shoes", "shoe":
		writeList(&b, "Shoes", c.Shoes, 0)
	case "nightwear", "pyjamas", "pajamas", "sleep":
		writeList(&b, "Nightwear", c.Nightwear, 0)
	case "growing", "growing-fast", "sizes":
		writeList(&b, "Growing fast", c.GrowingFast, 0)
	case "layering", "layers":
		writeList(&b, "Layering", c.Layering, 0)
	}
	labels := make([]string, len(c.ByAge))
	for i, a := range c.ByAge {
		labels[i] = a.Age
	}
	i, note, err := ageIndex(p.Age, labels)
	if err != nil {
		return "", err
	}
	b.WriteString(note)
	if i >= 0 {
		fmt.Fprintf(&b, "For %s: %s\n", c.ByAge[i].Age, strings.Join(c.ByAge[i].Ideas, "; "))
	}
	season := strings.ToLower(strings.TrimSpace(p.Season))
	if season == "fall" {
		season = "autumn"
	}
	if m, ok := parseMonth(season, knowledgeNow()); ok && season != "" {
		season = seasonOfMonth[m-1]
	}
	if season != "" {
		found := false
		for _, s := range c.BySeason {
			if strings.HasPrefix(strings.ToLower(s.Season), season) {
				fmt.Fprintf(&b, "%s: %s\n", s.Season, strings.Join(s.Ideas, "; "))
				found = true
			}
		}
		if !found {
			fmt.Fprintf(&b, "(season %q not understood: winter, spring, summer or autumn)\n", p.Season)
		}
	}
	if p.Topic == "" && i < 0 && season == "" {
		writeList(&b, "Layering", c.Layering, 0)
		fmt.Fprintf(&b, "Ask with an age (%s), a season or a topic (school, shoes, nightwear, growing).\n", strings.Join(labels, ", "))
	}
	return b.String(), nil
}

func kidsActivityTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		Age   string `json:"age"`
		Where string `json:"where"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	a := kb.activities
	var b strings.Builder
	writeList(&b, "Safety", a.Safety, 0)
	labels := make([]string, len(a.ByAge))
	for i, x := range a.ByAge {
		labels[i] = x.Age
	}
	i, note, err := ageIndex(p.Age, labels)
	if err != nil {
		return "", err
	}
	b.WriteString(note)
	where := slugify(p.Where)
	rainy := where == "" || where == "rainy" || where == "rainy-day" || where == "indoor" || where == "indoors" || where == "inside"
	outdoor := where == "" || where == "outdoor" || where == "outdoors" || where == "outside" || where == "park"
	if !rainy && !outdoor {
		rainy, outdoor = true, true
	}
	rows := a.ByAge
	if i >= 0 {
		rows = rows[i : i+1]
	}
	for _, x := range rows {
		if rainy {
			fmt.Fprintf(&b, "Rainy day ideas, %s: %s\n", x.Age, strings.Join(x.RainyDay, "; "))
		}
		if outdoor {
			fmt.Fprintf(&b, "Outdoor ideas, %s: %s\n", x.Age, strings.Join(x.Outdoor, "; "))
		}
	}
	writeList(&b, "Free or cheap", a.FreeOrCheap, 0)
	return b.String(), nil
}
