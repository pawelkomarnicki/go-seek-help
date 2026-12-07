package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func writeDoc(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCorpusSearch(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "account/login.MD", "# Account\n\n## Password reset\n\nUse the [reset link](/reset) to reset your password.\n\n## Recovery codes\n\nStore recovery codes in a safe place.\n")
	writeDoc(t, root, "ignore.txt", "Teleport the server.")
	data, digest, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Documents) != 1 || len(data.Passages) != 2 {
		t.Fatalf("unexpected corpus: %+v", data)
	}
	answer := search(data, "How do I reset my password?", "")
	if answer.Missing || answer.Text != "Use the reset link to reset your password." {
		t.Fatalf("unexpected answer: %+v", answer)
	}
	if source := answer.Sources[0]; source.Path != "account/login.MD" || source.Line != 5 || !strings.HasSuffix(source.URL, "#L5") {
		t.Fatalf("unexpected citation: %+v", source)
	}
	if len(answer.Followups) == 0 {
		t.Fatal("expected a suggested follow-up")
	}
	next := search(data, answer.Followups[0], "How do I reset my password?")
	if next.Missing || !strings.Contains(next.Text, "Store recovery codes") {
		t.Fatalf("unexpected follow-up answer: %+v", next)
	}
	if answer := search(data, "How do I teleport the server?", "reset password"); !answer.Missing {
		t.Fatalf("expected a missing answer: %+v", answer)
	}
	writeDoc(t, root, "account/login.MD", "New login instructions.")
	_, updated, err := buildCorpus(root)
	if err != nil || digest == updated {
		t.Fatalf("document update did not change digest: %v", err)
	}
}

func TestIndexerPublishesChanges(t *testing.T) {
	root := t.TempDir()
	index := filepath.Join(t.TempDir(), "corpus.json")
	t.Setenv("DOCS_DIR", root)
	t.Setenv("CORPUS_PATH", index)
	t.Setenv("SCAN_INTERVAL", "15ms")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"index"}) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	app := &application{index: index}
	waitFor := func(expected string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			data, err := app.load()
			if err == nil && data.Documents["nested/help.md"] == expected {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("corpus did not publish %q", expected)
	}
	waitFor("")
	writeDoc(t, root, "nested/help.md", "First version")
	waitFor("First version")
	writeDoc(t, root, "nested/help.md", "Updated version")
	waitFor("Updated version")
	if err := os.Remove(filepath.Join(root, "nested/help.md")); err != nil {
		t.Fatal(err)
	}
	waitFor("")
}

func TestWebAndAdmin(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "guide.md", "# Password reset\n\nReset your password on the account page.\n<script>alert(1)</script>")
	data, _, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	app := &application{index: filepath.Join(t.TempDir(), "corpus.json"), history: t.TempDir(), adminUser: "admin", adminPassword: "test-password"}
	handler := app.routes()
	request := func(method, path string, form url.Values, auth bool, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if auth {
			req.SetBasicAuth("admin", "test-password")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, rec.Code, status, rec.Body.String())
		}
		return rec.Body.String()
	}
	request("GET", "/", nil, false, 200)
	request("GET", "/readyz", nil, false, 503)
	if err := publish(app.index, data); err != nil {
		t.Fatal(err)
	}
	request("GET", "/readyz", nil, false, 200)
	question := "How do I reset my password?"
	body := request("POST", "/ask", url.Values{"question": {question}}, false, 200)
	for _, want := range []string{"Reset your password", "How this answer was found", "#L3"} {
		if !strings.Contains(body, want) {
			t.Errorf("answer page is missing %q", want)
		}
	}
	source := request("GET", "/source?path=guide.md", nil, false, 200)
	if !strings.Contains(source, `id="L3">Reset your password`) || strings.Contains(source, "<script>") {
		t.Errorf("source line or escaping is incorrect: %s", source)
	}
	request("GET", "/source?path=../README.md", nil, false, 404)
	for range 2 {
		request("POST", "/ask", url.Values{"question": {"Can I teleport?"}, "context": {question}}, false, 200)
	}
	request("POST", "/ask", nil, false, 400)
	request("GET", "/admin", nil, false, 401)
	report := request("GET", "/admin", nil, true, 200)
	for _, want := range []string{"<dd>3</dd>", "<dd>1</dd>", "<dd>2</dd>", "Can I teleport?", fmt.Sprintf("Follow-up to %s", question), "Ranked documentation passages"} {
		if !strings.Contains(report, want) {
			t.Errorf("admin report is missing %q", want)
		}
	}
}

func TestConversationalSearch(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "raft.md", "# Raft supplies\n\nYou can salvage these materials:\n\n- seaweed\n- wood\n\nWood can be used to build:\n\n- Houses\n- Coopers\n\nSeaweed can be used to build:\n\n- Gardens")
	data, _, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	answer := search(data, "Hey, could you please tell me what I can make with wood?", "")
	if answer.Missing || !strings.Contains(answer.Text, "- Houses\n- Coopers") {
		t.Fatalf("answer did not include complete list: %+v", answer)
	}
	answer = search(data, "What can I make with that?", "Where can I get seaweed?")
	if answer.Missing || !strings.Contains(answer.Text, "- Gardens") {
		t.Fatalf("follow-up did not use context: %+v", answer)
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestChatUsesOllamaAndKeepsConversation(t *testing.T) {
	root := t.TempDir()
	writeDoc(t, root, "raft.md", "# Raft supplies\n\nWood can be used to build houses.")
	data, _, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	app := &application{
		index: filepath.Join(t.TempDir(), "corpus.json"), history: t.TempDir(),
		modelURL: "http://ollama.test", model: "test-model",
	}
	if err := publish(app.index, data); err != nil {
		t.Fatal(err)
	}
	original := modelClient
	t.Cleanup(func() { modelClient = original })
	var calls int
	modelClient = &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		var payload struct {
			Model    string
			Messages []struct{ Role, Content string }
			Stream   bool
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if req.URL.Path != "/api/chat" || payload.Model != "test-model" || payload.Stream {
			t.Fatalf("unexpected model request: %+v", payload)
		}
		latest := payload.Messages[len(payload.Messages)-1].Content
		if !strings.Contains(latest, "Wood can be used to build houses.") {
			t.Fatalf("prompt is missing documentation: %s", latest)
		}
		if calls == 2 && !strings.Contains(payload.Messages[1].Content, "What can I build with wood?") {
			t.Fatalf("prompt is missing the previous question: %+v", payload.Messages)
		}
		if calls == 3 && (len(payload.Messages) <= 2 || !strings.Contains(payload.Messages[len(payload.Messages)-2].Content, "dwellings")) {
			t.Fatalf("named follow-up omitted the answer that introduced dwellings: %+v", payload.Messages)
		}
		if calls == 4 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"done":true,"message":{"content":"You can turn wood into houses. These are dwellings."}}`)),
		}, nil
	})}
	handler := app.routes()
	post := func(question, previous string) (string, string) {
		t.Helper()
		form := url.Values{"question": {question}, "previous": {previous}}
		req := httptest.NewRequest(http.MethodPost, "/ask", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body := rec.Body.String()
		match := regexp.MustCompile(`name="previous" value="([^"]+)"`).FindStringSubmatch(body)
		if rec.Code != http.StatusOK || len(match) != 2 || !turnID.MatchString(match[1]) {
			t.Fatalf("bad chat response: %d %s", rec.Code, body)
		}
		return body, match[1]
	}
	first, id := post("What can I build with wood?", "")
	if !strings.Contains(first, "You can turn wood into houses.") || !strings.Contains(first, "#L3") {
		t.Fatalf("model answer or source missing: %s", first)
	}
	second, id := post("What can I make with it?", id)
	if calls != 2 || !strings.Contains(second, "What can I build with wood?") {
		t.Fatalf("conversation lost prior turn: %s", second)
	}
	restore := httptest.NewRequest(http.MethodGet, "/conversation", nil)
	restore.Header.Set("X-Conversation-Turn", id)
	restored := httptest.NewRecorder()
	handler.ServeHTTP(restored, restore)
	if restored.Code != http.StatusOK || restored.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(restored.Body.String(), "What can I build with wood?") ||
		!strings.Contains(restored.Body.String(), "What can I make with it?") {
		t.Fatalf("conversation was not restored: %d %s", restored.Code, restored.Body.String())
	}
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/conversation", nil))
	if anonymous.Code != http.StatusNotFound {
		t.Fatalf("conversation without a turn ID returned %d", anonymous.Code)
	}
	named, id := post("What are dwellings?", id)
	if calls != 3 || !strings.Contains(named, "The question refers to a subject mentioned in the previous answer.") {
		t.Fatalf("named follow-up did not use the earlier answer: %s", named)
	}
	fallback, _ := post("Can I build houses?", id)
	if calls != 4 || !strings.Contains(fallback, "The language model was unavailable") {
		t.Fatalf("model failure did not fall back: %s", fallback)
	}
	_, _ = post("Can I teleport?", id)
	if calls != 4 {
		t.Fatal("model was called without relevant sources")
	}
}
