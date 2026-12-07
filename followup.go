package main

import (
	"regexp"
	"slices"
	"strings"
)

var references = regexp.MustCompile(`(?i)\b(it|its|they|them|their|that|those|these|this|there|same|else)\b`)
var continuation = regexp.MustCompile(`(?i)^(and|also|but|what about|how about|tell me more|go on)\b`)

func contextualQuestion(question string) bool {
	return len(questionTerms(question)) == 0 || references.MatchString(question) || continuation.MatchString(question)
}

// activeTopic starts with the latest standalone question and keeps the turns after it.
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

var followupVerbs = strings.Fields("affect apply build call change compare define describe find get happen help mean put take work")

// mentionedAnswer checks whether the question names a subject in the latest substantive answer.
func mentionedAnswer(question string, turns []entry) *entry {
	subject := slices.DeleteFunc(questionTerms(question), func(word string) bool {
		return len(word) < 3 || quantity.MatchString(word) || slices.Contains(followupVerbs, word)
	})
	if len(subject) == 0 {
		return nil
	}
	for i := len(turns) - 1; i >= 0; i-- {
		answer := &turns[i]
		if answer.Answer.NoSearch {
			continue
		}
		if len(answer.Answer.Sources) == 0 {
			return nil
		}
		words := terms(answer.Answer.Text)
		for _, word := range subject {
			if !slices.Contains(words, word) {
				return nil
			}
		}
		return answer
	}
	return nil
}

// addEarlierSources fills remaining citation slots with excerpts still present in the index.
func addEarlierSources(data *corpus, answer *response, prior entry) {
	for _, source := range prior.Answer.Sources {
		if len(answer.Sources) >= maxSources {
			break
		}
		if slices.ContainsFunc(answer.Sources, func(existing citation) bool {
			return existing.Path == source.Path && existing.Line == source.Line
		}) {
			continue
		}
		if slices.ContainsFunc(data.Passages, func(current passage) bool {
			return current.Path == source.Path && current.Line == source.Line &&
				current.Heading == source.Heading && current.Text == source.Text
		}) {
			answer.Sources = append(answer.Sources, source)
		}
	}
}

// followupExcerpt favors the part of a long answer that mentions the subject.
func followupExcerpt(text, question string) string {
	const limit = 400
	if len(text) <= limit {
		return text
	}
	subject := questionTerms(question)
	for _, span := range wordPattern.FindAllStringIndex(text, -1) {
		if span[0] < limit/2 {
			continue
		}
		word := terms(text[span[0]:span[1]])
		if len(word) == 0 || !slices.Contains(subject, word[0]) || slices.Contains(followupVerbs, word[0]) {
			continue
		}
		start := span[0] - limit/3
		if space := strings.IndexAny(text[start:span[0]], " \t\n"); space >= 0 {
			start += space + 1
		} else {
			start = span[0]
		}
		return "…" + clipText(text[start:], limit)
	}
	return clipText(text, limit)
}
