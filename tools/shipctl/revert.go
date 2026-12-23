package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
)

// verifiedRevert binds a passed rollback test to one Git commit. When the
// owner must answer, the exact original destination and release tag are saved
// before the question, so a later process can revalidate the same operation.
type verifiedRevert struct {
	ID        string   `json:"task"`
	Parent    string   `json:"parent"`
	Commit    string   `json:"commit"`
	Sources   []string `json:"sources"`
	RemoteKey string   `json:"remote_key"`
	Ref       string   `json:"ref"`
	Deployed  string   `json:"deployed"`

	compensated bool
}

func verifiedRevertPath(root string) (string, error) {
	common, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "devkit", "verified-revert.json"), nil
}

func readVerifiedRevert(root string) (*verifiedRevert, error) {
	path, err := verifiedRevertPath(root)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r verifiedRevert
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("запись проверенного отката не прочитана: %w", err)
	}
	if r.ID == "" || r.Parent == "" || r.Commit == "" || len(r.Sources) == 0 ||
		r.RemoteKey == "" || r.Ref == "" || r.Deployed == "" {
		return nil, fmt.Errorf("запись проверенного отката неполная")
	}
	return &r, nil
}

func saveVerifiedRevert(root string, r *verifiedRevert) error {
	path, err := verifiedRevertPath(root)
	if err != nil {
		return err
	}
	return writeShipState(path, r)
}

func (r *verifiedRevert) matches(q *publication.Request) bool {
	return q != nil && r.matchesSnapshot(q.Snapshot)
}

func (r *verifiedRevert) matchesSnapshot(s publication.Snapshot) bool {
	return s.Ref == r.Ref && s.RemoteKey == r.RemoteKey &&
		s.BaseSHA == r.Parent && s.PublishedSHA == r.Commit
}

func (r *verifiedRevert) resumeHint() string {
	return "После ответа продолжите через shipctl revert " + r.ID + " --resume. После отказа новый вопрос создаёт та же команда с --renew."
}

func (r *verifiedRevert) covers(root string, s *publication.Snapshot, deployed string) (bool, error) {
	if s.BaseSHA != r.Parent || s.PublishedSHA != r.Commit || len(s.Commits) != 1 || s.Commits[0] != r.Commit {
		return false, nil
	}
	if r.RemoteKey != "" && (r.RemoteKey != s.RemoteKey || r.Ref != s.Ref || r.Deployed != deployed) {
		return false, nil
	}
	// Code on the remote branch newer than the deployed tag would ride the
	// repeat deploy even though it is absent from the outgoing Git range.
	boardOnly, err := publication.BoardOnlyRange(root, deployed, s.BaseSHA)
	if err != nil || !boardOnly {
		return false, err
	}
	for _, sha := range r.Sources {
		if _, err := git(root, "merge-base", "--is-ancestor", sha, deployed); err != nil {
			return false, nil
		}
	}
	q, err := publication.CurrentRequest(root)
	if err != nil {
		return false, err
	}
	if q != nil && !r.matches(q) {
		return false, nil
	}
	r.RemoteKey, r.Ref, r.Deployed = s.RemoteKey, s.Ref, deployed
	return true, nil
}

// verifyRevertRecipient ensures that the deployment's origin configuration
// still refers to the endpoint that accepted the rollback.
func verifyRevertRecipient(root, id string, receipt *publication.Record) error {
	if receipt == nil {
		return nil
	}
	current, err := publication.FindForTask(root, id, receipt.PublishedSHA)
	if err != nil {
		return err
	}
	if current == nil {
		return fmt.Errorf("назначение origin изменилось после публикации отката; сверить состояние выката")
	}
	return nil
}

func observeRevertRelease(root string, p publication.Record, cfg deployConfig) (*release.Attempt, error) {
	a, err := release.Read(root, p)
	if err != nil {
		return nil, err
	}
	if a == nil {
		initial := release.New(p)
		for _, app := range p.Apps {
			initial.Apps = append(initial.Apps, release.App{Name: app, Mode: release.ByPush, State: release.Ready})
		}
		a = &initial
	}
	for i := range a.Apps {
		if a.Apps[i].State != release.Confirmed {
			if err := advancePublishedApp(root, p, a, i, cfg, ""); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}
