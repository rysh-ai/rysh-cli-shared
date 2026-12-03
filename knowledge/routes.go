// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	sharedtools "github.com/rysh-ai/rysh-cli-shared/tools"
)

// The route-finder and city-plan packs (hm-order-019, design
// out/heymates-web-hm-order-019-design.md): how to ride public transport in
// the 50 most visited cities (Otto, kind routes) and how the 100 most visited
// cities group into a day of sightseeing (Atlas, kind travel). Neither pack
// holds a timetable, a time, a frequency, a price or an opening hour, and no
// tool here reaches the network: live stops and places are rysh-server
// engine tools (P2/P3).

// Kinds that own the route packs.
const (
	KindRoutes = "routes"
	KindTravel = "travel"
)

type transitCity struct {
	City      string `json:"city"`
	Country   string `json:"country"`
	Slug      string `json:"slug"`
	Operators []struct {
		Name  string   `json:"name"`
		URL   string   `json:"url"`
		Modes []string `json:"modes"`
	} `json:"operators"`
	JourneyPlanner *struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"journey_planner"`
	Tickets struct {
		HowToPay        []string `json:"how_to_pay"`
		Contactless     string   `json:"contactless"`
		ContactlessNote string   `json:"contactless_note"`
		SmartCard       *struct {
			Name string `json:"name"`
			Note string `json:"note"`
		} `json:"smart_card"`
		Passes []struct {
			Name string `json:"name"`
			What string `json:"what"`
		} `json:"passes"`
		FaresNote string `json:"fares_note"`
	} `json:"tickets"`
	HowToRide         []string `json:"how_to_ride"`
	Etiquette         []string `json:"etiquette"`
	AccessibilityNote string   `json:"accessibility_note"`
	LateNightNote     string   `json:"late_night_note"`
	AirportLink       string   `json:"airport_link"`
	SafetyNote        string   `json:"safety_note"`
	Checked           string   `json:"checked"`
}

type cityPlan struct {
	City    string `json:"city"`
	Country string `json:"country"`
	Slug    string `json:"slug"`
	About   string `json:"about"`
	Areas   []struct {
		Name       string   `json:"name"`
		What       string   `json:"what"`
		Highlights []string `json:"highlights"`
		GoodFor    []string `json:"good_for"`
	} `json:"areas"`
	DayGroups []struct {
		Title         string   `json:"title"`
		Areas         []string `json:"areas"`
		Why           string   `json:"why"`
		GettingAround string   `json:"getting_around"`
	} `json:"day_groups"`
	FirstVisit struct {
		OneDay    []string `json:"one_day"`
		ThreeDays []string `json:"three_days"`
	} `json:"first_visit"`
	Tips             []string `json:"tips"`
	TravelAdviceNote string   `json:"travel_advice_note"`
	Checked          string   `json:"checked"`
}

// parseRoutePacks reads packs/transit and packs/cityplans (index.json left
// out: the city files are the data).
func parseRoutePacks(fsys fs.FS, kb *knowledgeBase) error {
	files, err := jsonFiles(fsys, "packs/transit", "index.json")
	if err != nil {
		return err
	}
	for _, f := range files {
		var c transitCity
		if err := readJSON(fsys, f, &c); err != nil {
			return err
		}
		kb.transit = append(kb.transit, c)
	}
	if files, err = jsonFiles(fsys, "packs/cityplans", "index.json"); err != nil {
		return err
	}
	for _, f := range files {
		var c cityPlan
		if err := readJSON(fsys, f, &c); err != nil {
			return err
		}
		kb.plans = append(kb.plans, c)
	}
	return nil
}

// cityAliases are other names people use for a covered city (folded slugs).
var cityAliases = map[string]string{
	"nyc": "new-york-city", "new-york": "new-york-city", "manhattan": "new-york-city", "la": "los-angeles",
	"bali": "denpasar", "saigon": "ho-chi-minh-city", "hcmc": "ho-chi-minh-city", "kl": "kuala-lumpur",
	"bombay": "mumbai", "new-delhi": "delhi", "madras": "chennai", "makkah": "mecca", "madinah": "medina",
	"peking": "beijing", "constantinople": "istanbul", "macao": "macau", "rio": "rio-de-janeiro",
}

// accentFold maps the accented Latin letters of city names to plain ones.
var accentFold = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ı", "i", "ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ů", "u", "ñ", "n", "ç", "c", "č", "c", "ş", "s", "š", "s", "ß", "ss",
	"ğ", "g", "ł", "l", "ř", "r", "ž", "z", "ý", "y", "đ", "d", "ơ", "o", "ư", "u",
)

func citySlug(s string) string { return slugify(accentFold.Replace(strings.ToLower(s))) }

// findCity is the index of the covered city named by q (slug, name, alias,
// or every word of q in its name), or -1.
func findCity(q string, slugs, names []string) int {
	s := citySlug(q)
	if s == "" {
		return -1
	}
	if a, ok := cityAliases[s]; ok {
		s = a
	}
	keys := make([]string, len(slugs))
	for i := range slugs {
		if slugs[i] == s || citySlug(names[i]) == s {
			return i
		}
		keys[i] = strings.ReplaceAll(slugs[i], "-", " ") + " " + accentFold.Replace(strings.ToLower(names[i]))
	}
	return matchAll(strings.ReplaceAll(s, "-", " "), keys)
}

var transitGuideSpec = sharedtools.ToolSpec{
	Name: "transit_guide",
	Description: "Look up how to ride public transport in one of the 50 most visited cities: the operators and their " +
		"official sites, the official journey planner, how to pay (contactless, the travel card, passes), how to ride, " +
		"etiquette, late night, the airport link, accessibility and safety. No timetables, times or prices.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"city": {"type": "string", "description": "The city, for example London, Tokyo, New York City."},
			"topic": {"type": "string", "enum": ["all", "pay", "ride", "planner", "night", "airport", "access", "safety"], "description": "What to look up, optional (default all)."}
		},
		"required": ["city"]
	}`),
}

func transitGuide(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		City  string `json:"city"`
		Topic string `json:"topic"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.City) == "" {
		return "", errors.New("city is required")
	}
	slugs, names := make([]string, len(kb.transit)), make([]string, len(kb.transit))
	for i, c := range kb.transit {
		slugs[i], names[i] = c.Slug, c.City
	}
	i := findCity(p.City, slugs, names)
	if i < 0 {
		return fmt.Sprintf("No transport notes for %q. Cities: %s. For another city, send the user to its official "+
			"transport operator's site and journey planner.", p.City, strings.Join(names, ", ")), nil
	}
	c := kb.transit[i]
	var b strings.Builder
	fmt.Fprintf(&b, "%s, %s (notes checked %s). No timetables, times, frequencies or prices here: never make them up.\n", c.City, c.Country, c.Checked)
	planner := func() {
		if c.JourneyPlanner != nil && c.JourneyPlanner.Name != "" {
			fmt.Fprintf(&b, "Official journey planner, for routes and times: %s (%s)\n", c.JourneyPlanner.Name, c.JourneyPlanner.URL)
		} else {
			b.WriteString("No single official journey planner: send the user to the operator sites below for routes and times.\n")
		}
	}
	operators := func() {
		b.WriteString("Operators:\n")
		for _, o := range c.Operators {
			fmt.Fprintf(&b, "- %s (%s): %s\n", o.Name, strings.Join(o.Modes, ", "), o.URL)
		}
	}
	pay := func() {
		t := c.Tickets
		writeList(&b, "How to pay", t.HowToPay, 0)
		writeField(&b, "Contactless", strings.TrimSpace(t.Contactless+". "+t.ContactlessNote))
		if t.SmartCard != nil && t.SmartCard.Name != "" {
			writeField(&b, "Travel card", t.SmartCard.Name+": "+t.SmartCard.Note)
		}
		if len(t.Passes) > 0 {
			b.WriteString("Passes:\n")
			for _, ps := range t.Passes {
				fmt.Fprintf(&b, "- %s: %s\n", ps.Name, ps.What)
			}
		}
		writeField(&b, "Fares", t.FaresNote)
	}
	switch strings.ToLower(strings.TrimSpace(p.Topic)) {
	case "pay", "tickets", "fares":
		pay()
	case "ride", "how_to_ride":
		writeList(&b, "How to ride", c.HowToRide, 0)
		writeList(&b, "Etiquette", c.Etiquette, 0)
	case "planner", "operators":
		planner()
		operators()
	case "night", "late_night":
		writeField(&b, "Late at night", c.LateNightNote)
		writeField(&b, "Safety", c.SafetyNote)
	case "airport":
		writeField(&b, "Airport", orDefault(c.AirportLink, "no airport link in the notes"))
	case "access", "accessibility":
		writeField(&b, "Accessibility", c.AccessibilityNote)
	case "safety":
		writeField(&b, "Safety", c.SafetyNote)
		writeField(&b, "Late at night", c.LateNightNote)
	default:
		planner()
		operators()
		pay()
		writeList(&b, "How to ride", c.HowToRide, 0)
		writeList(&b, "Etiquette", c.Etiquette, 0)
		writeField(&b, "Accessibility", c.AccessibilityNote)
		writeField(&b, "Late at night", c.LateNightNote)
		writeField(&b, "Airport", c.AirportLink)
		writeField(&b, "Safety", c.SafetyNote)
	}
	return b.String(), nil
}

var cityPlanSpec = sharedtools.ToolSpec{
	Name: "city_plan",
	Description: "Look up a day-by-day sightseeing plan for one of the 100 most visited cities: what the city is like, " +
		"its main areas with their highlights, how they group into a day (why, and how to get around), tips and a " +
		"travel advice line. No opening hours, prices or times.",
	Parameters: json.RawMessage(`{
		"type": "object",
		"properties": {
			"city": {"type": "string", "description": "The city, for example Rome, Bangkok, Istanbul."},
			"days": {"type": "integer", "minimum": 1, "maximum": 3, "description": "How many days to plan, 1 to 3 (default 1)."}
		},
		"required": ["city"]
	}`),
}

func cityPlanTool(kb *knowledgeBase, params json.RawMessage) (string, error) {
	var p struct {
		City string `json:"city"`
		Days int    `json:"days"`
	}
	if err := decodeParams(params, &p); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.City) == "" {
		return "", errors.New("city is required")
	}
	days := min(max(p.Days, 1), 3)
	slugs, names := make([]string, len(kb.plans)), make([]string, len(kb.plans))
	for i, c := range kb.plans {
		slugs[i], names[i] = c.Slug, c.City
	}
	i := findCity(p.City, slugs, names)
	if i < 0 {
		return fmt.Sprintf("No city notes for %q. Cities: %s. For another city, plan from what you know, name only "+
			"places you are sure of, and say the plan is not from your notes.", p.City, strings.Join(names, ", ")), nil
	}
	c := kb.plans[i]
	titles := c.FirstVisit.ThreeDays
	if days == 1 && len(c.FirstVisit.OneDay) > 0 {
		titles = c.FirstVisit.OneDay
	}
	if len(titles) > days {
		titles = titles[:days]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s, %s (notes checked %s). No opening hours, prices or times here: never make them up, and tell the user to check opening hours before they go.\n", c.City, c.Country, c.Checked)
	writeField(&b, "About", c.About)
	used := map[string]bool{}
	for n, t := range titles {
		for _, g := range c.DayGroups {
			if g.Title != t {
				continue
			}
			fmt.Fprintf(&b, "Day %d: %s\n", n+1, g.Title)
			writeField(&b, "- Why", g.Why)
			writeField(&b, "- Getting around", g.GettingAround)
			for _, an := range g.Areas {
				for _, a := range c.Areas {
					if a.Name == an {
						fmt.Fprintf(&b, "- %s: %s Highlights: %s.\n", a.Name, a.What, strings.Join(a.Highlights, ", "))
					}
				}
			}
			used[g.Title] = true
			break
		}
	}
	var more []string
	for _, g := range c.DayGroups {
		if !used[g.Title] {
			more = append(more, g.Title+" ("+strings.Join(g.Areas, ", ")+")")
		}
	}
	writeList(&b, "Other day groups", more, 0)
	writeList(&b, "Tips", c.Tips, 0)
	writeField(&b, "Travel advice", c.TravelAdviceNote)
	return b.String(), nil
}
