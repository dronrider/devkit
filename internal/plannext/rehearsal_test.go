package plannext

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/trace"
)

const scenario = "# Карточка\n\n## Сценарий проверки\n\n1. Запустить.\n"
const card = "docs/tasks/" + sampleID + ".md"

func commitCodeAndBuildRehearsalCard(t *testing.T, tree string) (string, string) {
	t.Helper()
	put(t, tree, "src.txt", "checked\n")
	g(t, tree, "commit", "-qam", "code")
	head, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	doc := scenario + "\n## Проверка\n\n" + taskform.RehearsalNote +
		" 2026-12-25 22:27, свежее дерево " + head[:12] + ", сценарий " +
		taskform.ScenarioPrint(scenario) + ", шагов 1, все зелёные.\n"
	return head, doc
}

func TestRehearsalWorktree(t *testing.T) {
	root, tree := fixture(t, step("rehearsal", trace.WordRehearsal, plans.ConfirmAuto), true)
	_, doc := commitCodeAndBuildRehearsalCard(t, tree)
	put(t, tree, card, doc)
	g(t, tree, "commit", "-qam", "receipt")
	want(t, root, Done, "")
	put(t, tree, "docs/tasks/"+sampleID+".review-audit.json", "{}\n")
	g(t, tree, "add", ".")
	g(t, tree, "commit", "-qm", "report")
	for _, dir := range []string{root, tree} {
		want(t, dir, Done, "")
		if ok, why, err := CheckStep(dir, sampleID, "rehearsal"); !ok || err != nil {
			t.Fatalf("обкатка в %s: %s (%v)", dir, why, err)
		}
	}
	put(t, tree, card, strings.Replace(doc, "Запустить", "Остановить", 1))
	want(t, root, Ready, "rehearsal")
	put(t, tree, card, doc)
	put(t, tree, "src.txt", "next\n")
	want(t, root, Ready, "rehearsal")
	g(t, tree, "commit", "-qam", "new code")
	want(t, tree, Ready, "rehearsal")
}

func TestRehearsalMerged(t *testing.T) {
	stages := step("rehearsal", trace.WordRehearsal, plans.ConfirmAuto) +
		step("verify", trace.WordVerify, plans.ConfirmAuto) + "after = [\"rehearsal\"]\n"
	root, tree := fixture(t, stages, true)
	head, doc := commitCodeAndBuildRehearsalCard(t, tree)
	previous, err := git(tree, "rev-parse", "HEAD^")
	if err != nil {
		t.Fatal(err)
	}
	g(t, root, "merge", "--ff-only", "xr-005-fixture")
	g(t, root, "worktree", "remove", tree)
	put(t, root, card, doc)
	t.Run("нет записи", func(t *testing.T) { want(t, root, Stopped, "rehearsal") })
	put(t, root, card, doc+"\n## Выкат\n\n- Слито: deadbeef\n")
	want(t, root, Stopped, "rehearsal")
	put(t, root, card, doc+"\n## Выкат\n\n- 2026-12-25 слито: "+head[:10]+", deadbeef\n")
	want(t, root, Stopped, "rehearsal")
	put(t, root, card, doc+"\n## Выкат\n\n- 2026-12-25 слито: "+head[:10]+", "+previous[:10]+"\n")
	board := strings.Replace(testBoard, "## Check\n\nНет.", "", 1)
	put(t, root, "docs/TASKS.md", strings.Replace(board, "## In progress", "## In progress\n\nНет.\n\n## Check", 1))
	g(t, root, "commit", "-qam", "release")
	before := want(t, root, Ready, "verify")
	if before.Reason.Code != "verification_required" {
		t.Fatal(before.Text())
	}
	put(t, root, "other.txt", "another task\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "other task")
	after := want(t, root, Ready, "verify")
	if before.Progress != after.Progress {
		t.Fatal("чужой коммит сменил решение")
	}
	put(t, root, "docs/TASKS.md", strings.Replace(testBoard, "Стенд |", "Стенд [провал: сломан запуск] |", 1))
	g(t, root, "commit", "-qam", "return")
	want(t, root, Stopped, "rehearsal")
	g(t, root, "worktree", "add", "-qb", "xr-005-again", tree)
	want(t, root, Ready, "rehearsal")
	put(t, tree, "src.txt", "next\n")
	g(t, tree, "commit", "-qam", "fix")
	want(t, root, Ready, "rehearsal")
}

func TestRehearsalParallelMerge(t *testing.T) {
	for _, modified := range []bool{false, true} {
		name := "чистое слияние"
		if modified {
			name = "код подменили при слиянии"
		}
		t.Run(name, func(t *testing.T) {
			root, tree := fixture(t, step("rehearsal", trace.WordRehearsal, plans.ConfirmAuto), true)
			head, doc := commitCodeAndBuildRehearsalCard(t, tree)
			put(t, root, "parallel.txt", "other work\n")
			g(t, root, "add", ".")
			g(t, root, "commit", "-qm", "parallel task")
			g(t, root, "merge", "--no-ff", "--no-commit", "xr-005-fixture")
			if modified {
				put(t, root, "src.txt", "manual edit\n")
			}
			g(t, root, "commit", "-qam", "merge")
			merge, err := git(root, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			g(t, root, "worktree", "remove", tree)
			put(t, root, card, doc+"\n## Выкат\n\n- Слито: "+merge[:10]+"\n")
			want(t, root, Stopped, "rehearsal")
			put(t, root, card, doc+"\n## Выкат\n\n- Слито: "+merge[:10]+", "+head[:10]+"\n")
			g(t, root, "commit", "-qam", "receipt")
			if modified {
				want(t, root, Stopped, "rehearsal")
				return
			}
			want(t, root, Done, "")
			put(t, root, "parallel.txt", "other change\n")
			g(t, root, "commit", "-qam", "unrelated code")
			want(t, root, Done, "")
		})
	}
}

func TestRehearsalGlobalFilter(t *testing.T) {
	root, tree := fixture(t, step("rehearsal", trace.WordRehearsal, plans.ConfirmAuto), true)
	head, doc := commitCodeAndBuildRehearsalCard(t, tree)
	put(t, root, "other.txt", "parallel task\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "parallel task")
	g(t, root, "merge", "--no-ff", "-m", "clean merge", "xr-005-fixture")
	merge, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	g(t, root, "worktree", "remove", tree)
	put(t, root, card, doc+"\n## Выкат\n\n- Слито: "+merge[:10]+", "+head[:10]+"\n")
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	g(t, root, "config", "--global", "filter.lfs.process", "git-lfs filter-process")
	// Записанная настройка LFS сама по себе не мешает проверить чистое слияние.
	want(t, root, Done, "")
}

func TestRehearsalMergeDriver(t *testing.T) {
	root, tree := fixture(t, step("rehearsal", trace.WordRehearsal, plans.ConfirmAuto), true)
	marker := filepath.Join(t.TempDir(), "driver-called")
	put(t, root, ".gitattributes", "src.txt merge=localfixture\n")
	g(t, root, "add", ".")
	g(t, root, "commit", "-qm", "attributes")
	g(t, tree, "merge", "--ff-only", "main")
	head, doc := commitCodeAndBuildRehearsalCard(t, tree)
	put(t, root, "src.txt", "from main\n")
	g(t, root, "commit", "-qam", "first parent")
	g(t, root, "config", "merge.localfixture.driver", "touch \""+marker+"\"")
	g(t, root, "merge", "--no-ff", "-m", "merge with driver", "xr-005-fixture")
	merge, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	g(t, root, "worktree", "remove", tree)
	put(t, root, card, doc+"\n## Выкат\n\n- Слито: "+merge[:10]+", "+head[:10]+"\n")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	d := want(t, root, Stopped, "rehearsal")
	if d.Reason.Code != "rehearsal_merge_unverified" {
		t.Fatal(d.Text())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("план вызвал драйвер слияния: %v", err)
	}
}

func TestPlanTestRunTracksCodeChanges(t *testing.T) {
	root, tree := fixture(t, step("tests", trace.WordTests, plans.ConfirmAuto), true)
	put(t, tree, "src.txt", "checked\n")
	put(t, tree, "inventory_test.py", "from pathlib import Path\nassert Path('src.txt').read_text().strip() == 'checked'\n")
	g(t, tree, "add", ".")
	g(t, tree, "commit", "-qm", "code and test")
	cmd := []string{"python3", "inventory_test.py"}
	gRun := exec.Command(cmd[0], cmd[1:]...)
	gRun.Dir = tree
	if err := gRun.Run(); err != nil {
		t.Fatal(err)
	}
	want(t, root, Ready, "tests")
	var output bytes.Buffer
	if err := RunTests(root, sampleID, "tests", cmd, &output, &output); err != nil {
		t.Fatalf("%v: %s", err, output.String())
	}
	want(t, root, Done, "")
	put(t, tree, card, "# Карточка\n\n## Проверка\n\nОтчёт\n")
	g(t, tree, "commit", "-qam", "card")
	want(t, tree, Done, "")
	put(t, tree, "src.txt", "next\n")
	want(t, root, Ready, "tests")
}
