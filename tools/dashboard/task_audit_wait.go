package main

import (
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/taskstate"
)

func (s *server) taskAuditWait(root, id string) *taskstate.AuditWaitStatus {
	state, err := taskstate.ReadSnapshot(s.home(), root, id)
	if err != nil || state.Stopped {
		return nil
	}
	if failures := state.ObservationFailures; failures != nil {
		if head, ok := taskAuditTreeHead(root, failures.Tree); ok {
			if status, current := reviewaudit.ObservationFailureWait(s.home(), failures.Tree, id, head, failures); current {
				return &status
			}
		}
	}
	if state.Review == nil || state.Review.AuditWait == nil {
		return nil
	}
	wait := state.Review.AuditWait
	if head, ok := taskAuditTreeHead(root, wait.Tree); !ok || head != wait.Head || wait.Head == "" ||
		!reviewaudit.ObservationWaitCurrent(wait.Tree, id, wait.ReportDigest) {
		return nil
	}
	return &wait.Status
}

func taskAuditTreeHead(root, tree string) (string, bool) {
	if !filepath.IsAbs(tree) {
		return "", false
	}
	scope, err := gitLine(tree, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "HEAD")
	parts := strings.Split(scope, "\n")
	if err != nil || len(parts) != 3 || !sameMaterialFile(tree, parts[0]) {
		return "", false
	}
	if !sameMaterialFile(root, tree) {
		common, err := gitLine(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil || !sameMaterialFile(common, parts[1]) {
			return "", false
		}
	}
	return parts[2], true
}
