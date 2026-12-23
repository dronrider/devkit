package publication

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/merged"
)

func git(root string, args ...string) (string, error) {
	timeout, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	raw, err := gitrun.Run(root, args, timeout)
	return strings.TrimSpace(raw), err
}

func key(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func projectKey(root string) (string, error) {
	tree, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(tree)
	if err != nil {
		return "", err
	}
	project, _ := json.Marshal([]string{abs})
	return key(string(project)), nil
}

// Matches reports whether the saved request still addresses the current
// local project, push destination and release tip. It never contacts origin.
func (r Request) Matches(root string) bool {
	project, projectErr := projectKey(root)
	target, remoteErr := destination(root)
	tip, localErr := git(root, "rev-parse", "--verify", r.Ref+"^{commit}")
	return !r.Invalidated && projectErr == nil && remoteErr == nil && localErr == nil &&
		project == r.ProjectKey && key(target) == r.RemoteKey && tip == r.PublishedSHA
}

// Protected reports whether a Git ref can be used as the release branch.
func Protected(ref string) bool { return ref == "refs/heads/main" || ref == "refs/heads/master" }

func destination(root string) (string, error) {
	target, err := git(root, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || target == "" || strings.ContainsAny(target, "\r\n") {
		return "", fmt.Errorf("нужен один действующий адрес отправки origin")
	}
	// A relative local remote is relative to the repository issuing the push.
	if !strings.Contains(target, ":") && !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	return target, nil
}

func fetchUsesTarget(root, target string) bool {
	fetch, err := git(root, "remote", "get-url", "--all", "origin")
	if err != nil {
		return false
	}
	if !strings.Contains(fetch, ":") && !filepath.IsAbs(fetch) {
		fetch = filepath.Join(root, fetch)
	}
	return fetch == target
}

// refreshTracking updates the usual fetch ref when it follows the actual
// push destination. A parallel fetch may have moved it farther ahead.
func refreshTracking(root, target, ref, observed string) {
	if !fetchUsesTarget(root, target) {
		return
	}
	tracking := "refs/remotes/origin/" + strings.TrimPrefix(ref, "refs/heads/")
	previous, _ := git(root, "rev-parse", "--verify", "--quiet", tracking)
	if previous == observed {
		return
	}
	if previous == "" {
		previous = strings.Repeat("0", len(observed))
	} else if _, err := git(root, "merge-base", "--is-ancestor", previous, observed); err != nil {
		return
	}
	git(root, "update-ref", tracking, observed, previous)
}

func validSHA(sha string) bool {
	if (len(sha) != 40 && len(sha) != 64) || strings.Trim(sha, "0") == "" {
		return false
	}
	return strings.Trim(sha, "0123456789abcdef") == ""
}

func (e endpoint) tip(root, ref string) (string, error) {
	sha, err := e.readRef(root, ref)
	if err == nil && sha == "" {
		return "", fmt.Errorf("на origin нет %s; проверьте назначение и наличие основной ветки", ref)
	}
	return sha, err
}

func (e endpoint) readRef(root, ref string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", fmt.Errorf("неверный срок сверки origin; проверьте DEVKIT_GIT_TIMEOUT")
	}
	result, err := gitrun.RunRawEnv(root,
		[]string{"ls-remote", "--refs", "--exit-code", "--", e.name, ref}, e.env, limit)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", fmt.Errorf("git ls-remote не кончился за %s при чтении %s на origin; проверьте учётку и доступ или увеличьте DEVKIT_GIT_TIMEOUT", limit, ref)
		}
		var status *exec.ExitError
		if errors.As(err, &status) {
			if status.ExitCode() == 2 && result == "" {
				return "", nil
			}
			return "", fmt.Errorf("Git завершил чтение %s на origin с кодом %d; проверьте доступ и настройки транспорта", ref, status.ExitCode())
		}
		return "", fmt.Errorf("Git не запустил сверку %s на origin; проверьте настройки Git и DEVKIT_GIT_TIMEOUT", ref)
	}
	sha, gotRef, _ := strings.Cut(strings.TrimSuffix(result, "\n"), "\t")
	if gotRef != ref || !validSHA(sha) {
		return "", fmt.Errorf("origin вернул неожиданный ответ для %s; проверьте назначение и повторите сверку", ref)
	}
	return sha, nil
}

func (e endpoint) fetchMissing(root, ref, sha string) error {
	if _, err := git(root, "cat-file", "-e", sha+"^{commit}"); err == nil {
		return nil
	}
	limit, err := gitrun.Timeout()
	if err != nil {
		return fmt.Errorf("неверный срок сверки origin; проверьте DEVKIT_GIT_TIMEOUT")
	}
	if _, err := gitrun.RunRawEnv(root,
		[]string{"fetch", "--no-tags", "--no-write-fetch-head", "--", e.name, ref}, e.env, limit); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("git fetch не кончился за %s при чтении %s на origin; проверьте учётку и доступ или увеличьте DEVKIT_GIT_TIMEOUT", limit, ref)
		}
		return fmt.Errorf("не удалось восстановить историю %s на origin; проверьте доступ и наличие объекта", ref)
	}
	_, err = git(root, "cat-file", "-e", sha+"^{commit}")
	return err
}

func outgoing(root, old, tip string) ([]string, string, error) {
	if !validSHA(old) || !validSHA(tip) || len(old) != len(tip) {
		return nil, "", fmt.Errorf("неизвестны границы истории публикации")
	}
	shallow, err := git(root, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return nil, "", fmt.Errorf("публикация ждёт полной истории Git")
	}
	if _, err := git(root, "merge-base", "--is-ancestor", old, tip); err != nil {
		return nil, "", fmt.Errorf("публикация допускается только fast-forward от %s: %w", old, err)
	}
	out, err := git(root, "rev-list", "--reverse", "--topo-order", old+".."+tip)
	if err != nil {
		return nil, "", err
	}
	shas := strings.Fields(out)
	kind := BoardOnly
	for _, sha := range shas {
		timeout, err := gitrun.Timeout()
		if err != nil {
			return nil, "", err
		}
		names, err := gitrun.RunRaw(root, []string{"diff-tree", "-r", "-m", "--root", "--no-commit-id",
			"--no-ext-diff", "--no-renames", "--name-only", "-z", sha, "--"}, timeout)
		if err != nil {
			return nil, "", err
		}
		for _, path := range strings.Split(strings.TrimSuffix(names, "\x00"), "\x00") {
			if path != "" && (strings.ContainsAny(path, "\n\r") || !merged.BoardPathAt(root, path)) {
				kind = Mixed
			}
		}
	}
	return shas, kind, nil
}

// BoardOnlyRange checks every commit between two known snapshots.
func BoardOnlyRange(root, base, tip string) (bool, error) {
	_, kind, err := outgoing(root, base, tip)
	return kind == BoardOnly, err
}

// CheckHook authorizes the advertised range for the Git pre-push hook.
func CheckHook(root, target, ref, old, tip string) error {
	_, kind, err := outgoing(root, old, tip)
	if err != nil {
		return err
	}
	if kind == BoardOnly {
		return nil
	}
	id := os.Getenv("DEVKIT_PUBLICATION_ID")
	if id != "" {
		dir, err := stateDir(root)
		if err != nil {
			return err
		}
		record, err := readRecord(dir, id)
		if err != nil {
			return err
		}
		if record != nil && record.State == "attempting" && record.RemoteKey == key(target) &&
			record.Ref == ref && record.BaseSHA == old && record.PublishedSHA == tip &&
			activePublication(dir, id) {
			current, err := git(root, "rev-parse", "--verify", ref+"^{commit}")
			if err == nil && current == tip {
				return nil
			}
		}
	}
	return fmt.Errorf("отправка кода в %s требует shipctl push", ref)
}
