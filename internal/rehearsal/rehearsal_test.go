package rehearsal_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/rehearsal"
	"github.com/dronrider/devkit/internal/taskform"
)

// doc собирает файл задачи со сценарием и заданным хвостом.
func doc(tail string) string {
	return "# XR-001\n\n## Сценарий проверки\n\n1. Запустить.\n" + tail
}

func stamp(scenario, sha string) string {
	return "\n## Проверка\n\n" + taskform.RehearsalNote + " 2026-09-24 10:00, свежее дерево " +
		sha + ", сценарий " + taskform.ScenarioPrint(scenario) + ", шагов 1, все зелёные.\n"
}

// TestMarkNeedsStamp: без отметки и без пометки-исключения ворот отказывает,
// называя команду обкатки и тот выход, с которого его позвали.
func TestMarkNeedsStamp(t *testing.T) {
	err := rehearsal.Mark("XR-001", doc(""), "закрытие")
	if err == nil {
		t.Fatal("файл без отметки ворот проходить не должен")
	}
	for _, want := range []string{"taskctl rehearse XR-001", "повторить закрытие"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("в отказе нет %q: %v", want, err)
		}
	}
}

// TestMarkPasses: отметка и пометка-исключение открывают ворот одинаково.
func TestMarkPasses(t *testing.T) {
	d := doc("")
	if err := rehearsal.Mark("XR-001", d+stamp(d, "1a2b3c4d5e6f"), "закрытие"); err != nil {
		t.Fatalf("отметка ворот не открыла: %v", err)
	}
	if err := rehearsal.Mark("XR-001", doc("\n- Исключение: обкатка (шаги гоняет прод)\n"), "закрытие"); err != nil {
		t.Fatalf("пометка-исключение ворот не погасила: %v", err)
	}
}

// TestFreshCatchesSwappedScenario: сценарий, переписанный после обкатки, ворот
// не открывает даже без git: отпечаток в отметке разошёлся с текстом раздела.
func TestFreshCatchesSwappedScenario(t *testing.T) {
	d := doc("")
	swapped := "# XR-001\n\n## Сценарий проверки\n\n1. Запустить другое.\n" + stamp(d, "1a2b3c4d5e6f")
	err := rehearsal.Fresh(t.TempDir(), "XR-001", swapped, "слияние")
	if err == nil {
		t.Fatal("подменённый сценарий ворот не отбил")
	}
	if !strings.Contains(err.Error(), "сценарий менялся после обкатки") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestFreshOutsideGit: вне git сверять коммит не с чем, и вороту довольно
// самой отметки: доска живёт и там, где код лежит отдельно от неё.
func TestFreshOutsideGit(t *testing.T) {
	d := doc("")
	if err := rehearsal.Fresh(t.TempDir(), "XR-001", d+stamp(d, "1a2b3c4d5e6f"), "слияние"); err != nil {
		t.Fatalf("вне git отметки должно хватать: %v", err)
	}
}

// repo заводит репозиторий с одним коммитом и отдаёт его путь.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "t"},
		{"config", "user.email", "t@t"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// commit кладёт файл и коммитит его, отдавая новый HEAD.
func commit(t *testing.T, dir, rel, body string) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "правка " + rel}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// TestFreshSurvivesNeighbourTaskDoc: запись обкатки соседней задачи отметку не
// гасит. Поезд собирается из нескольких строк, запись каждой ложится в файл
// своей задачи, и раньше первая же такая запись числила соседа протухшим
// (DK-1161).
func TestFreshSurvivesNeighbourTaskDoc(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "docs/tasks/XR-002.md", "запись обкатки соседа\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err != nil {
		t.Fatalf("коммит файла соседней задачи погасил отметку: %v", err)
	}
}

func TestFreshSurvivesOwnReviewReport(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "docs/tasks/XR-001.md", "вердикт ревью\n")
	commit(t, dir, "docs/tasks/XR-001.review-audit.json", "{\"id\":\"XR-001\"}\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err != nil {
		t.Fatalf("отчёт о ревью погасил обкатку: %v", err)
	}
	commit(t, dir, "docs/tasks/XR-001-fixture.json", "{}\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err == nil {
		t.Fatal("изменилась фикстура сценария, обкатка должна устареть")
	}
}

func TestFreshCatchesOtherReviewReport(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "docs/tasks/XR-002.review-audit.json", "{\"id\":\"XR-002\"}\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err == nil {
		t.Fatal("отчёт другой задачи не относится к обкатке XR-001")
	}
}

// TestFreshCatchesCodeAfterMark: код, приехавший после обкатки, ворот отбивает
// по-прежнему. Послабление про записи доски кода не касается.
func TestFreshCatchesCodeAfterMark(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "tools/x/other.go", "package main\n\nfunc f() {}\n")
	err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние")
	if err == nil {
		t.Fatal("код после обкатки ворот не отбил")
	}
	if !strings.Contains(err.Error(), "отметка обкатки стоит на коммите") {
		t.Fatalf("отказ не называет причину: %v", err)
	}
}

// TestFreshSurvivesBoardMove: перевод строки соседа по поезду отметку не гасит.
// Такой коммит правит доску и запись задачи вместе, и без доски послабление
// накрывало бы половину случая (замечание ревью DK-1161).
func TestFreshSurvivesBoardMove(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "docs/TASKS.md", "| XR-002 |\n")
	commit(t, dir, "docs/tasks/XR-002.md", "запись соседа\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err != nil {
		t.Fatalf("перевод строки соседа погасил отметку: %v", err)
	}
}

// TestFreshCatchesScriptNextToTaskDoc: сценарный скрипт рядом с записью задачи
// это код, и отметку он гасит: по нему гоняются шаги проверки.
func TestFreshCatchesScriptNextToTaskDoc(t *testing.T) {
	dir := repo(t)
	head := commit(t, dir, "tools/x/main.go", "package main\n")
	d := doc("")
	commit(t, dir, "docs/tasks/XR-001-check.sh", "echo шаг\n")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, head), "слияние"); err == nil {
		t.Fatal("правка сценарного скрипта ворот не отбила")
	}
}

// TestFreshRejectsChangesAfterRebase перебазирует обкатанный код на запись
// соседа и проверяет, что изменение дерева или сценария отменяет допуск.
func TestFreshRejectsChangesAfterRebase(t *testing.T) {
	tests := []struct {
		name   string
		change func(*testing.T, string, string, string) string
		reason string
	}{
		{
			name: "source",
			change: func(t *testing.T, dir, d, mark string) string {
				commit(t, dir, "run.sh", "echo другой шаг\n")
				return d + stamp(d, mark)
			},
		},
		{
			name: "mode",
			change: func(t *testing.T, dir, d, mark string) string {
				if out, err := gitrun.Run(dir, []string{"update-index", "--chmod=+x", "run.sh"}, 0); err != nil {
					t.Fatalf("git: %v %s", err, out)
				}
				if out, err := gitrun.Run(dir, []string{"commit", "-qm", "исполняемый режим"}, 0); err != nil {
					t.Fatalf("git: %v %s", err, out)
				}
				return d + stamp(d, mark)
			},
		},
		{
			name: "board file mode",
			change: func(t *testing.T, dir, d, mark string) string {
				if out, err := gitrun.Run(dir, []string{"update-index", "--chmod=+x", "docs/TASKS.md"}, 0); err != nil {
					t.Fatalf("git: %v %s", err, out)
				}
				if out, err := gitrun.Run(dir, []string{"commit", "-qm", "исполняемый режим доски"}, 0); err != nil {
					t.Fatalf("git: %v %s", err, out)
				}
				return d + stamp(d, mark)
			},
		},
		{
			name: "other task audit",
			change: func(t *testing.T, dir, d, mark string) string {
				commit(t, dir, "docs/tasks/XR-002.review-audit.json", "{}\n")
				return d + stamp(d, mark)
			},
		},
		{
			name: "non-board doc",
			change: func(t *testing.T, dir, d, mark string) string {
				commit(t, dir, "docs/fixture guide.md", "инструкция сценария\n")
				return d + stamp(d, mark)
			},
		},
		{
			name: "scenario",
			change: func(t *testing.T, dir, d, mark string) string {
				swapped := strings.Replace(d, "Запустить.", "Запустить другое.", 1)
				commit(t, dir, "docs/tasks/XR-001.md", swapped)
				return swapped + stamp(d, mark)
			},
			reason: "сценарий менялся после обкатки",
		},
		{
			name: "missing mark",
			change: func(t *testing.T, dir, d, mark string) string {
				return d + stamp(d, strings.Repeat("0", len(mark)))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := repo(t)
			commit(t, dir, "docs/TASKS.md", "| XR-001 |\n")
			if out, err := gitrun.Run(dir, []string{"checkout", "-qb", "xr-001"}, 0); err != nil {
				t.Fatalf("git: %v %s", err, out)
			}
			mark := commit(t, dir, "run.sh", "echo шаг\n")
			if out, err := gitrun.Run(dir, []string{"checkout", "-q", "main"}, 0); err != nil {
				t.Fatalf("git: %v %s", err, out)
			}
			commit(t, dir, "docs/tasks/XR-002.md", "запись соседа\n")
			if out, err := gitrun.Run(dir, []string{"rebase", "main", "xr-001"}, 0); err != nil {
				t.Fatalf("git: %v %s", err, out)
			}
			d := tt.change(t, dir, doc(""), mark)
			reason := tt.reason
			if reason == "" {
				reason = "отметка обкатки стоит на коммите"
			}
			if err := rehearsal.Fresh(dir, "XR-001", d, "слияние"); err == nil || !strings.Contains(err.Error(), reason) {
				t.Fatalf("ожидался отказ %q, получено %v", reason, err)
			}
		})
	}
}

// При сравнении разошедшихся веток учитываются и удалённые файлы.
// В HEAD после пропуска коммита обкатанный код отсутствует.
func TestFreshRejectsOmittedCode(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "docs/TASKS.md", "| XR-001 |\n")
	if out, err := gitrun.Run(dir, []string{"checkout", "-qb", "xr-001"}, 0); err != nil {
		t.Fatalf("git: %v %s", err, out)
	}
	mark := commit(t, dir, "run.sh", "echo шаг\n")
	if out, err := gitrun.Run(dir, []string{"checkout", "-q", "main"}, 0); err != nil {
		t.Fatalf("git: %v %s", err, out)
	}
	commit(t, dir, "docs/tasks/XR-002.md", "запись соседа\n")
	d := doc("")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, mark), "слияние"); err == nil {
		t.Fatal("потеря обкатанного кода не погасила отметку")
	}
}

func TestFreshRejectsUnrelatedHistory(t *testing.T) {
	dir := repo(t)
	mark := commit(t, dir, "run.sh", "echo шаг\n")
	tree, err := gitrun.Run(dir, []string{"rev-parse", "HEAD^{tree}"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := gitrun.Run(dir, []string{"commit-tree", tree, "-m", "другая история"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := gitrun.Run(dir, []string{"reset", "--hard", unrelated}, 0); err != nil {
		t.Fatalf("git: %v %s", err, out)
	}
	d := doc("")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, mark), "слияние"); err == nil {
		t.Fatal("отметка из другой истории открыла ворота")
	}
}

func TestFreshRejectsRevertedCodeChange(t *testing.T) {
	dir := repo(t)
	mark := commit(t, dir, "run.sh", "echo шаг\n")
	commit(t, dir, "run.sh", "echo другой шаг\n")
	if out, err := gitrun.Run(dir, []string{"revert", "--no-edit", "HEAD"}, 0); err != nil {
		t.Fatalf("git: %v %s", err, out)
	}
	d := doc("")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, mark), "слияние"); err == nil {
		t.Fatal("изменение кода в потомке отметки погасилось откатом")
	}
}

func TestFreshRejectsEarlierHead(t *testing.T) {
	dir := repo(t)
	base := commit(t, dir, "run.sh", "echo шаг\n")
	mark := commit(t, dir, "docs/TASKS.md", "| XR-001 |\n")
	if out, err := gitrun.Run(dir, []string{"checkout", "--detach", base}, 0); err != nil {
		t.Fatalf("git: %v %s", err, out)
	}
	d := doc("")
	if err := rehearsal.Fresh(dir, "XR-001", d+stamp(d, mark), "слияние"); err == nil {
		t.Fatal("старый HEAD открыл ворота с отметкой из более позднего коммита")
	}
}

func TestFreshRejectsUnbornHead(t *testing.T) {
	dir := repo(t)
	taskDir := filepath.Join(dir, "docs", "tasks")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatal(err)
	}
	d := doc("")
	taskPath := filepath.Join(taskDir, "XR-001.md")
	want := d + stamp(d, "1a2b3c4d5e6f")
	if err := os.WriteFile(taskPath, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(taskPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != want {
		t.Fatalf("сохранённая отметка изменилась: %q", saved)
	}
	if err := rehearsal.Fresh(dir, "XR-001", string(saved), "слияние"); err == nil || !strings.Contains(err.Error(), "не удалось найти коммит HEAD") {
		t.Fatalf("ожидался отказ из-за недоступного HEAD, получено %v", err)
	}
}

func TestFreshAfterNeighbourStart(t *testing.T) {
	const before, after = "XR-002 backlog\n", "XR-002 in progress\n"
	tpl, err := plans.Parse("task.toml", "title = \"План\"\n[start]\ntitle = \"Начало\"\nby = \"сам\"\ntrace = \"слово\"\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []string{"start", "own", "wrong-owner", "wrong-board", "unrelated", "invalid", "executable", "separate"} {
		t.Run(test, func(t *testing.T) {
			root := repo(t)
			head := commit(t, root, "docs/TASKS.md", before)
			d := doc("")
			task := d + stamp(d, head)
			owner := "XR-002"
			if test == "own" {
				owner = "XR-001"
			}
			s := plans.NewSnapshot(owner, "task", "agent", tpl, time.Now())
			s.Start = &plans.StartCapture{Board: plans.StartFile{
				Before: fmt.Sprintf("%x", sha256.Sum256([]byte(before))),
				After:  fmt.Sprintf("%x", sha256.Sum256([]byte(after))),
			}}
			if test == "wrong-board" {
				s.Start.Board.After = s.Start.Board.Before
			}
			if test == "wrong-owner" {
				s.Task = "XR-003"
			}
			data, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			rel := "docs/tasks/" + owner + "-plan.json"
			if test == "unrelated" {
				rel = "docs/tasks/XR-002-fixture.json"
			}
			if test == "invalid" {
				data = []byte("{}")
			}
			if test == "separate" {
				commit(t, root, "docs/TASKS.md", after)
			}
			path := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			mode := os.FileMode(0644)
			if test == "executable" {
				mode = 0755
			}
			if err := os.WriteFile(path, data, mode); err != nil {
				t.Fatal(err)
			}
			commit(t, root, "docs/TASKS.md", after)
			err = rehearsal.Fresh(root, "XR-001", task, "слияние")
			if test != "start" {
				if err == nil {
					t.Fatal("ожидался отказ")
				}
				return
			}
			if err != nil {
				t.Fatalf("запуск соседа погасил обкатку: %v", err)
			}
			commit(t, root, rel, string(data)+"\n")
			if rehearsal.Fresh(root, "XR-001", task, "слияние") == nil {
				t.Fatal("правка готового плана должна погасить обкатку")
			}
		})
	}
}
