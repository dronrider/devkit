package publication

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
)

// CommitSnapshot коммитит известное содержимое файлов через отдельный
// индекс. Изменения, появившиеся позже на диске, остаются рабочими правками.
// При подтверждённом отказе onReject вызывается под замком реального индекса.
func CommitSnapshot(root, message, destination, expectedBase string, changes []drafttx.Change, onReject func() error) (revision string, finalErr error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.MkdirTemp("", "devkit-publication-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			cleanupErr := fmt.Errorf("не удалось удалить временный индекс %s: %w", dir, err)
			if revision != "" {
				cleanupErr = fmt.Errorf("коммит %s создан, повторите публикацию после очистки: %w", revision, cleanupErr)
			}
			finalErr = errors.Join(finalErr, cleanupErr)
		}
	}()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	ref := "HEAD"
	if destination != "" {
		ref = "refs/heads/" + destination
	}
	base, err := gitrun.RunRawEnvContext(ctx, root, []string{"rev-parse", ref}, nil, limit)
	base = strings.TrimSpace(base)
	if err != nil {
		return "", err
	}
	if expectedBase != "" && base != expectedBase {
		return "", fmt.Errorf("вершина изменилась после записи доски, проверьте рабочие правки перед повтором")
	}
	if _, err = gitrun.RunRawEnvContext(ctx, root, []string{"read-tree", base}, env, limit); err != nil {
		return "", err
	}
	for _, change := range changes {
		args := []string{"update-index", "--force-remove", "--", change.Path}
		if change.After.Exists {
			hash, err := gitrun.RunInputContext(ctx, root, []string{"hash-object", "-w", "--stdin"}, bytes.NewReader(change.After.Data), limit)
			if err != nil {
				return "", err
			}
			mode := "100644"
			if change.After.Mode&0100 != 0 {
				mode = "100755"
			}
			args = []string{"update-index", "--add", "--cacheinfo", mode, strings.TrimSpace(hash), change.Path}
		}
		if _, err = gitrun.RunRawEnvContext(ctx, root, args, env, limit); err != nil {
			return "", err
		}
	}
	tree, err := gitrun.RunRawEnvContext(ctx, root, []string{"write-tree"}, env, limit)
	if err != nil {
		return "", err
	}
	// Keep git switch out until the real index is installed. Prepare its
	// two-tree merge before committing, so conflicting staged edits abort early.
	index, err := gitrun.RunRawEnvContext(ctx, root, []string{"rev-parse", "--path-format=absolute", "--git-path", "index"}, nil, limit)
	index = strings.TrimSuffix(index, "\n")
	if err != nil {
		return "", err
	}
	info, err := os.Stat(index)
	if err != nil {
		return "", err
	}
	path := index + ".lock"
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return "", err
	}
	installed := false
	owned, err := lock.Stat()
	if err != nil {
		return "", fmt.Errorf("не удалось определить владельца блокировки %s, файл сохранён для проверки: %w", path, errors.Join(err, lock.Close()))
	}
	defer func() {
		if installed {
			return
		}
		current, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return
		}
		if err == nil && !os.SameFile(owned, current) {
			err = fmt.Errorf("файл блокировки заменён, не удалён")
		} else if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("не удалось снять блокировку индекса %s: %w", path, err))
		}
	}()
	defer func() {
		if lock != nil {
			finalErr = errors.Join(finalErr, lock.Close())
		}
	}()
	if destination != "" {
		branch, err := gitrun.RunRawEnvContext(ctx, root, []string{"symbolic-ref", "-q", "--short", "HEAD"}, nil, limit)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(branch) != destination {
			return "", fmt.Errorf("ветка сменилась до коммита разбора")
		}
	}
	current, err := os.ReadFile(index)
	if err != nil {
		return "", err
	}
	// Git replaces its output via rename. Keep that operation in the private
	// directory so a cancelled read-tree cannot replace the worktree lock.
	merged := filepath.Join(dir, "merged")
	if err := os.WriteFile(merged, current, 0600); err != nil {
		return "", err
	}
	args := []string{"read-tree", "-i", "-m", base, strings.TrimSpace(tree)}
	if _, err := gitrun.RunRawEnvContext(ctx, root, args, []string{"GIT_INDEX_FILE=" + merged}, limit); err != nil {
		return "", err
	}
	data, err := os.ReadFile(merged)
	if err != nil {
		return "", err
	}
	if _, err := lock.Write(data); err != nil {
		return "", err
	}
	err = lock.Close()
	lock = nil
	if err != nil {
		return "", err
	}
	beforeCommit, err := os.Lstat(path)
	if err != nil || !os.SameFile(owned, beforeCommit) {
		return "", errors.Join(fmt.Errorf("блокировка индекса изменилась до коммита"), err)
	}
	reflogArgs := []string{"reflog", "show", "-2", "--format=%H%x09%gs", ref}
	var beforeLog string
	var beforeLogErr error
	if onReject != nil {
		beforeLog, beforeLogErr = gitrun.RunRawEnvContext(ctx, root, reflogArgs, nil, limit)
	}
	_, commitErr := gitrun.RunRawEnvContext(ctx, root, []string{"commit", "-m", message}, env, limit)
	// Even an interrupted commit or a failed query can have advanced the ref.
	// Inspect the pinned branch independently, before releasing the index lock.
	// Reconcile even after cancellation, with a separate deadline for each local read.
	head, logErr := gitrun.RunRaw(root, []string{"log", "-1", "--format=%H %T %P", ref, "--"}, limit)
	fields := strings.Fields(head)
	if logErr != nil {
		id, idErr := gitrun.RunRaw(root, []string{"rev-parse", ref}, limit)
		id = strings.TrimSpace(id)
		if idErr != nil {
			return "", fmt.Errorf("состояние %s после попытки коммита неизвестно, проверьте ветку и индекс до повтора: %w", ref, errors.Join(commitErr, logErr, idErr))
		}
		actualTree, treeErr := gitrun.RunRaw(root, []string{"rev-parse", id + "^{tree}"}, limit)
		parents, parentErr := gitrun.RunRaw(root, []string{"rev-list", "--parents", "-1", id}, limit)
		if treeErr != nil || parentErr != nil {
			return "", fmt.Errorf("не удалось сверить коммит %s с индексом, проверьте ветку до повтора: %w", id, errors.Join(commitErr, logErr, treeErr, parentErr))
		}
		fields = strings.Fields(id + " " + actualTree + " " + strings.TrimPrefix(parents, id+" "))
	}
	if len(fields) != 3 || fields[1] != strings.TrimSpace(tree) || fields[2] != base {
		if len(fields) > 0 && fields[0] == base && commitErr != nil {
			var exit *exec.ExitError
			if onReject != nil && logErr == nil && ctx.Err() == nil && beforeLogErr == nil && beforeLog != "" &&
				errors.As(commitErr, &exit) && exit.ExitCode() > 0 {
				currentLock, lockErr := os.Lstat(path)
				afterLog, reflogErr := gitrun.RunRaw(root, reflogArgs, limit)
				if lockErr == nil && os.SameFile(owned, currentLock) && reflogErr == nil && afterLog == beforeLog {
					return "", errors.Join(commitErr, onReject())
				}
			}
			return "", errors.Join(commitErr, logErr)
		}
		return "", errors.Join(fmt.Errorf("состав или основание коммита изменились при публикации, проверьте ветку и индекс"), commitErr, logErr)
	}
	currentLock, err := os.Lstat(path)
	if err != nil || !os.SameFile(owned, currentLock) {
		return "", errors.Join(fmt.Errorf("коммит %s создан, блокировка индекса изменилась, проверьте индекс перед повтором", fields[0]), err, commitErr, logErr)
	}
	if err := os.Rename(path, index); err != nil {
		return "", fmt.Errorf("коммит %s создан, индекс не обновлён. После устранения ошибки проверьте HEAD и git diff --cached. Если HEAD равен %s и индекс не менялся, восстановите его через git read-tree -i -m %s %s перед повтором публикации: %w", fields[0], fields[0], base, fields[0], errors.Join(err, commitErr, logErr))
	}
	installed = true
	if commitErr != nil || logErr != nil || ctx.Err() != nil {
		if onReject != nil {
			return "", fmt.Errorf("коммит %s создан, индекс обновлён. Сверьте коммит, журнал этапов и оставшиеся вопросы перед продолжением: %w", fields[0], errors.Join(commitErr, logErr, ctx.Err()))
		}
		return "", fmt.Errorf("коммит %s создан, индекс обновлён, повторите публикацию: %w", fields[0], errors.Join(commitErr, logErr, ctx.Err()))
	}
	return fields[0], nil
}
