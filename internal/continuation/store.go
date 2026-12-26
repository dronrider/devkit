package continuation

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
)

type run struct {
	Launch           string            `json:"launch,omitempty"`
	QuestionBoundary *questionBoundary `json:"question_boundary,omitempty"`
	Retired          bool              `json:"retired,omitempty"`
	WaitID           string            `json:"wait_id,omitempty"`
	Turn             *Turn             `json:"turn,omitempty"`
	Binding
	Owner    Source          `json:"owner"`
	Active   bool            `json:"active"`
	Stage    string          `json:"stage,omitempty"`
	Progress string          `json:"progress,omitempty"`
	Idle     int             `json:"idle,omitempty"`
	Delivery *Delivery       `json:"delivery,omitempty"`
	Dispatch *Assignment     `json:"dispatch,omitempty"`
	Hold     *Response       `json:"hold,omitempty"`
	Seen     map[string]bool `json:"seen,omitempty"`
}

func location(root, id string) (string, error) {
	if _, err := plans.TaskPath(id); err != nil {
		return "", err
	}
	link, err := tasklink.Lookup(root, id)
	if err != nil {
		return "", err
	}
	if link != nil && link.Recovered {
		return filepath.Join(link.Dir(), "owner.json"), nil
	}
	return localLocation(root, id)
}

func localLocation(root, id string) (string, error) {
	dir, err := drafttx.ServiceDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "continuation", id+".json"), nil
}

func read(path string) (run, error) {
	var r run
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.RunID == "" || r.ProjectID == "" || !r.Owner.valid() ||
		(r.Dispatch == nil) != (r.Delivery == nil) ||
		r.Delivery != nil && r.Dispatch.ID != r.Delivery.AssignmentID {
		return r, fmt.Errorf("привязка продолжения повреждена")
	}
	return r, nil
}

func write(path string, r run) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, data)
}

func token() string {
	return rand.Text()
}

func receipt(kind, id string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

func (r *run) remember(kind, id string) bool {
	key := receipt(kind, id)
	if r.Seen[key] {
		return false
	}
	if r.Seen == nil {
		r.Seen = make(map[string]bool)
	}
	r.Seen[key] = true
	return true
}
