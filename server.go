package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed ui/*
var assets embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"lineNumber": func(index int) int { return index + 1 },
}).ParseFS(assets, "ui/*.html"))

type application struct {
	index         string
	docs          string
	history       string
	adminUser     string
	adminPassword string
	modelURL      string
	model         string

	docsMu     sync.Mutex // Serializes edits made through this process.
	snapshotMu sync.Mutex
	snapshot   *corpus
	indexInfo  os.FileInfo
}

func runServer(ctx context.Context, index string) error {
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
		Addr:              setting("LISTEN_ADDR", ":8080"),
		Handler:           app.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      100 * time.Second,
		IdleTimeout:       60 * time.Second,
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
