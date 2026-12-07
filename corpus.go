package main

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type passage struct {
	Path    string
	Heading string
	Text    string
	Line    int
}

type corpus struct {
	Passages  []passage
	Documents map[string]string
	Postings  map[string]map[int]int
}

var stopWords = strings.Fields("a about actually again an and are as at be been by can could details did do does for from give had happen happens has have hello hey hi how else i in into is it its just know like maybe me mean my of okay on or our please really should so some something than thank thanks that the their them then there these they this those to up want was we were what when where which who why will with would you your also more tell explain")
var wordPattern = regexp.MustCompile(`[\pL\pN]+`)
var inlineLink = regexp.MustCompile(`!?\[([^\]]+)\]\([^)]*\)`)

var buildTerms = strings.Fields("build building built construct constructing constructed make making made")
var listItem = regexp.MustCompile(`^([-+*]|[0-9]+[.)])\s+`)
var courtesy = regexp.MustCompile(`(?i)^\s*((hi|hey|hello)[!,.\s]*)?((thank you|thanks)( very much| so much| a lot)?[!,.\s]*)?$`)

var references = regexp.MustCompile(`(?i)\b(it|its|they|them|their|that|those|these|this|there|same|else)\b`)
var continuation = regexp.MustCompile(`(?i)^(and|also|but|what about|how about|tell me more|go on)\b`)

func contextualQuestion(question string) bool {
	return len(questionTerms(question)) == 0 || references.MatchString(question) || continuation.MatchString(question)
}

func activeTopic(turns []entry) (string, []entry) {
	start := 0
	for i := len(turns) - 1; i >= 0; i-- {
		if !turns[i].Answer.NoSearch && len(terms(turns[i].Question)) > 0 && !references.MatchString(turns[i].Question) {
			start = i
			break
		}
	}
	topic := turns[start:]
	var queries []string
	for i, turn := range topic {
		if !turn.Answer.NoSearch && (i == 0 || !turn.Answer.Missing) {
			queries = append(queries, turn.Question)
		}
	}
	return strings.Join(queries, " "), topic
}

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

func parseMarkdown(path, document string) ([]passage, error) {
	scanner := bufio.NewScanner(strings.NewReader(document))
	scanner.Buffer(make([]byte, 4096), len(document)+1)
	heading := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var passages []passage
	var lines []string
	line, start := 0, 0
	var fence byte
	pendingBlank := false
	fenceLength := 0
	flush := func() {
		if len(lines) == 0 {
			return
		}
		passages = append(passages, passage{Path: path, Heading: heading, Text: strings.Join(lines, "\n"), Line: start})
		lines = nil
		pendingBlank = false
	}
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if len(raw) >= 3 && (raw[0] == '`' || raw[0] == '~') {
			run := len(raw) - len(strings.TrimLeft(raw, string(raw[0])))
			if run >= 3 && fence == 0 {
				flush()
				fence, fenceLength = raw[0], run
				continue
			}
			if raw[0] == fence && run >= fenceLength && strings.TrimSpace(raw[run:]) == "" {
				flush()
				fence = 0
				continue
			}
		}
		if raw == "" {
			pendingBlank = len(lines) > 0
			continue
		}
		if pendingBlank {
			if fence != 0 || (listItem.MatchString(raw) && (listItem.MatchString(lines[len(lines)-1]) || strings.HasSuffix(lines[len(lines)-1], ":"))) {
				lines = append(lines, "")
			} else {
				flush()
			}
			pendingBlank = false
		}
		if fence == 0 {
			marks := len(raw) - len(strings.TrimLeft(raw, "#"))
			if marks >= 1 && marks <= 6 && len(raw) > marks && unicode.IsSpace(rune(raw[marks])) {
				flush()
				heading = strings.TrimSpace(strings.TrimRight(raw[marks:], "#"))
				continue
			}
			if len(lines) == 1 && len(raw) >= 2 && (strings.Trim(raw, "=") == "" || strings.Trim(raw, "-") == "") {
				heading = lines[0]
				lines = nil
				continue
			}
			raw = strings.TrimSpace(inlineLink.ReplaceAllString(raw, "$1"))
			raw = strings.NewReplacer("**", "", "__", "", "`", "").Replace(raw)
		} else {
			raw = scanner.Text()
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if len(lines) == 0 {
			start = line
		}
		lines = append(lines, raw)
		if len(lines) >= 16 {
			flush()
		}
	}
	flush()
	return passages, scanner.Err()
}

func buildCorpus(root string) (*corpus, [32]byte, error) {
	result := &corpus{Documents: map[string]string{}, Postings: map[string]map[int]int{}}
	hash := sha256.New()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxDocumentSize {
			log.Printf("skipping Markdown file larger than 2 MiB: %s", path)
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		fmt.Fprintf(hash, "%q:%d:", relative, len(body))
		hash.Write(body)
		result.Documents[relative] = string(body)
		passages, err := parseMarkdown(relative, string(body))
		if err != nil {
			return err
		}
		for _, p := range passages {
			id := len(result.Passages)
			result.Passages = append(result.Passages, p)
			for _, term := range terms(p.Text + " " + p.Heading + " " + p.Heading + " " + relative) {
				if result.Postings[term] == nil {
					result.Postings[term] = map[int]int{}
				}
				result.Postings[term][id]++
			}
		}
		return nil
	})
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	return result, digest, err
}

func publish(path string, data *corpus) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".corpus-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := json.NewEncoder(tmp).Encode(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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

type match struct {
	id      int
	score   float64
	matched int
}

func search(data *corpus, question, context string) response {
	if courtesy.MatchString(question) {
		reply := "Hi! What would you like to know about the docs?"
		if strings.Contains(strings.ToLower(question), "thank") {
			reply = "You’re welcome. Let me know if you have another question."
		}
		return response{Text: reply, NoSearch: true}
	}
	query := map[string]float64{}
	for _, word := range terms(context) {
		query[word] = 0.35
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
	if len(ranked) == 0 || ranked[0].matched*2 < len(primary) {
		return response{Text: "I couldn’t find enough information in the documentation to answer that. Try naming the feature or including an error message.", Explanation: "No passage matched enough of the question’s search terms.", Missing: true}
	}
	answer := response{}
	for _, hit := range ranked {
		if hit.matched*2 < len(primary) || len(answer.Sources) >= 3 {
			break
		}
		if hit.score < ranked[0].score*0.55 {
			continue
		}
		p := data.Passages[hit.id]
		sourceURL := "/source?" + url.Values{"path": {p.Path}}.Encode() + fmt.Sprintf("#L%d", p.Line)
		answer.Sources = append(answer.Sources, citation{
			Path: p.Path, Heading: p.Heading, Text: p.Text, Line: p.Line, URL: sourceURL,
		})
	}
	answer.Text = answer.Sources[0].Text
	answer.Explanation = fmt.Sprintf("Ranked documentation passages by matching terms and term rarity. The top passage matched %d of %d question terms.", ranked[0].matched, len(primary))
	if context != "" {
		answer.Explanation += " Earlier questions supplied additional search terms."
	}
	seenHeadings := map[string]bool{answer.Sources[0].Heading: true}
	for _, source := range answer.Sources[1:] {
		if !seenHeadings[source.Heading] {
			answer.Followups = append(answer.Followups, "What should I know about "+source.Heading+"?")
			seenHeadings[source.Heading] = true
		}
	}
	if len(answer.Followups) == 0 {
		for _, candidate := range data.Passages {
			if candidate.Path != answer.Sources[0].Path || candidate.Heading == answer.Sources[0].Heading {
				continue
			}
			answer.Followups = []string{"What should I know about " + candidate.Heading + "?"}
			break
		}
	}
	return answer
}
