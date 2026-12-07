package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGroundedCalculationPrompt(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "raft.md", "# Raft\n\nBuildings are 2x2 tiles. Monuments are 3×3 tiles. The required matching resources are 3 out of 4 for buildings and 5 out of 9 for monuments. Other spaces may contain plastic.")
	data, _, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, question := range []string{
		"How many extra plastic spaces can a monument have?",
		"What percentage of the tiles must match for buildings and monuments?",
		"How much area do two buildings and one monument cover together?",
	} {
		answer := search(data, question, "")
		if answer.Missing || len(answer.Sources) == 0 {
			t.Fatalf("no calculation evidence retrieved for %q", question)
		}
	}
	question := "How many extra plastic spaces can a monument have?"
	answer := search(data, question, "")
	original := modelClient
	t.Cleanup(func() { modelClient = original })
	modelClient = &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		prompt := payload.Messages[len(payload.Messages)-1].Content
		for _, want := range []string{"Arithmetic from passage [1]", "2 × 2 = 4", "3 × 3 = 9", "75.00%", "55.56%", "9 − 5 = 4", "19.44 percentage points"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("prompt omitted %q: %s", want, prompt)
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"done":true,"message":{"content":"Up to four spaces can be plastic. The monument covers nine spaces and requires five matching resources, so 9 − 5 = 4."}}`)),
		}, nil
	})}
	app := &application{modelURL: "http://ollama.test", model: "test-model"}
	if err := app.composeAnswer(t.Context(), question, nil, &answer); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer.Text, "9 − 5 = 4") || len(answer.Sources) == 0 {
		t.Fatalf("calculated answer or its source was lost: %+v", answer)
	}
}
