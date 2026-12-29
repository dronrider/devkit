package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// branchNoID заводит ветку задачи, в коммитах которой ID не упомянут: ровно
// тот случай, ради которого коммиты пишутся в файл задачи. Тестовый файл
// выводится из имени правки, чтобы второй круг доработки дал свой тест, а не
// повторил уже слитый в main.
func branchNoID(t *testing.T, root, id, branch, file string) {
	t.Helper()
	gitT(t, root, "checkout", "-qb", branch, "main")
	write(t, root, file, "правка\n")
	write(t, root, strings.TrimSuffix(file, filepath.Ext(file))+"_test.go", "package main\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "fix: правка без номера задачи")
	completeReviewAudit(t, root, id, true)
}

func TestMergeRecordPreservesDirtyBoard(t *testing.T) {
	t.Parallel()
	root, callLog := setup(t, rowInProg, "")
	branchWithFix(t, root)
	const board = "docs/TASKS.md"
	committed, err := os.ReadFile(filepath.Join(root, board))
	if err != nil {
		t.Fatal(err)
	}
	staged := string(committed) + "<!-- правка в индексе -->\n"
	write(t, root, board, staged)
	gitT(t, root, "add", "--", board)
	working := staged + "<!-- правка в рабочем дереве -->\n"
	write(t, root, board, working)

	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if files := gitT(t, root, "show", "--name-only", "--format=", "HEAD"); files != "docs/tasks/XR-001.md" {
		t.Errorf("в коммите записи слияния оказались чужие файлы: %s", files)
	}
	if got := gitT(t, root, "show", ":"+board); got != strings.TrimSpace(staged) {
		t.Errorf("снимок доски в индексе изменился: %q", got)
	}
	if got, err := os.ReadFile(filepath.Join(root, board)); err != nil || string(got) != working {
		t.Errorf("доска в рабочем дереве изменилась: %q, %v", got, err)
	}
	calls, err := os.ReadFile(callLog)
	if err == nil && strings.Contains(string(calls), " wake --quiet") {
		t.Errorf("с грязной доской запущен обход ждущих: %s", calls)
	}
	if !strings.Contains(msg, "обход ждущих отложен") {
		t.Errorf("в отчёте не сказано об отложенном обходе: %s", msg)
	}
}

func TestMergeRecordRefusesDirtyTaskFileBeforeFastForward(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	base := gitT(t, root, "rev-parse", "main")
	branch := gitT(t, root, "rev-parse", "HEAD")
	const card = "docs/tasks/XR-001.md"
	working := gitT(t, root, "show", "HEAD:"+card) + "\n\nНезавершённая правка карточки.\n"
	write(t, root, card, working)
	gitT(t, root, "add", "--", card)

	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil || !strings.Contains(err.Error(), card) {
		t.Errorf("ожидал отказ с путём %s, получил %v", card, err)
	}
	if got := gitT(t, root, "rev-parse", "main"); got != base {
		t.Errorf("main сдвинулась с %s на %s", base, got)
	}
	if got := gitT(t, root, "rev-parse", "xr-001-fix"); got != branch {
		t.Errorf("ветка задачи сдвинулась с %s на %s", branch, got)
	}
	if got := gitT(t, root, "show", ":"+card); got != strings.TrimSpace(working) {
		t.Errorf("снимок карточки в индексе изменился: %q", got)
	}
}

func TestMergeRecordRefusesDirtyBoardBeforeDocsFastForward(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	base := gitT(t, root, "rev-parse", "main")
	gitT(t, root, "checkout", "-qb", "xr-001-docs")
	write(t, root, "docs/help.md", "# Справка\n")
	gitT(t, root, "add", "docs/help.md")
	gitT(t, root, "commit", "-qm", "docs: XR-001 справка")
	completeReviewAudit(t, root, "XR-001", true)
	branch := gitT(t, root, "rev-parse", "HEAD")
	const board = "docs/TASKS.md"
	working := gitT(t, root, "show", "HEAD:"+board) + "\n<!-- поздняя правка доски -->\n"
	test := "printf '%s' '" + working + "' > '" + filepath.Join(root, board) + "'"

	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: test}); err == nil || !strings.Contains(err.Error(), board) {
		t.Errorf("ожидал отказ с путём %s, получил %v", board, err)
	}
	if got := gitT(t, root, "rev-parse", "main"); got != base {
		t.Errorf("main сдвинулась с %s на %s", base, got)
	}
	if got := gitT(t, root, "rev-parse", "xr-001-docs"); got != branch {
		t.Errorf("ветка задачи сдвинулась с %s на %s", branch, got)
	}
	if got, err := os.ReadFile(filepath.Join(root, board)); err != nil || string(got) != working {
		t.Errorf("доска в рабочем дереве изменилась: %q, %v", got, err)
	}
}

func TestMergeRecordRefusesFastForwardWithoutRecord(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	branch := gitT(t, root, "rev-parse", "HEAD")
	gitT(t, root, "checkout", "main")
	gitT(t, root, "merge", "--ff-only", "xr-001-fix")
	gitT(t, root, "checkout", "xr-001-fix")

	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err == nil ||
		!strings.Contains(err.Error(), "git reflog") || !strings.Contains(err.Error(), branch) {
		t.Fatalf("ожидал подсказку по восстановлению записи слияния, получил %v", err)
	}
	if got := gitT(t, root, "rev-parse", "xr-001-fix"); got != branch {
		t.Errorf("ветка задачи сдвинулась с %s на %s", branch, got)
	}
}

func TestMergeRecordRefusesRebasedFastForwardWithoutRecord(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	enableShipUI(t, root)
	approveShipUI(t, root)
	const branch = "xr-001-fix"
	queueBranch(t, root, "XR-001", branch, "code.txt")
	source := gitT(t, root, "rev-parse", branch)
	board := gitT(t, root, "show", "HEAD:docs/TASKS.md")
	write(t, root, "docs/TASKS.md", board+"\n<!-- независимая правка доски -->\n")
	gitT(t, root, "commit", "-qam", "docs(tasks): XR-002 правка доски")

	hooks := t.TempDir()
	gitT(t, root, "config", "core.hooksPath", hooks)
	write(t, hooks, "pre-commit", "#!/bin/sh\nexit 1\n")
	hook := filepath.Join(hooks, "pre-commit")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	params := MergeParams{ID: "XR-001", Test: "true"}
	if _, err := cmdMerge(root, params); err == nil || !strings.Contains(err.Error(), "коммиты не записаны") {
		t.Fatalf("ожидал отказ при записи после fast-forward, получил %v", err)
	}
	merged := gitT(t, root, "rev-parse", "main")
	if merged == source {
		t.Fatal("кандидат на слияние должен быть перебазирован")
	}
	if _, err := git(root, "merge-base", "--is-ancestor", source, merged); err == nil {
		t.Fatal("исходная вершина уже входит в main, случай не воспроизведён")
	}
	// Убираем только рабочую запись, оставшуюся после отказа хука.
	gitT(t, root, "restore", "--", "docs/tasks/XR-001.md")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMerge(root, params); err == nil ||
		!strings.Contains(err.Error(), "git reflog") || !strings.Contains(err.Error(), merged) {
		t.Fatalf("ожидал подсказку о записи перебазированного кандидата %s, получил %v", merged, err)
	}
	if got := gitT(t, root, "rev-parse", branch); got != source {
		t.Errorf("ветка задачи сдвинулась с %s на %s", source, got)
	}
	if got := gitT(t, root, "rev-parse", "main"); got != merged {
		t.Errorf("main сдвинулась с %s на %s", merged, got)
	}
}

func TestMergeRecordIgnoresBoardCommitAfterFastForward(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	branchWithFix(t, root)
	candidate := gitT(t, root, "rev-parse", "HEAD")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$3" = merge ] && [ "$4" = --ff-only ]; then
    "$TEST_REAL_GIT" "$@" || exit
    printf '%s\n' '<!-- поздний коммит доски -->' >> "$2/docs/TASKS.md" || exit
    unset GIT_REFLOG_ACTION
    exec "$TEST_REAL_GIT" -C "$2" -c commit.gpgsign=false commit -qm 'docs(tasks): XR-002 поздняя запись' -- docs/TASKS.md
fi
exec "$TEST_REAL_GIT" "$@"
`
	write(t, bin, "git", script)
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_REAL_GIT", realGit)

	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	late := gitT(t, root, "log", "-1", "--format=%H", "--grep=XR-002 поздняя запись", "main")
	if late == "" {
		t.Fatal("поздний коммит доски не появился в истории main")
	}
	recorded, err := mergedShas(root, "XR-001")
	if err != nil || len(recorded) != 1 || !inRecord(recorded, candidate) {
		t.Errorf("ждал в записи только кандидата %s, получил %v, %v", candidate, recorded, err)
	}
}

func TestMergeRecordPreservesLateCardEdit(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	const card = "docs/tasks/XR-001.md"
	const marker = "Незавершённая поздняя правка карточки."
	sha := gitT(t, root, "rev-parse", "--short", "HEAD")
	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$3" = commit ]; then
    printf '\n%s\n' '` + marker + `' >> "$2/` + card + `" || exit
fi
exec "$TEST_REAL_GIT" "$@"
`
	write(t, bin, "git", script)
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_REAL_GIT", realGit)

	if _, err := recordMerge(root, "XR-001", []string{sha}); err != nil {
		t.Fatal(err)
	}
	if doc := gitT(t, root, "show", "HEAD:"+card); strings.Contains(doc, marker) || !strings.Contains(doc, "слито: "+sha) {
		t.Errorf("в коммите неверное содержимое карточки: %s", doc)
	}
	if got := gitT(t, root, "diff", "--cached", "--name-only"); got != "" {
		t.Errorf("индекс разошёлся с коммитом: %s", got)
	}
	if got, err := os.ReadFile(filepath.Join(root, card)); err != nil || !strings.Contains(string(got), marker) {
		t.Errorf("поздняя правка потерялась: %q, %v", got, err)
	}
}

// TestMergeRecordsCommits: слияние пишет коммиты диапазона в файл задачи, и
// дальше очередь держится этой записью, а не ID в subject. Без записи merge
// следующей задачи прошёл бы при непроверенном выкате на проде.
func TestMergeRecordsCommits(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchNoID(t, root, "XR-001", "xr-001-fix", "code.txt")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "в коммитах ветки нет XR-001 в subject") {
		t.Fatalf("про потерянный ID должно быть сказано: %q", msg)
	}
	if !strings.Contains(msg, "коммиты задачи записаны") {
		t.Fatalf("про запись должно быть сказано: %q", msg)
	}
	rec, err := mergedShas(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(rec) != 1 {
		t.Fatalf("в записи ждал один коммит, получил %v", rec)
	}
	code := gitT(t, root, "log", "main", "--format=%h", "--grep", "правка без номера")
	if _, err := cmdShip(root, ShipParams{Deploy: "true"}); err != nil {
		t.Fatalf("запись слияния не позволила подготовить выкат: %v", err)
	}
	if !inRecord(rec, code) {
		t.Fatalf("записан не тот коммит: %v против %s", rec, code)
	}
	// Коммит записи трогает только docs/, поэтому кодом не считается и в
	// очередь задачу не тянет сам по себе.
	if files := gitT(t, root, "show", "--name-only", "--pretty=", "main"); !docsOnly(files) {
		t.Fatalf("коммит записи трогает не только docs/: %s", files)
	}

	// Отражаем выполненный выкат в доске, которую стаб taskctl не двигает.
	// Следующее локальное слияние проходит, очередь выпуска остаётся занятой.
	board, err := os.ReadFile(filepath.Join(root, "docs", "TASKS.md"))
	if err != nil {
		t.Fatal(err)
	}
	moved := strings.Replace(string(board), "## In progress\n\n"+section(rowInProg),
		"## In progress\n\n"+section(rowInProg3), 1)
	moved = strings.Replace(moved, "## Check\n\nНет.\n", "## Check\n\n"+section(rowInProg), 1)
	write(t, root, "docs/TASKS.md", moved)
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 в Check")

	taskWithScenario(t, root, "XR-003")
	branchFor(t, root, "XR-003", "xr-003-fix", "b.txt")
	msg, err = cmdMerge(root, MergeParams{ID: "XR-003", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	// Запись связывает коммит без ID с ожидающей проверки XR-001.
	if !strings.Contains(msg, "очередь занята: XR-001") {
		t.Fatalf("очередь должна держаться записью, а не ID в subject: %q", msg)
	}
	if !strings.Contains(msg, "удерживает публикацию и выкат") {
		t.Fatalf("при занятой очереди слияние должно стать поездным: %q", msg)
	}
}

// TestTrainTasksFromRecord: состав поезда собирается по записи. Задача с
// коммитами без ID иначе уехала бы на прод, не попав ни в поезд, ни в Check.
func TestTrainTasksFromRecord(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg+rowInProg3, "")
	branchNoID(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	st, err := cmdStatus(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, "поезд: XR-001 слиты") {
		t.Fatalf("задача с коммитами без ID пропала из поезда:\n%s", st)
	}
}

// TestRevertFromRecord: откат находит коммиты задачи по записи. Раньше он
// отвечал «откатывать нечего», и прод оставался сломанным.
func TestRevertFromRecord(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchNoID(t, root, "XR-001", "xr-001-fix", "code.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	msg, err := cmdRevert(root, RevertParams{ID: "XR-001", Test: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "откачено коммитов: 1") {
		t.Fatalf("откат по записи: %q", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "code.txt")); string(got) != "old\n" {
		t.Fatalf("код не откатился: %q", got)
	}
}

// TestRecordSecondRound: круг доработки после возврата из Check дописывает
// строку в тот же раздел, прежние коммиты остаются в записи.
func TestRecordSecondRound(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	branchNoID(t, root, "XR-001", "xr-001-fix", "code.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	first, err := mergedShas(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	branchNoID(t, root, "XR-001", "xr-001-fix2", "code2.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatal(err)
	}
	second, err := mergedShas(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != len(first)+1 {
		t.Fatalf("второй круг должен дописать коммит: было %v, стало %v", first, second)
	}
	body, _ := os.ReadFile(filepath.Join(root, "docs", "tasks", "XR-001.md"))
	if n := strings.Count(string(body), mergedSection); n != 1 {
		t.Fatalf("раздел «Выкат» задвоился (%d):\n%s", n, body)
	}
	if !strings.Contains(string(body), "## Ревью") {
		t.Fatalf("запись съела соседний раздел:\n%s", body)
	}
}

// TestMergedShasParse: разбор берёт из раздела только коммиты и не путается
// в соседних разделах и прозе.
func TestMergedShasParse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "docs/tasks/XR-001.md", "# XR-001: заголовок\n\n"+
		"## Выкат\n\n- 2026-08-02 слито: 1a2b3c4, 5d6e7f8\n- 2026-08-03 слито: abcdef1\n"+
		"- перевыкат руками, коммит не записан\n\n"+
		"## Ревью\n\n- замечание про 9999999: исправлено\n")
	got, err := mergedShas(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1a2b3c4", "5d6e7f8", "abcdef1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("разбор записи: %v, ждал %v", got, want)
	}
	if none, err := mergedShas(root, "XR-777"); err != nil || none != nil {
		t.Fatalf("задача без файла: %v, %v", none, err)
	}
}

// TestMergedShasSkipsFenced: вывод, вложенный в файл задачи по сценарию
// проверки, цитирует чужую запись выката. Читая её как свою, очередь считает
// выкаченной не ту задачу: sha из цитаты в логе есть.
func TestMergedShasSkipsFenced(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "docs/tasks/XR-001.md", "# XR-001: заголовок\n\n"+
		"## Сценарий проверки\n\nВывод shipctl merge на синтетической доске:\n\n"+
		"```\n## Выкат\n\n- 2026-08-01 слито: 9999999, 8888888\n```\n\n"+
		"## Выкат\n\n- 2026-08-02 слито: 1a2b3c4\n")
	got, err := mergedShas(root, "XR-001")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "1a2b3c4" {
		t.Fatalf("цитата из ограждённого блока попала в запись: %v", got)
	}
}

// TestAppendToSectionSkipsFenced: запись нового круга ищет свой раздел мимо
// цитаты, иначе строка уедет внутрь ограждённого блока и запись потеряется.
func TestAppendToSectionSkipsFenced(t *testing.T) {
	t.Parallel()
	doc := "# XR-001: задача\n\n## Ход работы\n\n~~~\n## Выкат\n\n- 2026-08-01 слито: 9999999\n~~~\n\n" +
		"## Выкат\n\n- 2026-08-02 слито: 1111111\n"
	got := appendToSection(doc, "- 2026-08-03 слито: 2222222")
	want := "# XR-001: задача\n\n## Ход работы\n\n~~~\n## Выкат\n\n- 2026-08-01 слито: 9999999\n~~~\n\n" +
		"## Выкат\n\n- 2026-08-02 слито: 1111111\n- 2026-08-03 слито: 2222222\n"
	if got != want {
		t.Fatalf("строка встала не в свой раздел:\n%s", got)
	}
	// Раздела нет вовсе, есть только цитата: заводится настоящий раздел в
	// конце файла, а не дописывается строка в чужой вывод.
	only := "# XR-001: задача\n\n```\n## Выкат\n\n- 2026-08-01 слито: 9999999\n```\n"
	if got := appendToSection(only, "- 2026-08-03 слито: 2222222"); !strings.HasSuffix(got,
		"```\n\n## Выкат\n\n- 2026-08-03 слито: 2222222\n") {
		t.Fatalf("раздел не заведён рядом с цитатой:\n%s", got)
	}
}

// TestMergeIgnoresFencedReviewNote: замечание, процитированное в выводе
// внутри файла задачи, отбивало слияние, хотя своё ревью закрыто.
func TestMergeIgnoresFencedReviewNote(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	write(t, root, "docs/tasks/XR-001.md", "# XR-001: починка бага\n\n"+
		"## Сценарий проверки\n\nВывод taskctl review show соседней задачи:\n\n"+
		"```\n## Ревью\n\n- гонка в close без исхода\n```\n"+
		fixtureRehearsal+fixtureReviewLevel+"\n- нейминг: отклонено, стиль проекта\n")
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "docs(tasks): XR-001 сценарий проверки")
	branchWithFix(t, root)
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true"}); err != nil {
		t.Fatalf("слияние отбито цитатой замечания: %v", err)
	}
}

// TestTrainOverlapFromRecord: подсказка про пересечение файлов поезда должна
// видеть коммиты задачи по записи. Иначе она молчит ровно там, где нужнее
// всего: на ветке, чьи коммиты ID не несут, а файл правят оба.
func TestTrainOverlapFromRecord(t *testing.T) {
	t.Parallel()
	root, _ := setup(t, rowInProg, "")
	setBoard7(t, root)
	taskWithScenario(t, root, "XR-003")

	branchNoID(t, root, "XR-001", "xr-001-fix", "a.txt")
	if _, err := cmdMerge(root, MergeParams{ID: "XR-001", Test: "true", Train: true}); err != nil {
		t.Fatal(err)
	}
	branchFor(t, root, "XR-003", "xr-003-fix", "a.txt")
	msg, err := cmdMerge(root, MergeParams{ID: "XR-003", Test: "true", Train: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "XR-001: a.txt") {
		t.Fatalf("пересечение с задачей поезда без ID в subject не найдено: %q", msg)
	}
}

// TestAppendToSectionKeepsTail: запись встаёт в конец своего раздела, а не в
// конец файла. Раздел «Выкат» оказывается последним не всегда: у задачи с
// разделом «Ревью» после него строка уехала бы в чужой раздел.
func TestAppendToSectionKeepsTail(t *testing.T) {
	t.Parallel()
	doc := "# XR-001: задача\n\n## Выкат\n\n- 2026-08-01 слито: 1111111\n\n## Ревью\n\n- замечание: исправлено\n"
	got := appendToSection(doc, "- 2026-08-02 слито: 2222222")
	want := "# XR-001: задача\n\n## Выкат\n\n- 2026-08-01 слито: 1111111\n- 2026-08-02 слито: 2222222\n\n## Ревью\n\n- замечание: исправлено\n"
	if got != want {
		t.Fatalf("строка ушла из раздела:\n%s", got)
	}
}

// TestAppendToSectionGoesByForm: раздела «Выкат» нет, и он встаёт по форме
// TASKFORM.md перед «Проверкой», а не в хвост файла. Файл, где «Проверка»
// написана до слияния, иначе получал переставленный раздел и находку lint.
func TestAppendToSectionGoesByForm(t *testing.T) {
	t.Parallel()
	doc := "# XR-001: задача\n\n## Сценарий проверки\n\n1. шаг\n\n## Проверка\n\nвывод прогона\n"
	got := appendToSection(doc, "- 2026-08-02 слито: 2222222")
	want := "# XR-001: задача\n\n## Сценарий проверки\n\n1. шаг\n\n## Выкат\n\n- 2026-08-02 слито: 2222222\n\n## Проверка\n\nвывод прогона\n"
	if got != want {
		t.Fatalf("«Выкат» не по форме:\n%s", got)
	}
}
