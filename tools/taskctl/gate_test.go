package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/sessions"
	"github.com/dronrider/devkit/internal/stage"
)

// dropScenario оставляет задаче файл без раздела сценария: так выглядит файл,
// заведённый в начале работы и не дописанный к переводу в Check.
func dropScenario(t *testing.T, root, id string) {
	t.Helper()
	p := filepath.Join(root, "docs", "tasks", id+".md")
	if err := os.WriteFile(p, []byte("# "+id+"\n\n## Ход работы\n\n- начали\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// branchWithCommit заводит ветку с одним коммитом и возвращает дерево на main.
func branchWithCommit(t *testing.T, root, branch string) {
	t.Helper()
	gitOut(t, root, "checkout", "-q", "-b", branch)
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte(branch+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "work.txt")
	gitOut(t, root, "commit", "-q", "-m", "feat: работа ветки")
	gitOut(t, root, "checkout", "-q", "main")
}

func sect(t *testing.T, root, id string) string {
	t.Helper()
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	r := b.find(id)
	if r == nil {
		t.Fatalf("%s нет на доске", id)
	}
	return r.Sect
}

// markRehearsed переписывает отметки обкатки в файлах задач на нынешний HEAD:
// ворота сверяют коммит отметки с ним, и фикстурный коммит устаревал бы после
// каждого нового коммита теста (DK-643).
func markRehearsed(t *testing.T, root string) {
	t.Helper()
	head := gitOut(t, root, "rev-parse", "--short=12", "HEAD")
	paths, err := filepath.Glob(filepath.Join(root, "docs", "tasks", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		body := fixtureShaRe.ReplaceAllString(string(b), "свежее дерево "+head)
		if body == string(b) {
			continue
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

var fixtureShaRe = regexp.MustCompile(`свежее дерево [0-9a-f]{7,}`)

func TestMoveToCheckNeedsScenarioSection(t *testing.T) {
	root := setup(t)
	dropScenario(t, root, "XR-005")
	_, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err == nil {
		t.Fatal("move в Check без раздела сценария должен падать")
	}
	if !strings.Contains(err.Error(), "Сценарий проверки") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
	if s := sect(t, root, "XR-005"); s != SectInProgress {
		t.Fatalf("строка уехала при отказе: %s", s)
	}
}

func TestMoveToCheckNeedsTaskFile(t *testing.T) {
	root := setup(t)
	// Строка старого запаса: без файла задачи изменяющий move отказывает
	// раньше ворот Check и называет taskctl file (DK-394).
	dropTaskFile(t, root, "XR-004")
	_, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{})
	if err == nil {
		t.Fatal("move строке без файла задачи должен падать")
	}
	if !strings.Contains(err.Error(), "taskctl file XR-004") {
		t.Fatalf("отказ не называет следующий шаг: %v", err)
	}
}

func TestMoveToCheckPassesWithScenario(t *testing.T) {
	root := setup(t)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if s := sect(t, root, "XR-005"); s != SectCheck {
		t.Fatalf("строка не дошла до Check: %s", s)
	}
}

func TestMoveToCheckAcceptsAgentScenario(t *testing.T) {
	root := setup(t)
	p := filepath.Join(root, "docs", "tasks", "XR-005.md")
	doc := "# XR-005\n\n## Сценарий проверки (агентский)\n\n1. Прогнать.\n"
	if err := os.WriteFile(p, []byte(doc+verificationFor(doc)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("агентский сценарий тоже сценарий: %v", err)
	}
}

// Заголовок внутри ограждённого блока это чужой вывод, вложенный в файл, а не
// сценарий этой задачи.
func TestMoveToCheckIgnoresFencedScenario(t *testing.T) {
	root := setup(t)
	p := filepath.Join(root, "docs", "tasks", "XR-005.md")
	body := "# XR-005\n\n## Ход работы\n\n```\n## Сценарий проверки\n\n1. Чужой вывод.\n```\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err == nil {
		t.Fatal("сценарий в ограждённом блоке не считается разделом файла")
	}
}

// LLD-задача описывает проверку в дизайне, и строка ведёт туда: файла задачи у
// неё может не быть, и ворота такую строку пропускают.
func TestMoveToCheckSkipsRowLinkedToLLD(t *testing.T) {
	root := setup(t)
	if _, err := cmdMove(root, "XR-001", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdSet(root, SetParams{ID: "XR-001", Link: "[lld/search.md](lld/search.md)"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-001", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("строка со ссылкой на LLD должна проходить: %v", err)
	}
}

func TestMoveToCheckRefusesUnmergedBranch(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	branchWithCommit(t, root, "xr-005-gate")
	markRehearsed(t, root)
	_, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err == nil {
		t.Fatal("move в Check при неслитой ветке должен падать")
	}
	for _, want := range []string{"xr-005-gate", "shipctl merge XR-005"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("в отказе нет %q: %v", want, err)
		}
	}
	if s := sect(t, root, "XR-005"); s != SectInProgress {
		t.Fatalf("строка уехала при отказе: %s", s)
	}
}

func TestMoveToCheckPassesMergedBranch(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	branchWithCommit(t, root, "xr-005-gate")
	gitOut(t, root, "merge", "-q", "--ff-only", "xr-005-gate")
	markRehearsed(t, root)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("слитая ветка воротам не помеха: %v", err)
	}
}

// Чужая ветка с похожим началом имени не считается веткой задачи: опознание
// то же, что у shipctl, по ID до дефиса.
func TestMoveToCheckIgnoresForeignBranch(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	branchWithCommit(t, root, "xr-0051-other")
	markRehearsed(t, root)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("чужая ветка не должна держать строку: %v", err)
	}
}

func TestLintFindsUnmergedCheckBranch(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	markRehearsed(t, root)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	branchWithCommit(t, root, "xr-005-gate")
	finds, err := cmdLint(root)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(finds, "\n")
	for _, want := range []string{"XR-005 в Check", "xr-005-gate", "shipctl merge XR-005"} {
		if !strings.Contains(got, want) {
			t.Fatalf("в находках нет %q:\n%s", want, got)
		}
	}
	gitOut(t, root, "merge", "-q", "--ff-only", "xr-005-gate")
	finds, err = cmdLint(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(finds, "\n"); strings.Contains(got, "xr-005-gate") {
		t.Fatalf("слитая ветка не находка:\n%s", got)
	}
}

// dropVerification оставляет задаче файл без раздела «Проверка»: так выглядит
// агентская задача, закрытая до того, как вывод прогона вложен.
func dropVerification(t *testing.T, root, id string) {
	t.Helper()
	p := filepath.Join(root, "docs", "tasks", id+".md")
	if err := os.WriteFile(p, []byte("# "+id+"\n"+fixtureScenario), 0o644); err != nil {
		t.Fatal(err)
	}
}

// emptyVerification заводит файл с пустым разделом «Проверка»: заголовок стоит,
// а тела нет, и ворота обязаны считать это пустым закрытием.
func emptyVerification(t *testing.T, root, id string) {
	t.Helper()
	p := filepath.Join(root, "docs", "tasks", id+".md")
	if err := os.WriteFile(p, []byte("# "+id+"\n"+fixtureScenario+"\n## Проверка\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCloseAgentGateRejectsWithoutVerification: агентская задача без раздела
// «Проверка» воротами close не закрывается (LLD DK-292, решение 4). На старом
// коде ворот не было, и пустое закрытие проходило.
func TestCloseAgentGateRejectsWithoutVerification(t *testing.T) {
	root := setup(t)
	dropVerification(t, root, "XR-005")
	_, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"})
	if err == nil {
		t.Fatal("close агентской задачи без «Проверка» должен падать")
	}
	if !strings.Contains(err.Error(), "Проверка") {
		t.Fatalf("отказ не называет раздел «Проверка»: %v", err)
	}
	// Строка осталась на доске, в архив не уехала.
	b, _ := LoadBoard(boardPath(root))
	if b.find("XR-005") == nil {
		t.Fatal("строка уехала в архив при отказе ворот")
	}
}

// TestCloseAgentGateRejectsEmptyVerification: пустой раздел «Проверка»
// считается отсутствующим, ворота требуют непустого тела с реальным выводом.
func TestCloseAgentGateRejectsEmptyVerification(t *testing.T) {
	root := setup(t)
	emptyVerification(t, root, "XR-005")
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err == nil {
		t.Fatal("close агентской задачи с пустым разделом «Проверка» должен падать")
	}
}

// TestCloseAgentGatePassesWithVerification: непустой раздел «Проверка»
// пропускает агентскую задачу в архив.
func TestCloseAgentGatePassesWithVerification(t *testing.T) {
	root := setup(t)
	// XR-005 в фикстуре уже с непустой «Проверкой» (fixtureVerification).
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err != nil {
		t.Fatalf("close агентской задачи с непустой «Проверкой» должен пройти: %v", err)
	}
	arch, _ := LoadArchive(archivePath(root))
	if !arch.has("XR-005") {
		t.Fatal("задача не уехала в архив")
	}
}

// TestCloseAgentGateIgnoresFencedVerification: заголовок «## Проверка» внутри
// ограждённого блока это чужой вывод, вложенный в файл, а не раздел этой задачи,
// и ворота его не считают.
func TestCloseAgentGateIgnoresFencedVerification(t *testing.T) {
	root := setup(t)
	p := filepath.Join(root, "docs", "tasks", "XR-005.md")
	body := "# XR-005\n" + fixtureScenario +
		"\n```\n## Проверка\n\n- чужой вывод.\n```\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err == nil {
		t.Fatal("«Проверка» в ограждённом блоке не считается разделом файла")
	}
}

// TestCloseNonAgentSkipsVerificationGate: не агентский вид воротами close не
// трогается, его перебор обходов держат ворота move check. user-задача без
// раздела «Проверка» закрывается, как и раньше.
func TestCloseNonAgentSkipsVerificationGate(t *testing.T) {
	root := setup(t)
	if _, err := cmdAdd(root, AddParams{BodyFile: fixtureAddBody(t, root, "XR-100"), ID: "XR-100", Title: "Пользовательская", Type: "task", Rank: "0+1+1+0+1", Accept: "user", Barrier: "событие"}); err != nil {
		t.Fatal(err)
	}
	acceptanceBody := "# XR-100: Пользовательская\n" + fixtureScenario +
		"\n## Приёмка\n\n- вид: user\n- барьер «событие»: причина\n" +
		"  - событие в логе: годится\n" +
		"  - пустой лог: годится\n" +
		"  - сторонний источник: годится\n"
	if err := os.WriteFile(filepath.Join(root, "docs", "tasks", "XR-100.md"), []byte(acceptanceBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdClose(root, CloseParams{ID: "XR-100", Date: "2026-07-08"}); err != nil {
		t.Fatalf("не агентский вид закрывается без «Проверки»: %v", err)
	}
}

// commitFile кладёт файл в main отдельным коммитом с заданной темой: так
// выглядит коммит задачи, по теме которого подсказка и ищет промпты.
func commitFile(t *testing.T, root, rel, subject string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("текст "+rel+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", rel)
	gitOut(t, root, "commit", "-q", "-m", subject)
}

// Задача правила скилл и файл правил: перевод в Check проходит, а в выводе
// стоит строка про стенд с готовой командой прогона. Подсказка ищет по
// коммитам с ID в теме, поэтому работает и на слитой задаче, у которой диффа
// ветки против main уже нет.
func TestMoveToCheckHintsPromptDiff(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	commitFile(t, root, "kit/skills/board-draft/SKILL.md", "feat(skills): XR-005 черновик доски")
	commitFile(t, root, "RULES.md", "docs: XR-005 правило выноса")
	markRehearsed(t, root)
	out, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err != nil {
		t.Fatalf("подсказка не должна отказывать: %v", err)
	}
	for _, want := range []string{"prompt-test", "obeycheck --task XR-005 --for", "kit/skills/board-draft/SKILL.md", "RULES.md"} {
		if !strings.Contains(out, want) {
			t.Fatalf("в выводе нет %q:\n%s", want, out)
		}
	}
	if s := sect(t, root, "XR-005"); s != SectCheck {
		t.Fatalf("строка не доехала до Check: %s", s)
	}
}

// Задача правила только код и свою доку: подсказке взяться неоткуда, и вывод
// про стенд молчит.
func TestMoveToCheckSilentWithoutPromptDiff(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	commitFile(t, root, "tools/taskctl/ops.go", "feat(taskctl): XR-005 подсказка ворот")
	commitFile(t, root, "tools/taskctl/README.md", "docs(taskctl): XR-005 строка про подсказку")
	markRehearsed(t, root)
	out, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "prompt-test") {
		t.Fatalf("подсказка без промптов в коммитах:\n%s", out)
	}
}

// Чужая задача с похожим номером не считается своей: тема коммита XR-0051
// подсказку XR-005 не поднимает.
func TestMoveToCheckIgnoresLongerTaskID(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	commitFile(t, root, "kit/skills/board-draft/SKILL.md", "feat(skills): XR-0051 чужой скилл")
	markRehearsed(t, root)
	out, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "prompt-test") {
		t.Fatalf("подсказку подняла чужая задача:\n%s", out)
	}
}

// Прогон сценария чужими руками (DK-642): closeVerifyGate сверяет сессию
// прогона с сессиями участников круга разработки и доработки, и совпадение
// закрытия не даёт, а совпадение имён моделей помехой не служит (DK-1360).
// Задача без записи прогона проходит молча, на этом держится автозакрытие
// тиком (DK-516).

// stagedDoc кладёт файл задачи с разделом «Ход работы» из данных строк, дальше
// сценарий и непустая «Проверка», чтобы ворота агентского вида не мешали.
func stagedDoc(t *testing.T, root, id string, lines ...string) {
	t.Helper()
	doc := "# " + id + "\n\n## Ход работы\n\n" + strings.Join(lines, "\n") + "\n" +
		fixtureScenario + fixtureVerification
	if err := os.WriteFile(filepath.Join(root, "docs", "tasks", id+".md"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

func devStageLine(model string) string {
	return "- Разработка: субагент " + model + "/high по вердикту pick, 2026-08-30 10:00-11:00."
}

func verifyStageLine(model string) string {
	return "- Проверка: сценарий прогнал " + model + ", 2026-08-31 12:00."
}

// devSessionLine и verifySessionLine несут ID сессии харнеса (DK-1360): хвост
// «сессия <ID>,» перед датой ставит хук смены статуса, и по нему ворота
// узнают сессию участника круга и прогона.
func devSessionLine(model, session string) string {
	return "- Разработка: субагент " + model + "/high по вердикту pick, сессия " + session + ", 2026-08-30 10:00-11:00."
}

func verifySessionLine(model, session string) string {
	return "- Проверка: сценарий прогнал " + model + ", сессия " + session + ", 2026-08-31 12:00."
}

func TestCloseRefusesSameSessionVerifyRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devSessionLine("opus", "ses-dev-1"),
		verifySessionLine("opus", "ses-dev-1"))
	_, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"})
	if err == nil {
		t.Fatal("закрытие с прогоном из сессии разработки прошло")
	}
	for _, want := range []string{"та же сессия", "разработка"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("в отказе нет %q: %v", want, err)
		}
	}
}

// Штатный порядок доходит до прогона после слияния и выката, и круг обязан
// удержать автора выкаченного кода: пустой круг закрыл бы самопроверку молча
// (DK-1360).
func TestCloseRefusesAuthorOfShippedCode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devSessionLine("opus", "ses-dev-1"),
		"- Слияние: a1b2c3d, 2026-08-31 10:00-10:10.",
		"- Выкат: задача выкачена, 2026-08-31 11:00-11:05.",
		verifySessionLine("opus", "ses-dev-1"))
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err == nil {
		t.Fatal("закрытие с прогоном из сессии автора выкаченного кода прошло")
	}
	stagedDoc(t, root, "XR-005",
		devSessionLine("opus", "ses-dev-1"),
		"- Слияние: a1b2c3d, 2026-08-31 10:00-10:10.",
		"- Выкат: задача выкачена, 2026-08-31 11:00-11:05.",
		verifySessionLine("opus", "ses-ver-2"))
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err != nil {
		t.Fatalf("закрытие с прогоном чужой сессией после выката: %v", err)
	}
}

// Та же модель из другой сессии проходит: независимость несёт сессия, а не
// имя (DK-1360).
func TestClosePassesForeignVerifyRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devSessionLine("opus", "ses-dev-1"),
		verifySessionLine("opus", "ses-ver-2"))
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-07-08"}); err != nil {
		t.Fatalf("закрытие с прогоном чужой сессией: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "docs", "tasks", "archive", "2026", "XR-005.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "сценарий прогнал opus") {
		t.Fatal("строка прогона не доехала до архивного файла задачи")
	}
}

func TestCloseVerifyGateSilentWithoutRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005", devStageLine("opus"))
	if err := closeVerifyGate(root, "XR-005"); err != nil {
		t.Fatalf("задача без записи прогона обязана проходить: %v", err)
	}
}

func TestCloseVerifyGateReadsPendingStage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005", devSessionLine("opus", "ses-dev-1"))
	t.Setenv(sessions.SessionEnv, "ses-dev-1")
	if err := stage.Open(stage.Home(), root, "XR-005", stage.Verify, stage.VerifyNote("opus"), time.Now()); err != nil {
		t.Fatal(err)
	}
	err := closeVerifyGate(root, "XR-005")
	if err == nil || !strings.Contains(err.Error(), "та же сессия") {
		t.Fatalf("незакрытый пакет из сессии разработки не остановил ворота: %v", err)
	}
	// Свежий прогон чужой сессией в том же пакете: закрытие проходит.
	t.Setenv(sessions.SessionEnv, "ses-ver-2")
	if err := stage.Open(stage.Home(), root, "XR-005", stage.Verify, stage.VerifyNote("opus"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := closeVerifyGate(root, "XR-005"); err != nil {
		t.Fatalf("свежий прогон чужой сессией обязан открывать ворота: %v", err)
	}
}

// Отказ закрытия несёт готовую команду отметки прогона (DK-1116). Под
// сессионной сверкой (DK-1360) место модели для повтора занимает рамка:
// повторный прогон идёт моделью самого проверяющего из его сессии, и ворота
// сессию знать не могут.
func TestCloseRefusalCarriesStageCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devSessionLine("sonnet", "ses-dev-1"),
		verifySessionLine("sonnet", "ses-dev-1"))
	err := closeVerifyGate(root, "XR-005")
	if err == nil {
		t.Fatal("прогон из сессии разработки ворота не остановили")
	}
	if !strings.Contains(err.Error(), "agentctl stage XR-005 проверка --by <модель>") {
		t.Fatalf("в отказе нет готовой команды: %v", err)
	}
}

// Утилиту расчёта ворота не зовут: отказ зависит только от записей этапов,
// и голый PATH ему не помеха.
func TestCloseRefusalWithoutAgentctl(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	t.Setenv("PATH", t.TempDir())
	stagedDoc(t, root, "XR-005",
		devSessionLine("sonnet", "ses-dev-1"),
		verifySessionLine("sonnet", "ses-dev-1"))
	err := closeVerifyGate(root, "XR-005")
	if err == nil {
		t.Fatal("прогон из сессии разработки ворота не остановили")
	}
	if !strings.Contains(err.Error(), "--by <модель>") {
		t.Fatalf("рамка модели не удержана: %v", err)
	}
}

// Другое написание имени модели ту же сессию не спасает: сверка идёт по
// сессиям, имена в суде не участвуют (DK-1360).
func TestCloseVerifyGateCaseInsensitive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devSessionLine("opus", "ses-dev-1"),
		verifySessionLine("Opus", "ses-dev-1"))
	err := closeVerifyGate(root, "XR-005")
	if err == nil || !strings.Contains(err.Error(), "та же сессия") {
		t.Fatalf("другое написание имени не выдало прогон за чужой: %v", err)
	}
}

// TestMoveToCheckNeedsRehearsal: агентскую задачу без отметки обкатки в Check
// не пускают, отказ называет команду, и строка остаётся на месте.
func TestMoveToCheckNeedsRehearsal(t *testing.T) {
	root := setup(t)
	writeTask(t, root, "XR-005", "# XR-005\n"+fixtureScenario)
	_, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err == nil {
		t.Fatal("move в Check без обкатки должен падать")
	}
	if !strings.Contains(err.Error(), "taskctl rehearse XR-005") {
		t.Fatalf("отказ не называет команду обкатки: %v", err)
	}
	if s := sect(t, root, "XR-005"); s != SectInProgress {
		t.Fatalf("строка уехала при отказе: %s", s)
	}
}

// TestMoveToCheckPassesAfterRehearsal: отметка от rehearse открывает ворота.
func TestMoveToCheckPassesAfterRehearsal(t *testing.T) {
	root := setup(t)
	writeTask(t, root, "XR-005", "# XR-005\n"+fixtureScenario+"\n## Проверка\n\n"+rehearsalFor(fixtureScenario))
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("обкатанный сценарий ворота держать не должны: %v", err)
	}
}

// TestMoveToCheckRehearsalException: пометка-исключение гасит ворот тем же
// порядком, что у ворот слияния.
func TestMoveToCheckRehearsalException(t *testing.T) {
	root := setup(t)
	writeTask(t, root, "XR-005", "# XR-005\n"+fixtureScenario+
		"\n## Ход работы\n\n- Исключение: обкатка (шаги проверяются на проде)\n")
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("пометка-исключение ворот не погасила: %v", err)
	}
}

// TestMoveToCheckQuotedRehearsalDoesNotPass: отметка, процитированная в
// ограждённом блоке вместе с чужим выводом, ворота не открывает.
func TestMoveToCheckQuotedRehearsalDoesNotPass(t *testing.T) {
	root := setup(t)
	writeTask(t, root, "XR-005", "# XR-005\n"+fixtureScenario+
		"\n## Проверка\n\n```console\n$ taskctl show XR-002\n"+rehearsalFor(fixtureScenario)+"```\n")
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err == nil {
		t.Fatal("процитированная отметка открыла ворота")
	}
}

// TestMoveToCheckSkipsRehearsalForUserKind: у не агентского вида часть шагов
// держит человек, машинной отметки с него не спрашивают.
func TestMoveToCheckSkipsRehearsalForUserKind(t *testing.T) {
	root := setup(t)
	if _, err := cmdSet(root, SetParams{ID: "XR-005", Accept: "user"}); err != nil {
		t.Fatal(err)
	}
	writeTask(t, root, "XR-005", "# XR-005\n"+fixtureScenario+
		"\n## Приёмка\n\n- барьер «глаза»:\n  - слепок не годится: правится вёрстка\n  - разметка не годится: смотрят на глаз\n  - метрика не годится: судит человек\n")
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("вид user отметку обкатки спрашивать не должен: %v", err)
	}
}

// TestMoveToCheckRejectsStaleRehearsal: отметка от прогона, после которого в
// ветку приехал код, ворота не открывает, и отказ называет оба коммита.
func TestMoveToCheckRejectsStaleRehearsal(t *testing.T) {
	root := setupRehearse(t, "echo проба")
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	stale := gitOut(t, root, "rev-parse", "--short=12", "HEAD")
	if err := os.WriteFile(filepath.Join(root, "after.txt"), []byte("код после обкатки\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "after.txt")
	gitOut(t, root, "commit", "-q", "-m", "правка после обкатки")
	_, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err == nil {
		t.Fatal("устаревшая отметка обкатки открыла ворота")
	}
	if !strings.Contains(err.Error(), stale) || !strings.Contains(err.Error(), "rehearse") {
		t.Fatalf("отказ не называет старый коммит и команду: %v", err)
	}
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("повторная обкатка ворота не открыла: %v", err)
	}
}

// TestMoveToCheckKeepsRehearsalAfterTaskDocCommit: коммит с самой записью
// прогона отметку не отменяет. Обкатка пишет вывод в файл задачи, и коммит с
// ним уезжает следом; считай его чужим кодом, отметка устаревала бы в ту же
// минуту, когда её положили.
func TestMoveToCheckKeepsRehearsalAfterTaskDocCommit(t *testing.T) {
	root := setupRehearse(t, "echo проба")
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", filepath.Join("docs", "tasks", "XR-005.md"))
	gitOut(t, root, "commit", "-q", "-m", "docs(tasks): XR-005 вывод обкатки")
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("коммит записи прогона отбил свою же отметку: %v", err)
	}
}

// TestMoveToCheckKeepsRehearsalAfterRebase проверяет обкатку ветки до
// перебазирования на коммит соседней задачи и перевод после её слияния.
func TestMoveToCheckKeepsRehearsalAfterRebase(t *testing.T) {
	root := setupRehearse(t, "test -f work.txt")
	gitOut(t, root, "checkout", "-qb", "xr-005")
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte("код задачи\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "work.txt")
	gitOut(t, root, "commit", "-qm", "XR-005 код задачи")
	rehearsed := gitOut(t, root, "rev-parse", "HEAD")
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: rehearseAt}); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "docs/tasks/XR-005.md")
	gitOut(t, root, "commit", "-qm", "XR-005 отметка обкатки")

	gitOut(t, root, "checkout", "-q", "main")
	writeTask(t, root, "XR-004", rehearseDoc(t, root, "XR-004")+"\nЗапись соседней задачи.\n")
	if err := os.WriteFile(filepath.Join(root, "docs", "tasks", "XR-005.review-audit.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", "docs/tasks/XR-004.md", "docs/tasks/XR-005.review-audit.json")
	gitOut(t, root, "commit", "-qm", "XR-004 запись задачи")
	gitOut(t, root, "rebase", "main", "xr-005")
	gitOut(t, root, "checkout", "-q", "main")
	gitOut(t, root, "merge", "--ff-only", "xr-005")
	if base := gitOut(t, root, "merge-base", rehearsed, "HEAD"); base == rehearsed {
		t.Fatal("отметка должна ссылаться на коммит до ребейза")
	}

	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("ребейз на запись соседней задачи погасил обкатку: %v", err)
	}
	if got := sect(t, root, "XR-005"); got != SectCheck {
		t.Fatalf("строка не перешла в Check: %s", got)
	}
}

// TestMoveToCheckRejectsSwappedScenario: подмена шага отдельным коммитом, где
// тронут один файл задачи, отметку отменяет. Так ревью воспроизвело дыру:
// обкатка шла на «echo шаг-раз», а в Check уезжал сценарий, которого прогон не
// видел (замечание 4). Отказ называет причину, повторная обкатка ворота
// открывает.
func TestMoveToCheckRejectsSwappedScenario(t *testing.T) {
	root := setupRehearse(t, "echo шаг-раз")
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", filepath.Join("docs", "tasks", "XR-005.md"))
	gitOut(t, root, "commit", "-q", "-m", "docs(tasks): XR-005 вывод обкатки")
	writeTask(t, root, "XR-005", strings.Replace(rehearseDoc(t, root, "XR-005"),
		"echo шаг-раз\n```", "echo шаг-другой\n```", 1))
	gitOut(t, root, "add", filepath.Join("docs", "tasks", "XR-005.md"))
	gitOut(t, root, "commit", "-q", "-m", "docs(tasks): XR-005 правка сценария")
	_, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{})
	if err == nil {
		t.Fatal("подменённый сценарий уехал в Check под старой отметкой")
	}
	if !strings.Contains(err.Error(), "сценарий менялся после обкатки") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("повторная обкатка ворота не открыла: %v", err)
	}
}

// TestMoveToCheckKeepsRehearsalAfterProseEdit: правка прозы файла вне раздела
// сценария отметку не трогает. Отпечаток снят с шагов, а не с файла целиком.
func TestMoveToCheckKeepsRehearsalAfterProseEdit(t *testing.T) {
	root := setupRehearse(t, "echo шаг-раз")
	if _, err := cmdRehearse(root, "XR-005", RehearseParams{Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	writeTask(t, root, "XR-005", rehearseDoc(t, root, "XR-005")+
		"\n## Развилки\n\nдописано после обкатки, шагов не касается.\n")
	gitOut(t, root, "add", filepath.Join("docs", "tasks", "XR-005.md"))
	gitOut(t, root, "commit", "-q", "-m", "docs(tasks): XR-005 развилка")
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatalf("правка прозы отбила отметку: %v", err)
	}
}

// TestMoveDryRunKeepsRow: сухой прогон ворот перевода отвечает тем же отказом,
// что и move, но строку не двигает. Им проверяет состав поезда shipctl ship
// (DK-781): перевод там идёт после выката, и узнать про непроходную строку
// надо до деплоя.
func TestMoveDryRunKeepsRow(t *testing.T) {
	root := setup(t)
	p := filepath.Join(root, "docs", "tasks", "XR-005.md")
	if err := os.WriteFile(p, []byte("# XR-005\n\n## Ход работы\n\nСценарий напишу потом.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	_, err = cmdMoveDry(root, "XR-005", "check")
	if err == nil || !strings.Contains(err.Error(), "нет раздела «Сценарий проверки»") {
		t.Fatalf("строка без сценария должна отбиваться и на сухом прогоне: %v", err)
	}
	if err := os.WriteFile(p, []byte("# XR-005\n"+fixtureScenario+fixtureVerification), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := cmdMoveDry(root, "XR-005", "check")
	if err != nil {
		t.Fatalf("готовая строка должна проходить ворота: %v", err)
	}
	if !strings.Contains(msg, "строка не двигалась") {
		t.Fatalf("сухой прогон не сказал, что строка на месте: %q", msg)
	}
	after, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("сухой прогон правил доску:\n%s", after)
	}
}

// Участник круга без ID сессии: этап открыт вне живой сессии харнеса, и
// независимость против него не доказать (DK-1360). Фиктивных ID ворота не
// создают и отказывают с причиной.
func TestCloseRefusesNamelessCircle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005",
		devStageLine("opus"),
		verifySessionLine("sonnet", "ses-ver-2"))
	err := closeVerifyGate(root, "XR-005")
	if err == nil {
		t.Fatal("ворота промолчали по участнику круга без сессии")
	}
	for _, want := range []string{"нет ID сессии", "разработка"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("в отказе нет %q: %v", want, err)
		}
	}
}

// DK-1081: проверяющего на строке в Check хук спавна кладёт этапом «проверка»,
// и запись его несёт модель с определением, как у исполнителя. Ворота
// закрытия судят по сессиям (DK-1360), и записи самого проверяющего за круг
// разработки не сходят: честный прогон чужой сессией закрытию не мешает.
func TestCloseVerifyGateIgnoresVerifierStage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005", devSessionLine("fable", "ses-dev-1"))
	now := time.Now()
	t.Setenv(sessions.SessionEnv, "ses-ver-2")
	hookNote := "субагент opus/medium по определению exec-medium, работа ae65e3b8a"
	if err := stage.Open(stage.Home(), root, "XR-005", stage.Verify, hookNote, now); err != nil {
		t.Fatal(err)
	}
	if err := stage.Open(stage.Home(), root, "XR-005", stage.Verify, stage.VerifyNote("opus"), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := closeVerifyGate(root, "XR-005"); err != nil {
		t.Fatalf("прогон чужой сессией отбит записью самого проверяющего: %v", err)
	}
}

// Та же сессия писала и код, и прогон: ворота обязаны отказать по совпадению
// с сессией разработки круга, а не промолчать (DK-1360).
func TestCloseVerifyGateRefusesWhenVerifierWroteTheCode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := setup(t)
	stagedDoc(t, root, "XR-005", devSessionLine("opus", "ses-ver-2"))
	now := time.Now()
	t.Setenv(sessions.SessionEnv, "ses-ver-2")
	if err := stage.Open(stage.Home(), root, "XR-005", stage.Verify, stage.VerifyNote("opus"), now); err != nil {
		t.Fatal(err)
	}
	err := closeVerifyGate(root, "XR-005")
	if err == nil || !strings.Contains(err.Error(), "та же сессия") {
		t.Fatalf("прогон сессией разработки прошёл ворота: %v", err)
	}
}
