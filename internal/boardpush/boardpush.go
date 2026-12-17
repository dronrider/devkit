// Package boardpush publishes board records on the shared main branch.
package boardpush

import (
	"fmt"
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
		return gitrun.RunRaw(root, append([]string{"push", "--porcelain"}, args...), limit)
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
	if err != nil || upstream != remoteRef || !branchMoved(out, branch) {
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
	local, err := git("rev-parse", branch)
	if err != nil {
		return "", err
	}
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := git("fetch", "origin", name); err != nil {
			return "", err
		}
		remote, err := git("rev-parse", remoteRef)
		if err != nil {
			return "", err
		}
		fork, err := git("merge-base", local, remote)
		if err != nil || fork == remote {
			return "", pushErr
		}
		candidate := remote
		if fork != local {
			candidate, err = replay(root, git, fork, local, remote, limit)
			if err != nil {
				return "", err
			}
		}
		out, pushErr, err = publish(root, git, push, branch, local, remote, candidate)
		if err != nil {
			return "", err
		}
		if pushErr == nil {
			return ", запушено после обновления " + name, nil
		}
		if !branchMoved(out, branch) {
			return "", pushErr
		}
	}
	return "", fmt.Errorf("origin/%s продолжает меняться: %w", name, pushErr)
}

func branchMoved(output, branch string) bool {
	rejected := false
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		if rejected || fields[0] != "!" || !strings.HasSuffix(fields[1], ":"+branch) ||
			(fields[2] != "[rejected] (fetch first)" && fields[2] != "[rejected] (non-fast-forward)") {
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

func publish(root string, git, push func(...string) (string, error), branch, local, remote, candidate string) (pushOutput string, pushErr, err error) {
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", nil, err
	}
	prepared := prepareLocal(git, branch, local, candidate)
	closeErr := lock.Close()
	if prepared != nil {
		return "", nil, prepared
	}
	if closeErr != nil {
		return "", nil, closeErr
	}
	// Git hooks may call taskctl. Neither the initial push nor a retry runs
	// while the common board lock is held.
	if candidate != remote {
		if out, err := push("origin", candidate+":"+branch); err != nil {
			return out, err, nil
		}
	}
	lock, err = drafttx.Acquire(root)
	if err != nil {
		return "", nil, fmt.Errorf("доска опубликована, локальный замок недоступен: %w", err)
	}
	defer lock.Close()
	if err := prepareLocal(git, branch, local, candidate); err != nil {
		return "", nil, fmt.Errorf("доска опубликована, локальное дерево не обновлено: %w", err)
	}
	if _, err := git("read-tree", "-m", "-u", local, candidate); err != nil {
		return "", nil, fmt.Errorf("доска опубликована, локальное дерево не обновлено: %w", err)
	}
	if _, err := git("update-ref", branch, candidate, local); err != nil {
		_, rollbackErr := git("read-tree", "-m", "-u", candidate, local)
		if rollbackErr != nil {
			return "", nil, fmt.Errorf("локальная ветка изменилась, рабочее дерево требует сверки: %v; %w", err, rollbackErr)
		}
		return "", nil, fmt.Errorf("доска опубликована, локальная ветка изменилась: %w", err)
	}
	return "", nil, nil
}

func prepareLocal(git func(...string) (string, error), branch, local, candidate string) error {
	head, err := git("rev-parse", "HEAD")
	if err != nil || head != local {
		return fmt.Errorf("локальный HEAD изменился во время подготовки публикации доски")
	}
	current, err := git("symbolic-ref", "--quiet", "HEAD")
	if err != nil || current != branch {
		return fmt.Errorf("рабочая ветка изменилась во время подготовки публикации доски")
	}
	if _, err := git("read-tree", "--dry-run", "-m", "-u", local, candidate); err != nil {
		return fmt.Errorf("локальные правки мешают обновлению доски: %w", err)
	}
	_, err = git("update-ref", "refs/devkit/board-before-publish/"+local, local)
	return err
}
