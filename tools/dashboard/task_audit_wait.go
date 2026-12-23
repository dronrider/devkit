package main

import (
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/taskstate"
)

func (s *server) taskAuditWait(root, id string) *taskstate.AuditWaitStatus {
	state, err := taskstate.ReadSnapshot(s.home(), root, id)
	if err != nil || state.Stopped || state.Review == nil || state.Review.AuditWait == nil {
		return nil
	}
	wait := state.Review.AuditWait
	if wait.Head == "" || !filepath.IsAbs(wait.Tree) {
		return nil
	}
	scope, err := gitLine(wait.Tree, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "HEAD")
	parts := strings.Split(scope, "\n")
	if err != nil || len(parts) != 3 || !sameMaterialFile(wait.Tree, parts[0]) || parts[2] != wait.Head {
		return nil
	}
	if !sameMaterialFile(root, wait.Tree) {
		common, err := gitLine(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil || !sameMaterialFile(common, parts[1]) {
			return nil
		}
	}
	if !reviewaudit.ObservationWaitCurrent(parts[0], id, wait.Report) {
		return nil
	}
	return &wait.Status
}
