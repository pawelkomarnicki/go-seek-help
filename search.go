package main

import (
	"cmp"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var stopWords = strings.Fields(`a about actually again an and are as at be been by can could details did do does for
from give had happen happens has have hello hey hi how else i in into is it its just know like maybe me mean my of okay on or
our please really should so some something than thank thanks that the their them then there these they this those
to up want was we were what when where which who why will with would you your also more tell explain`)
var wordPattern = regexp.MustCompile(`[\pL\pN]+`)
var buildTerms = strings.Fields("build building built construct constructing constructed make making made")
var courtesy = regexp.MustCompile(`(?i)^\s*((hi|hey|hello)[!,.\s]*)?((thank you|thanks)( very much| so much| a lot)?[!,.\s]*)?$`)

// terms applies the same lightweight normalization to indexed text and queries.
func terms(value string) []string {
	var result []string
	for _, word := range wordPattern.FindAllString(strings.ToLower(value), -1) {
		if slices.Contains(stopWords, word) {
			continue
		}
		if len(word) > 4 && strings.HasSuffix(word, "ies") {
			word = strings.TrimSuffix(word, "ies") + "y"
		} else if len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us") && !strings.HasSuffix(word, "is") {
			word = strings.TrimSuffix(word, "s")
		}
		if slices.Contains(buildTerms, word) {
			word = "build"
		}
		result = append(result, word)
	}
	return result
}

type citation struct {
	Path    string
	Heading string
	Text    string
	URL     string
	Line    int
}

type response struct {
	NoSearch    bool
	Text        string
	Sources     []citation
	Explanation string
	Followups   []string
	Missing     bool
}

const (
	maxSources           = 3
	minimumRelativeScore = 0.55
	contextTermWeight    = 0.35
)

type match struct {
	id      int
	score   float64
	matched int
}

// search returns the strongest excerpt, its citations, and suggested follow-up questions.
func search(data *corpus, question, context string) response {
	if courtesy.MatchString(question) {
		reply := "Hi! What would you like to know about the docs?"
		if strings.Contains(strings.ToLower(question), "thank") {
			reply = "You’re welcome. Let me know if you have another question."
		}
		return response{Text: reply, NoSearch: true}
	}
	ranked, primaryCount := rankPassages(data, question, context)
	if len(ranked) == 0 || ranked[0].matched*2 < primaryCount {
		return response{
			Text:        "I couldn’t find enough information in the documentation to answer that. Try naming the feature or including an error message.",
			Explanation: "No passage matched enough of the question’s search terms.",
			Missing:     true,
		}
	}
	answer := response{}
	for _, hit := range ranked {
		if hit.matched*2 < primaryCount || len(answer.Sources) >= maxSources {
			break
		}
		if hit.score < ranked[0].score*minimumRelativeScore {
			continue
		}
		p := data.Passages[hit.id]
		sourceURL := "/source?" + url.Values{"path": {p.Path}}.Encode() + fmt.Sprintf("#L%d", p.Line)
		answer.Sources = append(answer.Sources, citation{
			Path: p.Path, Heading: p.Heading, Text: p.Text, Line: p.Line, URL: sourceURL,
		})
	}
	answer.Text = answer.Sources[0].Text
	answer.Explanation = fmt.Sprintf("Ranked documentation passages by matching terms and term rarity. The top passage matched %d of %d question terms.", ranked[0].matched, primaryCount)
	if context != "" {
		answer.Explanation += " Earlier questions supplied additional search terms."
	}
	answer.Followups = suggestFollowups(data.Passages, answer.Sources)
	return answer
}

// rankPassages prioritizes coverage of the question, then uses term rarity and frequency
// to order equally complete matches. Passage order breaks any remaining ties.
func rankPassages(data *corpus, question, context string) ([]match, int) {
	query := map[string]float64{}
	for _, word := range terms(context) {
		query[word] = contextTermWeight
	}
	primary := map[string]bool{}
	for _, word := range questionTerms(question) {
		query[word] = 1
		primary[word] = true
	}
	var words []string
	for word := range query {
		words = append(words, word)
	}
	// Fix the order of floating-point additions for repeatable scores.
	slices.Sort(words)
	scores := map[int]match{}
	for _, word := range words {
		postings := data.Postings[word]
		weight := math.Log1p(float64(len(data.Passages)) / float64(1+len(postings)))
		for id, frequency := range postings {
			hit := scores[id]
			hit.id = id
			hit.score += query[word] * weight * (1 + math.Log1p(float64(frequency)))
			if primary[word] {
				hit.matched++
			}
			scores[id] = hit
		}
	}
	var ranked []match
	for _, hit := range scores {
		if hit.matched > 0 || (len(primary) == 0 && context != "") {
			ranked = append(ranked, hit)
		}
	}
	slices.SortFunc(ranked, func(a, b match) int {
		if ord := cmp.Compare(b.matched, a.matched); ord != 0 {
			return ord
		}
		if ord := cmp.Compare(b.score, a.score); ord != 0 {
			return ord
		}
		return cmp.Compare(a.id, b.id)
	})
	return ranked, len(primary)
}

func suggestFollowups(passages []passage, sources []citation) []string {
	const prefix = "What should I know about "
	best := sources[0]
	seenHeadings := map[string]bool{best.Heading: true}
	var followups []string
	for _, source := range sources[1:] {
		if !seenHeadings[source.Heading] {
			followups = append(followups, prefix+source.Heading+"?")
			seenHeadings[source.Heading] = true
		}
	}
	if len(followups) > 0 {
		return followups
	}
	for _, candidate := range passages {
		if candidate.Path == best.Path && candidate.Heading != best.Heading {
			return []string{prefix + candidate.Heading + "?"}
		}
	}
	return nil
}
