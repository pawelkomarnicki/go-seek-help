package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed ui/*
var assets embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{"lineNumber": func(index int) int { return index + 1 }}).ParseFS(assets, "ui/*.html"))

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: go-seek-help index|serve")
	}
	index := setting("CORPUS_PATH", "data/corpus.json")
	switch args[0] {
	case "index":
		interval, err := time.ParseDuration(setting("SCAN_INTERVAL", "15s"))
		if err != nil || interval <= 0 {
			return errors.New("SCAN_INTERVAL must be a positive Go duration")
		}
		if err := os.MkdirAll(filepath.Dir(index), 0750); err != nil {
			return err
		}
		root := setting("DOCS_DIR", "docs")
		var previous [32]byte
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
	case "serve":
		app := &application{
			index:         index,
			docs:          setting("DOCS_DIR", "docs"),
			history:       setting("HISTORY_DIR", "data/queries"),
			adminUser:     setting("ADMIN_USER", "admin"),
			adminPassword: os.Getenv("ADMIN_PASSWORD"),
			modelURL:      strings.TrimRight(os.Getenv("OLLAMA_URL"), "/"),
			model:         setting("OLLAMA_MODEL", "qwen2.5:1.5b"),
		}
		if err := os.MkdirAll(app.history, 0700); err != nil {
			return err
		}
		server := &http.Server{
			Addr: setting("LISTEN_ADDR", ":8080"), Handler: app.routes(),
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
			WriteTimeout: 100 * time.Second, IdleTimeout: 60 * time.Second,
		}
		go func() {
			<-ctx.Done()
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdown); err != nil {
				log.Printf("shutdown: %v", err)
			}
		}()
		log.Printf("listening on %s", server.Addr)
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	default:
		return errors.New("usage: go-seek-help index|serve")
	}
}

type application struct {
	index, history, adminUser, adminPassword string
	modelURL, model, docs                    string
	docsMu                                   sync.Mutex
	mu                                       sync.Mutex
	snapshot                                 *corpus
	info                                     os.FileInfo
}

func (app *application) load() (*corpus, error) {
	app.mu.Lock()
	defer app.mu.Unlock()
	file, err := os.Open(app.index)
	if err != nil {
		return app.snapshot, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return app.snapshot, err
	}
	if app.info != nil && os.SameFile(info, app.info) && info.ModTime().Equal(app.info.ModTime()) && info.Size() == app.info.Size() {
		return app.snapshot, nil
	}
	var next corpus
	if err := json.NewDecoder(file).Decode(&next); err != nil {
		return app.snapshot, err
	}
	app.info, app.snapshot = info, &next
	return app.snapshot, nil
}

type entry struct {
	ID, Previous string
	Time         time.Time
	Question     string
	Context      string
	Answer       response
}

func (app *application) record(item entry) error {
	tmp, err := os.CreateTemp(app.history, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := json.NewEncoder(tmp).Encode(item); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(app.history, item.ID+".json"))
}

const conversationLimit = 6

var turnID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[A-Z2-7]{26}$`)

func (app *application) conversation(id string) []entry {
	var turns []entry
	for len(turns) < conversationLimit && turnID.MatchString(id) {
		body, err := os.ReadFile(filepath.Join(app.history, id+".json"))
		if err != nil {
			break
		}
		var item entry
		if err := json.Unmarshal(body, &item); err != nil || item.ID != id {
			break
		}
		turns = append(turns, item)
		id = item.Previous
	}
	slices.Reverse(turns)
	return turns
}

func render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

func renderConversation(w http.ResponseWriter, turns []entry) {
	render(w, "search.html", struct {
		Turns   []entry
		Current entry
	}{turns, turns[len(turns)-1]})
}

func (app *application) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, "search.html", nil)
	})
	mux.HandleFunc("POST /ask", app.ask)
	mux.HandleFunc("GET /conversation", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		turns := app.conversation(r.Header.Get("X-Conversation-Turn"))
		if len(turns) == 0 {
			http.NotFound(w, r)
			return
		}
		renderConversation(w, turns)
	})
	mux.HandleFunc("GET /source", app.source)
	mux.HandleFunc("GET /admin", app.adminOnly(app.admin))
	mux.HandleFunc("GET /admin/docs", app.adminOnly(app.viewDocuments))
	mux.HandleFunc("POST /admin/docs", app.adminOnly(app.saveDocument))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		data, _ := app.load()
		if data == nil {
			http.Error(w, "Corpus unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ready")
	})
	for path, contentType := range map[string]string{
		"/style.css": "text/css; charset=utf-8",
		"/chat.css":  "text/css; charset=utf-8",
		"/chat.js":   "text/javascript; charset=utf-8",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			body, err := assets.ReadFile("ui" + path)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(body)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		mux.ServeHTTP(w, r)
	})
}

func (app *application) ask(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Cross-site submission", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	question := strings.TrimSpace(r.PostForm.Get("question"))
	context := strings.TrimSpace(r.PostForm.Get("context"))
	if question == "" || len(question) > 4000 || len(context) > 4000 {
		http.Error(w, "Enter a question of up to 4,000 bytes.", http.StatusBadRequest)
		return
	}
	data, err := app.load()
	if data == nil {
		log.Printf("load corpus: %v", err)
		http.Error(w, "Documentation is being indexed. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	turns := app.conversation(r.PostForm.Get("previous"))
	now := time.Now().UTC()
	item := entry{
		ID:   now.Format("20060102T150405.000000000Z") + "-" + rand.Text(),
		Time: now, Question: question, Context: context,
	}
	var modelTurns []entry
	prior := mentionedAnswer(question, turns)
	if len(turns) > 0 {
		last := turns[len(turns)-1]
		item.Previous, item.Context = last.ID, last.Question
		context = ""
		if contextualQuestion(question) || prior != nil {
			context, modelTurns = activeTopic(turns)
		}
		if prior != nil {
			item.Context = prior.Question
			// Keep the referenced answer in the model window even after courtesies.
			for i := len(modelTurns) - 1; i >= 0; i-- {
				if modelTurns[i].ID == prior.ID {
					modelTurns = modelTurns[:i+1]
					break
				}
			}
		}
	}
	item.Answer = search(data, question, context)
	if app.modelURL != "" {
		modelAnswer := item.Answer
		if prior != nil {
			addEarlierSources(data, &modelAnswer, *prior)
			modelAnswer.Explanation += " The question refers to a subject mentioned in the previous answer."
		}
		if !item.Answer.NoSearch && len(modelAnswer.Sources) > 0 {
			if err := app.composeAnswer(r.Context(), question, modelTurns, &modelAnswer); err != nil {
				log.Printf("Ollama answer unavailable: %v", err)
				if !item.Answer.Missing {
					item.Answer.Explanation += " The language model was unavailable, so this answer shows the best-matching passage."
				}
			} else {
				item.Answer = modelAnswer
			}
		}
	}
	if err := app.record(item); err != nil {
		log.Printf("record query: %v", err)
		http.Error(w, "Query storage is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	}
	renderConversation(w, append(turns, item))
}

func (app *application) source(w http.ResponseWriter, r *http.Request) {
	data, _ := app.load()
	if data == nil {
		http.Error(w, "Corpus unavailable", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	doc, found := data.Documents[path]
	if !found {
		http.NotFound(w, r)
		return
	}
	render(w, "source.html", struct {
		Path  string
		Lines []string
	}{path, strings.Split(doc, "\n")})
}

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
