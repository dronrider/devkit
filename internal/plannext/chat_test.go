package plannext

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/trace"
)

func wantChat(t *testing.T, root string, steps ...ChatStep) {
	t.Helper()
	got, err := ChatProgress(root, sampleID)
	if err != nil || !slices.Equal(got, steps) {
		t.Fatalf("ChatProgress = %v, %v, want %v", got, err, steps)
	}
}

func TestChatProgressIndependentStages(t *testing.T) {
	stages := step("migrate", trace.WordWord, plans.ConfirmAuto) + "paths = [\"migrations/**\"]\n"
	stages += step("dependent", trace.WordWord, plans.ConfirmAuto)
	stages += step("inventory", trace.WordWord, plans.ConfirmAuto) + "after = []\n"
	root, _ := fixture(t, stages, true)
	d := want(t, root, Ready, "inventory")
	wantChat(t, root, ChatStep{"migrate", "pending"}, ChatStep{"dependent", "pending"}, ChatStep{"inventory", "in_progress"})
	if err := Record(root, sampleID, Result{StepKey: "inventory", Progress: d.Progress, Outcome: "passed", Note: "Сверены таблицы схемы"}); err != nil {
		t.Fatal(err)
	}
	wantChat(t, root, ChatStep{"migrate", "in_progress"}, ChatStep{"dependent", "pending"}, ChatStep{"inventory", "completed"})
}

func TestChatProgressAcceptanceAndRollback(t *testing.T) {
	stages := step("bugfix", trace.WordWord, plans.ConfirmAuto) + "types = [\"bug\"]\n"
	stages += step("scenario", trace.WordScenario, plans.ConfirmAuto)
	root, tree := fixture(t, stages, true)
	card := "docs/tasks/" + sampleID + ".md"
	put(t, tree, card, "# Карточка\n\n## Сценарий проверки\n\n1. Выполнить локальную проверку.\n")
	wantChat(t, root, ChatStep{"scenario", "completed"})
	put(t, root, "docs/TASKS.md", strings.Replace(testBoard, "Стенд", "Стенд [приёмка: user]", 1))
	put(t, tree, card, "# Карточка\n\n## Приёмка\n\n- вид: user\n- барьер «согласие»:\n  - Предварительного разрешения нет.\n\n## Сценарий проверки\n\n1. Выполнить локальную проверку.\n")
	d := want(t, root, Question, "")
	wantChat(t, root, ChatStep{"scenario", "completed"}, ChatStep{d.Reason.Message, "in_progress"})
	put(t, tree, card, "# Карточка\n")
	wantChat(t, root, ChatStep{"scenario", "in_progress"})
}

func TestChatProgressArchive(t *testing.T) {
	root, _ := fixture(t, step("scenario", trace.WordScenario, plans.ConfirmAuto), false)
	put(t, root, "docs/TASKS.md", strings.Replace(testBoard, sampleID, "XR-006", 1))
	put(t, root, "docs/TASKS-archive.md", "| XR-005 | Стенд | task | P1 | M | 2026-01-01 |\n")
	wantChat(t, root, ChatStep{"scenario", "completed"})
	path, _ := plans.TaskPath(sampleID)
	if err := os.Remove(filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
	wantChat(t, root, ChatStep{sampleID, "completed"})
	put(t, root, path, "{")
	if _, err := ChatProgress(root, sampleID); err == nil {
		t.Fatal("invalid snapshot accepted")
	}
	want(t, root, Done, "")
}

func TestChatProgressHold(t *testing.T) {
	root, _ := fixture(t, step("work", trace.WordWord, plans.ConfirmAuto), true)
	hold := &Hold{State: Stopped, Code: "environment_unavailable", Message: "Среда отказала.", Resume: "Восстановить среду."}
	if err := SetHold(root, sampleID, hold); err != nil {
		t.Fatal(err)
	}
	wantChat(t, root, ChatStep{"work", "pending"}, ChatStep{hold.Message, "in_progress"})
	if err := SetHold(root, sampleID, nil); err != nil {
		t.Fatal(err)
	}
	wantChat(t, root, ChatStep{"work", "in_progress"})
}

func TestChatProgressArchivedPaths(t *testing.T) {
	stages := step("work", trace.WordWord, plans.ConfirmAuto)
	stages += step("migrate", trace.WordWord, plans.ConfirmAuto) + "paths = [\"migrations/**\"]\n"
	stages += step("code", trace.WordWord, plans.ConfirmAuto) + "paths = [\"src.txt\"]\n"
	stages += step("stand", trace.WordStand, plans.ConfirmAuto)
	root, _ := fixture(t, stages, false)
	put(t, root, "docs/TASKS.md", strings.Replace(testBoard, sampleID, "XR-006", 1))
	put(t, root, "docs/TASKS-archive.md", "| XR-005 | Стенд | task | P1 | M | 2026-01-01 |\n")
	put(t, root, "migrations/tmp", "temporary")
	g(t, root, "add", "migrations/tmp")
	g(t, root, "commit", "-qm", "temporary")
	prev, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	g(t, root, "rm", "-q", "migrations/tmp")
	put(t, root, "src.txt", "second\n")
	g(t, root, "commit", "-qm", "edit", "--", "src.txt", "migrations/tmp")
	head, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "docs/tasks/archive/2026/XR-005.md", "# Стенд\n\n- Исключение: stand (только исходный код)\n\n## Выкат\n\n- 2026-01-01 слито: "+head+", "+prev+"\n")
	wantChat(t, root, ChatStep{"work", "completed"}, ChatStep{"code", "completed"})
}
