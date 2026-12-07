package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var dimensions = regexp.MustCompile(`(?i)\b([1-9][0-9]{0,5})\s*[x×]\s*([1-9][0-9]{0,5})\b`)
var partsOfWhole = regexp.MustCompile(`(?i)\b([0-9]{1,6})\s+out of\s+([1-9][0-9]{0,5})\b`)
var quantity = regexp.MustCompile(`^[0-9]+$`)
var calculationQuestion = regexp.MustCompile(`(?i)\b(how many|how much|what percent[a-z]*|percent[a-z]*|proportion|fraction|calculate|count|total|area|add up|difference)\b`)
var calculationWords = strings.Fields(`amount area calculate compare count cover difference different enough
extra few fill fit fraction many match maximum minimum much need number numerically one percent percentage
permit proportion remain remaining require required share space spot total two three four five six seven
eight nine ten zero occupy must take together`)

// questionTerms keeps the subject of a calculation searchable by dropping
// quantities and arithmetic vocabulary that may be absent from the docs.
func questionTerms(question string) []string {
	words := terms(question)
	if !calculationQuestion.MatchString(question) {
		return words
	}
	return slices.DeleteFunc(words, func(word string) bool {
		return slices.Contains(calculationWords, word) || quantity.MatchString(word)
	})
}

// passageCalculations prepares arithmetic facts from dimensions and fractions in an excerpt.
func passageCalculations(text string) string {
	var lines []string
	for _, match := range dimensions.FindAllStringSubmatch(text, 4) {
		width, _ := strconv.ParseInt(match[1], 10, 64)
		height, _ := strconv.ParseInt(match[2], 10, 64)
		lines = append(lines, fmt.Sprintf("%d × %d = %d positions in that rectangle.", width, height, width*height))
	}
	type fraction struct{ part, whole int64 }
	var fractions []fraction
	for _, match := range partsOfWhole.FindAllStringSubmatch(text, 4) {
		part, _ := strconv.ParseInt(match[1], 10, 64)
		whole, _ := strconv.ParseInt(match[2], 10, 64)
		value := fraction{part, whole}
		if part > whole || slices.Contains(fractions, value) {
			continue
		}
		fractions = append(fractions, value)
		lines = append(lines, fmt.Sprintf(
			"%d out of %d is %.2f%% (rounded to two decimal places). %d − %d = %d positions outside that fraction.",
			part, whole, 100*float64(part)/float64(whole), whole, part, whole-part,
		))
	}
	if len(fractions) == 2 {
		a, b := fractions[0], fractions[1]
		points := 100 * (float64(a.part*b.whole-b.part*a.whole) / float64(a.whole*b.whole))
		if points < 0 {
			points = -points
		}
		lines = append(lines, fmt.Sprintf(
			"The difference between %d/%d and %d/%d is %.2f percentage points.",
			a.part, a.whole, b.part, b.whole, points,
		))
	}
	return strings.Join(lines, "\n")
}
