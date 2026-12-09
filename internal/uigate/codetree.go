package uigate

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
)

// TaskCodeRoot locates the checked-out task branch without changing worktree
// registrations. If no task branch is checked out, it uses the supplied tree.
func TaskCodeRoot(root, id string) (string, error) {
	out, err := gitrun.Run(root, []string{"worktree", "list", "--porcelain", "-z"}, gitrun.DefaultTimeout)
	if err != nil {
		return "", err
	}
	var tree, match string
	branch := "branch refs/heads/" + strings.ToLower(id)
	for _, field := range strings.Split(out, "\x00") {
		switch {
		case strings.HasPrefix(field, "worktree "):
			tree = strings.TrimPrefix(field, "worktree ")
		case tree != "" && (strings.ToLower(field) == branch || strings.HasPrefix(strings.ToLower(field), branch+"-")):
			if match != "" && match != tree {
				return "", fmt.Errorf("%s: несколько рабочих деревьев веток задачи", id)
			}
			match = tree
		}
	}
	if match != "" {
		return match, nil
	}
	return filepath.Abs(root)
}
