package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/release"
	"github.com/dronrider/devkit/internal/taskform"
)

func pendingPublication(root, main string) (*publication.Record, error) {
	all, err := publication.ForBranch(root, "refs/heads/"+main)
	if err != nil {
		return nil, err
	}
	deployed, _ := git(root, "rev-parse", "--verify", deployTag+"^{commit}")
	revert, err := readVerifiedRevert(root)
	if err != nil {
		return nil, err
	}
	var pending *publication.Record
	for _, p := range all {
		if p.State != "confirmed" || p.Kind == publication.BoardOnly {
			continue
		}
		attempt, err := release.Read(root, p)
		if err != nil {
			return nil, err
		}
		if attempt != nil && attempt.Complete {
			continue
		}
		if attempt == nil && deployed != "" {
			if _, err := git(root, "merge-base", "--is-ancestor", p.PublishedSHA, deployed); err == nil {
				continue
			}
		}
		if revert != nil && revert.matchesSnapshot(p.Snapshot) {
			return nil, fmt.Errorf("публикация проверенной компенсации %s. %s", p.PublishedSHA, revert.resumeHint())
		}
		if release.IsRevertMode(p.ReleaseMode) {
			continue
		}

		if pending != nil {
			if _, err := git(root, "merge-base", "--is-ancestor", p.PublishedSHA, pending.PublishedSHA); err != nil {
				if _, err := git(root, "merge-base", "--is-ancestor", pending.PublishedSHA, p.PublishedSHA); err != nil {
					return nil, fmt.Errorf("несвязанные публикации %s и %s ждут сверки", pending.ID, p.ID)
				}
				continue
			}
		}
		pending = &p
	}
	return pending, nil
}

func cmdDeploy(root, id string) (string, error) {
	if !touchIDRe.MatchString(id) {
		return "", fmt.Errorf("нужен ID задачи")
	}
	root, _, err := primaryRoot(root)
	if err != nil {
		return "", err
	}
	if corpActive(root) {
		return "", corpRefused("deploy")
	}
	unlock, err := acquireLock(root, lockWho("deploy", id))
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := guardAttempt(root); err != nil {
		return "", err
	}
	main, err := preflightMain(root)
	if err != nil {
		return "", err
	}
	if err := syncDeployTag(root); err != nil {
		return "", err
	}

	if err := publication.Recover(root, "refs/heads/"+main); err != nil {
		return "", err
	}
	shas := taskform.LatestMergedShas(readTaskDoc(root, id))
	if len(shas) == 0 {
		return "", fmt.Errorf("%s: нет зафиксированного слияния задачи", id)
	}
	sha, err := git(root, "rev-parse", "--verify", shas[0]+"^{commit}")
	if err != nil {
		return "", err
	}
	p, err := publication.FindForTask(root, id, sha)
	if err != nil {
		return "", err
	}
	if p == nil {
		return "", fmt.Errorf("%s: нет подтверждённой публикации версии %s, продолжить через shipctl push", id, sha)
	}
	if p.Kind != publication.BoardOnly && !slices.ContainsFunc(p.Tasks, func(t publication.Task) bool { return t.ID == id }) {
		return "", fmt.Errorf("%s не входит в сохранённый состав публикации %s", id, p.ID)
	}
	if release.IsRevertMode(p.ReleaseMode) {
		return "", fmt.Errorf("публикация относится к откату %s. Проверенная компенсация продолжается через shipctl revert %s --resume", p.PublishedSHA, id)
	}

	pending, err := pendingPublication(root, main)
	if err != nil {
		return "", err
	}
	if pending != nil && p.Kind != publication.BoardOnly && pending.ID != p.ID {
		current, err := release.Read(root, *p)
		if err != nil {
			return "", err
		}
		if current == nil || !current.Complete {
			return "", fmt.Errorf("сначала завершить выпуск %s (%s): shipctl ship", pending.ID, pending.PublishedSHA)
		}
	}
	return releasePublication(root, main, *p, ShipParams{})
}

func newPublishedAttempt(root string, p publication.Record) (release.Attempt, error) {
	a := release.New(p)
	if p.Kind == publication.BoardOnly {
		a.Skip = "публикация содержит только правки доски"
		return a, nil
	}
	apps := p.Apps
	if len(apps) == 0 {
		paths, err := mergeRangePaths(root, p.BaseSHA, p.PublishedSHA)
		if err != nil {
			return a, err
		}
		if len(nonDocsPaths(paths)) == 0 {
			a.Skip = "опубликованный диапазон не меняет приложение"
			return a, nil
		}
		return a, fmt.Errorf("публикация %s с кодом не содержит состава приложений", p.ID)
	}
	mode := p.ReleaseMode
	if mode == "" {
		mode = release.ByPush
	}
	if mode != release.ByPush && mode != release.ByCommand {
		return a, fmt.Errorf("неизвестный способ выпуска в публикации %s", p.ID)
	}
	for _, name := range apps {
		a.Apps = append(a.Apps, release.App{Name: name, Mode: mode, State: release.Ready})
	}
	return a, nil
}

func publishedTaskScope(root string, p publication.Record) ([]publication.Task, error) {
	var tasks []publication.Task
	for _, task := range p.Tasks {
		if len(task.Apps) != 0 {
			tasks = append(tasks, task)
			continue
		}
		// A board commit in the same push can mention a task that never merged.
		shas, err := latestMergedShasAt(root, p.PublishedSHA, task.ID)
		if err != nil {
			return nil, err
		}
		for _, sha := range shas {
			full, err := git(root, "rev-parse", "--verify", sha+"^{commit}")
			if err == nil && full == task.MergeSHA {
				tasks = append(tasks, task)
				break
			}
		}
	}
	return tasks, nil
}

func releasePublication(root, main string, p publication.Record, params ShipParams) (string, error) {
	cfg, err := loadDeployConfig(root)
	if err != nil {
		return "", err
	}
	previous, err := release.Read(root, p)
	if err != nil {
		return "", err
	}
	if previous != nil && previous.Complete {
		return publishedReleaseLine(p, previous), nil
	}
	a := release.New(p)
	if previous == nil {
		if p.Kind != publication.BoardOnly {
			if tag, err := git(root, "rev-parse", "--verify", deployTag+"^{commit}"); err == nil {
				if _, err := git(root, "merge-base", "--is-ancestor", p.PublishedSHA, tag); err == nil {
					return "", fmt.Errorf("deployed уже включает %s, запись выпуска отсутствует; сверить прежний выпуск", p.PublishedSHA)
				}
			}
		}
		a, err = newPublishedAttempt(root, p)
		if err != nil {
			return "", err
		}
	} else {
		a = *previous
	}
	if p.ReleaseMode == "" && !releaseByPush(cfg) {
		for i := range a.Apps {
			app := &a.Apps[i]
			if app.State != release.Confirmed && releaseCommand(cfg, app.Name, params.Deploy) != "" {
				app.Mode, app.State = release.ByCommand, release.Starting
			}
		}
	}

	if params.Deploy != "" && slices.ContainsFunc(a.Apps, func(app release.App) bool { return app.Mode == release.ByPush }) {
		return "", fmt.Errorf("публикация %s запускает выпуск по пушу, проверка берётся из deploy_check", p.ID)
	}
	if a.Skip != "" && p.Kind == publication.BoardOnly {
		a.Complete = true
		return publishedReleaseLine(p, &a), release.Save(root, p, a)
	}
	tasks, err := publishedTaskScope(root, p)
	if err != nil {
		return "", err
	}
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.ID)
	}
	if previous == nil || slices.ContainsFunc(a.Apps, func(app release.App) bool { return app.State != release.Confirmed }) {
		if err := publishedPreflight(root, main, p.ID, tasks, ids); err != nil {
			return "", err
		}
	}
	var confirmed []string
	for i := range a.Apps {
		if a.Apps[i].State != release.Confirmed {
			if err := advancePublishedApp(root, p, &a, i, cfg, params.Deploy); err != nil {
				if len(confirmed) > 0 {
					return "", fmt.Errorf("%w\nуже выкачены: %s", err, strings.Join(confirmed, ", "))
				}
				return "", err
			}
		}
		confirmed = append(confirmed, a.Apps[i].Name)
	}
	if err := release.Save(root, p, a); err != nil {
		return "", err
	}
	moved, err := finishPublishedRelease(root, main, p, tasks, ids, a.Skip == "", params.Push || cfg.Autonomous)
	if err != nil {
		return "", err
	}
	a.Complete = true
	if err := release.Save(root, p, a); err != nil {
		return "", err
	}
	msg := publishedReleaseLine(p, &a)
	if len(moved) > 0 {
		msg += "\nв Check: " + strings.Join(moved, ", ")
		if params.Drain && cfg.Autonomous {
			if note := checkRunNote(root, moved); note != "" {
				msg += "\n" + note
			}
		}
		if b, err := loadBoard(root); err == nil {
			if advice := nextAfterShipment(root, b, moved); advice != "" {
				msg += "\n" + advice
			}
		}
	}
	return msg, nil
}

func publishedPreflight(root, main, publicationID string, tasks []publication.Task, ids []string) error {
	branch, err := git(root, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch != main {
		return fmt.Errorf("для завершения выпуска основной чекаут должен быть на %s", main)
	}
	if err := requireCleanShip(root, ids); err != nil {
		return err
	}
	b, err := loadBoard(root)
	if err != nil {
		return err
	}
	busy, err := checkQueue(root, main, b)
	if err != nil {
		return err
	}
	if len(busy) > 0 {
		return fmt.Errorf("выпуск ждёт проверки %s", strings.Join(busy, ", "))
	}
	moving, err := tasksToCheck(root, b, publicationID, tasks)
	if err != nil {
		return err
	}
	for _, id := range moving {
		if err := failureGate(b, id); err != nil {
			return err
		}
		if err := taskMoveGate(root, id); err != nil {
			return fmt.Errorf("%s: ворота перевода в Check: %w", id, err)
		}
	}
	return nil
}

// The course used deploy as a read-only observer before deploy_check existed.
func legacyActionsObserver(cfg deployConfig) bool {
	args := strings.Fields(cfg.Deploy)
	return len(args) == 2 && args[0] == "bash" &&
		(args[1] == "deploy/wait-for-actions.sh" || args[1] == "./deploy/wait-for-actions.sh")
}

func releaseByPush(cfg deployConfig) bool {
	return cfg.OnPush || legacyActionsObserver(cfg)
}

func releaseCommand(cfg deployConfig, name, override string) string {
	if override != "" {
		return override
	}
	for _, component := range cfg.Components {
		if component.Name == name {
			return component.Command
		}
	}
	return cfg.Deploy
}

func pinnedDeployCommand(checkout, command string) (string, error) {
	if strings.TrimSpace(command) != "devkitctl build" {
		return command, nil
	}
	tree, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		return "", err
	}
	marker := filepath.Join(tree, "tools", "shipctl", "go.mod")
	resolved, err := filepath.EvalSymlinks(marker)
	if os.IsNotExist(err) {
		return command, nil
	}
	if err != nil {
		return "", err
	}
	if resolved != marker {
		return command, nil
	}
	module, err := os.ReadFile(marker)
	if err != nil {
		return "", err
	}
	header, _, _ := strings.Cut(string(module), "\n")
	if strings.TrimSpace(header) != "module github.com/dronrider/devkit/tools/shipctl" {
		return command, nil
	}
	const entry = "tools/devkitctl/devkitctl.py"
	path := filepath.Join(tree, entry)
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || actual != path {
		return "", fmt.Errorf("для сборки devkit нужен %s из опубликованного дерева", entry)
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("для сборки devkit в опубликованном дереве нужен обычный файл %s", entry)
	}
	return "python3 ./" + entry + " build", nil
}

const releaseAbsentExit = 3

func releaseAbsent(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == releaseAbsentExit
}

func advancePublishedApp(root string, p publication.Record, a *release.Attempt, i int, cfg deployConfig, flag string) error {
	app := &a.Apps[i]
	check := cfg.Check
	if legacyActionsObserver(cfg) && flag == "" {
		app.Mode = release.ByPush
		if check == "" {
			check = cfg.Deploy
		}
	}
	saveFailure := func(reason string) error {
		app.Reason = reason
		if err := release.Save(root, p, *a); err != nil {
			return fmt.Errorf("выпуск %s (%s): %s; сохранить результат: %w", app.Name, p.PublishedSHA, reason, err)
		}
		hint := "повторить проверку: shipctl ship"
		if release.IsRevertMode(p.ReleaseMode) {
			hint = "сверить выпуск отката"
			if r, err := readVerifiedRevert(root); err == nil && r != nil && r.matchesSnapshot(p.Snapshot) {
				hint = "повторить проверку: shipctl revert " + r.ID + " --resume"
			}
		}
		return fmt.Errorf("выпуск %s (%s): %s; %s", app.Name, p.PublishedSHA, reason, hint)
	}
	fail := func(reason, command, out string, timedOut bool, err error) error {
		if timedOut {
			_, full := deployProblem(command, true, cfg.Timeout)
			reason = "таймаут: " + full + ". Итог на стенде неизвестен"
		}
		if message := releaseOutput(root, out); message != "" {
			reason += ": " + message
		}
		return fmt.Errorf("компонент %s упал: %w: %w", app.Name, saveFailure(reason), err)
	}

	var files []*os.File
	if app.Mode == release.ByCommand {
		lease, err := release.CommandLease(root, p)
		if errors.Is(err, release.ErrCommandActive) {
			return saveFailure(err.Error())
		}
		if err != nil {
			return err
		}
		defer lease.Close()
		files = append(files, lease)
	}
	start := app.Mode == release.ByCommand && app.State == release.Ready
	if !start && check == "" {
		return saveFailure("исход выпуска требует сверки, настройте команду deploy_check")
	}

	dir, err := os.MkdirTemp("", "ship-published-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	checkout := filepath.Join(dir, "tree")
	if out, err := git(root, "-c", "core.hooksPath=/dev/null", "worktree", "add", "--detach", checkout, p.PublishedSHA); err != nil {
		return fmt.Errorf("закрепить дерево выпуска %s: %w (%s)", p.PublishedSHA, err, out)
	}
	defer git(root, "worktree", "remove", "--force", checkout)

	app.State, app.Reason = release.Starting, ""
	if err := release.Save(root, p, *a); err != nil {
		return err
	}
	env := append(os.Environ(), "DEVKIT_PUBLISHED_SHA="+p.PublishedSHA, "DEVKIT_PUBLICATION_ID="+p.ID,
		"DEVKIT_DEPLOY_APP="+app.Name, "DEVKIT_PROJECT_ROOT="+root)
	if !start {
		out, timedOut, err := runShellLimit(checkout, check, cfg.Timeout, env, files...)
		switch {
		case err == nil:
			app.State = release.Confirmed
			return release.Save(root, p, *a)
		case app.Mode != release.ByCommand || timedOut || !releaseAbsent(err):
			return fail("команда сверки завершилась ошибкой, итог выпуска не подтверждён", check, out, timedOut, err)
		}
	}
	command := releaseCommand(cfg, app.Name, flag)
	if command == "" {
		if start {
			app.State = release.Ready
		}
		return saveFailure("команда deploy не задана")
	}
	command, err = pinnedDeployCommand(checkout, command)
	if err != nil {
		if start {
			app.State = release.Ready
		}
		return saveFailure(err.Error())
	}
	out, timedOut, err := runShellLimit(checkout, command, cfg.Timeout, env, files...)
	if err != nil {
		return fail("команда выпуска завершилась ошибкой, итог на стенде неизвестен", command, out, timedOut, err)
	}
	if check != "" {
		out, timedOut, err = runShellLimit(checkout, check, cfg.Timeout, env, files...)
		if err != nil {
			return fail("проверка после команды выпуска завершилась ошибкой", check, out, timedOut, err)
		}
	}
	app.State = release.Confirmed
	return release.Save(root, p, *a)
}

func releaseOutput(root, out string) string {
	if out == "" {
		return ""
	}
	return strings.Join(strings.Fields(cmdoutFrame(root, "publication-release", out)), " ")
}

func tasksToCheck(root string, b *board, publicationID string, tasks []publication.Task) ([]string, error) {
	var moving []string
	for _, task := range tasks {
		if b.sectOf(task.ID) != "in-progress" {
			continue
		}
		shas := taskform.LatestMergedShas(readTaskDoc(root, task.ID))
		if len(shas) != 0 {
			sha, err := git(root, "rev-parse", "--verify", shas[0]+"^{commit}")
			if err != nil || sha != task.MergeSHA {
				return nil, fmt.Errorf("%s: слитая ревизия не совпадает с составом публикации %s", task.ID, publicationID)
			}
		}
		moving = append(moving, task.ID)
	}
	return moving, nil
}

func finishPublishedRelease(root, main string, p publication.Record, tasks []publication.Task, ids []string, installed, push bool) ([]string, error) {
	branch, err := git(root, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch != main {
		return nil, fmt.Errorf("для завершения выпуска основной чекаут должен быть на %s", main)
	}
	b, err := loadBoard(root)
	if err != nil {
		return nil, err
	}
	moving, err := tasksToCheck(root, b, p.ID, tasks)
	if err != nil {
		return nil, err
	}

	if installed {
		current, _ := git(root, "rev-parse", "--verify", deployTag+"^{commit}")
		if current != p.PublishedSHA {
			if current != "" {
				if _, err := git(root, "merge-base", "--is-ancestor", current, p.PublishedSHA); err != nil {
					return nil, fmt.Errorf("deployed (%s) уже не предок опубликованной версии %s", current, p.PublishedSHA)
				}
			}
		}
		if push {
			if err := publication.PushReleaseTag(root, p, deployTag); err != nil {
				return nil, fmt.Errorf("%w. После устранения отказа повторить shipctl ship", err)
			}
		}
		if current != p.PublishedSHA {
			if _, err := git(root, "tag", "--no-sign", "-f", deployTag, p.PublishedSHA); err != nil {
				return nil, err
			}
		}
	}
	var moved []string
	for _, id := range moving {
		if _, err := taskMove(root, id, "check"); err != nil {
			return nil, fmt.Errorf("выпуск подтверждён, перевод %s в Check: %w", id, err)
		}
		moved = append(moved, id)
	}

	if len(ids) != 0 {
		pathArgs := []string{"diff", "--quiet", "HEAD", "--", "docs/TASKS.md"}
		for _, id := range ids {
			pathArgs = append(pathArgs, "docs/tasks/"+id+".md")
		}
		if _, err := git(root, pathArgs...); err != nil {
			if _, err := commitBoard(root, "docs(tasks): "+strings.Join(ids, ", ")+" в Check после выпуска", ids...); err != nil {
				return nil, err
			}
		}
	}
	if push {
		if _, err := syncBoardPush(root, main); err != nil {
			return nil, err
		}
	}
	return moved, nil
}

func publishedReleaseLine(p publication.Record, a *release.Attempt) string {
	label := fmt.Sprintf("выпуск %s, версия %s", p.ID, p.PublishedSHA)
	if a == nil {
		return label + ": ждёт проверки (shipctl ship)"
	}
	if a.Skip != "" {
		return label + ": пропуск, " + a.Skip
	}
	if a.Complete {
		line := label + ": выкачен, результат подтверждён"
		if len(p.Apps) > 1 || (len(p.Apps) == 1 && p.Apps[0] != "default") {
			line += ". Компоненты: " + strings.Join(p.Apps, ", ")
		}
		return line
	}
	for _, app := range a.Apps {
		if app.Reason != "" {
			return label + ", " + app.Name + ": " + app.Reason
		}
	}
	return label + ": завершить через shipctl ship"
}
