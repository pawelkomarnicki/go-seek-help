package main

import (
	"bufio"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const maxPassageLines = 16

var inlineLink = regexp.MustCompile(`!?\[([^\]]+)\]\([^)]*\)`)
var inlineFormatting = strings.NewReplacer("**", "", "__", "", "`", "")
var listItem = regexp.MustCompile(`^([-+*]|[0-9]+[.)])\s+`)

// parseMarkdown groups excerpts by heading, paragraph, list, or fenced block.
// Each excerpt retains the original line number for citations.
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
			previous := lines[len(lines)-1]
			continuesList := listItem.MatchString(raw) &&
				(listItem.MatchString(previous) || strings.HasSuffix(previous, ":"))
			if fence != 0 || continuesList {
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
			raw = inlineFormatting.Replace(raw)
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
		if len(lines) >= maxPassageLines {
			flush()
		}
	}
	flush()
	return passages, scanner.Err()
}
