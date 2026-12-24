package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
)

// Квитанция доказывает принятие решения. Состав коммита проверяем отдельно.
// На копии доски повторяем расчёт от версии Git и сверяем результат с диском.
func prepareConfirmationPublicationRetry(root string, req draftproposal.ConfirmRequest, done confirmationPlan, opts CommitOpts, branch string) ([]drafttx.Change, string, error) {
	if err := boardGuard(root, "draft prepared answer"); err != nil {
		return nil, "", err
	}
	if opts.originalDraftPath != "" && len(req.Snapshots) != 1 {
		return nil, "", fmt.Errorf("нужен один исходник для --original-draft")
	}
	staged, err := newStagingBoard(root)
	if err != nil {
		return nil, "", err
	}
	defer staged.Close()
	paths, targets, err := preparePublicationInputs(staged, req, done.Key, done.Results, opts.originalDraftPath)
	if err != nil {
		return nil, "", err
	}
	status, err := gitRun(root, append([]string{"status", "--porcelain", "--untracked-files=all", "--"}, paths...)...)
	if err != nil {
		return nil, "", err
	}
	committed := status == ""
	base := "HEAD"
	if opts.Push {
		if branch == "" || branch != headBranch(root) {
			return nil, "", fmt.Errorf("для публикации нужна локальная ветка")
		}
		tracking := "refs/remotes/origin/" + branch
		pending, err := gitRun(root, "rev-list", "--count", tracking+"..HEAD")
		if err != nil {
			return nil, "", fmt.Errorf("не удалось сверить origin/%s: %w", branch, err)
		}
		if committed && pending == "0" {
			return nil, "", nil
		}
		if (committed && pending != "1") || (!committed && pending != "0") {
			return nil, "", fmt.Errorf("есть посторонние локальные коммиты")
		}
	}
	if committed {
		if !opts.Push {
			return nil, "", nil
		}
		base = "HEAD^"
	}
	if err := restorePublicationBase(root, staged.root, base, targets); err != nil {
		return nil, "", err
	}
	expected, err := projectConfirmation(staged.root, root, req)
	if err != nil {
		return nil, "", fmt.Errorf("повторная публикация: %w", err)
	}
	if expected.Repeated || expected.Key != done.Key {
		return nil, "", fmt.Errorf("не удалось восстановить подтверждённый состав")
	}
	if !reflect.DeepEqual(expected.Results, done.Results) {
		return nil, "", fmt.Errorf("квитанции отличаются от подтверждения")
	}
	var changes []drafttx.Change
	for _, change := range expected.Changes {
		if !slices.Contains(paths, change.Path) || !bytes.Equal(change.After.Data, staged.before[change.Path].Data) || change.After.Exists != staged.before[change.Path].Exists || change.After.Mode != staged.before[change.Path].Mode {
			return nil, "", fmt.Errorf("файл %s отличается от результата подтверждения", change.Path)
		}
		changes = append(changes, change)
	}
	for _, snap := range req.Snapshots {
		rel := draftRel(snap.Source)
		changes = append(changes, drafttx.Change{Path: rel, After: staged.before[rel]})
	}
	if committed {
		names, err := gitRun(root, "diff", "--name-only", "HEAD^", "HEAD")
		if err != nil {
			return nil, "", err
		}
		for _, name := range strings.Split(names, "\n") {
			if !slices.ContainsFunc(changes, func(c drafttx.Change) bool { return c.Path == name }) {
				return nil, "", fmt.Errorf("посторонний файл в коммите: %s", name)
			}
		}
		revision, err := gitRun(root, "rev-parse", "refs/heads/"+branch)
		return nil, revision, err
	}
	if err := checkPublicationIndex(root, changes); err != nil {
		return nil, "", err
	}
	return changes, "", nil
}

func checkPublicationIndex(root string, changes []drafttx.Change) error {
	for _, c := range changes {
		current, err := drafttx.Read(filepath.Join(root, c.Path))
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, c.After) {
			return fmt.Errorf("файл %s изменился до публикации", c.Path)
		}
		index, err := gitRun(root, "diff", "--cached", "--name-only", "--", c.Path)
		if err != nil {
			return err
		}
		if index != "" {
			diff, err := gitRun(root, "diff", "--name-only", "--", c.Path)
			if err != nil {
				return err
			}
			if diff != "" {
				return fmt.Errorf("в индексе другая версия %s", c.Path)
			}
		}
	}
	return nil
}

func preparePublicationInputs(staged *stagingBoard, req draftproposal.ConfirmRequest, key string, receipts []draftproposal.Receipt, originalPath string) ([]string, []string, error) {
	var paths []string
	var targets []string
	for _, snap := range req.Snapshots {
		source := snap.Source
		state, err := draftproposal.Load(staged.root, source, staged.before[draftRel(source)].Data)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range state.Proposals {
			if p.Result == nil || p.Result.Key != key {
				continue
			}
			if p.Target != "" && !idRe.MatchString(p.Target) {
				return nil, nil, fmt.Errorf("неверная цель %s", p.Target)
			}
			targets = append(targets, preparedTargetPaths("", p)...)
			if p.Outcome == "defer" && p.Target == "" && len(p.Result.IDs) == 1 && idRe.MatchString(p.Result.IDs[0]) {
				targets = append(targets, draftRel(p.Result.IDs[0]))
			}
		}
		if err := restoreAcceptedSource(staged.root, source, key, originalPath, state); err != nil {
			return nil, nil, err
		}
		paths = append(paths, draftRel(source), draftproposal.PreparedRel(source))
	}
	for _, r := range receipts {
		if r.Outcome != "add" {
			continue
		}
		if len(r.IDs) != 1 || !idRe.MatchString(r.IDs[0]) {
			return nil, nil, fmt.Errorf("нет номера задачи у %s", r.Proposal)
		}
		if err := os.Remove(taskFilePath(staged.root, r.IDs[0])); err != nil {
			return nil, nil, err
		}
		paths = append(paths, taskFilePath("", r.IDs[0]))
	}
	paths = append(paths, targets...)
	paths = append(paths, boardPath(""))
	return paths, targets, nil
}

func restorePublicationBase(root, dir, base string, targets []string) error {
	limit, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	for _, rel := range targets {
		tracked, err := gitRun(root, "ls-tree", "--name-only", base, "--", rel)
		if err != nil {
			return err
		}
		path := filepath.Join(dir, rel)
		if tracked == "" {
			if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		content, err := gitrun.RunRaw(root, []string{"show", base + ":" + rel}, limit)
		if err != nil {
			return err
		}
		if err = os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	board, err := gitrun.RunRaw(root, []string{"show", base + ":" + boardPath("")}, limit)
	if err != nil {
		return err
	}
	if err = os.WriteFile(boardPath(dir), []byte(board), 0644); err != nil {
		return err
	}
	return nil
}

// На временной доске снимаем только решения этого ответа. При расчёте
// заново проверяется показанный снимок, затем сверяется история целиком.
func restoreAcceptedSource(dir, source, key, originalPath string, state draftproposal.State) error {
	path := draftPath(dir, source)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if originalPath != "" {
		raw, err := os.ReadFile(originalPath)
		if err != nil {
			return err
		}
		if strings.NewReplacer("\u2013", "-", "\u00d7", "*").Replace(string(raw)) != string(data) {
			return fmt.Errorf("исходник %s изменён", source)
		}
		if err = os.WriteFile(path, raw, 0644); err != nil {
			return err
		}
	}
	for i, p := range state.Proposals {
		if p.Result == nil || p.Result.Key != key {
			continue
		}
		state.Proposals[i].Status = ""
		state.Proposals[i].Result = nil
	}
	state.State = "active"
	state.Receipts = slices.DeleteFunc(state.Receipts, func(r draftproposal.Receipt) bool { return r.Key == key })
	return draftproposal.SavePrepared(dir, source, state)
}

// Повтор завершает публикацию именно в origin. Ветка может следить за другим
// репозиторием, а push.default может выбирать сразу несколько веток.
func pushRecoveredBoard(root, branch, revision string) (string, error) {
	if branch == "" {
		return "", fmt.Errorf("для публикации нужна локальная ветка")
	}
	ref := "refs/heads/" + branch
	parent, err := gitRun(root, "rev-parse", revision+"^")
	if err != nil {
		return "", err
	}
	remote, err := gitRun(root, "rev-parse", "refs/remotes/origin/"+branch)
	if err != nil {
		return "", err
	}
	if parent != remote {
		return "", fmt.Errorf("коммит публикации не продолжает origin/%s", branch)
	}
	if _, err = gitRun(root, "push", "origin", revision+":"+ref); err != nil {
		return "", err
	}
	pushRecoveredBoardMessage := ", запушено в origin/" + branch
	return pushRecoveredBoardMessage, nil
}

// Для main и master сам вход CLI обновляет доску через syncSharedBoard.
// Остальные ветки сверяем до захвата общего замка, только для повтора.
func refreshRetryBranch(root, branch string, request draftproposal.ConfirmRequest) error {
	if branch == "" || branch == "main" || branch == "master" {
		return nil
	}
	if _, err := preparedChatRepeated(root, request); err != nil {
		return nil
	}
	refspec := "refs/heads/" + branch + ":refs/remotes/origin/" + branch
	if _, err := gitRun(root, "fetch", "--no-tags", "origin", refspec); err != nil {
		return fmt.Errorf("не удалось обновить origin/%s: %w", branch, err)
	}
	return nil
}

// Коммит с перечнем путей перечитывает рабочие файлы. Собираем отдельный
// индекс из проверенных объектов Git, оставляя поздние правки на диске.
func commitRepeatedAnswer(root, message, destination string, changes []drafttx.Change) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "taskctl-publication-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	ref := "HEAD"
	if destination != "" {
		ref = "refs/heads/" + destination
	}
	base, err := gitRun(root, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	if _, err = gitrun.RunRawEnv(root, []string{"read-tree", base}, env, limit); err != nil {
		return "", err
	}
	for _, change := range changes {
		args := []string{"update-index", "--force-remove", "--", change.Path}
		if change.After.Exists {
			hash, err := gitrun.RunInput(root, []string{"hash-object", "-w", "--stdin"}, bytes.NewReader(change.After.Data), limit)
			if err != nil {
				return "", err
			}
			mode := "100644"
			if change.After.Mode&0100 != 0 {
				mode = "100755"
			}
			args = []string{"update-index", "--add", "--cacheinfo", mode, strings.TrimSpace(hash), change.Path}
		}
		if _, err = gitrun.RunRawEnv(root, args, env, limit); err != nil {
			return "", err
		}
	}
	tree, err := gitrun.RunRawEnv(root, []string{"write-tree"}, env, limit)
	if err != nil {
		return "", err
	}
	// Keep git switch out until the real index is installed. Prepare its
	// two-tree merge before committing, so conflicting staged edits abort early.
	index, err := gitRun(root, "rev-parse", "--path-format=absolute", "--git-path", "index")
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
	defer func() {
		if !installed {
			os.Remove(path)
		}
	}()
	if err := lock.Close(); err != nil {
		return "", err
	}
	if destination != "" && headBranch(root) != destination {
		return "", fmt.Errorf("ветка сменилась до коммита разбора")
	}
	current, err := os.ReadFile(index)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, current, info.Mode().Perm()); err != nil {
		return "", err
	}
	args := []string{"read-tree", "-i", "-m", base, strings.TrimSpace(tree)}
	if _, err = gitrun.RunRawEnv(root, args, []string{"GIT_INDEX_FILE=" + path}, limit); err != nil {
		return "", err
	}
	if _, err = gitrun.RunRawEnv(root, []string{"commit", "-m", message}, env, limit); err != nil {
		return "", err
	}
	head, err := gitRun(root, "log", "-1", "--format=%H %T %P", ref, "--")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(head)
	if len(fields) != 3 || fields[1] != strings.TrimSpace(tree) || fields[2] != base {
		return "", fmt.Errorf("состав или основание коммита изменились при публикации")
	}
	if err := os.Rename(path, index); err != nil {
		return "", fmt.Errorf("коммит %s создан, индекс не обновлён: %w", fields[0], err)
	}
	installed = true
	return fields[0], nil
}
