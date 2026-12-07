package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// entry is the on-disk record of one question and answer. Previous links it to an earlier turn.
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

// conversation follows the stored links and returns recent turns in chronological order.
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
