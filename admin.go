package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func equalSecret(a, b string) bool {
	first, second := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(first[:], second[:]) == 1
}

const adminPageSize = 100

func (app *application) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if app.adminPassword == "" {
			http.NotFound(w, r)
			return
		}
		username, password, ok := r.BasicAuth()
		if !ok || !equalSecret(password, app.adminPassword) || !equalSecret(username, app.adminUser) {
			w.Header().Set("WWW-Authenticate", `Basic realm="Go Seek Help administration", charset="UTF-8"`)
			http.Error(w, "Authentication required", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (app *application) admin(w http.ResponseWriter, r *http.Request) {
	page := 1
	if value := r.URL.Query().Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 1 {
			http.Error(w, "Invalid page", http.StatusBadRequest)
			return
		}
	}
	files, err := os.ReadDir(app.history)
	if err != nil {
		http.Error(w, "Cannot read query storage", http.StatusInternalServerError)
		return
	}
	type topic struct {
		Question string
		Count    int
	}
	report := struct {
		Total, Answered, Missing, Conversation, Previous, Next int
		Topics                                                 []topic
		Recent                                                 []entry
	}{}
	topics := map[string]topic{}
	// History filenames begin with a UTC timestamp, and ReadDir sorts by name.
	// Walk newest first while counting all entries for the dashboard totals.
	for i := len(files) - 1; i >= 0; i-- {
		file := files[i]
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(app.history, file.Name()))
		var item entry
		if err == nil {
			err = json.Unmarshal(body, &item)
		}
		if err != nil {
			log.Printf("read query history %s: %v", file.Name(), err)
			http.Error(w, "Cannot read query storage", http.StatusInternalServerError)
			return
		}
		report.Total++
		if item.Answer.Missing {
			report.Missing++
			key := strings.ToLower(strings.Join(strings.Fields(item.Question), " "))
			t := topics[key]
			if t.Count == 0 {
				t.Question = item.Question
			}
			t.Count++
			topics[key] = t
		} else if item.Answer.NoSearch {
			report.Conversation++
		} else {
			report.Answered++
		}
		if (report.Total-1)/adminPageSize == page-1 {
			report.Recent = append(report.Recent, item)
		}
	}
	for _, t := range topics {
		report.Topics = append(report.Topics, t)
	}
	slices.SortFunc(report.Topics, func(a, b topic) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Question, b.Question)
	})
	if page > 1 {
		report.Previous = page - 1
	}
	if report.Total > 0 && (report.Total-1)/adminPageSize > page-1 {
		report.Next = page + 1
	}
	render(w, "admin.html", report)
}
