package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/drafttx"
)

// racer пишет скрипт, кладущий коммит поверх текущей вершины main. Так в тесте
// воспроизводится соседняя сессия, успевшая закоммитить, пока идёт прогон:
// ветка задачи стоит в чекауте, поэтому main двигается через отдельный
// detached-worktree и update-ref. Каждый запуск даёт новый коммит, счётчик
// лежит рядом со скриптом.
func racer(t *testing.T, root, file, subject string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "race.sh")
	body := "#!/bin/sh\nset -e\n" +
		"unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE\n" +
		"n=$(cat " + dir + "/n 2>/dev/null || echo 0)\n" +
		"n=$((n+1))\n" +
		"echo $n > " + dir + "/n\n" +
		"w=" + dir + "/wt$n\n" +
		"git -C " + root + " worktree add -q --detach $w main\n" +
		"mkdir -p $(dirname $w/" + file + ")\n" +
		"printf 'соседняя правка %s\\n' $n >> $w/" + file + "\n" +
		"git -C $w add -A\n" +
		"git -C $w commit -qm \"" + subject + " $n\"\n" +
		"git -C " + root + " update-ref refs/heads/main $(git -C $w rev-parse HEAD)\n" +
		"git -C " + root + " worktree remove --force $w\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMergeCatchUpBoardCommit: коммит доски, легший в main за время прогона, не
// валит слияние. Оно проходит одним вызовом, тесты гонятся один раз, добор
// назван в отчёте, а в файл задачи записан только коммит ветки.
func TestMergeCatchUpBoardCommit(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	race := racer(t, root, "docs/TASKS.md", "docs(tasks): XR-002 в работу")
	runs := filepath.Join(t.TempDir(), "runs")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "sh " + race + " && echo x >> " + runs})
	if err != nil {
		t.Fatalf("коммит доски за время прогона уронил слияние: %v", err)
	}
	if got := lines(t, runs); got != 1 {
		t.Fatalf("тесты гнались %d раза, добор перегонять их не должен", got)
	}
	if !strings.Contains(msg, "добран") {
		t.Fatalf("отчёт молчит про добор: %q", msg)
	}
	if br := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD"); br != "main" {
		t.Fatalf("после merge стоим на %q", br)
	}
	log := gitT(t, root, "log", "--format=%s", "main")
	if !strings.Contains(log, "fix: XR-001 правка") || !strings.Contains(log, "docs(tasks): XR-002 в работу 1") {
		t.Fatalf("история после добора:\n%s", log)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "code.txt")); string(got) != "new\n" {
		t.Fatalf("правка не доехала до main: %q", got)
	}
	// В файле задачи только коммит ветки: чужой коммит доски записался бы туда
	// со старым preSha, и revert с окном выката потащили бы его за собой.
	fix := gitT(t, root, "log", "--format=%h", "-1", "--grep", "fix: XR-001 правка", "main")
	board := gitT(t, root, "log", "--format=%h", "-1", "--grep", "XR-002 в работу", "main")
	doc, err := os.ReadFile(filepath.Join(root, "docs/tasks/XR-001.md"))
	if err != nil {
		t.Fatal(err)
	}
	rec := recordedLine(t, string(doc))
	if !strings.Contains(rec, fix) {
		t.Fatalf("коммит ветки %s не записан в файл задачи: %q", fix, rec)
	}
	if strings.Contains(rec, board) {
		t.Fatalf("чужой коммит доски %s записан в файл задачи: %q", board, rec)
	}
}

// TestMergeCatchUpCodeRefused: коммит с кодом за то же окно доборным не
// считается, слияние отказывает прежним отказом. Такой код обязан пройти тесты
// вместе с веткой.
func TestMergeCatchUpCodeRefused(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	race := racer(t, root, "other.txt", "fix: XR-002 соседняя правка")
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "sh " + race})
	if err == nil || !strings.Contains(err.Error(), "fast-forward не прошёл") {
		t.Fatalf("код в дельте main обязан держать слияние: %v", err)
	}
	if br := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD"); br != "main" {
		t.Fatalf("после отказа стоим на %q", br)
	}
	if strings.Contains(gitT(t, root, "log", "--format=%s", "main"), "fix: XR-001 правка") {
		t.Fatal("ветка уехала в main мимо отказа")
	}
}

// Ветка задачи уже проверена на коммите коллеги, а main получает этот
// коммит во время прогона. Следующий заход повторно выбирает состав поезда
// и прогоняет тесты. Помощь человека в синхронизации и ревью не нужна.
func TestMergeRetryJoinsTrainAfterMainAdvances(t *testing.T) {
	t.Parallel()
	for _, where := range []string{"origin", "main", "pre-push", "denied"} {
		t.Run(where, func(t *testing.T) { mergeRetryAfterMainAdvances(t, where) })
	}
}

func mergeRetryAfterMainAdvances(t *testing.T, where string) {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	write(t, root, "local.txt", "исходное\n")
	gitT(t, root, "add", "local.txt")
	gitT(t, root, "commit", "-qm", "стенд: общий файл")
	base := gitT(t, root, "rev-parse", "main")
	gitT(t, root, "tag", "deployed", base)
	origin := t.TempDir()
	gitT(t, origin, "init", "--bare", "--initial-branch=main")
	gitT(t, root, "remote", "add", "origin", origin)
	gitT(t, root, "push", "-u", "origin", "main", "deployed")
	colleague := filepath.Join(t.TempDir(), "colleague")
	gitT(t, origin, "clone", "-q", origin, colleague)
	gitT(t, colleague, "config", "user.name", "Коллега")
	gitT(t, colleague, "config", "user.email", "colleague@example.test")
	codeCommit(t, colleague, "XR-003", "other.txt")
	other := gitT(t, colleague, "rev-parse", "main")
	gitT(t, root, "fetch", colleague, "main")
	gitT(t, root, "merge", "--ff-only", other)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	// В дереве задачи коллегин коммит уже есть. Местный main ещё отстаёт.
	gitT(t, root, "reset", "--hard", base)
	write(t, root, "local.txt", "локальная правка\n")
	devkitDir(t, root)
	marker := filepath.Join(t.TempDir(), "single-deploy")
	write(t, root, ".devkit/deploy.local", "deploy = touch "+marker+"\n")
	publish := fmt.Sprintf("git -C %q push origin main", colleague)
	firstMain := base
	if where == "main" {
		publish += fmt.Sprintf(" && git -C %q pull --ff-only", root)
		firstMain = other
	}
	if where == "pre-push" || where == "denied" {
		hooks := t.TempDir()
		gitT(t, root, "config", "core.hooksPath", hooks)
		hook := filepath.Join(hooks, "pre-push")
		body := fmt.Sprintf("#!/bin/sh\nset -e\nunset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE\nif test ! -f %q; then\n  touch %q\n  %s\nfi\n", hook+".ran", hook+".ran", publish)
		if where == "denied" {
			body = "#!/bin/sh\nexit 1\n"
		}
		if err := os.WriteFile(hook, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		publish = "test -f other.txt && grep -qx new feature.txt"
	}
	first := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: publish})
	if where == "denied" {
		if len(first) != 1 || !first[0].Failed || first[0].Waiting || first[0].Merged || first[0].Held {
			t.Fatalf("запрет публикации должен остаться отказом: %+v", first)
		}
		if gitT(t, root, "rev-parse", "main") != base || gitT(t, origin, "rev-parse", "main") != base {
			t.Fatal("запрет публикации должен сохранить обе вершины")
		}
		if _, err := os.Stat(taskTree(root, "XR-001")); err != nil {
			t.Fatalf("дерево задачи должно пережить запрет публикации: %v", err)
		}
		return
	}
	if len(first) != 1 || first[0].ID != "XR-001" || !first[0].Waiting || first[0].Failed || first[0].Held {
		t.Fatalf("изменение main ожидает следующего захода очереди: %+v", first)
	}
	if got := gitT(t, root, "rev-parse", "main"); got != firstMain {
		t.Fatalf("первый заход не должен слить задачу: main %s, ожидалось %s", got, firstMain)
	}
	if _, err := os.Stat(taskTree(root, "XR-001")); err != nil {
		t.Fatalf("дерево задачи должно сохраниться для повтора: %v", err)
	}
	second := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "test -f other.txt && grep -qx new feature.txt"})
	if len(second) != 1 || second[0].ID != "XR-001" || !second[0].Merged {
		t.Fatalf("следующий заход должен перепроверить оба изменения и слить ветку: %+v", second)
	}
	status, err := cmdStatus(root)
	if err != nil || !strings.Contains(status, "поезд: XR-001, XR-003") {
		t.Fatalf("обе задачи ждут общего выката: %q, %v", status, err)
	}
	gitT(t, root, "merge-base", "--is-ancestor", other, "main")
	if got, want := gitT(t, origin, "rev-parse", "main"), gitT(t, root, "rev-parse", "main"); got != want {
		t.Fatalf("в origin должен быть опубликованный поезд: %s, локальный main %s", got, want)
	}
	if mark := loadQueue(root).Tasks["XR-001"]; mark != nil {
		t.Fatalf("после слияния в очереди осталась отметка: %+v", mark)
	}
	if data, err := os.ReadFile(filepath.Join(root, "local.txt")); err != nil || string(data) != "локальная правка\n" {
		t.Fatalf("локальная правка потеряна: %q, %v", data, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("одиночный выкат должен быть отложен: %v", err)
	}
}

func TestMergeCatchUpLeavesDirtyTaskQueued(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	devkitDir(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	work := taskTree(root, "XR-001")
	boardEdit := filepath.Join(root, "docs/tasks/XR-002.md")
	feature := filepath.Join(work, "feature.txt")
	run := fmt.Sprintf("echo запись >> %q && git -C %q add -- %q && git -C %q commit -qm 'docs(tasks): XR-002 запись' && echo правка >> %q",
		boardEdit, root, boardEdit, root, feature)
	first := queueJSONItems(t, root, QueueParams{Drain: true, Test: run})
	if len(first) != 1 || first[0].Merged || first[0].Held {
		t.Fatalf("грязное дерево должно остановить заход и сохранить ветку в очереди: %+v", first)
	}
	if mark := loadQueue(root).Tasks["XR-001"]; mark != nil && mark.Held {
		t.Fatalf("незакоммиченная правка ошибочно принята за конфликт: %+v", mark)
	}
	if data, err := os.ReadFile(feature); err != nil || string(data) != "new\nправка\n" {
		t.Fatalf("локальная правка потеряна: %q, %v", data, err)
	}
	gitT(t, work, "stash", "push", "--", "feature.txt")
	if got := gitT(t, root, "show", "stash:feature.txt"); got != "new\nправка" {
		t.Fatalf("стенд должен сохранить правку перед повтором: %q", got)
	}
	second := queueJSONItems(t, root, QueueParams{Drain: true, Test: "grep -qx new feature.txt"})
	if len(second) != 1 || second[0].ID != "XR-001" || !second[0].Merged {
		t.Fatalf("после сохранения правки следующий заход должен слить ветку: %+v", second)
	}
}

func TestMergeCatchUpRefusesChangedTaskBranch(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	race := racer(t, root, "docs/TASKS.md", "docs(tasks): XR-002 в работу")
	run := fmt.Sprintf("sh %q && touch %q && git -C %q add late.txt && git -C %q -c commit.gpgsign=false commit -qm 'fix: XR-001 правка после тестов'",
		race, filepath.Join(root, "late.txt"), root, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: run}); err == nil || !strings.Contains(err.Error(), "ветка xr-001-fix изменилась после проверки") {
		t.Fatalf("изменённая ветка должна остаться для нового прогона: %v", err)
	}
	if got := gitT(t, root, "log", "-1", "--format=%s", "xr-001-fix"); got != "fix: XR-001 правка после тестов" {
		t.Fatalf("новый коммит должен остаться в ветке задачи: %s", got)
	}
}

func TestMergePublicationHoldsBoardLock(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	service, err := drafttx.ServiceDir(root)
	if err != nil {
		t.Fatal(err)
	}
	hooks := t.TempDir()
	gitT(t, root, "config", "core.hooksPath", hooks)
	// Первый pre-push имитирует попытку taskctl взять общий замок доски.
	// Второй публикует тег поезда, к этому моменту работа на main завершена.
	hook := filepath.Join(hooks, "pre-push")
	probe := fmt.Sprintf(`#!/bin/sh
set -e
if test -f %q; then exit 0; fi
touch %q
python3 - %q <<'PY'
import fcntl, sys
with open(sys.argv[1], 'a') as lock:
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        sys.exit(0)
sys.exit('публикация не держит замок доски')
PY
`, hook+".ran", hook+".ran", filepath.Join(service, "lock"))
	if err := os.WriteFile(hook, []byte(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	items := queueJSONItems(t, root, QueueParams{Drain: true, Test: "true", Push: true})
	if len(items) != 1 || !items[0].Merged {
		t.Fatalf("очередь должна опубликовать проверенную задачу: %+v", items)
	}
	if local, remote := gitT(t, root, "rev-parse", "main"), gitT(t, origin, "rev-parse", "main"); local != remote {
		t.Fatalf("публикация и локальный fast-forward разошлись: %s и %s", local, remote)
	}
	lock, err := drafttx.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "docs/tasks/XR-002.md", "# XR-002: запись соседней задачи\n")
	gitT(t, root, "add", "--", "docs/tasks/XR-002.md")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-002 запись доски", "--", "docs/tasks/XR-002.md")
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "push", "origin", "main")
	if log := gitT(t, origin, "log", "--format=%s", "main"); !strings.Contains(log, "fix: XR-001 правка") || !strings.Contains(log, "docs(tasks): XR-002 запись доски") {
		t.Fatalf("обе правки должны остаться в общей истории:\n%s", log)
	}
}

func TestMergePublicationKeepsAdvancedTaskWorktree(t *testing.T) {
	for _, phase := range []string{"push", "cleanup"} {
		t.Run(phase, func(t *testing.T) { mergePublicationKeepsAdvancedTaskWorktree(t, phase) })
	}
}

func mergePublicationKeepsAdvancedTaskWorktree(t *testing.T, phase string) {
	t.Helper()
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	work := taskTree(root, "XR-001")
	firstHead := gitT(t, work, "rev-parse", "HEAD")
	write(t, work, "later_test.go", "package main\n")
	codeCommit(t, work, "XR-001", "later.txt")
	completeReviewAudit(t, work, "XR-001", true)
	laterHead := gitT(t, work, "rev-parse", "HEAD")
	gitT(t, work, "reset", "--hard", firstHead)
	if phase == "push" {
		hooks := t.TempDir()
		gitT(t, root, "config", "core.hooksPath", hooks)
		hook := filepath.Join(hooks, "pre-push")
		probe := fmt.Sprintf("#!/bin/sh\nset -e\nunset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE\nif test ! -f %q; then\n  touch %q\n  git -C %q merge --ff-only %s\nfi\n", hook+".ran", hook+".ran", work, laterHead)
		if err := os.WriteFile(hook, []byte(probe), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		advanceBeforeGitCommand(t, work, laterHead, "test \"$3\" = worktree && test \"$4\" = remove && test \"$5\" -ef ")
	}
	first := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "test ! -e later.txt"})
	if len(first) != 1 || !first[0].Merged {
		t.Fatalf("первый заход должен опубликовать проверенный снимок: %+v", first)
	}
	if got := gitT(t, work, "rev-parse", "HEAD"); got != laterHead {
		t.Fatalf("новая вершина должна остаться в рабочем дереве: %s", got)
	}
	if phase == "cleanup" {
		gitT(t, root, "worktree", "remove", work)
		gitT(t, root, "tag", "xr-001-fix", "main")
	}
	if _, err := cmdShip(root, ShipParams{Deploy: "false"}); err == nil || !strings.Contains(err.Error(), "оставшейся правки XR-001") {
		t.Fatalf("неполная задача должна дождаться следующего слияния: %v", err)
	}
	if phase == "cleanup" {
		gitT(t, root, "tag", "-d", "xr-001-fix")
		gitT(t, root, "worktree", "add", work, "xr-001-fix")
	}
	second := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "test -f feature.txt && test -f later.txt"})
	if len(second) != 1 || !second[0].Merged {
		t.Fatalf("очередь должна перепроверить и слить оставшуюся правку: %+v", second)
	}
	gitT(t, origin, "cat-file", "-e", "main:later.txt")
}

func TestOrdinaryMergePublishesMainWithoutAtomicTagPush(t *testing.T) {
	for _, mode := range []string{"no-atomic", "protected-tag"} {
		t.Run(mode, func(t *testing.T) {
			root, _ := setup(t, rowInProg, "")
			origin := addRemote(t, root)
			if mode == "no-atomic" {
				gitT(t, origin, "config", "receive.advertiseAtomic", "false")
			} else {
				hook := filepath.Join(origin, "hooks", "update")
				script := "#!/bin/sh\ncase \"$1\" in refs/tags/deployed) echo 'deployed is protected' >&2; exit 1;; esac\n"
				if err := os.WriteFile(hook, []byte(script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
			msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "true"})
			gitT(t, origin, "cat-file", "-e", "main:feature.txt")
			if err != nil {
				t.Fatalf("обычное слияние: %s, %v", msg, err)
			}
			if tag := gitT(t, origin, "tag", "--list", "deployed"); tag != "" {
				t.Fatalf("обычное первое слияние создало тег: %s", tag)
			}
			if doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md"); strings.Contains(doc, "- начало первого выката ") ||
				strings.Contains(doc, "- одиночный выкат от ") {
				t.Fatalf("после обычного выката сохранилась запись открытой границы: %s", doc)
			}
		})
	}
}

func TestMergeCatchUpRefusesUntestedRebaseResult(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	work := taskTree(root, "XR-001")
	firstHead := gitT(t, work, "rev-parse", "HEAD")
	write(t, work, "later_test.go", "package main\n")
	codeCommit(t, work, "XR-001", "later.txt")
	completeReviewAudit(t, work, "XR-001", true)
	laterHead := gitT(t, work, "rev-parse", "HEAD")
	gitT(t, work, "reset", "--hard", firstHead)
	board := filepath.Join(root, "docs/tasks/XR-002.md")
	test := fmt.Sprintf("test ! -e later.txt && echo запись >> %q && git -C %q add -- %q && git -C %q -c commit.gpgsign=false commit -qm 'docs(tasks): XR-002 запись'",
		board, root, board, root)
	advanceBeforeGitCommand(t, work, laterHead, "test \"$3\" = rebase && test \"$4\" = --no-autostash && test \"$2\" -ef ")
	first := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: test})
	if len(first) != 1 || first[0].Merged || !strings.Contains(first[0].Line, "код кандидата изменился") {
		t.Fatalf("добор не должен опубликовать непроверенный код: %+v", first)
	}
	if _, err := git(origin, "cat-file", "-e", "main:later.txt"); err == nil {
		t.Fatal("непроверенный код найден в origin")
	}
}

func advanceBeforeGitCommand(t *testing.T, work, head, match string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	shim := fmt.Sprintf("#!/bin/sh\nset -e\nif %s%q && test ! -f %q; then\n  touch %q\n  %q -C %q merge --ff-only %s\nfi\nexec %q \"$@\"\n", match, work, marker, marker, realGit, work, head, realGit)
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestMergePublicationKeepsFirstTrainOnLocalRefusal(t *testing.T) {
	t.Parallel()
	mergePublicationKeepsBoundaryOnLocalRefusal(t, false)
}

func TestOrdinaryMergeKeepsBoundaryOnLocalRefusal(t *testing.T) {
	t.Parallel()
	mergePublicationKeepsBoundaryOnLocalRefusal(t, true)
}

func TestOrdinaryFirstDeploymentExcludesPeer(t *testing.T) {
	root, _ := setup(t, rowInProg+rowInProg3, "")
	taskWithScenario(t, root, "XR-003")
	devkitDir(t, root)
	origin := addRemote(t, root)
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	dir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Первый выкат вызовет ship из второго клона, пока его команда ещё работает.
	deploy := fmt.Sprintf("grep -q '\"Outcome\":\"installing\"' .git/devkit/first-deploy-result.json && DEVKIT_TEST_DEPLOY_OWNER=%q DEVKIT_TEST_DEPLOY_ORIGIN=%q DEVKIT_TEST_DEPLOY_DIR=%q %q -test.run '^TestOrdinaryFirstDeploymentPeer$' > %q 2>&1",
		root, origin, dir, bin, filepath.Join(dir, "helper.log"))
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: deploy})
	helper, _ := os.ReadFile(filepath.Join(dir, "helper.log"))
	result, _ := os.ReadFile(filepath.Join(dir, "result"))
	if err != nil || !strings.Contains(msg, "выкат прошёл") || !strings.Contains(string(result), "занят одиночный выкат XR-001") {
		t.Fatalf("первый merge: %s, %v; второй ship: %s; журнал: %s", msg, err, result, helper)
	}
	if _, err := os.Stat(filepath.Join(dir, "second-deploy")); !os.IsNotExist(err) {
		t.Fatalf("второй клон запустил повторный выкат: %v", err)
	}
	gitT(t, origin, "cat-file", "-e", "main:other.txt")
	gitT(t, origin, "cat-file", "-e", "deployed:feature.txt")
	if _, err := git(origin, "cat-file", "-e", "deployed:other.txt"); err == nil {
		t.Fatal("одиночный выкат захватил код соседней задачи")
	}
	if doc := gitT(t, origin, "show", "main:docs/tasks/XR-001.md"); strings.Contains(doc, "- одиночный выкат от ") {
		t.Fatalf("после выката остался признак активного одиночного выката: %s", doc)
	}
}

func TestOrdinaryFirstDeploymentPeer(t *testing.T) {
	dir := os.Getenv("DEVKIT_TEST_DEPLOY_DIR")
	if dir == "" {
		return
	}
	setup(t, "", "")
	if owner := os.Getenv("DEVKIT_TEST_DEPLOY_OWNER"); owner != "" {
		deploy := fmt.Sprintf("printf duplicate > %q", filepath.Join(dir, "second-deploy"))
		out, err := cmdShip(owner, ShipParams{Drain: true, Deploy: deploy})
		if err != nil || !strings.Contains(out, "конвейер занят") {
			t.Fatalf("повтор в исходном клоне не должен обойти живой замок: %s, %v", out, err)
		}
	}
	peer := t.TempDir()
	gitT(t, peer, "clone", os.Getenv("DEVKIT_TEST_DEPLOY_ORIGIN"), ".")
	devkitDir(t, peer)
	gitT(t, peer, "config", "user.name", "peer")
	gitT(t, peer, "config", "user.email", "peer@test")
	gitT(t, peer, "cat-file", "-e", "main:feature.txt")
	queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
	next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"})
	if len(next) != 1 || !next[0].Merged {
		t.Fatalf("второй клон должен слить задачу во время одиночного выката: %+v", next)
	}
	deploy := fmt.Sprintf("printf duplicate > %q", filepath.Join(dir, "second-deploy"))
	msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: deploy})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "result"), []byte(msg), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestOrdinaryMergeKeepsBoundaryAcrossClones(t *testing.T) {
	t.Parallel()
	mergeBoundaryAcrossClones(t, true)
}

func TestOrdinaryMergeCanShipFromSecondClone(t *testing.T) {
	t.Parallel()
	mergeBoundaryAcrossClones(t, false)
}

func mergeBoundaryAcrossClones(t *testing.T, join bool) {
	t.Helper()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	taskWithScenario(t, root, "XR-003")
	origin := addRemote(t, root)
	base := gitT(t, root, "rev-parse", "main")
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	hooks := t.TempDir()
	gitT(t, root, "config", "core.hooksPath", hooks)
	localEdit := filepath.Join(root, "feature.txt")
	hook := "#!/bin/sh\nprintf 'local-edit\\n' > " + fmt.Sprintf("%q", localEdit) + "\n"
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "true"}); err == nil ||
		!strings.Contains(err.Error(), "опубликована") {
		t.Fatalf("удалённое слияние должно пройти до локального отказа: %v", err)
	}
	if tag := gitT(t, origin, "tag", "--list", "deployed"); tag != "" {
		t.Fatalf("обычное слияние опубликовало тег: %s", tag)
	}
	peer := t.TempDir()
	gitT(t, peer, "clone", origin, ".")
	gitT(t, peer, "config", "user.name", "peer")
	gitT(t, peer, "config", "user.email", "peer@test")
	gitT(t, peer, "cat-file", "-e", "main:feature.txt")
	want := "XR-001"
	if join {
		queueBranch(t, peer, "XR-003", "xr-003-fix", "other.txt")
		next := queueJSONItems(t, peer, QueueParams{Drain: true, Push: true, Test: "true"})
		if len(next) != 1 || !next[0].Merged {
			t.Fatalf("второй клон должен слить другую задачу: %+v", next)
		}
		if got := gitT(t, origin, "rev-parse", "refs/tags/deployed"); got != base {
			t.Fatalf("первый поезд потерял исходную границу: %s, ожидалось %s", got, base)
		}
		want += ", XR-003"
	}
	msg, err := cmdShip(peer, ShipParams{Drain: true, Deploy: "true"})
	if err != nil || !strings.Contains(msg, "поезд выкачен ("+want+")") {
		t.Fatalf("второй клон должен выкатить и перевести %s: %s, %v", want, msg, err)
	}
	if data, err := os.ReadFile(localEdit); err != nil || string(data) != "local-edit\n" {
		t.Fatalf("локальная правка первого клона потеряна: %q, %v", data, err)
	}
}

func mergePublicationKeepsBoundaryOnLocalRefusal(t *testing.T, ordinary bool) {
	t.Helper()
	root, calls := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	base := gitT(t, root, "rev-parse", "main")
	queueBranch(t, root, "XR-001", "xr-001-fix", "feature.txt")
	hooks := t.TempDir()
	gitT(t, root, "config", "core.hooksPath", hooks)
	hook := filepath.Join(hooks, "pre-push")
	localEdit := filepath.Join(root, "feature.txt")
	probe := fmt.Sprintf("#!/bin/sh\nset -e\nif test ! -f %q; then\n  touch %q\n  echo local-edit > %q\nfi\n", hook+".ran", hook+".ran", localEdit)
	if err := os.WriteFile(hook, []byte(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	if ordinary {
		_, err := cmdMerge(root, MergeParams{ID: "XR-001", Push: true, Test: "true", Deploy: "true"})
		if err == nil || !strings.Contains(err.Error(), "опубликована") {
			t.Fatalf("обычная публикация должна пройти, локальное слияние должно остановиться: %v", err)
		}
		if tag := gitT(t, origin, "tag", "--list", "deployed"); tag != "" {
			t.Fatalf("обычная публикация запушила тег: %s", tag)
		}
	} else {
		first := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "true"})
		if len(first) != 1 || !first[0].Failed || !strings.Contains(first[0].Line, "опубликована") {
			t.Fatalf("публикация должна пройти, локальное слияние должно остановиться: %+v", first)
		}
	}
	if got := gitT(t, root, "rev-parse", "main"); got != base {
		t.Fatalf("локальная правка должна остановить fast-forward на %s, получен %s", base, got)
	}
	gitT(t, origin, "cat-file", "-e", "main:feature.txt")
	if data, err := os.ReadFile(localEdit); err != nil || string(data) != "local-edit\n" {
		t.Fatalf("локальная правка потеряна: %q, %v", data, err)
	}
	if err := os.Rename(localEdit, filepath.Join(t.TempDir(), "saved-feature.txt")); err != nil {
		t.Fatal(err)
	}
	second := queueJSONItems(t, root, QueueParams{Drain: true, Push: true, Test: "true"})
	if len(second) != 1 || !second[0].Merged {
		t.Fatalf("очередь должна подтянуть опубликованный снимок: %+v", second)
	}
	for _, repo := range []string{root, origin} {
		if got := gitT(t, repo, "rev-parse", "deployed"); got != base {
			t.Fatalf("граница первого поезда должна остаться на %s, получен %s", base, got)
		}
	}
	msg, err := cmdShip(root, ShipParams{Drain: true, Deploy: "true"})
	if err != nil || !strings.Contains(msg, "поезд выкачен (XR-001)") {
		t.Fatalf("поезд должен сохранить опубликованную задачу: %q, %v", msg, err)
	}
	if data, err := os.ReadFile(calls); err != nil || !strings.Contains(string(data), "move XR-001 check") {
		t.Fatalf("после выката ожидается перевод в Check: %q, %v", data, err)
	}
}

// TestMergeCatchUpLimit: main, уезжающий после каждого ребейза, упирается в
// потолок доборов, и отказ говорит, что main меняется быстрее слияния.
func TestMergeCatchUpLimit(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	// Первый коммит доски кладёт прогон, дальше их кладёт хук post-rewrite после
	// каждого ребейза добора, и ff краснеет заново, пока не упрётся в потолок.
	hooks := t.TempDir()
	race := racer(t, root, "docs/TASKS.md", "docs(tasks): XR-002 в работу")
	if err := os.WriteFile(filepath.Join(hooks, "post-rewrite"),
		[]byte("#!/bin/sh\nsh "+race+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "config", "core.hooksPath", hooks)
	_, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "sh " + race})
	if err == nil || !strings.Contains(err.Error(), "доборов ребейза сделано") {
		t.Fatalf("серия сверх потолка обязана держать слияние: %v", err)
	}
	if br := gitT(t, root, "rev-parse", "--abbrev-ref", "HEAD"); br != "main" {
		t.Fatalf("после отказа стоим на %q", br)
	}
	if strings.Contains(gitT(t, root, "log", "--format=%s", "main"), "fix: XR-001 правка") {
		t.Fatal("ветка уехала в main мимо отказа")
	}
}

// lines считает строки в файле, заведённом тестовой командой.
func lines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("тестовая команда не запускалась: %v", err)
	}
	return len(strings.Fields(string(data)))
}

// recordedLine достаёт из файла задачи строку записи слияния.
func recordedLine(t *testing.T, doc string) string {
	t.Helper()
	for _, ln := range strings.Split(doc, "\n") {
		if strings.Contains(ln, "слито: ") {
			return ln
		}
	}
	t.Fatalf("в файле задачи нет записи слияния:\n%s", doc)
	return ""
}

func TestMergePreservesSilentPushFailure(t *testing.T) {
	const id = "XR-001"
	const branch = "xr-001-fix"
	root, _ := setup(t, rowInProg, "")
	origin := addRemote(t, root)
	base := gitT(t, origin, "rev-parse", "main")
	queueBranch(t, root, id, branch, "feature.txt")
	head := gitT(t, root, "rev-parse", branch)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\nif [ \"$3\" = push ]; then exit 73; fi\nexec %q \"$@\"\n", realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, err = cmdMerge(root, MergeParams{ID: id, Push: true, Test: "true", Deploy: "true"})
	if err == nil || !strings.Contains(err.Error(), "пуш XR-001 не прошёл") ||
		!strings.Contains(err.Error(), "exit status 73") {
		t.Fatalf("отказ должен сохранить операцию, ID задачи и причину Git: %v", err)
	}
	if gitT(t, origin, "rev-parse", "main") != base || gitT(t, root, "rev-parse", branch) != head {
		t.Fatal("отказ должен оставить origin/main и вершину проверенной ветки на месте")
	}
}
