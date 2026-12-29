package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
)

func cliPublishesBoard() bool {
	dashboardWrite := os.Getenv("DEVKIT_BOARD_SYNC") == "1"
	if cliCommitFlags == nil {
		return dashboardWrite
	}
	enabled := func(name string) bool {
		f := cliCommitFlags.Lookup(name)
		return f != nil && f.Value.(flag.Getter).Get() == true
	}
	c := CommitOpts{Msg: cliCommitFlags.Lookup("m").Value.String(), Push: enabled("push")}
	return c.validate() == nil && !enabled("dry-run") && (dashboardWrite || c.Push)
}

func syncSharedBoard(root string) error {
	lock, err := acquirePublicationLock(root)
	if err != nil {
		return err
	}
	return lock.Close()
}

func acquirePublicationLock(root string) (*drafttx.Lock, error) {
	branch, originalHead, err := fetchBoardBranch(root)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		return acquireCLILock(root)
	}
	if err := recoverCatchup(root); err != nil {
		return nil, err
	}
	lock, err := acquireCLILock(root)
	if err != nil {
		return nil, err
	}
	return syncBoardBeforePublication(root, branch, originalHead, lock)
}

// Fetch before taking the board lock so an unavailable origin cannot stall
// readers and other commands for the duration of a network timeout.
func fetchBoardBranch(root string) (branch, head string, err error) {
	branch = headBranch(root)
	if branch != "main" && branch != "master" {
		return "", "", nil
	}
	remotes, err := gitRun(root, "remote")
	if err != nil {
		return "", "", fmt.Errorf("запись доски отложена: %w", err)
	}
	if !slices.Contains(strings.Fields(remotes), "origin") {
		return "", "", nil
	}
	head, err = gitRevParse(root, "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("запись доски отложена: %w", err)
	}
	refspec := "refs/heads/" + branch + ":refs/remotes/origin/" + branch
	if _, err := gitRun(root, "fetch", "--no-tags", "origin", refspec); err != nil {
		return "", "", fmt.Errorf("запись доски отложена: не удалось обновить origin/%s: %w", branch, err)
	}
	return branch, head, nil
}

// syncBoardBeforePublication takes ownership of lock and returns a lock on
// success. The external lease protects fast-forward without holding flock
// across Git hooks.
func syncBoardBeforePublication(root, branch, originalHead string, lock *drafttx.Lock) (*drafttx.Lock, error) {
	refuse := func(err error) (*drafttx.Lock, error) {
		return nil, errors.Join(fmt.Errorf("запись доски отложена: %w", err), lock.Close())
	}
	if headBranch(root) != branch || gitBusy(root) {
		return refuse(fmt.Errorf("ветка изменилась или в дереве идёт операция Git"))
	}
	target, err := gitRevParse(root, "refs/remotes/origin/"+branch)
	if err != nil {
		return refuse(fmt.Errorf("не прочитан origin/%s: %w", branch, err))
	}
	head, err := gitRevParse(root, "HEAD")
	if err != nil {
		return refuse(err)
	}
	raw, err := gitRun(root, "rev-list", "--left-right", "--count", head+"..."+target)
	if err != nil {
		return refuse(fmt.Errorf("не удалось сравнить %s с origin/%s: %w", branch, branch, err))
	}
	counts := strings.Fields(raw)
	if len(counts) != 2 {
		return refuse(fmt.Errorf("Git не вернул счётчики коммитов для %s и origin/%s", branch, branch))
	}
	ahead, aheadErr := strconv.Atoi(counts[0])
	behind, behindErr := strconv.Atoi(counts[1])
	if aheadErr != nil || behindErr != nil || ahead < 0 || behind < 0 {
		return refuse(fmt.Errorf("Git вернул неверные счётчики коммитов для %s и origin/%s", branch, branch))
	}
	if ahead > 0 && behind > 0 {
		return refuse(fmt.Errorf("%s нельзя обновить до origin/%s простым fast-forward", branch, branch))
	}
	if behind == 0 {
		if os.Getenv("DEVKIT_BOARD_SYNC") == "1" && head != originalHead {
			return refuse(fmt.Errorf("доска обновилась, повторите действие по свежей доске"))
		}
		return lock, nil
	}
	if !treeClean(root) {
		return refuse(fmt.Errorf("%s отстаёт от origin/%s, в дереве есть рабочие правки", branch, branch))
	}
	digest, err := catchupDocsDigest(root)
	if err != nil {
		return refuse(err)
	}
	_, lease, err := lock.BeginExternal("catchup:" + head + ":" + target + ":" + digest)
	if err != nil {
		return refuse(err)
	}
	if err := lock.Close(); err != nil {
		lease.Close()
		return nil, err
	}
	current, err := gitRevParse(root, "HEAD")
	if err != nil || current != head || headBranch(root) != branch || gitBusy(root) || !treeClean(root) {
		lease.Close()
		return nil, errors.Join(fmt.Errorf("запись доски отложена: состояние Git изменилось перед fast-forward"), recoverCatchup(root))
	}
	cmd := exec.Command("git", "-C", root, "merge", "--ff-only", target)
	cmd.ExtraFiles = []*os.File{lease}
	out, mergeErr := cmd.CombinedOutput()
	lease.Close()
	recoverErr := recoverCatchup(root)
	if mergeErr != nil {
		return nil, errors.Join(fmt.Errorf("запись доски отложена: не удалось подтянуть origin/%s: %w (%s)", branch, mergeErr, strings.TrimSpace(string(out))), recoverErr)
	}
	if recoverErr != nil {
		return nil, recoverErr
	}
	if os.Getenv("DEVKIT_BOARD_SYNC") == "1" {
		return nil, fmt.Errorf("запись доски отложена: доска обновилась, повторите действие по свежей доске")
	}
	return acquireCLILock(root)
}

type boardCommitSnapshot struct {
	base, branch string
	files        map[string]drafttx.Change
	changes      []drafttx.Change
}

func (c *CommitOpts) loadBoardForCommit(root, id string, withPlan bool) (*Board, error) {
	path := boardPath(root)
	if !c.cleanCommit {
		return LoadBoard(path)
	}
	if cliTx == nil {
		return nil, fmt.Errorf("коммит снимка доски требует замка записи")
	}
	branch := headBranch(root)
	if branch == "" {
		return nil, fmt.Errorf("для коммита снимка доски нужна локальная ветка")
	}
	base, err := gitRevParse(root, "HEAD")
	if err != nil {
		return nil, err
	}
	// Для возврата после отказа Git нужно подтвердить, что ветка не
	// двигалась. Проверяем наличие записи до первой правки на диске.
	last, err := gitRun(root, "reflog", "show", "-1", "--format=%H", "refs/heads/"+branch)
	if err != nil {
		return nil, fmt.Errorf("не удалось проверить reflog ветки %s: %w", branch, err)
	}
	if strings.TrimSpace(last) != base {
		return nil, fmt.Errorf("в reflog ветки %s нет записи о текущем коммите, проверьте git reflog show %s перед повтором --clean-commit", branch, branch)
	}
	paths := []string{boardPath(""), filepath.Join("docs", "tasks", id+".md")}
	if withPlan {
		path, err := plans.TaskPath(id)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	files := make(map[string]drafttx.Change, len(paths))
	for _, rel := range paths {
		image, err := drafttx.Read(filepath.Join(root, rel))
		if err != nil {
			return nil, err
		}
		files[rel] = drafttx.Change{Path: rel, Before: image, After: image}
	}
	before := files[boardPath("")].Before
	if !before.Exists {
		return nil, fmt.Errorf("файл доски %s исчез до записи", path)
	}
	args := []string{"status", "--porcelain", "--untracked-files=all", "--ignored", "--no-renames", "--"}
	status, err := gitRun(root, append(args, paths...)...)
	if err != nil {
		return nil, err
	}
	if status != "" {
		return nil, fmt.Errorf("сначала сохраните правки файлов доски:\n%s", status)
	}
	// Если индекс уже занят, не переносим этапы и не меняем статус строки.
	// При публикации CommitSnapshot всё равно берёт собственную блокировку.
	index, err := gitRun(root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return nil, err
	}
	lock := strings.TrimSuffix(index, "\n") + ".lock"
	for attempt := 1; ; attempt++ {
		_, err := os.Lstat(lock)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, err
		}
		if attempt == boardIndexAttempts {
			return nil, fmt.Errorf("индекс занят (%s), повторите команду после освобождения", lock)
		}
		time.Sleep(boardIndexPause)
	}
	c.cleanSnapshot = &boardCommitSnapshot{base: base, branch: branch, files: files}
	return parseLines(path, strings.Split(string(before.Data), "\n"))
}

func (s *boardCommitSnapshot) boardChange(b *Board) drafttx.Change {
	before := s.files[boardPath("")].After
	after := before
	after.Data = []byte(strings.Join(b.Lines, "\n"))
	return drafttx.Change{Path: boardPath(""), Before: before, After: after}
}

func (s *boardCommitSnapshot) install(root string, writes []drafttx.Change) error {
	if err := cliTx.Apply(root, writes); err != nil {
		return err
	}
	for _, change := range writes {
		file := s.files[change.Path]
		file.After = change.After
		s.files[change.Path] = file
	}
	return nil
}

func (s *boardCommitSnapshot) capture(root string, paths []string) error {
	for path, file := range s.files {
		actual, err := drafttx.Read(filepath.Join(root, path))
		if err != nil {
			return err
		}
		if !captureImageMatches(actual, file.After) {
			return fmt.Errorf("конфликт %s: файл изменён", path)
		}
	}
	for _, path := range paths {
		file, ok := s.files[path]
		if !ok {
			return fmt.Errorf("%s отсутствует в снимке операции", path)
		}
		s.changes = append(s.changes, file)
	}
	return nil
}

func (s *boardCommitSnapshot) rollback(root string, paths []string) error {
	var result error
	for _, path := range paths {
		file := s.files[path]
		if captureImageMatches(file.Before, file.After) {
			continue
		}
		change := drafttx.Change{Path: path, Before: file.After, After: file.Before}
		if err := cliTx.Apply(root, []drafttx.Change{change}); err != nil {
			result = errors.Join(result, fmt.Errorf("не удалось вернуть %s: %w", path, err))
		}
	}
	return result
}

func (s *boardCommitSnapshot) restoreRejected(root string) (finalErr error) {
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return err
	}
	defer func() { finalErr = errors.Join(finalErr, lock.Close()) }()
	head, err := gitRevParse(root, "HEAD")
	if err != nil {
		return err
	}
	if head != s.base || headBranch(root) != s.branch || gitBusy(root) {
		return fmt.Errorf("ветка или вершина изменилась, рабочие файлы сохранены")
	}
	reverse := make([]drafttx.Change, 0, len(s.files))
	for _, file := range s.files {
		reverse = append(reverse, drafttx.Change{Path: file.Path, Before: file.After, After: file.Before})
	}
	if err := lock.Apply(root, reverse); err != nil {
		return fmt.Errorf("рабочие файлы не возвращены после отказа публикации: %w", err)
	}
	return nil
}
