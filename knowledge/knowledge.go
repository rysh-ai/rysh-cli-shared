// SPDX-License-Identifier: Apache-2.0

// Package knowledge holds the heymates agents' knowledge packs and their 14
// lookup tools (hm-order-011/012, out/heymates-knowledge/WIRING.md). It moved
// here from rysh-server internal/mates so the server engine and the hosted
// avatars (rysh-cli panes in a family's container) run one copy of the data
// and the code.
//
// The packs are JSON written by the content workers and copied here verbatim,
// JSON only (the dish photos are web static under heymates.app/k/cook/, never
// embedded). Each pack is far too big for a prompt, so its agent looks things
// up through the tools in tools.go and answers from what comes back. The
// tools read only these embedded packs: no files, no network, no shell.
package knowledge

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// knowledgeFS (packs_embed.go, or the empty one in packs_oss.go) holds the packs.

// HasPacks reports whether this build embeds the knowledge packs: false in the
// open-source build (rysh_oss, KP-1), where every tool answers not found.
func HasPacks() bool { return packsBuilt }

// Cap is the most any knowledge tool returns (bytes); a longer answer
// is cut at a line end with a note (capAnswer).
const Cap = 6000

// MaxPartsPerReply is how many image parts one reply may carry.
const MaxPartsPerReply = 4

// ImageBase is where the dish photos are served (the heymates web
// build copies out/heymates-knowledge/cook/images/ to apps/web/public/k/cook/).
const ImageBase = "https://heymates.app/k/cook/"

// ------------------------------------------------------------ pack shapes

type recipeIngredient struct {
	Item string   `json:"item"`
	Qty  *float64 `json:"qty"`
	Unit string   `json:"unit"`
	Note string   `json:"note"`
}

type recipeStep struct {
	N       int    `json:"n"`
	Text    string `json:"text"`
	Minutes *int   `json:"minutes"`
}

type recipe struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	LocalName   string             `json:"local_name"`
	Cuisine     string             `json:"cuisine"`
	Region      string             `json:"region"`
	Course      string             `json:"course"`
	Description string             `json:"description"`
	Serves      int                `json:"serves"`
	PrepMin     int                `json:"prep_min"`
	CookMin     int                `json:"cook_min"`
	Difficulty  string             `json:"difficulty"`
	Diet        []string           `json:"diet"`
	Allergens   []string           `json:"allergens"`
	Ingredients []recipeIngredient `json:"ingredients"`
	Steps       []recipeStep       `json:"steps"`
	Tips        []string           `json:"tips"`
	SafeTemps   []string           `json:"safe_temps"`
}

type cookCuisine struct {
	Cuisine             string   `json:"cuisine"`
	About               string   `json:"about"`
	SignatureIngredient []string `json:"signature_ingredients"`
	Recipes             []recipe `json:"recipes"`
	slug                string
}

type cookImage struct {
	RecipeID   string `json:"recipe_id"`
	File       string `json:"file"`
	Dish       string `json:"dish"`
	Author     string `json:"author"`
	Licence    string `json:"licence"`
	SourcePage string `json:"source_page"`
}

type petBreed struct {
	Name        string   `json:"name"`
	Size        string   `json:"size"`
	Temperament string   `json:"temperament"`
	Exercise    string   `json:"exercise"`
	Grooming    string   `json:"grooming"`
	HealthWatch []string `json:"health_watch"`
}

type petFile struct {
	ID            string     `json:"id"`
	Species       string     `json:"species"`
	About         string     `json:"about"`
	LifespanYears string     `json:"lifespan_years"`
	Size          string     `json:"size"`
	GoodFor       []string   `json:"good_for"`
	Breeds        []petBreed `json:"breeds"`
	Housing       string     `json:"housing"`
	DailyCare     string     `json:"daily_care"`
	Feeding       struct {
		What     string `json:"what"`
		HowMuch  string `json:"how_much"`
		HowOften string `json:"how_often"`
		Treats   string `json:"treats"`
	} `json:"feeding"`
	Toxic       []string `json:"toxic"`
	VetNowIf    []string `json:"vet_now_if"`
	Vaccination string   `json:"vaccinations_and_checks"`
	CostsNote   string   `json:"costs_note"`
	UKLawNote   string   `json:"uk_law_note"`
	Disclaimer  string   `json:"disclaimer"`
}

type titleEntry struct {
	Title   string `json:"title"`
	Creator string `json:"creator"`
	Year    int    `json:"year"`
	Why     string `json:"why"`
}

type titleGenre struct {
	Slug          string       `json:"slug"`
	ID            string       `json:"id"`
	Genre         string       `json:"genre"`
	About         string       `json:"about"`
	Classics      []titleEntry `json:"classics"`
	ModernBest    []titleEntry `json:"modern_best"`
	ForBeginners  []titleEntry `json:"for_beginners"`
	SimilarGenres []string     `json:"similar_genres"`
}

type trendsFile struct {
	AsOf   string `json:"as_of"`
	Note   string `json:"note"`
	Trends []struct {
		Trend     string   `json:"trend"`
		What      string   `json:"what"`
		Examples  []string `json:"examples"`
		SourceURL string   `json:"source_url"`
	} `json:"trends"`
}

type plantProblem struct {
	Sign  string `json:"sign"`
	Cause string `json:"cause"`
	Fix   string `json:"fix"`
}

// plantEntry is one plant of any kind (houseplants, outdoor, edibles); the
// fields a kind lacks stay empty.
type plantEntry struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	LatinName  string   `json:"latin_name"`
	AlsoCalled []string `json:"also_called"`
	Where      string   `json:"where"`
	Light      string   `json:"light"`
	Water      any      `json:"water"`
	Humidity   string   `json:"humidity"`
	Temp       string   `json:"temperature"`
	Hardiness  *struct {
		RHS  string `json:"rhs"`
		Note string `json:"note"`
	} `json:"hardiness"`
	SoilAndPot     string         `json:"soil_and_pot"`
	ContainerSize  string         `json:"container_size"`
	Feeding        string         `json:"feeding"`
	Repotting      string         `json:"repotting"`
	Prune          string         `json:"prune"`
	SowMonths      []string       `json:"sow_month_uk"`
	HarvestMonths  []string       `json:"harvest_month_uk"`
	StepByStep     []string       `json:"step_by_step"`
	DaysToHarvest  map[string]any `json:"days_to_harvest"`
	Propagation    []string       `json:"propagation"`
	CommonProblems []plantProblem `json:"common_problems"`
	Pests          []string       `json:"pests"`
	PetSafe        any            `json:"pet_safe"`
	PetNote        string         `json:"pet_note"`
	PetSource      string         `json:"pet_source"`
	ChildNote      string         `json:"child_note"`
	Difficulty     string         `json:"difficulty"`
	Size           string         `json:"size"`
	Varieties      []string       `json:"varieties"`
	Tips           []string       `json:"tips"`
	kind           string
}

type plantProblems struct {
	Note     string `json:"note"`
	Problems []struct {
		ID           string `json:"id"`
		Sign         string `json:"sign"`
		AppliesTo    string `json:"applies_to"`
		LikelyCauses []struct {
			Cause  string   `json:"cause"`
			Checks []string `json:"checks"`
			Fix    []string `json:"fix"`
		} `json:"likely_causes"`
		Prevent []string `json:"prevent"`
		SeeAlso []string `json:"see_also"`
	} `json:"problems"`
}

type gardenCalendar struct {
	Region string `json:"region"`
	Note   string `json:"note"`
	Months []struct {
		Month string `json:"month"`
		Jobs  []struct {
			Type  string `json:"type"`
			What  string `json:"what"`
			Where string `json:"where"`
		} `json:"jobs"`
	} `json:"months"`
}

type parentingStage struct {
	Stage              string   `json:"stage"`
	About              string   `json:"about"`
	DailyRhythm        string   `json:"daily_rhythm"`
	PlayAndLearning    []string `json:"play_and_learning"`
	TalkingAndFeelings []string `json:"talking_and_feelings"`
	BehaviourTips      []string `json:"behaviour_tips"`
	Independence       []string `json:"independence"`
	ScreenTimeNote     string   `json:"screen_time_note"`
	SeeAProfessionalIf []string `json:"see_a_professional_if"`
	slug               string   // its file name, the key of its picture
}

type bedtimeStory struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	AgeBand       string   `json:"age_band"`
	MinutesToRead int      `json:"minutes_to_read"`
	Theme         string   `json:"theme"`
	Characters    []string `json:"characters"`
	Text          string   `json:"text"`
}

// pictureStory is one of Nell's picture books: a few short pages, each with
// its own illustration (its "picture" line is gen_pack's prompt, never shown).
type pictureStory struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	AgeBand string `json:"age_band"`
	Theme   string `json:"theme"`
	Pages   []struct {
		N    int    `json:"n"`
		Text string `json:"text"`
	} `json:"pages"`
}

// careGuideDirs are the guide packs of mates whose own pack is not a guide
// pack: the guides sit in a guides folder beside it.
var careGuideDirs = []struct{ kind, dir string }{
	{KindGarden, "packs/plants/guides"},
	{KindPets, "packs/pets/guides"},
	{KindParenting, "packs/parenting/guides"},
}

type storyMaker struct {
	About          string         `json:"about"`
	HowToBuild     []string       `json:"how_to_build"`
	Rules          []string       `json:"rules"`
	Characters     []string       `json:"characters"`
	Places         []string       `json:"places"`
	GentleProblems []string       `json:"gentle_problems"`
	KindHelpers    []string       `json:"kind_helpers"`
	CosyEndings    []string       `json:"cosy_endings"`
	SleepyPhrases  []string       `json:"sleepy_phrases"`
	LengthTargets  map[string]int `json:"length_targets"`
}

type safetyLine struct {
	Line   string `json:"line"`
	Source string `json:"source"`
}

type kidsFood struct {
	HealthLine string       `json:"health_line"`
	Safety     []safetyLine `json:"safety"`
	ByAge      []struct {
		Age          string   `json:"age"`
		Note         string   `json:"note"`
		Breakfasts   []string `json:"breakfasts"`
		Lunches      []string `json:"lunches"`
		Dinners      []string `json:"dinners"`
		Snacks       []string `json:"snacks"`
		PortionIdeas string   `json:"portion_ideas"`
	} `json:"by_age"`
	FussyEaters     []string `json:"fussy_eaters"`
	CookingTogether []struct {
		Age  string   `json:"age"`
		Jobs []string `json:"jobs"`
	} `json:"cooking_together"`
	KitchenSafety []string `json:"kitchen_safety"`
}

type kidsClothing struct {
	Safety   []safetyLine `json:"safety"`
	Layering []string     `json:"layering"`
	BySeason []struct {
		Season string   `json:"season"`
		Ideas  []string `json:"ideas"`
	} `json:"by_season"`
	ByAge []struct {
		Age   string   `json:"age"`
		Ideas []string `json:"ideas"`
	} `json:"by_age"`
	SchoolUniform []string `json:"school_uniform"`
	GrowingFast   []string `json:"growing_fast"`
	Shoes         []string `json:"shoes"`
	Nightwear     []string `json:"nightwear"`
}

type kidsActivities struct {
	ByAge []struct {
		Age      string   `json:"age"`
		RainyDay []string `json:"rainy_day"`
		Outdoor  []string `json:"outdoor"`
	} `json:"by_age"`
	FreeOrCheap []string `json:"free_or_cheap"`
	Safety      []string `json:"safety"`
}

// knowledgeBase is every pack, parsed once.
type knowledgeBase struct {
	cuisines []cookCuisine
	recipes  map[string]recipe
	images   []cookImage
	imageFor map[string]cookImage
	byFile   map[string]cookImage // images.json rows by file name (CheckPart)

	pets []petFile

	genres        map[string][]titleGenre // "books", "films"
	trends        map[string]trendsFile
	streamingRule string

	plants   []plantEntry
	problems plantProblems
	calendar gardenCalendar

	stages         []parentingStage
	stories        []bedtimeStory
	pictureStories []pictureStory
	storyMaker     storyMaker
	food           kidsFood
	clothing       kidsClothing
	activities     kidsActivities

	guides map[string]guidePack // by guide kind (guides.go)

	illus map[string]Part // show_picture's parts by URL (CheckPart)

	transit []transitCity // routes.go
	plans   []cityPlan
}

var (
	knowledgeOnce sync.Once
	knowledgeKB   *knowledgeBase
	knowledgeErr  error
)

// loadKnowledge parses the embedded packs once.
func loadKnowledge() (*knowledgeBase, error) {
	knowledgeOnce.Do(func() {
		if !packsBuilt {
			knowledgeKB = newKnowledgeBase()
			return
		}
		knowledgeKB, knowledgeErr = parseKnowledge(knowledgeFS)
	})
	return knowledgeKB, knowledgeErr
}

func readJSON(fsys fs.FS, name string, v any) error {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// jsonFiles lists dir's *.json files, sorted, leaving out the given names.
func jsonFiles(fsys fs.FS, dir string, skip ...string) ([]string, error) {
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".json") || hasStr(skip, n) {
			continue
		}
		out = append(out, path.Join(dir, n))
	}
	sort.Strings(out)
	return out, nil
}

func hasStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func newKnowledgeBase() *knowledgeBase {
	return &knowledgeBase{recipes: map[string]recipe{}, imageFor: map[string]cookImage{}, byFile: map[string]cookImage{},
		genres: map[string][]titleGenre{}, trends: map[string]trendsFile{}}
}

func parseKnowledge(fsys fs.FS) (*knowledgeBase, error) {
	kb := newKnowledgeBase()

	// cook
	files, err := jsonFiles(fsys, "packs/cook", "index.json", "images.json")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		var c cookCuisine
		if err := readJSON(fsys, f, &c); err != nil {
			return nil, err
		}
		c.slug = strings.TrimSuffix(path.Base(f), ".json")
		for _, r := range c.Recipes {
			kb.recipes[r.ID] = r
		}
		kb.cuisines = append(kb.cuisines, c)
	}
	if err := readJSON(fsys, "packs/cook/images.json", &kb.images); err != nil {
		return nil, err
	}
	for _, im := range kb.images {
		if im.File != "" {
			kb.imageFor[im.RecipeID] = im
			kb.byFile[im.File] = im
		}
	}

	// pets
	if files, err = jsonFiles(fsys, "packs/pets", "index.json"); err != nil {
		return nil, err
	}
	for _, f := range files {
		var p petFile
		if err := readJSON(fsys, f, &p); err != nil {
			return nil, err
		}
		if p.ID == "" {
			p.ID = strings.TrimSuffix(path.Base(f), ".json")
		}
		kb.pets = append(kb.pets, p)
	}

	// books and films
	for _, k := range []string{"books", "films"} {
		if files, err = jsonFiles(fsys, "packs/"+k, "index.json", "trends.json"); err != nil {
			return nil, err
		}
		for _, f := range files {
			var g titleGenre
			if err := readJSON(fsys, f, &g); err != nil {
				return nil, err
			}
			if g.Slug == "" {
				g.Slug = g.ID
			}
			if g.Slug == "" {
				g.Slug = strings.TrimSuffix(path.Base(f), ".json")
			}
			kb.genres[k] = append(kb.genres[k], g)
		}
		var tr trendsFile
		if err := readJSON(fsys, "packs/"+k+"/trends.json", &tr); err != nil {
			return nil, err
		}
		kb.trends[k] = tr
	}
	var filmsIndex struct {
		StreamingRule string `json:"streaming_rule"`
	}
	if err := readJSON(fsys, "packs/films/index.json", &filmsIndex); err != nil {
		return nil, err
	}
	kb.streamingRule = filmsIndex.StreamingRule

	// plants
	for _, kind := range []string{"houseplants", "outdoor", "edibles"} {
		if files, err = jsonFiles(fsys, "packs/plants/"+kind); err != nil {
			return nil, err
		}
		for _, f := range files {
			var p plantEntry
			if err := readJSON(fsys, f, &p); err != nil {
				return nil, err
			}
			p.kind = kind
			kb.plants = append(kb.plants, p)
		}
	}
	if err := readJSON(fsys, "packs/plants/problems.json", &kb.problems); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, "packs/plants/calendar.json", &kb.calendar); err != nil {
		return nil, err
	}

	// parenting
	var pIndex struct {
		Stages []struct {
			File string `json:"file"`
		} `json:"stages"`
	}
	if err := readJSON(fsys, "packs/parenting/index.json", &pIndex); err != nil {
		return nil, err
	}
	for _, s := range pIndex.Stages { // the index keeps the stages in age order
		var st parentingStage
		if err := readJSON(fsys, path.Join("packs/parenting", s.File), &st); err != nil {
			return nil, err
		}
		st.slug = strings.TrimSuffix(path.Base(s.File), ".json")
		kb.stages = append(kb.stages, st)
	}
	for _, band := range []string{"2-4", "4-7", "7-10"} {
		var f struct {
			Stories []bedtimeStory `json:"stories"`
		}
		if err := readJSON(fsys, "packs/parenting/bedtime-stories/ages-"+band+".json", &f); err != nil {
			return nil, err
		}
		for _, s := range f.Stories {
			if s.AgeBand == "" {
				s.AgeBand = band
			}
			kb.stories = append(kb.stories, s)
		}
	}
	for name, v := range map[string]any{
		"bedtime-stories/story-maker.json": &kb.storyMaker,
		"food.json":                        &kb.food,
		"clothing.json":                    &kb.clothing,
		"activities.json":                  &kb.activities,
	} {
		if err := readJSON(fsys, "packs/parenting/"+name, v); err != nil {
			return nil, err
		}
	}
	if err := parseRoutePacks(fsys, kb); err != nil {
		return nil, err
	}
	// the step-by-step guide packs
	kb.guides = map[string]guidePack{}
	for _, kind := range guideKinds {
		if files, err = jsonFiles(fsys, "packs/"+kind, "index.json"); err != nil {
			return nil, err
		}
		gp, err := parseGuides(fsys, files)
		if err != nil {
			return nil, err
		}
		var idx struct {
			Safety    []string        `json:"safety"`
			Languages json.RawMessage `json:"languages"`
		}
		if err := readJSON(fsys, "packs/"+kind+"/index.json", &idx); err != nil {
			return nil, err
		}
		gp.safety = idx.Safety
		if len(idx.Languages) > 0 {
			langs, err := orderedFields(idx.Languages)
			if err != nil {
				return nil, fmt.Errorf("packs/%s/index.json languages: %v", kind, err)
			}
			for _, l := range langs {
				gp.langs = append(gp.langs, guideLang{code: l.key, name: fieldText(l.raw)})
			}
		}
		kb.guides[kind] = gp
	}
	// Fern's, Max's and Nell's care guides (hm-order-018): the same shape, one
	// picture per step at k/<kind>/steps/<id>/<n> (gen_pack.py guide_steps)
	for _, cg := range careGuideDirs {
		if files, err = jsonFiles(fsys, cg.dir, "index.json"); err != nil {
			return nil, err
		}
		gp, err := parseGuides(fsys, files)
		if err != nil {
			return nil, err
		}
		kb.guides[cg.kind] = gp
	}
	// Nell's picture stories: one illustration per page
	for _, band := range []string{"2-4", "5-7", "8-10"} {
		var f struct {
			Stories []pictureStory `json:"stories"`
		}
		if err := readJSON(fsys, "packs/parenting/picture-stories/ages-"+band+".json", &f); err != nil {
			return nil, err
		}
		for _, s := range f.Stories {
			if s.AgeBand == "" {
				s.AgeBand = band
			}
			kb.pictureStories = append(kb.pictureStories, s)
		}
	}
	kb.illus = buildIllustrations(kb)
	return kb, nil
}

// ------------------------------------------------------------ helpers

// capAnswer keeps a tool answer within Cap bytes: it is cut at the
// last line end that fits (never inside a rune) and says so.
func capAnswer(s string) string {
	if len(s) <= Cap {
		return s
	}
	const note = "\n[… cut to fit; ask for something narrower to see more]"
	cut := s[:Cap-len(note)]
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	if i := strings.LastIndexByte(cut, '\n'); i > len(cut)/2 {
		cut = cut[:i]
	}
	return cut + note
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// words lowercases s and splits it into words, dropping filler words.
func words(s string) []string {
	var out []string
	for _, w := range wordRE.FindAllString(strings.ToLower(s), -1) {
		if !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

var stopWords = map[string]bool{"a": true, "an": true, "the": true, "and": true, "or": true, "of": true, "with": true,
	"my": true, "is": true, "are": true, "to": true, "in": true, "on": true, "for": true, "it": true, "its": true,
	"me": true, "some": true, "recipe": true, "recipes": true, "dish": true, "please": true, "turning": true, "getting": true,
	"have": true, "has": true, "got": true, "i": true, "plant": true, "plants": true}

// stem is a rough English stem, enough to match "leaves"/"leaf",
// "yellowing"/"yellow", "dogs"/"dog".
func stem(w string) string {
	for _, suf := range []string{"ing", "ies", "ves", "es", "ed", "s"} {
		if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 3 {
			base := strings.TrimSuffix(w, suf)
			switch suf {
			case "ies":
				return base + "y"
			case "ves":
				return base + "f"
			}
			return base
		}
	}
	return w
}

func stems(s string) []string {
	ws := words(s)
	for i, w := range ws {
		ws[i] = stem(w)
	}
	return ws
}

// overlap counts the query stems found among the stems of hay.
func overlap(query []string, hay string) int {
	set := map[string]bool{}
	for _, w := range stems(hay) {
		set[w] = true
	}
	n := 0
	for _, q := range query {
		if set[q] {
			n++
		}
	}
	return n
}

// slugify is s in lower case with every run of non-letters as one '-'.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func writeList(b *strings.Builder, title string, items []string, max int) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", title)
	for i, it := range items {
		if max > 0 && i == max {
			fmt.Fprintf(b, "- (%d more)\n", len(items)-max)
			break
		}
		fmt.Fprintf(b, "- %s\n", it)
	}
}

func writeField(b *strings.Builder, label, value string) {
	if v := strings.TrimSpace(value); v != "" {
		fmt.Fprintf(b, "%s: %s\n", label, v)
	}
}
