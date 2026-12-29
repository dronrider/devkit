package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/taskhead"
)

// raiseCall это вызов подъёма, записанный стендом.
type raiseCall struct {
	ID     string
	Hidden bool
}

// muteRaiseInTests подменяет подъём головы и предполёт на весь пакет: close с
// DK-932 зовёт обход ждущих, и без подмены тест дотянулся бы до tmux и клиента
// машины.
func muteRaiseInTests() {
	raiseHead = func(root, id string, o runOpts) (string, int, error) {
		return "стенд: голова не поднимается\nступень: стенд, код 0\n", 0, nil
	}
	wakePreflight = func(root, id string, o runOpts) error { return nil }
}

// recordRaise подменяет подъём записью вызовов на время теста.
func recordRaise(t *testing.T) *[]raiseCall {
	t.Helper()
	var calls []raiseCall
	old := raiseHead
	raiseHead = func(root, id string, o runOpts) (string, int, error) {
		calls = append(calls, raiseCall{ID: id, Hidden: o.hidden})
		return "голова " + id + " поднята стендом\nступень: стенд, код 0\n", 0, nil
	}
	t.Cleanup(func() { raiseHead = old })
	return &calls
}

// parkRow доводит строку до работы и паркует причиной reason.
func parkRow(t *testing.T, root, id, reason string) {
	t.Helper()
	if sectOf(t, root, id) != SectInProgress {
		if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cmdMove(root, id, SectBlocked, reason, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
}

// archiveByHand увозит строку в архив мимо close: так выглядит событие,
// которое прошло мимо хвоста close и которое добирает тик.
func archiveByHand(t *testing.T, root, id string) {
	t.Helper()
	f, err := os.OpenFile(archivePath(root), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, "| %s | Закрыта руками | task | P2 | 2026-09-11 | - |\n", id)
}

func replaceInBoard(t *testing.T, root, from, to string) {
	t.Helper()
	data, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), from) {
		t.Fatalf("на доске нет %q", from)
	}
	if err := os.WriteFile(boardPath(root), []byte(strings.Replace(string(data), from, to, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wakeGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// DoD: разряды «слияние:» и «закрытие:» проходят с ID предпосылки. Разряд без
// ID, кривая форма разряда, ожидание самой себя, неизвестная предпосылка и уже
// случившееся событие дают отказ: такая строка спала бы в Blocked впустую.
func TestParkWaitClasses(t *testing.T) {
	root := setup(t)
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"слияние:", "слияние: потом", "закрытие:   ", "Закрытие: XR-005", "слияние : XR-005",
		"закрытие: XR-004", "закрытие: XR-999", "закрытие: XR-007",
	} {
		if _, err := cmdMove(root, "XR-004", SectBlocked, bad, CommitOpts{}); err == nil {
			t.Fatalf("причина %q должна падать", bad)
		}
	}
	if got := sectOf(t, root, "XR-004"); got != SectInProgress {
		t.Fatalf("отбитая парковка сдвинула строку в %s", got)
	}
	if _, err := cmdMove(root, "XR-004", SectBlocked, "закрытие: XR-005, после неё правка", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	b, _ := LoadBoard(boardPath(root))
	if !strings.Contains(b.find("XR-004").Title, "[блок: закрытие: XR-005, после неё правка]") {
		t.Fatalf("причина не легла в заголовок: %q", b.find("XR-004").Title)
	}
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	// Вне git признак «слита» спросить нечем: парковку это не держит.
	if _, err := cmdMove(root, "XR-004", SectBlocked, "слияние: XR-005", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
}

// DoD: close поднимает строку, припаркованную на «закрытие: <ID>», и только её.
// Подъём идёт без человека и виден строкой .devkit/log с разрядом и ID
// предпосылки.
func TestCloseWakesParkedOnClose(t *testing.T) {
	root := setup(t)
	if err := os.MkdirAll(filepath.Join(root, ".devkit"), 0o755); err != nil {
		t.Fatal(err)
	}
	calls := recordRaise(t)
	parkRow(t, root, "XR-004", "закрытие: XR-005")
	parkRow(t, root, "XR-001", "закрытие: XR-002")
	parkRow(t, root, "XR-003", "окружение: нет стенда")
	msg, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-09-11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0] != (raiseCall{ID: "XR-004", Hidden: true}) {
		t.Fatalf("жду один скрытый подъём XR-004, а было %+v\n%s", *calls, msg)
	}
	for id, want := range map[string]string{"XR-004": SectInProgress, "XR-001": SectBlocked, "XR-003": SectBlocked} {
		if got := sectOf(t, root, id); got != want {
			t.Fatalf("%s в %s, жду %s", id, got, want)
		}
	}
	for _, want := range []string{"XR-004: ждала «закрытие: XR-005», XR-005 закрыта", "голова XR-004 поднята стендом", "разбужено 1"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("в отчёте close нет %q:\n%s", want, msg)
		}
	}
	log, _ := os.ReadFile(filepath.Join(root, ".devkit", "log"))
	if !strings.Contains(string(log), "\ttaskctl\twake XR-004 закрытие: XR-005\t0\tуспех\n") {
		t.Fatalf("подъёма нет в .devkit/log:\n%s", log)
	}
}

// Close без ждущих отчёт не меняет: хвост обхода молчит.
func TestCloseWithoutWaitersIsQuiet(t *testing.T) {
	root := setup(t)
	msg, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-09-11"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg, "ждущ") {
		t.Fatalf("обход без ждущих заговорил в отчёте close:\n%s", msg)
	}
}

// DoD: строку на «слияние: <ID>» поднимает признак «слита», а не статус строки:
// коммит доски с ID задачи работой не считается, коммит кода считается.
// Проверяется на временном репозитории.
func TestWakeRaisesOnMerge(t *testing.T) {
	root := setup(t)
	wakeGit(t, root, "init", "-q", "-b", "main")
	wakeGit(t, root, "add", ".")
	wakeGit(t, root, "commit", "-qm", "seed")
	calls := recordRaise(t)
	parkRow(t, root, "XR-004", "слияние: XR-005")
	note := filepath.Join(root, "docs", "tasks", "XR-005.md")
	if err := os.WriteFile(note, []byte("# XR-005\nход работы\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wakeGit(t, root, "add", note)
	wakeGit(t, root, "commit", "-qm", "docs(tasks): XR-005 в работу")
	out, failed, err := cmdWake(root, nil, wakeOpts{})
	if err != nil || failed || len(*calls) != 0 {
		t.Fatalf("строка поднята до слияния кода: %v %v %+v\n%s", err, failed, *calls, out)
	}
	if !strings.Contains(out, "ждут событием 1, событие случилось у 0") {
		t.Fatalf("обход не назвал ждущую: %s", out)
	}
	if err := os.WriteFile(filepath.Join(root, "code.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wakeGit(t, root, "add", "code.go")
	wakeGit(t, root, "commit", "-qm", "feat(x): XR-005 правка")
	out, failed, err = cmdWake(root, nil, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("обход упал: %v %v\n%s", err, failed, out)
	}
	if len(*calls) != 1 || (*calls)[0] != (raiseCall{ID: "XR-004", Hidden: true}) {
		t.Fatalf("жду подъём XR-004 после слияния, а было %+v\n%s", *calls, out)
	}
	if got := sectOf(t, root, "XR-004"); got != SectInProgress {
		t.Fatalf("XR-004 в %s после подъёма", got)
	}
	if !strings.Contains(out, "XR-005 слита") {
		t.Fatalf("отчёт не называет событие: %s", out)
	}
	// Слитую предпосылку ждать уже нечего.
	if _, err := cmdMove(root, "XR-001", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-001", SectBlocked, "слияние: XR-005", CommitOpts{}); err == nil ||
		!strings.Contains(err.Error(), "уже случилось") {
		t.Fatalf("парковка на слитую предпосылку должна падать, а пришло %v", err)
	}
}

// DoD: событие, прошедшее мимо close, добирает обход тика. Строку предпосылки
// увезли в архив правкой доски руками, и `taskctl wake` поднимает ждущую.
func TestWakeCatchesMissedClose(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	parkRow(t, root, "XR-004", "закрытие: XR-002")
	archiveByHand(t, root, "XR-002")
	out, failed, err := cmdWake(root, nil, wakeOpts{quiet: true})
	if err != nil || failed {
		t.Fatalf("обход упал: %v\n%s", err, out)
	}
	if len(*calls) != 1 || (*calls)[0].ID != "XR-004" {
		t.Fatalf("пропущенное закрытие не добрано: %+v\n%s", *calls, out)
	}
}

// Предполёт отказал: строка стоит в Blocked, подъёма нет, обход называет
// причину и отдаёт признак провала, по нему тик повторит заход.
func TestWakePreflightKeepsRowParked(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	old := wakePreflight
	wakePreflight = func(root, id string, o runOpts) error {
		return fmt.Errorf("клиент claude не нашёлся в PATH")
	}
	t.Cleanup(func() { wakePreflight = old })
	parkRow(t, root, "XR-004", "закрытие: XR-002")
	archiveByHand(t, root, "XR-002")
	out, failed, err := cmdWake(root, nil, wakeOpts{})
	if err != nil || !failed {
		t.Fatalf("жду признак провала без ошибки: %v %v\n%s", err, failed, out)
	}
	if len(*calls) != 0 || sectOf(t, root, "XR-004") != SectBlocked {
		t.Fatalf("строка сдвинута при отказе предполёта: %+v\n%s", *calls, out)
	}
	if !strings.Contains(out, "голову поднять нечем") || !strings.Contains(out, "клиент claude") {
		t.Fatalf("отказ не назван словами: %s", out)
	}
}

// Названный ID поднимает вопрос с лежащим ответом, так его будит тик. Признак
// ожидания снимается, а голова поднимается не скрытой: её начал ответ человека.
func TestWakeNamedQuestion(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	parkRow(t, root, "XR-004", "вопрос: нужна схема")
	ask := chat.AskPath(root, chat.TaskName("XR-004"))
	if err := os.MkdirAll(filepath.Dir(ask), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ask, []byte("-\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, failed, err := cmdWake(root, []string{"xr-004"}, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("подъём по ID упал: %v\n%s", err, out)
	}
	if len(*calls) != 1 || (*calls)[0] != (raiseCall{ID: "XR-004", Hidden: false}) {
		t.Fatalf("жду открытый подъём XR-004, а было %+v", *calls)
	}
	if _, err := os.Stat(ask); !os.IsNotExist(err) {
		t.Fatal("признак ожидания пережил пробуждение")
	}
	if sectOf(t, root, "XR-004") != SectInProgress {
		t.Fatal("строка осталась в Blocked")
	}
	if !strings.Contains(out, "ответ человека лежит во входе") {
		t.Fatalf("отчёт не называет повод: %s", out)
	}
}

// TestWakeQuestionReturnsToRememberedSection: после ответа строка возвращается
// туда, откуда её увели парковкой вопроса (DK-839, развилка «возврат»).
// Секция запоминается в признаке ожидания строкой «секция <имя>», и до правки
// обход ждущих всегда уводил разбуженную строку в In progress, даже когда
// вопрос её поднял из Backlog.
func TestWakeQuestionReturnsToRememberedSection(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	parkRow(t, root, "XR-004", "вопрос: нужна схема")
	ask := chat.AskPath(root, chat.TaskName("XR-004"))
	if err := os.MkdirAll(filepath.Dir(ask), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ask, []byte("-\nсекция backlog\nзадача XR-004\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, failed, err := cmdWake(root, []string{"xr-004"}, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("подъём по ID упал: %v\n%s", err, out)
	}
	if len(*calls) != 0 {
		t.Fatalf("возврат в backlog не поднимает голову, а было %+v", *calls)
	}
	if got := sectOf(t, root, "XR-004"); got != SectBacklog {
		t.Fatalf("строка должна вернуться в backlog, а стоит в %s", got)
	}
}

// TestAskFromBacklogCycle: живой цикл вопроса из Backlog. Ask паркует строку с
// памятью секции, ответ через wake возвращает её в Backlog и голову не
// поднимает: конвейер не работает неначатой строкой (DK-839, замечание 1).
func TestAskFromBacklogCycle(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	st := newAskStand(t)
	st.deps.Park = func(id, reason string) (string, error) {
		return cmdMove(root, id, SectBlocked, reason, CommitOpts{})
	}
	if _, err := st.run(root, AskParams{ID: "XR-004", Question: "нужна схема"}); err != nil {
		t.Fatal(err)
	}
	if got := sectOf(t, root, "XR-004"); got != SectBlocked {
		t.Fatalf("ask не припарковал строку из Backlog: %s", got)
	}
	out, failed, err := cmdWake(root, []string{"XR-004"}, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("wake упал: %v\n%s", err, out)
	}
	if got := sectOf(t, root, "XR-004"); got != SectBacklog {
		t.Fatalf("строка должна вернуться в backlog, а стоит в %s", got)
	}
	if len(*calls) != 0 {
		t.Fatalf("голову поднимать нельзя, строка в backlog: %+v", *calls)
	}
	if !strings.Contains(out, "голову не поднимаю") {
		t.Fatalf("отчёт не назвал пропуск подъёма: %s", out)
	}
}

// TestMoveQuestionRemembersSection: move с причиной «вопрос:» пишет ту же
// память секции, что и ask (DK-839, замечание 2). Ответ возвращает строку
// туда, откуда её увели, а не в In progress.
func TestMoveQuestionRemembersSection(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	if _, err := cmdMove(root, "XR-004", SectBlocked, "вопрос: нужна схема", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	out, failed, err := cmdWake(root, []string{"XR-004"}, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("wake упал: %v\n%s", err, out)
	}
	if got := sectOf(t, root, "XR-004"); got != SectBacklog {
		t.Fatalf("move-парковка должна помнить backlog, а строка в %s", got)
	}
	if len(*calls) != 0 {
		t.Fatalf("возврат в backlog не поднимает голову, а было %+v", *calls)
	}
}

// TestWakeQuestionToInProgressRaisesHead: возврат в In progress это продолжение
// работы, и голова поднимается. Иначе ответ на вопрос останавливал бы конвейер.
func TestWakeQuestionToInProgressRaisesHead(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	parkRow(t, root, "XR-005", "вопрос: нужна схема")
	out, failed, err := cmdWake(root, []string{"XR-005"}, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("wake упал: %v\n%s", err, out)
	}
	if len(*calls) != 1 {
		t.Fatalf("возврат в in-progress поднимает голову, а было %+v", *calls)
	}
	if got := sectOf(t, root, "XR-005"); got != SectInProgress {
		t.Fatalf("строка должна быть в in-progress, а стоит в %s", got)
	}
}

// Строка цели выходит из Blocked, а голова задачи поверх её цикла не встаёт.
func TestWakeGoalRowOnlyUnparks(t *testing.T) {
	root := setup(t)
	calls := recordRaise(t)
	replaceInBoard(t, root, "| XR-004 | Хвост |", "| XR-004 | Цель: хвост |")
	parkRow(t, root, "XR-004", "закрытие: XR-002")
	archiveByHand(t, root, "XR-002")
	out, failed, err := cmdWake(root, nil, wakeOpts{})
	if err != nil || failed {
		t.Fatalf("обход упал: %v\n%s", err, out)
	}
	if len(*calls) != 0 || sectOf(t, root, "XR-004") != SectInProgress || !strings.Contains(out, "это цель") {
		t.Fatalf("цель жду снятой с парковки без головы: %+v\n%s", *calls, out)
	}
}

// Будить некого: с --quiet обход молчит, без него говорит словами. Кривая
// причина, поправленная руками мимо move, идёт строкой отчёта, а не падением.
func TestWakeQuietAndBrokenReason(t *testing.T) {
	root := setup(t)
	if out, failed, err := cmdWake(root, nil, wakeOpts{quiet: true}); out != "" || failed || err != nil {
		t.Fatalf("тихий обход без ждущих заговорил: %q %v %v", out, failed, err)
	}
	if out, _, _ := cmdWake(root, nil, wakeOpts{}); out != "ждущих событием нет" {
		t.Fatalf("обход без ждущих молчит: %q", out)
	}
	if _, _, err := cmdWake(root, nil, wakeOpts{push: true}); err == nil {
		t.Fatal("--push без коммита должен падать")
	}
	parkRow(t, root, "XR-004", "окружение: стенд")
	replaceInBoard(t, root, "[блок: окружение: стенд]", "[блок: слияние: потом]")
	out, failed, err := cmdWake(root, nil, wakeOpts{quiet: true})
	if err != nil || failed || !strings.Contains(out, "XR-004: разряд «слияние:» ждёт ID") {
		t.Fatalf("кривая причина не названа: %v %v %q", err, failed, out)
	}
}

// DK-932, замечание ревью: обход поднимает голову той же лестницей, что run, и
// модель головы берёт тем же вердиктом agentctl pick. До правки вопрос,
// разбуженный тиком, стартовал клиента без модели.
func TestWakeRaisesWithPickedModel(t *testing.T) {
	root := setup(t)
	_, _, dk := runDevkit(t)
	parkRow(t, root, "XR-004", "вопрос: нужна схема")
	logs, _ := pickStand(t, dk, "sonnet")
	old := raiseHead
	raiseHead = func(root, id string, o runOpts) (string, int, error) { return cmdRun(root, id, o) }
	t.Cleanup(func() { raiseHead = old })
	out, _, err := cmdWake(root, []string{"XR-004"}, wakeOpts{})
	if err != nil {
		t.Fatal(err)
	}
	wantHeadless(t, out)
	runner := readStub(logs, "runner.log")
	if !strings.Contains(runner, "XR-004 -C ") || !strings.Contains(runner, "-- claude --permission-mode auto --model sonnet") {
		t.Fatalf("голова вопроса поднята без модели вердикта:\n%s\nотчёт:\n%s", runner, out)
	}
	if pick := strings.TrimSpace(readStub(logs, "pick.log")); pick != "claude-code pick XR-004" {
		t.Fatalf("вердикт спрошен не так: %q", pick)
	}
}

// regcheck:test-begin
// TestMain отключает проверку профиля для всего пакета. Здесь нужен
// настоящий профиль из дерева, а запуск клиента по-прежнему перехвачен.
var preflightBeforeTestMain = wakePreflight

func TestWakeCodexProfile(t *testing.T) {
	root := armStand(t, 3)
	calls := recordRaise(t)
	old := wakePreflight
	wakePreflight = preflightBeforeTestMain
	t.Cleanup(func() { wakePreflight = old })
	dk, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_HOME", dk)
	t.Setenv("DEVKIT_HARNESS", "codex")
	bin := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	const id = "XR-003"
	if _, err := cmdArm(root, id, "", false, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	out, _, err := cmdWake(root, []string{id}, wakeOpts{})
	if err != nil || !strings.Contains(out, "клиент codex") || sectOf(t, root, id) != SectBacklog || len(*calls) != 0 {
		t.Fatalf("без клиента задача должна ждать: %v %s, вызовы %v", err, out, *calls)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	lock := taskhead.LockPath(os.Getenv("HOME"), id)
	if err := os.MkdirAll(lock, 0700); err != nil {
		t.Fatal(err)
	}
	out, _, err = cmdWake(root, nil, wakeOpts{})
	if err != nil || sectOf(t, root, id) != SectBacklog || !armed(armTitle(t, root, id)) || len(*calls) != 0 {
		t.Fatalf("до записи pid взвод должен сохраниться: %v %s, вызовы %v", err, out, *calls)
	}
	if err := os.WriteFile(filepath.Join(lock, "pid"), []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	out, _, err = cmdWake(root, nil, wakeOpts{})
	if err != nil || sectOf(t, root, id) != SectBacklog || !armed(armTitle(t, root, id)) || len(*calls) != 0 {
		t.Fatalf("при занятом замке взвод должен сохраниться: %v %s, вызовы %v", err, out, *calls)
	}
	taskhead.Release(lock, os.Getpid())
	out, failed, err := cmdWake(root, nil, wakeOpts{})
	if err != nil || failed || sectOf(t, root, id) != SectInProgress || len(*calls) != 1 || (*calls)[0].ID != id {
		t.Fatalf("после установки клиента нужен один запуск: %v %s, вызовы %v", err, out, *calls)
	}
}

// regcheck:test-end

func cleanWakeQuestionFixture(t *testing.T) (root, ask string) {
	t.Helper()
	root = setup(t)
	const id = "XR-005"
	replaceInBoard(t, root, "| XR-005 | Задача в работе |", "| XR-005 | Цель: задача в работе |")
	parkRow(t, root, id, "вопрос: нужна схема")
	ask = chat.AskPath(root, chat.TaskName(id))
	if err := chat.WriteAsk(root, chat.TaskName(id), chat.Ask{Task: id, From: SectBacklog}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".devkit/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	return root, ask
}

func cleanWakeGitWrapper(t *testing.T, script string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_REAL_GIT", git)
	t.Setenv("TEST_WRAPPER", wrapper)
}

func TestCleanWakeQuestionRetryAfterCardConflict(t *testing.T) {
	bin := buildTaskctl(t)
	root, ask := cleanWakeQuestionFixture(t)
	const id = "XR-005"
	const card = "docs/tasks/XR-005.md"
	base := gitOut(t, root, "rev-parse", "HEAD")
	cleanWakeGitWrapper(t, `#!/bin/sh
if [ "$3" = status ] && [ "$#" -gt 5 ] && [ ! -e "$TEST_WRAPPER/fired" ]; then
    "$TEST_REAL_GIT" "$@" || exit
    touch "$TEST_WRAPPER/fired" || exit
    printf '%s\n' '<!-- чужая правка -->' >> "$2/docs/tasks/XR-005.md"
    exit
fi
exec "$TEST_REAL_GIT" "$@"
`)
	args := []string{"-C", root, "wake", id, "--clean-commit"}
	if out, err := exec.Command(bin, args...).CombinedOutput(); err == nil || !strings.Contains(string(out), card) {
		t.Fatalf("ждал отказ из-за чужой правки карточки: %v\n%s", err, out)
	}
	if got := sectOf(t, root, id); got != SectBlocked {
		t.Errorf("после отказа строка в %s", got)
	}
	if head := gitOut(t, root, "rev-parse", "HEAD"); head != base {
		t.Errorf("отказ сдвинул HEAD с %s на %s", base, head)
	}
	if saved, ok := chat.ReadAsk(ask); !ok || saved.From != SectBacklog {
		t.Errorf("после отказа потерялась секция возврата вопроса: %+v", saved)
	}
	gitOut(t, root, "restore", "--worktree", "--", card)
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("повтор: %v\n%s", err, out)
	}
	if got := sectOf(t, root, id); got != SectBacklog {
		t.Errorf("после повтора строка в %s", got)
	}
	if _, err := os.Stat(ask); !os.IsNotExist(err) {
		t.Errorf("успешный повтор оставил отвеченный вопрос: %v", err)
	}
}

func TestCleanWakeQuestionPreservesAskOnPublicationFailureOrReplacement(t *testing.T) {
	bin := buildTaskctl(t)
	for _, action := range []string{"reject", "replace"} {
		t.Run(action, func(t *testing.T) {
			root, ask := cleanWakeQuestionFixture(t)
			base := gitOut(t, root, "rev-parse", "HEAD")
			t.Setenv("TEST_ASK", ask)
			t.Setenv("TEST_ACTION", action)
			cleanWakeGitWrapper(t, `#!/bin/sh
if [ "$3" = commit ]; then
    case "$TEST_ACTION" in
        reject) exit 1 ;;
        replace) cp "$TEST_ASK" "$TEST_ASK.new" && mv "$TEST_ASK.new" "$TEST_ASK" || exit ;;
    esac
fi
exec "$TEST_REAL_GIT" "$@"
`)
			out, err := exec.Command(bin, "-C", root, "wake", "XR-005", "--clean-commit").CombinedOutput()
			if err == nil {
				t.Errorf("ждал сообщения об отказе: %s", out)
			}
			headChanged := gitOut(t, root, "rev-parse", "HEAD") != base
			if headChanged != (action == "replace") {
				t.Errorf("неверный результат публикации: %v\n%s", err, out)
			}
			if saved, ok := chat.ReadAsk(ask); !ok || saved.From != SectBacklog {
				t.Errorf("вопрос должен остаться на диске: %+v", saved)
			}
			if action == "reject" {
				if got := sectOf(t, root, "XR-005"); got != SectBlocked {
					t.Errorf("отказ сдвинул строку в %s", got)
				}
				if got := gitOut(t, root, "status", "--porcelain", "--", "docs"); got != "" {
					t.Errorf("отказ оставил правки: %s", got)
				}
				t.Setenv("TEST_ACTION", "retry")
				if out, err := exec.Command(bin, "-C", root, "wake", "XR-005", "--clean-commit").CombinedOutput(); err != nil {
					t.Fatalf("повтор пробуждения: %v\n%s", err, out)
				}
				if got := sectOf(t, root, "XR-005"); got != SectBacklog {
					t.Errorf("повтор не вернул строку в Backlog, она в %s", got)
				}
				if _, err := os.Stat(ask); !os.IsNotExist(err) {
					t.Errorf("успешный повтор оставил вопрос: %v", err)
				}
				if got := gitOut(t, root, "status", "--porcelain", "--", "docs"); got != "" {
					t.Errorf("повтор оставил правки: %s", got)
				}
				if gitOut(t, root, "rev-parse", "HEAD") == base {
					t.Error("повтор не записал коммит")
				}
			}
		})
	}
}

func TestCleanWakeQuestionInterruptedPublication(t *testing.T) {
	bin := buildTaskctl(t)
	for _, phase := range []string{"empty-reflog", "after-commit"} {
		t.Run(phase, func(t *testing.T) {
			root, ask := cleanWakeQuestionFixture(t)
			base := gitOut(t, root, "rev-parse", "HEAD")
			want := SectBlocked
			if phase == "empty-reflog" {
				gitOut(t, root, "reflog", "expire", "--expire=all", "--all")
				writeHook(t, root, "pre-commit", "#!/bin/sh\nexit 1\n")
			} else {
				want = SectBacklog
				cleanWakeGitWrapper(t, `#!/bin/sh
"$TEST_REAL_GIT" "$@" || exit $?
if [ "$3" = commit ]; then exit 1; fi
exit 0
`)
			}
			var first string
			for attempt := 1; attempt <= 2; attempt++ {
				out, err := exec.Command(bin, "-C", root, "wake", "XR-005", "--clean-commit").CombinedOutput()
				if err == nil {
					t.Fatalf("попытка %d сообщила об успехе при оставшемся вопросе: %s", attempt, out)
				}
				if phase == "empty-reflog" && !strings.Contains(string(out), "reflog") {
					t.Fatalf("нет причины отказа до записи: %s", out)
				}
				if phase == "after-commit" && !strings.Contains(string(out), "вопрос") {
					t.Fatalf("нет указания сверить вопрос: %s", out)
				}
				if saved, ok := chat.ReadAsk(ask); !ok || saved.From != SectBacklog {
					t.Fatalf("вопрос потерян: %+v", saved)
				}
				if got := sectOf(t, root, "XR-005"); got != want {
					t.Fatalf("секция %s, ожидалась %s", got, want)
				}
				if got := gitOut(t, root, "status", "--porcelain", "--", "docs"); got != "" {
					t.Fatalf("остались правки: %s", got)
				}
				head := gitOut(t, root, "rev-parse", "HEAD")
				if (head == base) != (phase == "empty-reflog") || attempt == 2 && head != first {
					t.Fatalf("неожиданный коммит при попытке %d: %s", attempt, head)
				}
				first = head
			}
		})
	}
}

func TestCleanWakeQuestionRefusesProtectedParking(t *testing.T) {
	bin := buildTaskctl(t)
	root := setup(t)
	gitSetup(t, root)
	const id = "XR-004"
	ask := chat.AskPath(root, chat.TaskName(id))
	base := gitOut(t, root, "rev-parse", "HEAD")
	args := []string{"-C", root, "move", id, "blocked", "--reason", "вопрос: нужна схема", "-m", "docs(tasks): XR-004 ждёт ответа"}
	out, err := exec.Command(bin, append(args, "--clean-commit")...).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "без --clean-commit") {
		t.Errorf("ждал отказ защищённой парковки: %v\n%s", err, out)
	}
	if _, err := os.Stat(ask); !os.IsNotExist(err) {
		t.Errorf("отказ создал вопрос: %v", err)
	}
	if got := sectOf(t, root, id); got != SectBacklog {
		t.Errorf("отказ переместил строку в %s", got)
	}
	if head := gitOut(t, root, "rev-parse", "HEAD"); head != base {
		t.Errorf("отказ сдвинул HEAD с %s на %s", base, head)
	}
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("обычная парковка: %v\n%s", err, out)
	}
	if got := sectOf(t, root, id); got != SectBlocked {
		t.Errorf("обычная парковка оставила строку в %s", got)
	}
	if saved, ok := chat.ReadAsk(ask); !ok || saved.From != SectBacklog {
		t.Errorf("обычная парковка не сохранила секцию возврата: %+v", saved)
	}
}
