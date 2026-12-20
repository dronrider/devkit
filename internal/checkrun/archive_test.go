package checkrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunSkipsUnmergedUpstreamClosure(t *testing.T) {
	t.Run("отдельный коммит", func(t *testing.T) { testUpstreamClosure(t, false) })
	t.Run("при слиянии", func(t *testing.T) { testUpstreamClosure(t, true) })
}

func testUpstreamClosure(t *testing.T, closeInMerge bool) {
	t.Helper()
	root := project(t, autonomous, map[string]string{"XR-3": doc})
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writeArchive := func(row string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "docs", "TASKS-archive.md"), []byte("# Архив\n"+row), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	activeCard := filepath.Join(root, "docs", "tasks", "XR-3.md")
	archivedCard := filepath.Join(root, "docs", "tasks", "archive", "2026", "XR-3.md")
	moveCard := func(from, to string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		git("add", "-A", "docs/tasks")
	}
	writeReopened := func() {
		t.Helper()
		mark := "- Возврат из архива 2026-12-20: ещё один круг (закрыта 2026-12-19). <!-- taskctl:reopen -->"
		if err := os.WriteFile(activeCard, []byte(doc+"\n## Ход работы\n\n"+mark+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.name", "Checkrun Test")
	git("config", "user.email", "checkrun@example.test")
	writeArchive("| XR-30 | Другая задача |\n")
	git("add", ".")
	git("commit", "-m", "Локальный Check")
	git("branch", "upstream")

	rows := map[string]Row{"XR-3": {ID: "XR-3", Sect: "check", Section: "Check"}}
	run := func(wantRaised bool) Report {
		t.Helper()
		f := &fake{tier: "base", ladder: ladder}
		got := Run(f, root, rows, []string{"XR-3"})[0]
		if got.Raised != wantRaised || got.Failed || (len(f.planned) != 0) != wantRaised {
			t.Fatalf("ожидался запуск %t, отчёт %+v, планов %d", wantRaised, got, len(f.planned))
		}
		return got
	}
	run(true)
	git("config", "branch.main.remote", ".")
	git("config", "branch.main.merge", "refs/heads/unavailable")
	if got := run(false); !strings.Contains(got.Line, "вышестоящая ветка не читается: локальный объект или ссылка отсутствует") {
		t.Fatalf("не названа причина пропуска: %+v", got)
	}
	git("branch", "--set-upstream-to=upstream", "main")
	run(true)
	git("switch", "upstream")
	git("rm", "docs/TASKS-archive.md")
	git("commit", "-m", "Архив отсутствует в известной ветке")
	git("switch", "main")
	if got := run(false); !strings.Contains(got.Line, "архив вышестоящей ветки не читается: локальный объект или ссылка отсутствует") {
		t.Fatalf("не названа причина пропуска: %+v", got)
	}
	git("rm", "docs/TASKS-archive.md")
	run(true)
	git("restore", "--source=HEAD", "--staged", "--worktree", "docs/TASKS-archive.md")

	recordUpstream := func(branch, row, message string) {
		t.Helper()
		git("switch", "upstream")
		if closeInMerge {
			git("switch", "-c", branch)
			git("commit", "--allow-empty", "-m", "Изменение в боковой ветке")
			git("switch", "upstream")
			git("merge", "--no-ff", "--no-commit", branch)
		}
		writeArchive(row)
		git("add", "docs/TASKS-archive.md")
		if branch == "side-reopen" {
			if closeInMerge {
				moveCard(archivedCard, activeCard)
			}
			writeReopened()
		} else if closeInMerge {
			moveCard(activeCard, archivedCard)
		}
		git("commit", "-am", message)
	}
	const other = "| XR-30 | Другая задача |\n"
	const closed = other + "| XR-3 | Закрытая задача |\n"
	recordUpstream("side-close", closed, "Закрыли XR-3")
	git("switch", "main")
	git("commit", "--allow-empty", "-m", "Есть и местные коммиты")
	if got := run(false); !strings.Contains(got.Line, "уже в архиве") {
		t.Fatalf("не названа причина пропуска: %+v", got)
	}

	git("merge", "--no-edit", "upstream")
	if closeInMerge {
		moveCard(archivedCard, activeCard)
	}
	writeArchive(other)
	writeReopened()
	git("commit", "-am", "Локально переоткрыли XR-3")
	run(true)

	recordUpstream("side-reopen", other, "Переоткрыли XR-3 в upstream")
	recordUpstream("side-reclose", closed, "Повторно закрыли XR-3 в upstream")
	git("switch", "main")
	run(false)
}
