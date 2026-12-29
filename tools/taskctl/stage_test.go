package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/stage"
)

// stageHome уводит записи этапов во временный дом: они лежат на уровне машины, и
// без подмены тест писал бы в живой ~/.devkit/runs.
func stageHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// openStages отмечает этапы задачи так, как это делает конвейер: pick --record
// на каждый вердикт, без единой правки рабочего дерева.
func openStages(t *testing.T, root, id string, kinds ...string) {
	t.Helper()
	base := time.Date(2026, 8, 15, 10, 0, 0, 0, time.Local)
	for i, kind := range kinds {
		note := "субагент opus/high по вердикту pick"
		if err := stage.Open(stage.Home(), stage.MainRoot(root), id, kind, note, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMoveFlushesStagesIntoTaskFile(t *testing.T) {
	stageHome(t)
	root := setup(t)
	openStages(t, root, "XR-002", stage.Dev, stage.Review)
	if _, err := cmdMove(root, "XR-002", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(taskFilePath(root, "XR-002"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "## Ход работы") {
		t.Fatalf("раздела «Ход работы» не завелось:\n%s", text)
	}
	if !strings.Contains(text, "- Разработка: субагент opus/high по вердикту pick, 2026-08-15 10:00-11:00.") {
		t.Fatalf("этап разработки не записан:\n%s", text)
	}
	if !strings.Contains(text, "- Ревью: субагент opus/high по вердикту pick, 2026-08-15 11:00-") {
		t.Fatalf("этап ревью не записан:\n%s", text)
	}
	// Пакет уехал целиком, и запись за ним не осталась: иначе следующий переход
	// записал бы те же этапы второй раз, а дашборд выдавал бы закрытый этап за
	// живой.
	rec, err := stage.Load(stage.Path(stage.Home(), stage.MainRoot(root), "XR-002"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Stages) != 0 {
		t.Fatalf("запись пережила пакет: %+v", rec.Stages)
	}
}

func TestMoveCommitsStageNoteWithTypographicDash(t *testing.T) {
	root := setup(t)
	const id = "XR-005"
	const prose = "Авторская запись: задачи №1\u20132."
	path := taskFilePath(root, id)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, ("\n"+prose+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	hooks := filepath.Clean(filepath.Join(repoKitPlans(t), "..", "..", "hooks"))
	gitOut(t, root, "config", "core.hooksPath", hooks)
	const note = "подтверждены три блокера №5\u20137"
	if err := stage.Open(stage.Home(), stage.MainRoot(root), id, stage.Review, note, stageNow); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, id, SectBlocked, "ждём ответа", CommitOpts{Msg: "docs(tasks): XR-005 ждёт ответа"}); err != nil {
		t.Fatal(err)
	}
	card := gitOut(t, root, "show", "HEAD:docs/tasks/XR-005.md")
	if !strings.Contains(card, "- Ревью: подтверждены три блокера №5-7,") {
		t.Fatalf("в коммите нет записи о ревью с дефисом:\n%s", card)
	}
	if !strings.Contains(card, prose) {
		t.Fatalf("изменился авторский текст:\n%s", card)
	}
	if status := gitOut(t, root, "status", "--porcelain", "docs"); status != "" {
		t.Fatalf("после перехода осталась незакоммиченная правка:\n%s", status)
	}
}

func TestMoveWithoutStagesLeavesTaskFileAlone(t *testing.T) {
	stageHome(t)
	root := setup(t)
	before, err := os.ReadFile(taskFilePath(root, "XR-002"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-002", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(taskFilePath(root, "XR-002"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("переход без единого этапа тронул файл задачи:\n%s", after)
	}
}

func TestMoveToCheckOpensWaitHuman(t *testing.T) {
	stageHome(t)
	root := setup(t)
	openStages(t, root, "XR-005", stage.Dev)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	rec, err := stage.Load(stage.Path(stage.Home(), stage.MainRoot(root), "XR-005"))
	if err != nil {
		t.Fatal(err)
	}
	live, ok := rec.Live()
	if !ok {
		t.Fatal("перевод в Check не отметил ожидания человека")
	}
	if live.Kind != stage.WaitHuman {
		t.Fatalf("вид деятельности после Check %q, жду %q", live.Kind, stage.WaitHuman)
	}
	if len(rec.Stages) != 1 {
		t.Fatalf("ожидание должно открывать новый пакет, а в нём %d этапов", len(rec.Stages))
	}
}

// TestMoveToBlockedOpensWaitByReason: человеческий разряд причины парковки
// пишется ожиданием человека, машинный разряд (слияние соседа) ожиданием
// события. Слова «снаружи» на записи больше нет (DK-911).
func TestMoveToBlockedOpensWaitByReason(t *testing.T) {
	stageHome(t)
	root := setup(t)
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-004", SectBlocked, "ждём железо", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	rec, err := stage.Load(stage.Path(stage.Home(), stage.MainRoot(root), "XR-004"))
	if err != nil {
		t.Fatal(err)
	}
	live, _ := rec.Live()
	if live.Kind != stage.WaitHuman || !strings.Contains(live.Note, "ждём железо") {
		t.Fatalf("блокер не назван ожиданием человека с причиной: %+v", live)
	}
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-004", SectBlocked, "слияние: XR-005 ждёт поезда", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	rec, err = stage.Load(stage.Path(stage.Home(), stage.MainRoot(root), "XR-004"))
	if err != nil {
		t.Fatal(err)
	}
	live, _ = rec.Live()
	if live.Kind != stage.WaitEvent || !strings.Contains(live.Note, "блок: слияние: XR-005") {
		t.Fatalf("ожидание соседа не названо ожиданием события: %+v", live)
	}
}

func TestMoveToBacklogOpensNothing(t *testing.T) {
	stageHome(t)
	root := setup(t)
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	rec, err := stage.Load(stage.Path(stage.Home(), stage.MainRoot(root), "XR-004"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Stages) != 0 {
		t.Fatalf("взятие в работу объявило этап раньше, чем за него взялись: %+v", rec.Stages)
	}
}

func TestCloseFlushesStagesBeforeArchive(t *testing.T) {
	stageHome(t)
	root := setup(t)
	if _, err := cmdMove(root, "XR-005", SectCheck, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdDebtDone(root, "XR-005", DebtDoneParams{Note: "пересечений нет"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdClose(root, CloseParams{ID: "XR-005", Date: "2026-08-16"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(root + "/docs/tasks/archive/2026/XR-005.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "- Ждёт человека: проверка после выката,") {
		t.Fatalf("этап ожидания не доехал до архивного файла задачи:\n%s", data)
	}
}

// TestUnparkEndsWaitStage: второй писатель вида «ждёт события» это парковка в
// Blocked с разрядом слияния либо закрытия соседа. Конец её записи ставит тот
// же переход статуса, которым парковку и снимают: пакет уезжает в «Ход работы»
// до открытия нового этапа, и ожидание получает концом момент снятия (развилка
// «парковка» DK-1193). Строка доски после подъёма про ожидание уже не говорит.
func TestUnparkEndsWaitStage(t *testing.T) {
	stageHome(t)
	root := setup(t)
	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "XR-004", SectBlocked, "слияние: XR-005", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	path := stage.Path(stage.Home(), stage.MainRoot(root), "XR-004")
	rec, err := stage.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	live, ok := rec.Live()
	if !ok || live.Kind != stage.WaitEvent {
		t.Fatalf("парковка не открыла ожидание события: %+v, %v", live, ok)
	}

	if _, err := cmdMove(root, "XR-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("запись после снятия парковки осталась: %v", err)
	}
	data, err := os.ReadFile(taskFilePath(root, "XR-004"))
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ln := range strings.Split(string(data), "\n") {
		s, _, ok := stage.ParseLine(ln)
		if ok && s.Kind == stage.WaitEvent {
			found = true
		}
	}
	if !found {
		t.Fatalf("ожидание не легло строкой «Хода работы»:\n%s", data)
	}
	out, err := cmdList(root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "ждёт события") {
		t.Fatalf("снятая парковка осталась словом строки:\n%s", out)
	}
}
