package main

import (
	"crypto/rand"
	"log"
	"net/http"
	"strings"
	"time"
)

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
	searchContext := strings.TrimSpace(r.PostForm.Get("context"))
	if question == "" || len(question) > 4000 || len(searchContext) > 4000 {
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
		ID:       now.Format("20060102T150405.000000000Z") + "-" + rand.Text(),
		Time:     now,
		Question: question,
		Context:  searchContext,
	}
	var modelTurns []entry
	prior := mentionedAnswer(question, turns)
	if len(turns) > 0 {
		last := turns[len(turns)-1]
		item.Previous, item.Context = last.ID, last.Question
		searchContext = ""
		if contextualQuestion(question) || prior != nil {
			searchContext, modelTurns = activeTopic(turns)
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
	excerpt := search(data, question, searchContext)
	item.Answer = app.answerWithModel(r.Context(), data, question, modelTurns, prior, excerpt)
	if err := app.record(item); err != nil {
		log.Printf("record query: %v", err)
		http.Error(w, "Query storage is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	}
	renderConversation(w, append(turns, item))
}
