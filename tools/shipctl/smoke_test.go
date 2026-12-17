package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Двухступенчатый Check (LLD DK-400, решение 7): очередь выката держит выкат
// без отметки smoke, а не незакрытая задача. Отметка это строка «smoke
// прогнан, <дата>» в разделе «Выкат» файла задачи.

// deployedCheckTask имитирует выкаченную задачу в Check: коммит кода с ID в
// subject и файл задачи с записью слияния. smoke-строка дописывается в файл,
// если прогон уже состоялся.
func deployedCheckTask(t *testing.T, root, id, smoke string) {
	t.Helper()
	codeCommit(t, root, id, id+".txt")
	sha := gitT(t, root, "rev-parse", "--short", "HEAD")
	doc := "# " + id + ": ждёт приёмки\n\n## Выкат\n\n- 2026-08-01 слито: " + sha + "\n"
	if smoke != "" {
		doc += "- " + smokeNote + ", " + smoke + "\n"
	}
	write(t, root, "docs/tasks/"+id+".md", doc)
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): "+id+" файл задачи")
}

// Сессия прогонявшего едет в отметке smoke хвостом (DK-1360): в харнесе это
// хвост «сессия <ID>» из окружения сессии, вне харнеса отметка остаётся без
// хвоста, как прежде.
func TestSmokeMarkCarriesSessionTail(t *testing.T) {
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "ses-smoke-1")
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-009"}); err != nil {
		t.Fatalf("smoke в живой сессии не отметился: %v", err)
	}
	doc, err := os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-009.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), ", сессия ses-smoke-1") {
		t.Fatalf("отметка smoke не несёт хвост сессии:\n%s", doc)
	}
	root, _ = setup(t, rowInProg, "| XR-010 | Ждёт проверки | task | P2 | 30 (25+5+0+0+0) |  |\n")
	deployedCheckTask(t, root, "XR-010", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-010"}); err != nil {
		t.Fatalf("smoke вне харнеса не отметился: %v", err)
	}
	doc, err = os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-010.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), ", сессия ") {
		t.Fatalf("вне харнеса у отметки появился хвост сессии:\n%s", doc)
	}
}

// TestSmokeMarkFreesQueue: выкат с отметкой smoke освобождает очередь до
// закрытия строки пользователем. Следующее слияние едет одиночным выкатом, а
// не поездом, и status называет очередь свободной, видя приёмку глазами за
// человеком. На старом коде отметки не существовало, и слияние уходило в
// поездной режим.
func TestSmokeMarkFreesQueue(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "2026-08-02")

	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Deploy: "true"})
	if err != nil {
		t.Fatalf("выкат с отметкой smoke должен освобождать очередь: %v", err)
	}
	if strings.Contains(msg, "слияние поездное") || !strings.Contains(msg, "выкат прошёл") {
		t.Fatalf("слияние должно пройти одиночным выкатом, а не поездом: %q", msg)
	}
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "очередь свободна") || !strings.Contains(st, "smoke прогнан за XR-009") {
		t.Fatalf("status должен видеть в Check задачу с прогнанным smoke и свободную очередь:\n%s", st)
	}
}

// TestQueueHeldByRecordWithoutSmoke: запись слияния без отметки smoke держит
// очередь, как и до двухступенчатого Check. Отметка это ослабление, а не
// отмена инварианта «непроверенный выкат один».
func TestQueueHeldByRecordWithoutSmoke(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "")

	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "очередь занята: XR-009") || !strings.Contains(msg, "слияние поездное") {
		t.Fatalf("выкат без отметки smoke должен держать очередь: %q", msg)
	}
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "очередь занята: XR-009") || !strings.Contains(st, "shipctl smoke XR-009") {
		t.Fatalf("status обязан назвать путь освобождения очереди:\n%s", st)
	}
}

// TestSmokeStaleAfterRework: круг доработки дописывает в раздел новую строку
// слияния, и отметка прошлого круга новый выкат не прикрывает: считается
// отметка после последней записи, иначе доработка ехала бы на прод мимо
// инварианта.
func TestSmokeStaleAfterRework(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "2026-08-02")
	f, _ := os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-009.md"))
	write(t, root, "docs/tasks/XR-009.md", string(f)+"- 2026-08-15 слито: abc1234\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-009 круг доработки")

	branchWithFix(t, root)
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "очередь занята: XR-009") || !strings.Contains(msg, "слияние поездное") {
		t.Fatalf("отметка прошлого круга не должна прикрывать новый выкат: %q", msg)
	}
}

// TestSmokeCommand: отметку ставит команда после прогона агентской части
// сценария, повторная отметка отбивается, а очередь команда освобождает
// сразу.
func TestSmokeCommand(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")

	msg, err := cmdSmoke(root, SmokeParams{ID: "XR-009"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "очередь выката задача больше не держит") {
		t.Fatalf("команда молчит про освобождение очереди: %q", msg)
	}
	body, err := os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-009.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "## Выкат\n\n") || !strings.Contains(string(body), "- "+smokeNote+", ") {
		t.Fatalf("отметка не встала в раздел «Выкат»:\n%s", body)
	}
	if log := gitT(t, root, "log", "--format=%s"); !strings.Contains(log, "docs(tasks): XR-009 smoke прогнан") {
		t.Fatalf("коммит отметки не найден:\n%s", log)
	}

	// Повторная отметка на тот же выкат не нужна.
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-009"}); err == nil ||
		!strings.Contains(err.Error(), "уже отмечен") {
		t.Fatalf("повторная отметка должна отбиваться: %v", err)
	}

	// Освобождённая очередь пропускает следующее слияние с выкатом.
	branchWithFix(t, root)
	msg, err = cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Deploy: "true"})
	if err != nil {
		t.Fatalf("после отметки очередь должна быть свободна: %v", err)
	}
	if !strings.Contains(msg, "выкат прошёл") {
		t.Fatalf("слияние должно доехать до выката: %q", msg)
	}
}

func TestSmokePublishesAfterOriginAdvances(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck+strings.ReplaceAll(rowCheck, "XR-009", "XR-010"))
	deployedCheckTask(t, root, "XR-009", "")
	deployedCheckTask(t, root, "XR-010", "")
	bare := addRemote(t, root)
	peer := t.TempDir()
	gitT(t, peer, "clone", bare, ".")
	gitT(t, peer, "config", "user.name", "peer")
	gitT(t, peer, "config", "user.email", "peer@test")
	for n := 0; n < 8; n++ {
		gitT(t, peer, "commit", "--allow-empty", "-qm", "XR-150 шаг независимой задачи")
	}
	gitT(t, peer, "push")
	beforeRetry := gitT(t, peer, "rev-parse", "HEAD")
	hooks := t.TempDir()
	gitT(t, root, "config", "core.hooksPath", hooks)
	firstPush, retryPush, localEdit := filepath.Join(hooks, "first"), filepath.Join(hooks, "retry"), filepath.Join(hooks, "local-edit")
	script := fmt.Sprintf(`#!/bin/sh
set -e
if [ -f %q ] && [ ! -f %q ]; then
  touch %q
  git -C %q commit --allow-empty -qm 'XR-150 продвинул main во время повтора'
  git -C %q push
elif [ -f %q ] && [ ! -f %q ]; then
  touch %q
  echo "соседняя правка" > docs/tasks/local.md
  git add docs/tasks/local.md
  git commit -qm 'docs(tasks): независимая запись' -- docs/tasks/local.md
fi
touch %q
`, firstPush, retryPush, retryPush, peer, peer, retryPush, localEdit, localEdit, firstPush)
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	write(t, root, "staged.txt", "staged\n")
	gitT(t, root, "add", "staged.txt")
	write(t, root, "untracked.txt", "untracked\n")
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-009"}); err != nil {
		t.Fatal(err)
	}
	first := gitT(t, root, "rev-parse", "HEAD")
	msg, err := cmdSmoke(root, SmokeParams{ID: "XR-010", Push: true})
	if err != nil {
		t.Fatal(err)
	}
	smoke := gitT(t, root, "rev-parse", "--short", "HEAD^")
	if !strings.Contains(msg, "коммит "+smoke+", запушено после обновления main") {
		t.Fatalf("отчёт о повторе: %s", msg)
	}
	remote := gitT(t, peer, "rev-parse", "HEAD")
	if remote == beforeRetry || gitT(t, root, "rev-parse", "HEAD~3") != remote ||
		gitT(t, root, "rev-parse", "HEAD") != gitT(t, bare, "rev-parse", "main") {
		t.Fatal("обе отметки должны быть опубликованы поверх актуального origin/main")
	}
	backups := strings.Fields(gitT(t, root, "for-each-ref", "--format=%(objectname)", "refs/devkit/board-before-publish/"))
	if len(backups) != 2 {
		t.Fatalf("ожидались две локальные вершины: %v", backups)
	}
	original := backups[0]
	if gitT(t, root, "show", "--format=%s", "--no-patch", original) != "docs(tasks): независимая запись" {
		original = backups[1]
	}
	if got := gitT(t, root, "rev-parse", original+"^^"); got != first {
		t.Fatalf("потеряна исходная локальная история: %s", got)
	}
	if got := gitT(t, bare, "show", "main:docs/tasks/local.md"); got != "соседняя правка" {
		t.Fatalf("независимая локальная запись: %s", got)
	}
	for _, id := range []string{"XR-009", "XR-010"} {
		doc := gitT(t, bare, "show", "main:docs/tasks/"+id+".md")
		if !strings.Contains(doc, smokeNote) {
			t.Fatalf("отметка %s не опубликована: %s", id, doc)
		}
	}
	if status := gitT(t, root, "status", "--porcelain", "--", "staged.txt", "untracked.txt"); status != "A  staged.txt\n?? untracked.txt" {
		t.Fatalf("локальные файлы: %s", status)
	}
}

func TestSmokePreservesServerRefusal(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "")
	bare := addRemote(t, root)
	remote := gitT(t, bare, "rev-parse", "main")
	attempts := filepath.Join(t.TempDir(), "push-attempts")
	hook := fmt.Sprintf("#!/bin/sh\necho push >> %q\necho 'board publication denied' >&2\nexit 1\n", attempts)
	if err := os.WriteFile(filepath.Join(bare, "hooks", "pre-receive"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	_, err := cmdSmoke(root, SmokeParams{ID: "XR-009", Push: true})
	if err == nil || !strings.Contains(err.Error(), "board publication denied") {
		t.Fatalf("отказ сервера должен быть виден: %v", err)
	}
	if data, err := os.ReadFile(attempts); err != nil || string(data) != "push\n" {
		t.Fatalf("сервер должен получить один пуш: %q, %v", data, err)
	}
	if gitT(t, bare, "rev-parse", "main") != remote || gitT(t, root, "rev-parse", "HEAD^") != remote {
		t.Fatal("серверный отказ должен сохранить отметку только локально")
	}
	if doc := gitT(t, root, "show", "HEAD:docs/tasks/XR-009.md"); !strings.Contains(doc, smokeNote) {
		t.Fatalf("отметка потеряна: %s", doc)
	}
}

// TestSmokeIgnoresForeignDirty: чужое незакоммиченное мимо файлов задачи не
// должно отбивать smoke, той же сужением предусловия, что у merge (DK-720).
func TestSmokeIgnoresForeignDirty(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	write(t, root, "docs/tasks/XR-777.md", "# XR-777: чужая задача\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-777 заведена")
	codeCommit(t, root, "XR-009", "nine.txt")
	write(t, root, "docs/tasks/XR-777.md", "# XR-777: чужая задача\n\nправка соседней сессии\n")
	msg, err := cmdSmoke(root, SmokeParams{ID: "XR-009"})
	if err != nil {
		t.Fatalf("чужая правка мимо файлов задачи не должна отбивать smoke: %v", err)
	}
	if !strings.Contains(msg, "очередь выката задача больше не держит") {
		t.Fatalf("отметка не прошла: %q", msg)
	}
}

// TestSmokeRefusedOnOwnFileDirty: незакоммиченное по файлу самой задачи
// по-прежнему отбивает smoke, и отказ называет именно этот путь.
func TestSmokeRefusedOnOwnFileDirty(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	codeCommit(t, root, "XR-009", "nine.txt")
	write(t, root, "nine.txt", "недокоммиченное\n")
	_, err := cmdSmoke(root, SmokeParams{ID: "XR-009"})
	if err == nil || !strings.Contains(err.Error(), "nine.txt") {
		t.Fatalf("smoke должен отбиться по своему файлу и назвать его: %v", err)
	}
}

// TestSmokeRefusedWithoutDeploy: отметка нужна ровно задаче в Check с
// непроверенным выкатом. Бескодовой задаче в Check и задаче вне Check она не
// ставится: освобождать нечего, а лишняя отметка только путала бы запись.
func TestSmokeRefusedWithoutDeploy(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowLLD)
	lldCommit(t, root, "XR-005")
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-005"}); err == nil ||
		!strings.Contains(err.Error(), "нет непроверенного выката") {
		t.Fatalf("бескодовой задаче отметка не нужна: %v", err)
	}
	if _, err := cmdSmoke(root, SmokeParams{ID: "XR-001"}); err == nil ||
		!strings.Contains(err.Error(), "не в Check") {
		t.Fatalf("задаче вне Check отметка не ставится: %v", err)
	}
}

func TestSmokeArchivedTask(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	const id = "XR-009"
	const archived = "docs/tasks/archive/2026/XR-009.md"
	initial := gitT(t, root, "rev-parse", "HEAD")
	deployedCheckTask(t, root, id, "")
	if err := os.MkdirAll(filepath.Join(root, "docs/tasks/archive/2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "mv", taskFilePath(root, id), archived)
	write(t, root, "docs/TASKS-archive.md", "| XR-009 | Закрытая | task | P2 | 2026-08-02 | [карточка](tasks/archive/2026/XR-009.md) |\n")
	gitT(t, root, "add", "docs/TASKS-archive.md")
	gitT(t, root, "commit", "-qm", "docs(tasks): архивная карточка")

	gitT(t, root, "tag", "-f", deployTag, initial)
	if _, err := cmdSmoke(root, SmokeParams{ID: id}); err == nil || !strings.Contains(err.Error(), "не подтверждён по deployed") {
		t.Fatalf("ожидался отказ до выката: %v", err)
	}
	gitT(t, root, "tag", "-f", deployTag)
	msg, err := cmdSmoke(root, SmokeParams{ID: id})
	if err != nil || !strings.Contains(msg, "taskctl reopen") {
		t.Fatalf("архивная отметка: %s, %v", msg, err)
	}
	doc, err := os.ReadFile(filepath.Join(root, archived))
	if err != nil || !strings.Contains(string(doc), "- "+smokeNote+", ") {
		t.Fatalf("в архивной карточке нет отметки: %s, %v", doc, err)
	}
	if paths := gitT(t, root, "show", "--format=", "--name-only", "HEAD"); paths != archived {
		t.Fatalf("изменены другие файлы: %s", paths)
	}
	if _, err := cmdSmoke(root, SmokeParams{ID: id}); err == nil || !strings.Contains(err.Error(), "уже отмечен") {
		t.Fatalf("ожидался отказ повторной отметки: %v", err)
	}
}

// TestSmokeDoneParse: разбор отметки берёт раздел «Выкат» мимо цитат и
// прозы, и действующей считается отметка после последней строки с коммитами.
func TestSmokeDoneParse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cases := []struct {
		name string
		doc  string
		want bool
	}{
		{"отметка после записи", "## Выкат\n\n- 2026-08-01 слито: 1a2b3c4\n- smoke прогнан, 2026-08-02\n", true},
		{"отметки нет", "## Выкат\n\n- 2026-08-01 слито: 1a2b3c4\n", false},
		{"новый круг после отметки", "## Выкат\n\n- 2026-08-01 слито: 1a2b3c4\n- smoke прогнан, 2026-08-02\n- 2026-08-15 слито: 5d6e7f8\n", false},
		{"отметка без записи", "## Выкат\n\n- smoke прогнан, 2026-08-02\n", true},
		{"проза с двоеточием", "## Выкат\n\n- smoke прогнан, 2026-08-02\n- перевыкат руками, коммит не записан: позже\n", true},
		{"отметка в цитате", "## Сценарий проверки\n\n```\n## Выкат\n\n- smoke прогнан, 2026-08-02\n```\n\n## Выкат\n\n- 2026-08-01 слито: 1a2b3c4\n", false},
		{"раздела нет", "## Ревью\n\n- замечание: исправлено\n", false},
	}
	for _, c := range cases {
		write(t, root, "docs/tasks/XR-777.md", "# XR-777: задача\n\n"+c.doc)
		got, err := smokeDone(root, "XR-777")
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: smokeDone = %v, ждал %v", c.name, got, c.want)
		}
	}
	if got, err := smokeDone(root, "XR-778"); err != nil || got {
		t.Errorf("задача без файла: %v, %v", got, err)
	}
}

// TestStatusNamesWhoWaitsForHuman: после smoke status называет ждущих человека
// поимённо и с видом приёмки, а агентскую строку отдаёт тику сторожка. До
// DK-516 обе строки шли одной фразой «приёмка глазами за пользователем», и
// совет «закрыть задачу» стоял над строкой, закрывать которую было некому.
func TestStatusNamesWhoWaitsForHuman(t *testing.T) {
	t.Parallel()
	userRow := "| XR-008 | Ждёт глаз [приёмка: user] | task | P2 | 30 (25+5+0+0+0) |  |\n"
	root, _ := setup(t, rowInProg, rowCheck+userRow)
	deployedCheckTask(t, root, "XR-009", "2026-08-02")
	write(t, root, "docs/tasks/XR-009.md", readDoc(t, root, "XR-009")+"\n## Проверка\n\n- прогон пройден, вывод вложен.\n")
	deployedCheckTask(t, root, "XR-008", "2026-08-02")

	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "ждут человека в Check: XR-008 (user)") {
		t.Fatalf("status не называет ждущего человека поимённо и с видом:\n%s", st)
	}
	if !strings.Contains(st, "агентские XR-009 закроет тик devkitctl watch") {
		t.Fatalf("status не отдаёт агентскую строку тику:\n%s", st)
	}
	if strings.Contains(st, "приёмка глазами за пользователем") {
		t.Fatalf("общая фраза про приёмку глазами осталась:\n%s", st)
	}
	last := st[strings.LastIndex(st, "\n")+1:]
	if !strings.Contains(last, "приёмка за человеком по XR-008 (user)") {
		t.Fatalf("совет не называет, за кем приёмка: %q", last)
	}
	if !strings.Contains(last, "XR-009 доведёт до Done тик") {
		t.Fatalf("совет зовёт закрывать руками то, что закрывает тик: %q", last)
	}
}

// TestStatusNamesEmptyVerification: агентская строка с прогнанным smoke, но
// пустым разделом «Проверка», тику не по зубам (ворота close требуют вывода),
// и status зовёт вложить вывод, а не ждать закрытия.
func TestStatusNamesEmptyVerification(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, rowCheck)
	deployedCheckTask(t, root, "XR-009", "2026-08-02")

	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "вложить вывод прогона в раздел «Проверка» файла задачи XR-009") {
		t.Fatalf("status молчит про пустой раздел «Проверка»:\n%s", st)
	}
	if strings.Contains(st, "XR-009 доведёт до Done тик") {
		t.Fatalf("status обещает закрытие тиком там, где ворота close откажут:\n%s", st)
	}
}

// readDoc читает файл задачи стенда.
func readDoc(t *testing.T, root, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "docs", "tasks", id+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestStatusSilentOnFailedCheck: строку с непогашенным провалом status тику не
// обещает. Отбор `taskctl closable` её не отдаёт (сначала чинится прод), и
// обещание закрытия расходилось бы с тем, что тик сделает на самом деле.
func TestStatusSilentOnFailedCheck(t *testing.T) {
	t.Parallel()
	failRow := "| XR-009 | Ждёт проверки [провал: упал вход] | task | P2 | 30 (25+5+0+0+0) |  |\n"
	root, _ := setup(t, rowInProg, failRow)
	deployedCheckTask(t, root, "XR-009", "2026-08-02")
	write(t, root, "docs/tasks/XR-009.md", readDoc(t, root, "XR-009")+"\n## Проверка\n\n- прогон пройден, вывод вложен.\n")

	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st, "закроет тик devkitctl watch") {
		t.Fatalf("status обещает закрытие тиком строке с непогашенным провалом:\n%s", st)
	}
	if !strings.Contains(st, "провал проверки за XR-009") {
		t.Fatalf("строка провала пропала из status:\n%s", st)
	}
}
