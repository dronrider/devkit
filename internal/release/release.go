// Package release stores durable outcomes tied to an immutable publication.
package release

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/publication"
)

const (
	Ready        = "ready"
	Starting     = "starting"
	Confirmed    = "confirmed"
	ByPush       = "push"
	ByCommand    = "command"
	ByRevert     = "revert"
	ByRevertPush = "revert_push"
)

func IsRevertMode(mode string) bool {
	return mode == ByRevert || mode == ByRevertPush
}

type App struct {
	Name   string `json:"app"`
	Mode   string `json:"mode"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type Attempt struct {
	Version       int    `json:"version"`
	PublicationID string `json:"publication_id"`
	Project       string `json:"project_key"`
	SHA           string `json:"published_sha"`
	Apps          []App  `json:"apps,omitempty"`
	Skip          string `json:"skip_reason,omitempty"`
	Complete      bool   `json:"complete"`
}

func New(p publication.Record) Attempt {
	return Attempt{Version: 1, PublicationID: p.ID, Project: p.ProjectKey, SHA: p.PublishedSHA}
}

func path(root string, p publication.Record) (string, error) {
	raw, err := hex.DecodeString(p.ID)
	if err != nil || len(raw) != 16 || p.State != "confirmed" {
		return "", fmt.Errorf("нужна подтверждённая публикация")
	}
	out, err := exec.Command("git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return "", err
	}
	return filepath.Join(strings.TrimSpace(string(out)), "devkit", "releases", "v1", p.ID+".json"), nil
}

func validate(a Attempt, p publication.Record) error {
	valid := a.Version == 1 && a.PublicationID == p.ID && a.SHA == p.PublishedSHA && a.Project == p.ProjectKey &&
		((a.Skip == "" && len(a.Apps) > 0) || (a.Skip != "" && len(a.Apps) == 0))
	seen := map[string]bool{}
	for _, app := range a.Apps {
		valid = valid && app.Name != "" && !seen[app.Name] &&
			(app.Mode == ByPush || app.Mode == ByCommand) &&
			(app.State == Ready || app.State == Starting || app.State == Confirmed) &&
			(!a.Complete || app.State == Confirmed)
		seen[app.Name] = true
	}
	if !valid {
		return fmt.Errorf("некорректная запись выпуска для %s", p.ID)
	}
	return nil
}

func Read(root string, p publication.Record) (*Attempt, error) {
	name, err := path(root, p)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Attempt
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	return &a, validate(a, p)
}

// Save is called with the shipctl project lock held.
func Save(root string, p publication.Record, a Attempt) error {
	if err := validate(a, p); err != nil {
		return err
	}
	name, err := path(root, p)
	if err != nil {
		return err
	}
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".release-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(a)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), name); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// ErrCommandActive means a previous process still holds the command lease.
var ErrCommandActive = errors.New("предыдущая команда выпуска ещё выполняется")

// CommandLease is inherited by the external command. Close the handle without
// unlocking it so that an orphaned command still prevents an unsafe retry.
func CommandLease(root string, p publication.Record) (*os.File, error) {
	name, err := path(root, p)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name+".command", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrCommandActive
		}
		return nil, err
	}
	return f, nil
}
