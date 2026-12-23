package plannext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/runsguard"
	"github.com/dronrider/devkit/internal/trace"
)

func TestMain(m *testing.M) {
	os.Exit(runsguard.Guard(m))
}

const sampleID = "XR-005"

const testBoard = `# Доска

## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|----|--------|-----|---|---|------|-------|
| XR-005 | Стенд | task | P1 | 67 | M | [tasks/XR-005.md](tasks/XR-005.md) |

## Check

Нет.

## Blocked

Нет.

## Backlog

Нет.
`

func put(t *testing.T, root, name, data string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func g(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
}

func fixture(t *testing.T, stages string, addTree bool) (string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	parent := t.TempDir()
	root := filepath.Join(parent, "project")
	put(t, root, "docs/TASKS.md", testBoard)
	put(t, root, "docs/tasks/"+sampleID+".md", "# Карточка\n")
	put(t, root, ".gitignore", ".devkit/deploy.local\n")
	put(t, root, "src.txt", "initial\n")
	tpl, err := plans.Parse("task.toml", "name = \"task\"\ntitle = \"Стенд\"\n"+stages)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := plans.NewSnapshot(sampleID, "task", "agent", tpl, time.Unix(1, 0))
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := plans.TaskPath(sampleID)
	put(t, root, path, string(raw))
	g(t, root, "init", "-q", "--initial-branch=main")
	g(t, root, "config", "user.name", "Fixture")
	g(t, root, "config", "user.email", "fixture@example.invalid")
	g(t, root, "config", "core.hooksPath", os.DevNull)
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "base")
	tree := filepath.Join(parent, "work")
	if addTree {
		g(t, root, "worktree", "add", "-qb", "xr-005-fixture", tree)
	}
	return root, tree
}

func step(key, traceWord, mode string) string {
	return fmt.Sprintf("\n[%s]\ntitle = %q\nby = \"сам\"\ntrace = %q\nconfirm = %q\n", key, key, traceWord, mode)
}

func want(t *testing.T, root, state, key string) Decision {
	t.Helper()
	d, err := Decide(root, sampleID)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	if d.StepKey != nil {
		got = *d.StepKey
	}
	if d.State != state || got != key {
		t.Fatalf("decision %s/%s, want %s/%s: %s", d.State, got, state, key, d.Text())
	}
	return d
}

func TestIndependentStepAndExplicitResult(t *testing.T) {
	stages := step("migrate", trace.WordWord, plans.ConfirmAuto) + "paths = [\"migrations/**\"]\n"
	stages += step("dependent", trace.WordWord, plans.ConfirmAuto)
	stages += step("inventory", trace.WordWord, plans.ConfirmAuto) + "after = []\n"
	root, tree := fixture(t, stages, true)
	d := want(t, root, Ready, "inventory")
	if fromTree := want(t, tree, Ready, "inventory"); !reflect.DeepEqual(d, fromTree) {
		t.Fatalf("decision depends on caller tree: %v / %v", d, fromTree)
	}
	if err := Record(root, sampleID, Result{StepKey: "inventory", Progress: d.Progress, Outcome: "passed", Note: "Сверены таблицы схемы"}); err != nil {
		t.Fatal(err)
	}
	want(t, tree, Waiting, "migrate")
	put(t, tree, "migrations/001.sql", "select 1;\n")
	want(t, root, Ready, "migrate")
	if err := Record(root, sampleID, Result{StepKey: "inventory", Progress: d.Progress, Outcome: "passed", Note: "Старый ответ"}); err == nil {
		t.Fatal("stale decision accepted")
	}
}

func TestWorktreeCardAndUnrelatedMain(t *testing.T) {
	stages := step("migrate", trace.WordWord, plans.ConfirmAuto) + "paths = [\"migrations/**\"]\n"
	root, _ := fixture(t, stages, false)
	put(t, root, "migrations/unrelated.sql", "select 1;\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "another task")
	wait := want(t, root, Waiting, "migrate")
	if wait.Reason.Code != "diff_unknown" {
		t.Fatal(wait.Text())
	}

	root, tree := fixture(t, step("scenario", trace.WordScenario, plans.ConfirmAuto), true)
	want(t, root, Ready, "scenario")
	put(t, tree, "docs/tasks/"+sampleID+".md", "# Карточка\n\n## Сценарий проверки\n\n1. Выполнить локальную проверку.\n")
	want(t, root, Done, "")
	want(t, tree, Done, "")
}

func TestExplicitCardPathsAreApplicable(t *testing.T) {
	stages := step("card", trace.WordWord, plans.ConfirmAuto) + "paths = [\"docs/tasks/**\"]\n"
	root, tree := fixture(t, stages, true)
	want(t, root, Waiting, "card")
	put(t, tree, "docs/tasks/"+sampleID+".md", "# Карточка\n\nПравка постановки.\n")
	want(t, root, Ready, "card")
}

func TestApprovalAndHoldRemainControls(t *testing.T) {
	root, tree := fixture(t, step("approval", trace.WordWord, plans.ConfirmManual), true)
	initial := want(t, root, Question, "approval")
	ask := &Request{Kind: "approval", Ref: "request-5"}
	if err := SetHold(root, sampleID, &Hold{State: Stopped, Code: "environment_unavailable", Message: "Среда отказала.", Resume: "Восстановить среду.", Request: ask}); err != nil {
		t.Fatal(err)
	}
	put(t, root, ".devkit/deploy.local", "autonomous = true\n")
	blocked := want(t, tree, Stopped, "")
	if blocked.Request.Ref != ask.Ref || blocked.Progress == initial.Progress {
		t.Fatal(blocked.Text())
	}
	if err := SetHold(tree, sampleID, nil); err != nil {
		t.Fatal(err)
	}
	want(t, root, Ready, "approval")
}

func TestProofSurvivesOnlyBoardCommit(t *testing.T) {
	root, tree := fixture(t, step("regression", trace.WordRegcheck, plans.ConfirmAuto), true)
	put(t, tree, "src.txt", "version one\n")
	g(t, tree, "commit", "-qam", "code")
	sha, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	subject, err := trace.TreeSubject(tree)
	if err != nil {
		t.Fatal(err)
	}
	if err := trace.StoreRunResult(tree, trace.WordRegcheck, subject, trace.RunPassed); err != nil {
		t.Fatal(err)
	}
	put(t, tree, ".devkit/test-runs.log", "В журнале появился результат прогона.\n")
	put(t, tree, ".devkit/log", "В журнале появилась команда.\n")
	want(t, root, Done, "")
	put(t, tree, "docs/tasks/"+sampleID+".md", "# Карточка\n\n## Ревью\n\n- Вердикт: без замечаний до "+sha[:7]+".\n")
	g(t, tree, "commit", "-qam", "write verdict")
	want(t, root, Done, "")
	verdict := "## Ревью\n\n- Вердикт: без замечаний до " + sha[:7] + ".\n"
	reviewed := trace.CleanReviewSHA(verdict)
	same, err := trace.SameCodeSince(tree, sampleID, reviewed)
	if err != nil || !same {
		t.Fatalf("card commit invalidates reviewed code: %v", err)
	}
	put(t, tree, "src.txt", "version two\n")
	g(t, tree, "commit", "-qam", "edit code")
	want(t, root, Ready, "regression")
	same, err = trace.SameCodeSince(tree, sampleID, reviewed)
	if err != nil || same {
		t.Fatalf("actual edit accepted as reviewed: same=%v error=%v", same, err)
	}
}

func TestInvalidAutonomyAndExpiredAsk(t *testing.T) {
	root, _ := fixture(t, step("approval", trace.WordWord, plans.ConfirmAuto), true)
	put(t, root, ".devkit/deploy.local", "autonomous = ture\n")
	if d := want(t, root, Stopped, ""); d.Reason.Code != "config_invalid" {
		t.Fatal(d.Text())
	}
	put(t, root, ".devkit/deploy.local", "autonomous = true\n")
	ask := chat.Ask{Task: sampleID, Until: time.Unix(1, 0), Questions: []chat.Question{{Text: "Старый вопрос"}}}
	if err := chat.WriteAsk(root, chat.TaskName(sampleID), ask); err != nil {
		t.Fatal(err)
	}
	want(t, root, Ready, "approval")
	ask.Until = time.Time{}
	if err := chat.WriteAsk(root, chat.TaskName(sampleID), ask); err != nil {
		t.Fatal(err)
	}
	want(t, root, Question, "approval")
}

func TestGoTestDirectoryFlag(t *testing.T) {
	tree := t.TempDir()
	for _, args := range [][]string{{"go", "-C", ".", "test"}, {"go", "-C=.", "test"}} {
		index, err := goTestIndex(tree, args)
		if err != nil || args[index] != "test" {
			t.Fatalf("go test prefix %v: index %d, error %v", args, index, err)
		}
	}
	if _, err := goTestIndex(tree, []string{"go", "-C", "..", "test"}); err == nil {
		t.Fatal("test directory outside task worktree accepted")
	}
}

func TestDevkitTestRequiresExecutedGoTest(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("нет python3 для штатной обёртки devkitctl")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PYTHONDONTWRITEBYTECODE", "1")
	wrapper, err := filepath.Abs("../../tools/devkitctl/devkitctl.py")
	if err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	put(t, tree, "go.mod", "module fixture\n\ngo 1.22\n")
	put(t, tree, "proof_test.go", `package fixture
import "testing"

func TestBroken(t *testing.T) { t.Fatal("красный тест") }
func TestPassing(t *testing.T) {}
`)
	for _, sample := range []struct {
		filter, cause string
	}{
		{"^Absent$", "ни одного теста"},
		{"^TestBroken$", "exit status"},
		{"^TestPassing$", ""},
	} {
		t.Run(sample.filter, func(t *testing.T) {
			var output bytes.Buffer
			err := runTestCommand(tree, []string{python, wrapper, "test", ".", "-run", sample.filter}, &output, &output)
			switch {
			case sample.cause == "" && err != nil:
				t.Fatalf("успешный тест отклонён: %v\n%s", err, output.String())
			case sample.cause != "" && (err == nil || !strings.Contains(err.Error(), sample.cause)):
				t.Fatalf("жду отказ %q, получил %v\n%s", sample.cause, err, output.String())
			}
		})
	}
}
