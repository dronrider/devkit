package plans

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/taskform"
)

const snapshotVersion = 1

var taskID = regexp.MustCompile(taskform.TaskIDPattern)

type Revision struct {
	Source   string    `json:"source"`
	Digest   string    `json:"digest"`
	TOML     string    `json:"toml"`
	Template Template  `json:"template"`
	At       time.Time `json:"at"`
	Reason   string    `json:"reason,omitempty"`
}

type StartFile struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type StartCapture struct {
	Board StartFile  `json:"board"`
	Card  *StartFile `json:"card,omitempty"`
}

type Snapshot struct {
	Version   int           `json:"version"`
	Task      string        `json:"task"`
	TaskType  string        `json:"task_type"`
	Accept    string        `json:"accept"`
	Revisions []Revision    `json:"revisions"`
	Start     *StartCapture `json:"start,omitempty"`
}

// Current возвращает последнюю сохранённую редакцию.
func (s Snapshot) Current() Revision {
	return s.Revisions[len(s.Revisions)-1]
}

func NewSnapshot(id, kind, accept string, tpl *Template, now time.Time) *Snapshot {
	return &Snapshot{
		Version: snapshotVersion,
		Task:    id, TaskType: kind, Accept: accept,
		Revisions: []Revision{newRevision(tpl, now, "")},
	}
}

// Revise добавляет редакцию, сохраняя исходный снимок и предыдущие поправки.
func (s *Snapshot) Revise(tpl *Template, now time.Time, reason string) (bool, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return false, fmt.Errorf("укажите причину поправки к плану")
	}
	next := newRevision(tpl, now, reason)
	previous := s.Current()
	if previous.Source == next.Source && previous.Digest == next.Digest {
		return false, nil
	}
	s.Revisions = append(s.Revisions, next)
	return true, nil
}

func newRevision(tpl *Template, now time.Time, reason string) Revision {
	layer := "kit/plans"
	if tpl.Project {
		layer = ProjectDir(".")
	}
	result := Revision{
		Source: filepath.ToSlash(filepath.Join(layer, tpl.Name+".toml")),
		Digest: digestTOML(tpl.Raw), TOML: tpl.Raw, Template: *tpl,
		At: now.UTC(), Reason: reason,
	}
	return result
}

func digestTOML(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

// TaskPath возвращает относительный путь к снимку действующей задачи.
func TaskPath(id string) (string, error) {
	if !taskID.MatchString(id) {
		return "", fmt.Errorf("неверный ID задачи %q", id)
	}
	return filepath.Join("docs", "tasks", id+"-plan.json"), nil
}

// ReadTask читает сохранённый план из основного дерева доски или её архива.
// Отсутствие снимка возвращается как (nil, nil).
func ReadTask(root, id string) (*Snapshot, error) {
	path, err := TaskPath(id)
	if err != nil {
		return nil, err
	}
	root = BoardRoot(root)
	file := filepath.Join(root, path)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		matches, err := archivedFiles(root, filepath.Base(path))
		if err != nil {
			return nil, err
		}
		if len(matches) == 0 {
			return nil, nil
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("%s: несколько сохранённых планов в архиве", id)
		}
		file = matches[0]
		data, err = os.ReadFile(file)
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	s, err := DecodeSnapshot(id, data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return s, nil
}

func archivedFiles(root, name string) ([]string, error) {
	dir := filepath.Join(root, "docs", "tasks", "archive")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var matches []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name(), name)
		if _, err := os.Stat(path); err == nil {
			matches = append(matches, path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return matches, nil
}

// BoardRoot maps a linked worktree board to the same directory in the primary tree.
func BoardRoot(root string) string {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--path-format=absolute",
		"--git-dir", "--git-common-dir", "--show-prefix")
	out, err := cmd.Output()
	if err != nil {
		return root
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) < 3 || lines[0] == lines[1] {
		return root
	}
	list, err := exec.Command("git", "-C", root, "worktree", "list", "--porcelain", "-z").Output()
	if err != nil {
		return root
	}
	first, _, _ := strings.Cut(string(list), "\x00")
	main, found := strings.CutPrefix(first, "worktree ")
	if !found {
		return root
	}
	return filepath.Join(main, lines[2])
}

// DecodeSnapshot проверяет формат плана и его принадлежность задаче.
// При сверке коммита данные берут из Git, рабочая копия могла измениться.
func DecodeSnapshot(id string, data []byte) (*Snapshot, error) {
	var s Snapshot
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return nil, err
	}
	var extra any
	if d.Decode(&extra) != io.EOF || s.Version != snapshotVersion || s.Task != id || len(s.Revisions) == 0 {
		return nil, fmt.Errorf("неверный формат сохранённого плана")
	}
	for i, r := range s.Revisions {
		if r.Digest != digestTOML(r.TOML) || r.TOML == "" || r.Source == "" || r.At.IsZero() ||
			len(r.Template.Stages) == 0 || (i > 0 && strings.TrimSpace(r.Reason) == "") {
			return nil, fmt.Errorf("неверная редакция плана %d", i+1)
		}
		seen := map[string]bool{}
		for _, stage := range r.Template.Stages {
			if stage.Key == "" || seen[stage.Key] || !validConfirm(stage.Confirm) {
				return nil, fmt.Errorf("неверный этап %q в редакции плана %d", stage.Key, i+1)
			}
			seen[stage.Key] = true
		}
	}
	return &s, nil
}

// ArchivedCard читает карточку из того же архива, что и снимок плана.
func ArchivedCard(root, id string) (string, error) {
	if _, err := TaskPath(id); err != nil {
		return "", err
	}
	files, err := archivedFiles(root, id+".md")
	if err != nil || len(files) == 0 {
		return "", err
	}
	if len(files) > 1 {
		return "", fmt.Errorf("%s: несколько карточек в архиве", id)
	}
	data, err := os.ReadFile(files[0])
	return string(data), err
}
