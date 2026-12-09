package main

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/uigate"
)

type uiCaptureCommit struct {
	changes   []drafttx.Change
	admission uigate.Admission
}

func (c uiCaptureCommit) commit(root, message string, paths []string) error {
	base, err := gitRun(root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	base = strings.TrimSpace(base)
	index, err := exec.Command("git", append([]string{"-C", root, "ls-files", "--stage", "-z", "--"}, paths...)...).Output()
	if err != nil {
		return fmt.Errorf("снимок индекса для коммита захвата: %w", err)
	}
	reverse := make([]drafttx.Change, 0, len(c.changes))
	for _, change := range c.changes {
		after, err := drafttx.Read(filepath.Join(root, change.Path))
		if err != nil {
			return err
		}
		reverse = append(reverse, drafttx.Change{Path: change.Path, Before: after, After: change.Before})
	}
	if _, err := gitRun(root, append([]string{"commit", "--only", "-m", message, "--"}, paths...)...); err != nil {
		return errors.Join(err, rollbackUICapture(root, reverse, "", base, index, paths))
	}
	head, err := gitRun(root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if err := c.admission.ConfirmCode(); err != nil {
		return errors.Join(err, rollbackUICapture(root, reverse, strings.TrimSpace(head), base, index, paths))
	}
	return nil
}

// rollbackUICapture restores only the images installed by this capture and
// rewinds only its own unpublished commit. A concurrent edit wins the check.
func rollbackUICapture(root string, reverse []drafttx.Change, commit, base string, index []byte, paths []string) error {
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if commit != "" {
		parent, err := gitRun(root, "rev-parse", commit+"^")
		if err != nil || strings.TrimSpace(parent) != base {
			return fmt.Errorf("откат захвата: вершина изменилась, коммит %s сохранён", commit)
		}
	}
	for _, change := range reverse {
		current, err := drafttx.Read(filepath.Join(root, change.Path))
		if err != nil || current.Exists != change.Before.Exists || current.Mode != change.Before.Mode ||
			string(current.Data) != string(change.Before.Data) {
			return fmt.Errorf("откат захвата: %s изменился, редакция сохранена", change.Path)
		}
	}
	if commit != "" {
		if _, err := gitRun(root, "update-ref", "HEAD", base, commit); err != nil {
			return fmt.Errorf("откат захвата: %w", err)
		}
		var entries strings.Builder
		for _, path := range paths {
			fmt.Fprintf(&entries, "0 %s\t%s\x00", strings.Repeat("0", len(base)), path)
		}
		entries.Write(index)
		command := exec.Command("git", "-C", root, "update-index", "-z", "--index-info")
		command.Stdin = strings.NewReader(entries.String())
		if out, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("откат индекса захвата: %w (%s)", err, out)
		}
	}
	return lock.Apply(root, reverse)
}
