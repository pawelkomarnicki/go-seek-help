package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentLibrary(t *testing.T) {
	root := t.TempDir()
	app := &application{docs: root, adminUser: "admin", adminPassword: "secret"}
	handler := app.routes()
	request := func(method, target string, data url.Values, authenticate bool, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(data.Encode()))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if authenticate {
			req.SetBasicAuth("admin", "secret")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, target, rec.Code, status, rec.Body.String())
		}
		return rec
	}

	const library = "/admin/docs"
	name := "guides/start & finish.md"
	target := library + "?" + url.Values{"path": {name}}.Encode()
	form := url.Values{"path": {name}, "content": {"# First steps\r\n\r\nUse the starter kit. <script>alert(1)</script>"}}
	request("GET", library, nil, false, "", http.StatusUnauthorized)
	request("POST", library, form, false, "", http.StatusUnauthorized)
	request("POST", library, form, true, "https://other.example", http.StatusForbidden)
	request("POST", library, url.Values{"path": {"../escaped.md"}}, true, "", http.StatusBadRequest)
	rec := request("POST", library, form, true, "", http.StatusSeeOther)
	if rec.Header().Get("Location") != target+"&saved=1" {
		t.Fatalf("unexpected redirect: %s", rec.Header().Get("Location"))
	}
	request("POST", library, form, true, "", http.StatusConflict)

	content, err := os.ReadFile(filepath.Join(root, name))
	if err != nil || strings.Contains(string(content), "\r") {
		t.Fatalf("unexpected file content: %q, error: %v", content, err)
	}
	page := request("GET", target, nil, true, "", http.StatusOK).Body.String()
	if strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("document markup was not escaped")
	}
	if !strings.Contains(page, "guides%2fstart%20%26%20finish.md") {
		t.Fatal("document URLs did not encode the path")
	}
	version := documentVersion(content)
	page = request("GET", target+"&edit=1", nil, true, "", http.StatusOK).Body.String()
	if !strings.Contains(page, version) || !strings.Contains(page, "Save document") {
		t.Fatal("edit page omitted the document version or save button")
	}

	form.Set("version", version)
	form.Set("content", "# New instructions\n\nUnlock the toolbox.")
	request("POST", library, form, true, "", http.StatusSeeOther)
	form.Set("content", "Unsaved draft text.")
	conflict := request("POST", library, form, true, "", http.StatusConflict)
	if !strings.Contains(conflict.Body.String(), "Unsaved draft text.") {
		t.Fatal("conflict response discarded the draft")
	}
	corpus, _, err := buildCorpus(root)
	if err != nil {
		t.Fatal(err)
	}
	if answer := search(corpus, "How do I unlock the toolbox?", ""); answer.Missing || !strings.Contains(answer.Text, "Unlock the toolbox.") {
		t.Fatalf("index did not pick up a saved document: %+v", answer)
	}
}

func TestDocumentLibraryRejectsSymlinkDirectories(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "external")); err != nil {
		t.Fatal(err)
	}
	app := &application{docs: root}
	page := documentPage{Path: "external/escape.md", New: true, Content: "# Must stay in docs"}
	if err := app.writeDocument(page); err == nil {
		t.Fatal("saved through a symlink outside the docs folder")
	}
	if _, err := os.Stat(filepath.Join(outside, "escape.md")); !os.IsNotExist(err) {
		t.Fatalf("unexpected file outside docs: %v", err)
	}
}

func TestActiveTopicResetsWhenConversationSwitchesSubject(t *testing.T) {
	turns := []entry{
		{Question: "How do I reset my password?"},
		{Question: "Can I do that in the app?"},
		{Question: "How do I change billing plans?"},
		{Question: "Thanks!", Answer: response{NoSearch: true}},
	}
	if contextualQuestion(turns[2].Question) || !contextualQuestion("What about that on mobile?") {
		t.Fatal("standalone question or follow-up classified incorrectly")
	}
	context, relevant := activeTopic(turns)
	if context != turns[2].Question || len(relevant) != 2 {
		t.Fatalf("follow-up used the wrong context: %q, %v", context, relevant)
	}
}
