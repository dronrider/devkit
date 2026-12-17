// Package boardpush publishes board records on the shared main branch.
package boardpush

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/freshtree"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/merged"
)

// Push repeats a rejected fast-forward push of board records on a newer origin.
func Push(root string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	git := func(args ...string) (string, error) { return gitrun.Run(root, args, limit) }
	push := func(args ...string) (string, error) {
		return gitrun.RunRawEnv(root, append([]string{"push", "--porcelain"}, args...), []string{"LC_ALL=C"}, limit)
	}
	out, pushErr := push()
	if pushErr == nil {
		return "", nil
	}
	branch, err := git("symbolic-ref", "--quiet", "HEAD")
	if err != nil || (branch != "refs/heads/main" && branch != "refs/heads/master") {
		return "", pushErr
	}
	// Recovery has the same destination as a conventional main push.
	name := strings.TrimPrefix(branch, "refs/heads/")
	remoteRef := "refs/remotes/origin/" + name
	upstream, err := git("rev-parse", "--symbolic-full-name", "@{upstream}")
	if err != nil || upstream != remoteRef || !RemoteAdvanced(out, branch, pushErr) {
		return "", pushErr
	}
	destination, err := git("rev-parse", "--symbolic-full-name", "@{push}")
	if err != nil || destination != remoteRef {
		return "", pushErr
	}
	fetchURL, err := git("remote", "get-url", "origin")
	if err != nil {
		return "", pushErr
	}
	pushURL, err := git("remote", "get-url", "--push", "--all", "origin")
	if err != nil || pushURL != fetchURL {
		return "", pushErr
	}
	var published struct{ local, remote string }
	lastErr := pushErr
	for attempt := 0; attempt < 3; attempt++ {
		local, err := git("rev-parse", branch)
		if err != nil {
			return "", err
		}
		if _, err := git("fetch", "origin", name); err != nil {
			return "", err
		}
		remote, err := git("rev-parse", remoteRef)
		if err != nil {
			return "", err
		}
		fork, err := git("merge-base", local, remote)
		if err != nil {
			return "", err
		}
		if published.local != "" {
			if _, err := git("merge-base", "--is-ancestor", published.remote, remote); err != nil {
				return "", fmt.Errorf("origin/%s сменил опубликованную историю доски: %w", name, err)
			}
			if _, err := git("merge-base", "--is-ancestor", published.local, local); err != nil {
				return "", fmt.Errorf("локальная ветка %s сменила исходную историю доски: %w", name, err)
			}
			// The published range already represents this local prefix.
			// Replay only the commits added while its push was in flight.
			if _, err := git("merge-base", "--is-ancestor", published.local, fork); err != nil {
				fork = published.local
			}
		}
		candidate := remote
		if fork != local {
			candidate, err = replay(root, git, fork, local, remote, limit)
			if err != nil {
				return "", err
			}
		}
		sent, out, pushErr, err := publish(root, git, push, branch, local, remote, candidate)
		if sent {
			published.local, published.remote = local, candidate
		}
		if errors.Is(err, errLocalAdvanced) {
			lastErr = err
			continue
		}
		if err != nil {
			return "", err
		}
		if pushErr == nil {
			message := ", запушено после обновления " + name
			return message, nil
		}
		if !RemoteAdvanced(out, branch, pushErr) {
			return "", pushErr
		}
		lastErr = pushErr
	}
	return "", fmt.Errorf("публикация доски: %s продолжает меняться: %w", name, lastErr)
}

var changedExpectedRef = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) but expected ([0-9a-f]{40}|[0-9a-f]{64})\b`)

// RemoteAdvanced identifies a push rejection caused by an updated branch.
func RemoteAdvanced(output, branch string, pushErr error) bool {
	rejected := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		if rejected || fields[0] != "!" || !strings.HasSuffix(fields[1], ":"+branch) {
			return false
		}
		switch fields[2] {
		case "[rejected] (fetch first)", "[rejected] (non-fast-forward)":
		case "[remote rejected] (failed to update ref)":
			// receive-pack can advertise the old SHA and discover the
			// concurrent update only when it tries to lock the branch.
			if pushErr == nil {
				return false
			}
			_, detail, found := strings.Cut(pushErr.Error(), "cannot lock ref '"+branch+"': is at ")
			match := changedExpectedRef.FindStringSubmatch(detail)
			if !found || match == nil || match[1] == match[2] {
				return false
			}
		default:
			return false
		}
		rejected = true
	}
	return rejected
}

func replay(root string, git func(...string) (string, error), fork, local, remote string, limit time.Duration) (string, error) {
	commits, err := git("rev-list", "--reverse", "--parents", fork+".."+local)
	if err != nil {
		return "", err
	}
	var toReplay []string
	for _, line := range strings.Split(commits, "\n") {
		item := strings.Fields(line)
		if len(item) != 2 {
			return "", fmt.Errorf("локальная история разошлась с origin: автоматический повтор допускает линейные коммиты доски")
		}
		files, err := gitrun.RunRaw(root, []string{"diff-tree", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", item[0]}, limit)
		if err != nil {
			return "", err
		}
		for _, file := range strings.Split(strings.TrimSuffix(files, "\x00"), "\x00") {
			if file != "" && !merged.BoardRel(file) {
				return "", fmt.Errorf("локальный коммит %s содержит изменения вне доски, обе вершины сохранены", item[0])
			}
		}
		toReplay = append(toReplay, item[0])
	}
	tree, _, cleanup, err := freshtree.Make(root, remote, freshtree.MergePrefix)
	if err != nil {
		return "", err
	}
	defer cleanup()
	stagedGit := func(args ...string) (string, error) { return gitrun.Run(tree, args, limit) }
	raw := func(args ...string) (string, error) { return gitrun.RunRaw(tree, args, limit) }
	for _, sha := range toReplay {
		if out, err := stagedGit("cherry-pick", "--keep-redundant-commits", sha); err != nil {
			if resolution := resolveBoardConflict(tree, raw, stagedGit); resolution != nil {
				return "", fmt.Errorf("коммит доски %s не перенесён, обе вершины сохранены: %w\n%s", sha, resolution, out)
			}
			if _, err := stagedGit("-c", "core.editor=true", "cherry-pick", "--continue"); err != nil {
				return "", err
			}
		}
	}
	return stagedGit("rev-parse", "HEAD")
}

var errLocalAdvanced = errors.New("локальный HEAD изменился во время публикации доски")

func publish(root string, git, push func(...string) (string, error), branch, local, remote, candidate string) (sent bool, pushOutput string, pushErr, err error) {
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return false, "", nil, err
	}
	prepared := prepareLocal(git, branch, local, candidate)
	closeErr := lock.Close()
	if prepared != nil {
		return false, "", nil, prepared
	}
	if closeErr != nil {
		return false, "", nil, closeErr
	}
	// Git hooks may call taskctl. Neither the initial push nor a retry runs
	// while the common board lock is held.
	if candidate != remote {
		if out, err := push("origin", candidate+":"+branch); err != nil {
			return false, out, err, nil
		}
	}
	lock, err = drafttx.Acquire(root)
	if err != nil {
		return true, "", nil, fmt.Errorf("доска опубликована, локальный замок недоступен: %w", err)
	}
	defer lock.Close()
	if err := prepareLocal(git, branch, local, candidate); err != nil {
		return true, "", nil, fmt.Errorf("доска опубликована, локальное дерево не обновлено: %w", err)
	}
	if _, err := git("read-tree", "-m", "-u", local, candidate); err != nil {
		return true, "", nil, fmt.Errorf("доска опубликована, локальное дерево не обновлено: %w", err)
	}
	if _, err := git("update-ref", branch, candidate, local); err != nil {
		_, rollbackErr := git("read-tree", "-m", "-u", candidate, local)
		if rollbackErr != nil {
			return true, "", nil, fmt.Errorf("локальная ветка изменилась, рабочее дерево требует сверки: %v; %w", err, rollbackErr)
		}
		return true, "", nil, fmt.Errorf("доска опубликована, локальная ветка изменилась: %w", err)
	}
	return true, "", nil, nil
}

func prepareLocal(git func(...string) (string, error), branch, local, candidate string) error {
	current, err := git("symbolic-ref", "--quiet", "HEAD")
	if err != nil || current != branch {
		return fmt.Errorf("рабочая ветка изменилась во время подготовки публикации доски")
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != local {
		return errLocalAdvanced
	}
	if _, err := git("read-tree", "--dry-run", "-m", "-u", local, candidate); err != nil {
		return fmt.Errorf("локальные правки мешают обновлению доски: %w", err)
	}
	_, err = git("update-ref", "refs/devkit/board-before-publish/"+local, local)
	return err
}
