package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/uigate"
)

type uiCaptureCommit struct {
	changes      []drafttx.Change
	admission    uigate.Admission
	expectedBase string
}

func (c uiCaptureCommit) commit(root, message string, paths []string) error {
	base, err := gitRun(root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	base = strings.TrimSpace(base)
	if c.expectedBase != "" && base != c.expectedBase {
		return fmt.Errorf("вершина изменилась во время восстановления старта, повторите команду")
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	index, err := gitrun.RunRaw(root, append([]string{"ls-files", "--stage", "-z", "--"}, paths...), limit)
	if err != nil {
		return fmt.Errorf("снимок индекса для коммита захвата: %w", err)
	}
	reverse := make([]drafttx.Change, 0, len(c.changes))
	if c.expectedBase == "" {
		for _, change := range c.changes {
			reverse = append(reverse, drafttx.Change{Path: change.Path, Before: change.After, After: change.Before})
		}
	}
	if err := confirmCaptureFiles(root, c.changes); err != nil {
		return errors.Join(err, rollbackUICapture(root, reverse, "", base, index, paths))
	}
	// git commit --only requires new paths to be in the index. Keep only
	// intent-to-add there until the capture commits successfully.
	var added []string
	for _, change := range c.changes {
		if !change.Before.Exists && change.After.Exists &&
			!strings.Contains(index, "\t"+change.Path+"\x00") {
			added = append(added, change.Path)
		}
	}
	if len(added) != 0 {
		if _, err := gitRun(root, append([]string{"add", "-N", "--"}, added...)...); err != nil {
			return errors.Join(err, rollbackUICapture(root, reverse, "", base, index, paths))
		}
	}
	action := "devkit-ui-capture-" + rand.Text()
	args := append([]string{"-c", "core.logAllRefUpdates=true", "commit", "--only", "-m", message, "--"}, paths...)
	_, commitErr := gitrun.RunRawEnv(root, args, []string{"GIT_REFLOG_ACTION=" + action}, limit)
	if commitErr != nil {
		commitErr = fmt.Errorf("коммит захвата UI: %w", commitErr)
	}
	head, err := gitRun(root, "rev-parse", "HEAD")
	if err != nil {
		return errors.Join(commitErr, err)
	}
	head = strings.TrimSpace(head)
	if commitErr != nil && head == base {
		var indexErr error
		if len(added) != 0 {
			_, indexErr = gitRun(root, append([]string{"reset", "-q", base, "--"}, added...)...)
		}
		return errors.Join(commitErr, indexErr, rollbackUICapture(root, reverse, "", base, index, paths))
	}
	if err := confirmOwnedCapture(root, action, head); err != nil {
		return errors.Join(commitErr, err)
	}
	if commitErr != nil {
		return errors.Join(commitErr, rollbackUICapture(root, reverse, head, base, index, paths))
	}
	for _, check := range []func() error{
		c.admission.ConfirmCode,
		func() error { return confirmCaptureFiles(root, c.changes) },
		func() error {
			if c.admission.Enforced {
				return c.admission.ConfirmPublication(root, head)
			}
			return nil
		},
		func() error {
			if c.expectedBase == "" {
				return nil
			}
			allowed := make(map[string]bool, len(c.changes))
			prefix, err := gitRun(root, "rev-parse", "--show-prefix")
			if err != nil {
				return err
			}
			for _, change := range c.changes {
				allowed[prefix+filepath.ToSlash(change.Path)] = true
				data, err := gitrun.RunRaw(root, []string{"show", head + ":./" + filepath.ToSlash(change.Path)}, limit)
				if err != nil || !bytes.Equal([]byte(data), change.After.Data) {
					return fmt.Errorf("%s изменился в коммите восстановления старта", change.Path)
				}
			}
			files, err := gitrun.RunRaw(root, []string{"diff-tree", "--name-only", "-r", "-z", c.expectedBase, head}, limit)
			if err != nil {
				return err
			}
			for _, path := range strings.Split(strings.TrimSuffix(files, "\x00"), "\x00") {
				if !allowed[path] {
					return fmt.Errorf("%s не входит в коммит восстановления старта", path)
				}
			}
			return nil
		},
	} {
		if err := check(); err != nil {
			return errors.Join(err, rollbackUICapture(root, reverse, head, base, index, paths))
		}
	}
	return nil
}

// confirmOwnedCapture proves that this invocation wrote the current HEAD.
// A same-parent commit made by an unrelated Git process is insufficient.
func confirmOwnedCapture(root, action, head string) error {
	log, err := gitRun(root, "reflog", "-n", "32", "--format=%H%x00%gs", "HEAD")
	if err != nil {
		return err
	}
	entries := strings.Split(log, "\n")
	first := strings.SplitN(entries[0], "\x00", 2)
	if len(first) == 2 && first[0] == head && strings.HasPrefix(first[1], action+": ") &&
		strings.Count(log, "\x00"+action+": ") == 1 {
		return nil
	}
	return fmt.Errorf("захват не опубликован: вершина Git изменилась, коммит %s сохранён", head)
}

func confirmCaptureFiles(root string, changes []drafttx.Change) error {
	for _, change := range changes {
		actual, err := drafttx.Read(filepath.Join(root, change.Path))
		if err != nil {
			return err
		}
		if !captureImageMatches(actual, change.After) {
			return fmt.Errorf("файл захвата %s изменился во время публикации", change.Path)
		}
	}
	return nil
}

func captureImageMatches(a, b drafttx.Image) bool {
	return a.Exists == b.Exists && a.Mode == b.Mode && bytes.Equal(a.Data, b.Data)
}

// rollbackUICapture restores only the images installed by this capture and
// rewinds only its own unpublished commit. A concurrent edit wins the check.
func rollbackUICapture(root string, reverse []drafttx.Change, commit, base, index string, paths []string) error {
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
	} else {
		head, err := gitRun(root, "rev-parse", "HEAD")
		if err != nil || strings.TrimSpace(head) != base {
			return fmt.Errorf("откат захвата: вершина изменилась, текущая редакция сохранена")
		}
	}
	var owned []drafttx.Change
	for _, change := range reverse {
		current, err := drafttx.Read(filepath.Join(root, change.Path))
		if err != nil {
			return err
		}
		if captureImageMatches(current, change.Before) {
			owned = append(owned, change)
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
		entries.WriteString(index)
		limit, err := gitrun.Timeout()
		if err != nil {
			return err
		}
		if _, err := gitrun.RunInput(root, []string{"update-index", "-z", "--index-info"}, strings.NewReader(entries.String()), limit); err != nil {
			return fmt.Errorf("откат индекса захвата: %w", err)
		}
	}
	if len(owned) != 0 {
		return lock.Apply(root, owned)
	}
	return nil
}
