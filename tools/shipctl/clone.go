package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
)

func checkChat(chat, id string) (string, error) {
	client := os.Getenv("CODEX_THREAD_ID")
	if client == "" || os.Getenv("DEVKIT_RUN_DEPTH") != "" || os.Getenv("DEVKIT_TASK_HEAD_SESSION") != "" {
		return "", fmt.Errorf("укажите исходный проект из корневого чата Codex")
	}
	check := exec.Command("agentctl", "-C", chat, "codex", "check-link", id)
	data, err := check.CombinedOutput()
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("проверьте исходный ход в %s: %s (%v)", chat, strings.TrimSpace(string(data)), err)
	}
	return client, nil
}

func checkBase(a, b, id string) error {
	base, err := git(a, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	tip, err := git(b, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if base != tip {
		return fmt.Errorf("разные исходные версии. Сверьте HEAD обеих копий %s", id)
	}
	plan, err := plans.TaskPath(id)
	if err != nil {
		return err
	}
	for _, root := range []string{a, b} {
		if _, err := os.Lstat(filepath.Join(root, plan)); !os.IsNotExist(err) {
			return fmt.Errorf("в %s уже есть снимок %s. Сверьте исходный запуск, повторно брать задачу нельзя", root, id)
		}
		out, err := git(root, "status", "--porcelain", "--", "docs/TASKS.md", "docs/tasks/"+id+".md", ".devkit/plans")
		if err != nil || out != "" {
			return fmt.Errorf("сверьте местные правки доски и плана в %s: %s", root, out)
		}
		board, err := loadBoard(root)
		if err != nil {
			return err
		}
		if board.sectOf(id) != "backlog" {
			return fmt.Errorf("проверьте исходную строку %s в Backlog %s", id, root)
		}
		if err := continuation.CheckFree(stage.Home(), root, id); err != nil {
			return err
		}
	}
	return nil
}

func startClone(b, from string, p StartParams) (string, error) {
	a, err := tasklink.Canonical(plans.BoardRoot(from))
	if err != nil {
		return "", err
	}
	b, err = tasklink.Canonical(b)
	if err != nil {
		return "", err
	}
	p.ID = strings.ToUpper(p.ID)
	session, err := checkChat(a, p.ID)
	if err != nil {
		return "", err
	}
	if a == b {
		return "", fmt.Errorf("у связанных деревьев общий проект. Выполните обычный shipctl start %s", p.ID)
	}
	if p.Push {
		return "", fmt.Errorf("сначала свяжите копии без --push")
	}
	first, second := a, b
	if first > second {
		first, second = second, first
	}
	release, err := tasklink.Acquire(first, p.ID)
	if err != nil {
		return "", err
	}
	defer release()
	unlock, err := tasklink.Acquire(second, p.ID)
	if err != nil {
		return "", err
	}
	defer unlock()
	link, err := reserveClone(a, b, p.ID, session)
	if err != nil {
		return "", err
	}
	if err := link.CheckIdentity(a); err != nil {
		return "", err
	}
	if err := link.CheckIdentity(b); err != nil {
		return "", err
	}
	if link.Snapshot != "" {
		if err := link.Match(b); err != nil {
			return "", err
		}
	}
	if link.Snapshot == "" {
		p.CloneToken = link.Token
		if err := link.CheckStart(); err != nil {
			return "", err
		}
		if _, err := cmdStart(b, p); err != nil {
			return "", err
		}
		if err := link.Activate(); err != nil {
			return "", err
		}
	}
	message, err := bindCodexStart(a, p.ID)
	if err != nil {
		return "", err
	}
	if message == "" {
		return "", fmt.Errorf("сверьте привязку в исходном чате %s", a)
	}
	wt, err := taskWorktree(b, p.ID)
	if err != nil || wt == nil {
		return "", fmt.Errorf("проверьте рабочее дерево %s в %s", p.ID, b)
	}
	return fmt.Sprintf("%s в %s. Продолжайте в %s. Для возврата после переноса ветки и коммита доски выполните shipctl -C %q handback %s --from %q.%s", p.ID, b, wt.Path, a, p.ID, b, message), nil
}

func reserveClone(a, b, id, session string) (tasklink.Link, error) {
	first, second := a, b
	if first > second {
		first, second = second, first
	}
	for _, root := range []string{first, second} {
		release, err := tasklink.TryBoardFence(root)
		if err != nil {
			return tasklink.Link{}, fmt.Errorf("повторите старт после завершения записи доски %s: %w", root, err)
		}
		defer release()
	}
	for _, root := range []string{first, second} {
		guard, err := taskstate.TryAcquire(stage.Home(), root, id)
		if err != nil {
			return tasklink.Link{}, err
		}
		defer guard.Close()
	}
	for _, root := range []string{first, second} {
		board, err := drafttx.TryAcquireSnapshot(root)
		if err != nil {
			return tasklink.Link{}, err
		}
		if board != nil {
			defer board.Close()
		}
	}
	exists, err := tasklink.Exists(a, id)
	if err != nil {
		return tasklink.Link{}, err
	}
	if !exists {
		if err := checkBase(a, b, id); err != nil {
			return tasklink.Link{}, err
		}
	}
	return tasklink.Prepare(a, b, id, session)
}

func handback(chat, from, id string) (string, error) {
	if from == "" {
		return "", fmt.Errorf("укажите рабочую копию через --from")
	}
	id = strings.ToUpper(id)
	a, err := tasklink.Canonical(chat)
	if err != nil {
		return "", err
	}
	b, err := tasklink.Canonical(plans.BoardRoot(from))
	if err != nil {
		return "", err
	}
	session, err := checkChat(a, id)
	if err != nil {
		return "", err
	}
	release, err := tasklink.Acquire(a, id)
	if err != nil {
		return "", err
	}
	defer release()
	guard, err := taskstate.TryAcquire(stage.Home(), a, id)
	if err != nil {
		return "", err
	}
	defer guard.Close()
	link, err := tasklink.Lookup(a, id)
	if err != nil {
		return "", err
	}
	if link == nil || link.Chat.Root != a || link.Clone.Root != b {
		return "", fmt.Errorf("нет подтверждённой связи %s с этой копией. Сверьте исходный start --from", id)
	}
	if err := continuation.CheckReturn(*link, session); err != nil {
		return "", err
	}
	if err := link.CheckIdentity(b); err != nil {
		return "", err
	}
	if link.Returned {
		return "Возврат " + id + " уже записан в исходном запуске.", nil
	}
	if err := link.Match(a); err != nil {
		return "", err
	}
	if err := verifyBranch(a, b, id); err != nil {
		return "", err
	}
	if err := publication.ReturnQuestion(*link); err != nil {
		return "", err
	}
	return fmt.Sprintf("Задача %s возвращена в %s, запуск %s. Сверьте agentctl plan next %s.", id, a, link.RunID, id), nil
}

func verifyBranch(a, b, id string) error {
	tree, err := taskWorktree(b, id)
	if err != nil {
		return err
	}
	if tree == nil {
		var version string
		for _, root := range []string{a, b} {
			doc, err := os.ReadFile(filepath.Join(root, "docs", "tasks", id+".md"))
			if err != nil {
				return err
			}
			shas := taskform.LatestMergedShas(string(doc))
			if len(shas) == 0 {
				return fmt.Errorf("сверьте ветку или запись слияния %s в %s", id, root)
			}
			head, err := git(root, "rev-parse", "--verify", shas[0]+"^{commit}")
			if err != nil || version != "" && head != version {
				return fmt.Errorf("сверьте версии слияния %s в обеих копиях", id)
			}
			if _, err := git(root, "merge-base", "--is-ancestor", head, "HEAD"); err != nil {
				return fmt.Errorf("задача %s отсутствует в текущей ветке %s", id, root)
			}
			version = head
		}
		return nil
	}
	target, err := taskWorktree(a, id)
	if err != nil {
		return err
	}
	if target == nil || target.Branch != tree.Branch {
		return fmt.Errorf("перенесите ветку %s и подключите её через git worktree add в %s", tree.Branch, a)
	}
	left, err := git(tree.Path, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	right, err := git(target.Path, "rev-parse", "HEAD")
	if err != nil || left != right {
		return fmt.Errorf("сверьте вершины %s в обеих копиях", tree.Branch)
	}
	for _, root := range []string{tree.Path, target.Path} {
		got, err := trace.TreeSubject(root)
		if err != nil {
			return err
		}
		want, err := trace.CommittedSubject(root, "HEAD")
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("проверяемое дерево %s отличается от HEAD. Сохраните изменения в ветке и повторите возврат", root)
		}
	}
	return nil
}
