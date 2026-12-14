package taskhead

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/uigate"
)

func uiLaunchStand(t *testing.T) *stand {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	s := newStand(t, true, true)
	if err := os.Symlink(git, filepath.Join(s.bin, "git")); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", s.root}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	put(t, filepath.Join(s.root, "docs", "TASKS.md"), "## In progress\n## Check\n## Blocked\n## Backlog\n| DK-1 | Задача | task | P1 | 40 | S | - |\n", 0o644)
	run("add", "docs")
	run("commit", "-qm", "Backlog")
	base := run("rev-parse", "HEAD")
	put(t, filepath.Join(s.root, uigate.PolicyPath), `{"version":1,"board_commit":"`+base+`"}`, 0o644)
	run("add", "docs")
	run("commit", "-qm", "UI policy")
	return s
}

func TestRaiseRefusesWorkBeforeStartingRun(t *testing.T) {
	s := uiLaunchStand(t)
	// Строка стала In progress после включения, исторического допуска нет.
	put(t, filepath.Join(s.root, "docs", "TASKS.md"), "## In progress\n| DK-1 | Задача | task | P1 | 40 | S | - |\n## Check\n## Blocked\n## Backlog\n", 0o644)
	q := s.req()
	q.ContinueStopped = true
	q.AllowUIPreparation = true
	_, err := Raise(q)
	if err == nil || !strings.Contains(err.Error(), "classification-required") {
		t.Fatalf("Raise = %v, нужен отказ по классификации", err)
	}
	path, _, err := taskstate.Path(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("состояние запуска изменилось, stat = %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.d, "keys.log")); !os.IsNotExist(err) {
		t.Fatalf("команда в окно задачи подана, stat = %v", err)
	}
}

func TestRaiseRequiresExplicitRetryForUncertainTerminalOrder(t *testing.T) {
	s := uiLaunchStand(t)
	q := s.req()
	q.Order, q.AllowUIPreparation = "Выполни DK-1", true
	put(t, filepath.Join(s.root, "docs", "tasks", q.ID+".md"), "# DK-1: тест\n\n## Проектирование UI\n```json\n{\"version\":1,\"role\":\"none\",\"reason\":\"Журнал\",\"verification\":\"Сравнить строки\"}\n```\n", 0o644)
	state, err := taskstate.Acquire(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	state.State.UIOrder = q.Order
	state.State.UIDelivery = &taskstate.UIDelivery{LocalRun: "отказавший клиент"}
	err = state.Save()
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Raise(q); err == nil || !strings.Contains(err.Error(), "--retry-ui-order") {
		t.Fatalf("повтор без сверки = %v", err)
	}
	q.RetryUIOrder = true
	res, err := Raise(q)
	if err != nil || res.Code != CodeRaised {
		t.Fatalf("ручной повтор после сверки: %v\n%s", err, s.why(res))
	}
	if got := s.read("runner.log"); !strings.Contains(got, "--pending-ui") {
		t.Fatalf("ручной повтор потерял сохранённый заказ: %s", got)
	}
}

func TestRaiseBacklogCardForUIClassification(t *testing.T) {
	s := uiLaunchStand(t)
	q := s.req()
	q.Order = "Выполни DK-1"
	doc := filepath.Join(s.root, "docs", "tasks", q.ID+".md")
	absent := "# DK-1: тест\n"
	refuse := func(code string) {
		t.Helper()
		if _, err := Raise(q); err == nil || !strings.Contains(err.Error(), code) {
			t.Fatalf("Raise = %v, ожидается %s", err, code)
		}
		if got := s.read("runner.log"); got != "" {
			t.Fatalf("при отказе запущена оболочка: %s", got)
		}
	}
	refuse("classification-required")
	q.AllowUIPreparation = true
	put(t, doc, absent+"\n## Проектирование UI\nтекст вместо JSON\n", 0o644)
	refuse("record-unavailable")
	for _, section := range []string{
		"## Проектирование UI\n",
		"## Проектирование UI\n```json\n{\"version\":1,\"role\":\"none\"}\n```\n",
		"## Проектирование UI\n```json\n{\"version\":1,\"role\":\"implementation\",\"basis\":\"design\",\"subject\":{\"summary\":\"Меню\",\"scenarios\":{\"open\":\"Открыть\"},\"elements\":{\"menu\":\"Меню\"},\"constraints\":{\"links\":\"Ссылки\"},\"consumers\":{\"user\":\"Читатель\"},\"changes\":{\"items\":\"Пункты\"}}}\n```\n",
	} {
		put(t, doc, absent+"\n"+section, 0o644)
		if err := GuardWork(s.root, q.ID); err == nil {
			t.Fatalf("допуск к работе выдан для %s", section)
		}
		if err := GuardPreparationLaunchAt(s.root, s.root, q.ID); err != nil {
			t.Fatalf("ход подготовки для %s: %v", section, err)
		}
	}
	put(t, doc, absent, 0o644)
	before, err := os.ReadFile(filepath.Join(s.root, "docs", "TASKS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := GuardWork(s.root, q.ID); err == nil || !strings.Contains(err.Error(), "classification-required") {
		t.Fatalf("обычная проверка пропустила работу: %v", err)
	}
	admission, err := q.admissionForWork()
	if err != nil || admission == nil || !admission.NeedsClassificationForLaunch() {
		t.Fatalf("проверка не вернула основание для подготовки: %+v, %v", admission, err)
	}
	if q.prepareUI {
		t.Fatal("чтение допуска изменило заказ до запуска")
	}
	res, err := Raise(q)
	if err != nil || res.Code != CodeRaised || res.Rung != RungWindow {
		t.Fatalf("запуск подготовки: %v\n%s", err, s.why(res))
	}
	if got := s.read("runner.log"); !strings.Contains(got, "--order Выполни DK-1 --prepare-ui") {
		t.Fatalf("оболочка не получила заказ с подготовкой: %s", got)
	}
	state, err := taskstate.Acquire(s.home, s.root, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if got := state.State.UIOrder; got != q.Order {
		t.Fatalf("сохранённый заказ = %q, ожидалось %q", got, q.Order)
	}
	after, err := os.ReadFile(filepath.Join(s.root, "docs", "TASKS.md"))
	if err != nil || string(after) != string(before) {
		t.Fatalf("при подготовке изменилась доска: %s, %v", after, err)
	}
}
