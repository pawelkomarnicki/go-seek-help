package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// passage holds the searchable text and the location of its first line in the original document.
type passage struct {
	Path    string
	Heading string
	Text    string
	Line    int
}

// corpus is the JSON snapshot shared by the indexer and HTTP server.
// Postings map each normalized term to its frequency in each matching passage.
type corpus struct {
	Passages  []passage
	Documents map[string]string
	Postings  map[string]map[int]int
}

func runIndexer(ctx context.Context, index string) error {
	interval, err := time.ParseDuration(setting("SCAN_INTERVAL", "15s"))
	if err != nil || interval <= 0 {
		return errors.New("SCAN_INTERVAL must be a positive Go duration")
	}
	if err := os.MkdirAll(filepath.Dir(index), 0750); err != nil {
		return err
	}
	root := setting("DOCS_DIR", "docs")
	var previous corpusDigest
	published := false
	scan := func() {
		data, digest, err := buildCorpus(root)
		if err == nil && published && digest == previous {
			if _, err := os.Stat(index); err == nil {
				return
			}
		}
		if err == nil {
			err = publish(index, data)
		}
		if err != nil {
			log.Printf("index scan failed: %v", err)
			return
		}
		previous, published = digest, true
		log.Printf("indexed %d documents and %d passages", len(data.Documents), len(data.Passages))
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	scan()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			scan()
		}
	}
}

type corpusDigest [sha256.Size]byte

// buildCorpus indexes Markdown in filesystem walk order and hashes the relative paths and contents.
func buildCorpus(root string) (*corpus, corpusDigest, error) {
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
			// Count heading terms twice to give them extra weight in search.
			for _, term := range terms(p.Text + " " + p.Heading + " " + p.Heading + " " + relative) {
				if result.Postings[term] == nil {
					result.Postings[term] = map[int]int{}
				}
				result.Postings[term][id]++
			}
		}
		return nil
	})
	var digest corpusDigest
	copy(digest[:], hash.Sum(nil))
	return result, digest, err
}

// publish renames a completed snapshot into place so readers see a whole index.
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

// load keeps the last readable snapshot when the index is temporarily unavailable.
func (app *application) load() (*corpus, error) {
	app.snapshotMu.Lock()
	defer app.snapshotMu.Unlock()
	file, err := os.Open(app.index)
	if err != nil {
		return app.snapshot, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return app.snapshot, err
	}
	// The indexer replaces the file, so a new inode also invalidates the cache.
	if previous := app.indexInfo; previous != nil && os.SameFile(info, previous) &&
		info.ModTime().Equal(previous.ModTime()) && info.Size() == previous.Size() {
		return app.snapshot, nil
	}
	var next corpus
	if err := json.NewDecoder(file).Decode(&next); err != nil {
		return app.snapshot, err
	}
	app.indexInfo, app.snapshot = info, &next
	return app.snapshot, nil
}
