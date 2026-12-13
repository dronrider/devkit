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
	q.AllowUIClassification = true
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
	q.AllowUIClassification = true
	for _, tc := range []struct{ section, code string }{
		{"## Проектирование UI\n", "classification-required"},
		{"## Проектирование UI\nтекст вместо JSON\n", "record-unavailable"},
		{"## Проектирование UI\n```json\n{\"version\":1,\"role\":\"none\"}\n```\n", "classification-required"},
	} {
		put(t, doc, absent+"\n"+tc.section, 0o644)
		refuse(tc.code)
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
	after, err := os.ReadFile(filepath.Join(s.root, "docs", "TASKS.md"))
	if err != nil || string(after) != string(before) {
		t.Fatalf("при подготовке изменилась доска: %s, %v", after, err)
	}
}
