package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/publication"
)

// Квитанция доказывает принятие решения. Состав коммита проверяем отдельно.
// На копии доски повторяем расчёт от версии Git и сверяем результат с диском.
func prepareConfirmationPublicationRetry(root string, req draftproposal.ConfirmRequest, done confirmationPlan, opts CommitOpts, branch string) (changes []drafttx.Change, pendingRevision string, finalErr error) {
	if err := boardGuard(root, "draft prepared answer"); err != nil {
		return nil, "", err
	}
	if opts.originalDraftPath != "" && len(req.Snapshots) != 1 {
		return nil, "", fmt.Errorf("нужен один исходник для --original-draft")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer func() {
		if err := ctx.Err(); err != nil && !errors.Is(finalErr, err) {
			finalErr = errors.Join(finalErr, fmt.Errorf("подготовка повторной публикации прервана: %w", err))
		}
	}()
	staged, err := newStagingBoard(root)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if err := staged.Close(); err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("не удалось удалить временную копию доски: %w", err))
		}
	}()
	paths, targets, err := preparePublicationInputs(staged, req, done.Key, done.Results, opts.originalDraftPath)
	if err != nil {
		return nil, "", err
	}
	status, err := readPublicationGit(ctx, root, append([]string{"status", "--porcelain", "--untracked-files=all", "--"}, paths...)...)
	if err != nil {
		return nil, "", err
	}
	committed := status == ""
	base := "HEAD"
	if opts.Push {
		current, err := readPublicationGit(ctx, root, "symbolic-ref", "-q", "--short", "HEAD")
		if err != nil {
			return nil, "", err
		}
		if branch == "" || branch != current {
			return nil, "", fmt.Errorf("для публикации нужна локальная ветка")
		}
		tracking := "refs/remotes/origin/" + branch
		pending, err := readPublicationGit(ctx, root, "rev-list", "--count", tracking+"..HEAD")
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
	if err := restorePublicationBase(ctx, root, staged.root, base, targets); err != nil {
		return nil, "", err
	}
	expected, err := projectConfirmation(staged.root, root, req, false)
	if err != nil {
		return nil, "", fmt.Errorf("повторная публикация: %w", err)
	}
	if expected.Repeated || expected.Key != done.Key {
		return nil, "", fmt.Errorf("не удалось восстановить подтверждённый состав")
	}
	if !reflect.DeepEqual(expected.Results, done.Results) {
		return nil, "", fmt.Errorf("квитанции отличаются от подтверждения")
	}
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
		names, err := readPublicationGit(ctx, root, "diff", "--name-only", "HEAD^", "HEAD")
		if err != nil {
			return nil, "", err
		}
		for _, name := range strings.Split(names, "\n") {
			if !slices.ContainsFunc(changes, func(c drafttx.Change) bool { return c.Path == name }) {
				return nil, "", fmt.Errorf("посторонний файл в коммите: %s", name)
			}
		}
		revision, err := readPublicationGit(ctx, root, "rev-parse", "refs/heads/"+branch)
		return nil, revision, err
	}
	if err := checkPublicationIndex(ctx, root, changes); err != nil {
		return nil, "", err
	}
	return changes, "", nil
}

func checkPublicationIndex(ctx context.Context, root string, changes []drafttx.Change) error {
	for _, c := range changes {
		current, err := drafttx.Read(filepath.Join(root, c.Path))
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(current, c.After) {
			return fmt.Errorf("файл %s изменился до публикации", c.Path)
		}
		index, err := readPublicationGit(ctx, root, "diff", "--cached", "--name-only", "--", c.Path)
		if err != nil {
			return err
		}
		if index != "" {
			diff, err := readPublicationGit(ctx, root, "diff", "--name-only", "--", c.Path)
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

func restorePublicationBase(ctx context.Context, root, dir, base string, targets []string) error {
	limit, err := gitrun.Timeout()
	if err != nil {
		return err
	}
	for _, rel := range targets {
		tracked, err := readPublicationGit(ctx, root, "ls-tree", "--name-only", base, "--", rel)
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
		content, err := gitrun.RunRawEnvContext(ctx, root, []string{"show", base + ":" + rel}, nil, limit)
		if err != nil {
			return err
		}
		if err = os.WriteFile(path, []byte(content), 0644); err != nil {
			return err
		}
	}
	board, err := gitrun.RunRawEnvContext(ctx, root, []string{"show", base + ":" + boardPath("")}, nil, limit)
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
		if errors.Is(err, errConfirmationLockClose) {
			return err
		}
		return nil
	}
	refspec := "refs/heads/" + branch + ":refs/remotes/origin/" + branch
	if _, err := gitRun(root, "fetch", "--no-tags", "origin", refspec); err != nil {
		return fmt.Errorf("не удалось обновить origin/%s: %w", branch, err)
	}
	return nil
}

func commitRepeatedAnswer(root, message, destination string, changes []drafttx.Change) (string, error) {
	return publication.CommitSnapshot(root, message, destination, "", changes, nil)
}

func readPublicationGit(ctx context.Context, root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	out, err := gitrun.RunRawEnvContext(ctx, root, args, nil, limit)
	return strings.TrimSpace(out), err
}
