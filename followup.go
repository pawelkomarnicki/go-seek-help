package main

import (
	"slices"
	"strings"
)

var followupVerbs = strings.Fields("affect apply build call change compare define describe find get happen help mean put take work")

// An explicitly named subject can refer to an answer even without a pronoun.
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

func addEarlierSources(data *corpus, answer *response, prior entry) {
	for _, source := range prior.Answer.Sources {
		if len(answer.Sources) >= 3 {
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

// Include the part of a long earlier answer that actually mentions the subject.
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
