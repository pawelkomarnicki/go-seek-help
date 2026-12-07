package main

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxDocumentSize = 2 << 20

var documentOrigin = http.NewCrossOriginProtection()
var errDocumentTooLarge = errors.New("Markdown exceeds the 2 MiB limit")

type documentPage struct {
	Files   []string
	Path    string
	Content string
	Version string
	New     bool
	Editing bool
	Saved   bool
	Problem string
}

func validDocumentPath(name string) bool {
	return name != "." && len(name) <= 512 && fs.ValidPath(name) &&
		strings.EqualFold(path.Ext(name), ".md") &&
		!strings.Contains(name, "\\") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func documentVersion(content []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(content))
}

// readDocument ignores symlinks and other entries the indexer would skip.
func readDocument(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxDocumentSize+1))
	if len(content) > maxDocumentSize {
		return nil, errDocumentTooLarge
	}
	return content, err
}

func listDocuments(root *os.Root) ([]string, error) {
	var files []string
	err := fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && validDocumentPath(name) {
			files = append(files, name)
		}
		return nil
	})
	return files, err
}

func (app *application) viewDocuments(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	name := query.Get("path")
	if name != "" && !validDocumentPath(name) {
		http.NotFound(w, r)
		return
	}

	root, err := os.OpenRoot(app.docs)
	if err != nil {
		documentStorageError(w, err)
		return
	}
	defer root.Close()
	files, err := listDocuments(root)
	if err != nil {
		documentStorageError(w, err)
		return
	}

	page := documentPage{Files: files, Path: name, New: query.Get("new") == "1" && name == ""}
	if name != "" {
		parent, err := documentDirectory(root, path.Dir(name), false)
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			documentStorageError(w, err)
			return
		}
		defer parent.Close()
		content, err := readDocument(parent, path.Base(name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			http.NotFound(w, r)
			return
		case errors.Is(err, errDocumentTooLarge):
			page.Problem = err.Error()
		case err != nil:
			documentStorageError(w, err)
			return
		default:
			page.Content, page.Version = string(content), documentVersion(content)
			page.Editing = query.Get("edit") == "1"
			page.Saved = query.Get("saved") == "1"
		}
	}
	render(w, "documents.html", page)
}

func (app *application) saveDocument(w http.ResponseWriter, r *http.Request) {
	if err := documentOrigin.Check(r); err != nil {
		http.Error(w, "Cross-origin changes are forbidden.", http.StatusForbidden)
		return
	}
	// Allow for URL encoding and browser CRLF expansion before checking the decoded size.
	r.Body = http.MaxBytesReader(w, r.Body, 6*maxDocumentSize+(16<<10))
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form or document too large.", http.StatusBadRequest)
		return
	}
	page := documentPage{
		Path:    r.PostForm.Get("path"),
		Content: strings.ReplaceAll(r.PostForm.Get("content"), "\r\n", "\n"),
		Version: r.PostForm.Get("version"),
	}
	page.New, page.Editing = page.Version == "", page.Version != ""
	if page.New {
		page.Path = strings.TrimSpace(page.Path)
	}
	fail := func(status int, problem string) {
		page.Problem = problem
		if root, err := os.OpenRoot(app.docs); err == nil {
			page.Files, _ = listDocuments(root)
			root.Close()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		render(w, "documents.html", page)
	}
	if !validDocumentPath(page.Path) {
		fail(http.StatusBadRequest, "Enter a relative Markdown path such as guides/getting-started.md.")
		return
	}
	if !utf8.ValidString(page.Content) || len(page.Content) > maxDocumentSize {
		fail(http.StatusBadRequest, "Use UTF-8 Markdown up to 2 MiB.")
		return
	}

	err := app.writeDocument(page)
	switch {
	case errors.Is(err, fs.ErrExist):
		message := "That file already exists. Choose a different path."
		if page.Editing {
			message = "The file changed since you opened it. Copy your draft before opening the current version."
		}
		fail(http.StatusConflict, message)
	case errors.Is(err, fs.ErrNotExist) && page.Editing:
		fail(http.StatusConflict, "This file is no longer available. Copy your draft before opening the document library.")
	case err != nil:
		log.Printf("save documentation: %v", err)
		fail(http.StatusInternalServerError, "Couldn’t save the file. Check that the docs folder is writable.")
	default:
		params := url.Values{"path": {page.Path}, "saved": {"1"}}
		http.Redirect(w, r, "/admin/docs?"+params.Encode(), http.StatusSeeOther)
	}
}

// writeDocument checks the version and publishes the edit while holding the same lock.
func (app *application) writeDocument(page documentPage) error {
	app.docsMu.Lock()
	defer app.docsMu.Unlock()
	root, err := os.OpenRoot(app.docs)
	if err != nil {
		return err
	}
	defer root.Close()

	parent, err := documentDirectory(root, path.Dir(page.Path), page.New)
	if err != nil {
		return err
	}
	defer parent.Close()

	name := path.Base(page.Path)
	if page.Editing {
		current, err := readDocument(parent, name)
		if err != nil {
			return err
		}
		if documentVersion(current) != page.Version {
			return fs.ErrExist
		}
	}
	// The indexer only sees the completed .md file.
	tempName := ".draft-" + rand.Text()
	file, err := parent.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer parent.Remove(tempName)
	if _, err := file.WriteString(page.Content); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if page.New {
		// Publish only if the destination does not already exist.
		return parent.Link(tempName, name)
	}
	return parent.Rename(tempName, name)
}

// documentDirectory checks each path component so the editor skips symlinked
// directories just as the indexer's walk does.
func documentDirectory(root *os.Root, dir string, create bool) (*os.Root, error) {
	if dir == "." {
		return root.OpenRoot(dir)
	}
	for current := ""; ; {
		part, rest, more := strings.Cut(dir, "/")
		current = path.Join(current, part)
		info, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := root.Mkdir(current, 0755); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		} else if !info.IsDir() {
			return nil, fs.ErrNotExist
		}
		if !more {
			return root.OpenRoot(current)
		}
		dir = rest
	}
}

func documentStorageError(w http.ResponseWriter, err error) {
	log.Printf("read documentation: %v", err)
	http.Error(w, "The docs folder is unavailable.", http.StatusServiceUnavailable)
}
