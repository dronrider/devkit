package reviewaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func reviewWorkingChanges(root, head string) (map[string]bool, error) {
	diff, err := gitRaw(root, "--no-replace-objects", "-c", "core.fsmonitor=false",
		"diff", "--no-ext-diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", head, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := gitRaw(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return pathSet(diff + untracked), nil
}

func attachedTaskInTree(root, auditPath string) string {
	if task := taskPath(auditPath); task != "" {
		return reviewPathInTree(root, task)
	}
	return ""
}

func reviewPathInTree(root, path string) string {
	path = filepath.Join(canonicalPath(filepath.Dir(path)), filepath.Base(path))
	relative, err := filepath.Rel(canonicalPath(root), path)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return ""
	}
	return filepath.ToSlash(relative)
}

func readReviewWorkingFile(root, name string) (string, string, error) {
	files, err := os.OpenRoot(root)
	if err != nil {
		return "", "", err
	}
	defer files.Close()
	info, err := files.Lstat(name)
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s: ожидается обычный файл в рабочем дереве", name)
	}
	mode := "100644"
	if info.Mode()&0100 != 0 {
		mode = "100755"
	}
	body, err := files.ReadFile(name)
	return mode, string(body), err
}

func (d *reviewTreeDelta) addWorktreeChanges(auditPath, head string) error {
	dirty, err := reviewWorkingChanges(d.root, head)
	if err != nil {
		return err
	}
	if ownAudit := reviewPathInTree(d.root, auditPath); ownAudit != "" {
		for name := range dirty {
			if name == ownAudit || strings.HasPrefix(name, ownAudit+".previous-") {
				delete(dirty, name)
			}
		}
	}
	if task := attachedTaskInTree(d.root, auditPath); dirty[task] {
		headMode, headBody, headErr := nameRuntimeBlob(d.root, head, task)
		mode, body, fileErr := readReviewWorkingFile(d.root, task)
		if headErr == nil && fileErr == nil && headMode == mode && taskContent(headBody) == taskContent(body) {
			delete(dirty, task)
		}
	}
	d.dirty = dirty
	return nil
}
