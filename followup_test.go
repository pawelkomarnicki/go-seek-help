package main

import (
	"strings"
	"testing"
)

func TestMentionedAnswerUsesTheLatestTopic(t *testing.T) {
	raft := entry{
		Question: "What can I build with wood?",
		Answer: response{
			Text:    "You can build Coopers and Houses.",
			Sources: []citation{{Path: "game.md", Heading: "Buildings", Text: "Wood can build Coopers and Houses.", Line: 5}},
		},
	}
	courtesy := entry{Answer: response{NoSearch: true}}
	if result := mentionedAnswer("What are Coopers?", []entry{raft, courtesy}); result == nil || result.Question != raft.Question {
		t.Fatal("lost the mention after a courtesy")
	}
	if result := mentionedAnswer("How do I reset my password?", []entry{raft}); result != nil {
		t.Fatal("an unrelated question inherited the earlier answer")
	}
	stale := &corpus{Passages: []passage{{Path: "game.md", Heading: "Buildings", Text: "Wood can build Houses.", Line: 5}}}
	answer := response{}
	addEarlierSources(stale, &answer, raft)
	if len(answer.Sources) != 0 {
		t.Fatal("a passage changed on disk was reused")
	}
	long := strings.Repeat("Here is some background. ", 25) + "You can build Coopers and Houses."
	if excerpt := followupExcerpt(long, "What are Coopers?"); !strings.Contains(excerpt, "Coopers") {
		t.Fatal("the model excerpt dropped the referenced subject")
	}
}
