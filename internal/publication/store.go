// Package publication owns the local records for updates to the release branch.
package publication

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const (
	BoardOnly = "board_only"
	Mixed     = "mixed"
)

type Task struct {
	ID       string   `json:"id"`
	MergeSHA string   `json:"merge_sha"`
	Apps     []string `json:"apps,omitempty"`
}

type Snapshot struct {
	ProjectKey   string   `json:"project_key"`
	RemoteKey    string   `json:"remote_key"`
	Ref          string   `json:"ref"`
	BaseSHA      string   `json:"base_sha"`
	PublishedSHA string   `json:"published_sha"`
	Commits      []string `json:"commits"`
	Tasks        []Task   `json:"tasks,omitempty"`
	Apps         []string `json:"apps,omitempty"`
	Kind         string   `json:"kind"`
	ReleaseMode  string   `json:"release_mode,omitempty"`
}

func (s Snapshot) same(t Snapshot) bool {
	// Git fixes the commit set and its contents by these two endpoints.
	return s.ProjectKey == t.ProjectKey && s.RemoteKey == t.RemoteKey &&
		s.Ref == t.Ref && s.BaseSHA == t.BaseSHA && s.PublishedSHA == t.PublishedSHA
}

type Record struct {
	Version int    `json:"schema_version"`
	ID      string `json:"publication_id"`
	Snapshot
	State       string     `json:"state"`
	ObservedSHA string     `json:"observed_sha,omitempty"`
	ConfirmedBy string     `json:"confirmed_by,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
}

type Request struct {
	Invalidated bool   `json:"invalidated,omitempty"`
	ID          string `json:"id"`
	Snapshot
	Text      string `json:"text"`
	Answer    string `json:"answer,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

func stateDir(root string) (string, error) {
	common, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "devkit", "publications", "v1"), nil
}

func lock(root string) (string, func(), error) {
	dir, err := stateDir(root)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return "", nil, err
	}
	return dir, func() { f.Close() }, nil
}

// LockLocal serializes a devkit commit with the final publication check.
func LockLocal(root string) (func(), error) {
	_, unlock, err := lock(root)
	return unlock, err
}

// sendingLock is held by the sender for one exact recorded attempt.
func sendingLock(dir, id string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dir, id+".sending"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func activePublication(dir, id string) bool {
	file, err := os.OpenFile(filepath.Join(dir, id+".sending"), os.O_RDWR, 0600)
	if err != nil {
		return false
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	return errors.Is(err, syscall.EWOULDBLOCK)
}

func write(dir, name string, value any) error {
	f, err := os.CreateTemp(dir, ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func read[T any](path string) (*T, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("запись публикации %s: %w", filepath.Base(path), err)
	}
	return &value, nil
}

func newID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func readRecord(dir, id string) (*Record, error) {
	if raw, err := hex.DecodeString(id); err != nil || len(raw) != 16 {
		return nil, fmt.Errorf("неверный ID публикации")
	}
	r, err := read[Record](filepath.Join(dir, id+".json"))
	if r != nil && (r.Version != 1 || r.ID != id || (r.State != "confirmed" && r.State != "attempting")) {
		return nil, fmt.Errorf("повреждена запись публикации %s", id)
	}
	return r, err
}

// Read reads one local publication, including an unconfirmed attempt.
func Read(root, id string) (*Record, error) {
	dir, err := stateDir(root)
	if err != nil {
		return nil, err
	}
	return readRecord(dir, id)
}

func records(dir string) ([]Record, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []Record
	for _, file := range files {
		name := file.Name()
		if len(name) != 37 || filepath.Ext(name) != ".json" {
			continue
		}
		record, err := readRecord(dir, name[:32])
		if err != nil {
			return nil, err
		}
		if record != nil {
			result = append(result, *record)
		}
	}
	return result, nil
}

// FindForTask finds the publication that carried this particular merge.
func FindForTask(root, taskID, mergeSHA string) (*Record, error) {
	if mergeSHA == "" {
		return nil, nil
	}
	dir, err := stateDir(root)
	if err != nil {
		return nil, err
	}
	all, err := records(dir)
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, nil
	}
	target, err := destination(root)
	if err != nil {
		return nil, err
	}
	project, err := projectKey(root)
	if err != nil {
		return nil, err
	}
	ref := "refs/heads/main"
	if _, err := git(root, "show-ref", "--verify", "--quiet", ref); err != nil {
		ref = "refs/heads/master"
	}
	for i := range all {
		r := &all[i]
		if r.State != "confirmed" || r.ProjectKey != project || r.RemoteKey != key(target) || r.Ref != ref {
			continue
		}
		if slices.ContainsFunc(r.Tasks, func(t Task) bool { return t.ID == taskID && t.MergeSHA == mergeSHA }) {
			return r, nil
		}
		// Older receipts and board-only pushes may have no task mapping.
		// A release receipt uses its explicit scope, even when the Git range
		// also contains a task whose merge was rolled back before publication.
		if (r.Kind == BoardOnly || r.ReleaseMode == "") && slices.Contains(r.Commits, mergeSHA) {
			return r, nil
		}
	}
	return nil, nil
}

const requestName = "request.json"

// CurrentRequest reads the persisted question without contacting origin.
func CurrentRequest(root string) (*Request, error) {
	dir, err := stateDir(root)
	if err != nil {
		return nil, err
	}
	return read[Request](filepath.Join(dir, requestName))
}
