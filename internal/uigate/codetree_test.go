package uigate

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocateTaskCodeFindsCheckedOutAndSavedBranch(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "main")
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		root = filepath.Join(resolved, "main")
		dir = resolved
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q", "-b", "main", root)
	run("-C", root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "Base")
	tree := filepath.Join(dir, "task with space")
	run("-C", root, "worktree", "add", "-qb", "xr-007-design", tree)
	got, err := LocateTaskCode(root, root, "XR-007")
	if err != nil || got.Root != tree || got.Ref != "" {
		t.Fatalf("LocateTaskCode = %+v, %v, want worktree %q", got, err, tree)
	}
	run("-C", root, "worktree", "remove", tree)
	got, err = LocateTaskCode(root, root, "XR-007")
	if err != nil || got.Root != root || got.Ref != "refs/heads/xr-007-design" {
		t.Fatalf("LocateTaskCode = %+v, %v, want saved branch", got, err)
	}
	run("-C", root, "worktree", "add", "-qb", "xr-007-other", filepath.Join(dir, "other"))
	if _, err := LocateTaskCode(root, root, "XR-007"); err == nil {
		t.Fatal("неоднозначное дерево задачи допущено")
	}
}
