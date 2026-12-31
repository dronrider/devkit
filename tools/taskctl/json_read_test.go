package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
)

func jsonReadFixture(t *testing.T) string {
	t.Helper()
	root := setup(t)
	body := strings.Replace(fixtureBoard, "Средняя |", "Средняя [после XR-002] [взвод] |", 1)
	if err := os.WriteFile(boardPath(root), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, root)
	return root
}

var jsonReadCommands = []struct {
	name string
	run  func(string) (string, error)
}{
	{"list", func(root string) (string, error) { return cmdListJSON(root, "", false) }},
	{"show", func(root string) (string, error) { return cmdShowJSON(root, "XR-001") }},
	{"dep list", func(root string) (string, error) { return cmdDepListJSON(root, "XR-001") }},
}

func lockedJSONRead(t *testing.T, root string, run func(string) (string, error)) (string, error) {
	t.Helper()
	previousEnabled, previousReadOnly := cliTxEnabled, cliReadOnly
	previousRoot, previousMain := cliWorktreeRoot, cliMainRoot
	previousLinked, previousSkipLog := cliIsLinkedWorktree, cliSkipRunLog
	cliTxEnabled, cliReadOnly = true, true
	defer func() {
		if _, err := cliFinishDraftLock(false); err != nil {
			t.Error(err)
		}
		cliTxEnabled, cliReadOnly = previousEnabled, previousReadOnly
		cliWorktreeRoot, cliMainRoot = previousRoot, previousMain
		cliIsLinkedWorktree, cliSkipRunLog = previousLinked, previousSkipLog
	}()
	if err := cliTakeDraftLock(root); err != nil {
		t.Fatal(err)
	}
	return run(root)
}

func TestJSONBoardReadIgnoresUnrelatedArchiveBytes(t *testing.T) {
	for _, command := range jsonReadCommands {
		t.Run(command.name, func(t *testing.T) {
			root := jsonReadFixture(t)
			t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
			start := perfReadBytes.Load()
			want, err := lockedJSONRead(t, root, command.run)
			if err != nil {
				t.Fatal(err)
			}
			before := perfReadBytes.Load() - start
			dir := filepath.Join(root, "docs", "tasks", "archive", "2025")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "XR-100.md"), []byte(strings.Repeat("x", 1<<20)), 0644); err != nil {
				t.Fatal(err)
			}
			start = perfReadBytes.Load()
			got, err := lockedJSONRead(t, root, command.run)
			if err != nil || got != want {
				t.Fatalf("ответ изменился: %v\n%s", err, got)
			}
			if after := perfReadBytes.Load() - start; after != before {
				t.Fatalf("байты чтения выросли после добавления несвязанного архива: %d -> %d", before, after)
			}
		})
	}
}

// Второй lock_wait наступает после Git и до возврата замка. Запись здесь
// проверяет передачу замка писателю без зависимости от задержек машины.
func writeBetweenJSONLocks(t *testing.T, root, path, contents string) {
	t.Helper()
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
	t.Setenv("DEVKIT_PERF_DELAY", "lock_wait=1")
	old := perfSleep
	calls := 0
	perfSleep = func(time.Duration) {
		calls++
		if calls != 2 {
			return
		}
		service, err := drafttx.ServiceDir(root)
		if err != nil {
			t.Fatal(err)
		}
		lock, err := os.Open(filepath.Join(service, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatalf("чтение не отпустило замок: %v", err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		perfSleep = old
		if calls < 2 {
			t.Error("пишущий процесс не получил проверяемую границу чтения")
		}
	})
}

func TestJSONBoardReadAcceptsUnchangedMergeRecord(t *testing.T) {
	for _, command := range jsonReadCommands {
		t.Run(command.name, func(t *testing.T) {
			root := jsonReadFixture(t)
			path := taskFilePath(root, "XR-002")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeBetweenJSONLocks(t, root, path, string(data)+"\nЗаметка без записи выката.\n")
			got, err := lockedJSONRead(t, root, command.run)
			if err != nil || !strings.Contains(got, "XR-002") {
				t.Fatalf("запись прозы сорвала чтение: %v\n%s", err, got)
			}
		})
	}
}

func TestJSONBoardReadRejectsChangedInputs(t *testing.T) {
	for _, command := range jsonReadCommands {
		t.Run(command.name, func(t *testing.T) {
			for _, changed := range []string{"board", "release record"} {
				t.Run(changed, func(t *testing.T) {
					root := jsonReadFixture(t)
					path, contents := boardPath(root), strings.Replace(fixtureBoard, "Средняя", "Другая задача", 1)
					if changed == "release record" {
						path = taskFilePath(root, "XR-002")
						contents = "# XR-002\n\n## Выкат\n\n- Слияние: abc1234\n"
					}
					writeBetweenJSONLocks(t, root, path, contents)
					got, err := lockedJSONRead(t, root, command.run)
					if !errors.Is(err, errDraftChanged) || got != "" {
						t.Fatalf("ожидался отказ при изменении входа: %v\n%s", err, got)
					}
				})
			}
		})
	}
}

func TestJSONDepReadsDirectEdgesFromBothTrees(t *testing.T) {
	main := jsonReadFixture(t)
	board := strings.NewReplacer(
		"Верхняя |", "Верхняя [после XR-003] |",
		"Та же R, больший ID |", "Та же R, больший ID [после XR-001] |",
		"Хвост |", "Хвост [после XR-001] |",
	)
	data, err := os.ReadFile(boardPath(main))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath(main), []byte(board.Replace(string(data))), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, main, "commit", "-am", "cycle and incoming edge")

	for _, name := range []string{"work.txt", "another.txt"} {
		if err := os.WriteFile(filepath.Join(main, name), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
		gitOut(t, main, "add", name)
		gitOut(t, main, "commit", "-m", "work without a task ID")
	}

	linked := filepath.Join(t.TempDir(), "linked")
	gitOut(t, main, "worktree", "add", "-q", "--detach", linked)
	archive := filepath.Join(main, "docs", "tasks", "archive", "2026")
	if err := os.MkdirAll(archive, 0755); err != nil {
		t.Fatal(err)
	}
	sha := gitOut(t, main, "rev-parse", "HEAD~1")
	if err := os.WriteFile(filepath.Join(archive, "XR-002.md"), []byte("# XR-002\n\n## Выкат\n\n- Слияние: "+sha+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	log := filepath.Join(t.TempDir(), "batch")
	bin := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \" $* \" in *\" cat-file --batch \"*) tee " + shQuote(log) + " | " + shQuote(git) + " \"$@\"; exit $?;; esac\nexec " + shQuote(git) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	run := func(root string) (string, error) { return cmdDepListJSON(root, "XR-001") }
	got, err := lockedJSONRead(t, linked, run)
	if err != nil {
		t.Fatal(err)
	}
	var dep jsonDep
	if err := json.Unmarshal([]byte(got), &dep); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dep.After, []string{"XR-002"}) ||
		!slices.Equal(dep.Blocks, []string{"XR-003", "XR-004"}) ||
		len(dep.Edges) != 1 || dep.Edges[0].State != "слита" || !strings.Contains(dep.Edges[0].Why, sha[:7]) {
		t.Fatalf("ожидались прямое снятое ребро и обратные рёбра: %s", got)
	}
	batch, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	paths := strings.Split(strings.TrimSpace(string(batch)), "\n")
	if len(paths) != 1 || !strings.HasSuffix(paths[0], ":docs/tasks/XR-002.md") {
		t.Fatalf("Git прочитал лишние постановки: %q", batch)
	}
}

func TestJSONDepRejectsSymlinkToSelectedRecord(t *testing.T) {
	root := jsonReadFixture(t)
	outside := filepath.Join(t.TempDir(), "private.md")
	if err := os.WriteFile(outside, []byte("личный материал"), 0644); err != nil {
		t.Fatal(err)
	}
	path := taskFilePath(root, "XR-002")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	got, err := lockedJSONRead(t, root, func(root string) (string, error) {
		return cmdDepListJSON(root, "XR-001")
	})
	if err == nil || !strings.Contains(err.Error(), "символическая ссылка") || got != "" {
		t.Fatalf("небезопасный путь к предпосылке: %v\n%s", err, got)
	}
}

func TestJSONBoardReadWaitsForRelatedRecovery(t *testing.T) {
	main := jsonReadFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	gitOut(t, main, "worktree", "add", "-q", "--detach", linked)

	// Leave a valid journal for an interrupted write in the main checkout.
	// The linked checkout shares the lock but may not recover that journal.
	canonical, err := filepath.EvalSymlinks(main)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := drafttx.Acquire(main)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(lock.ServiceDir(), fmt.Sprintf("%x", sha256.Sum256([]byte(canonical))))
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	path := boardPath(main)
	before, err := drafttx.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	after := before
	after.Data = []byte(strings.Replace(string(before.Data), "Средняя", "После восстановления", 1))
	plan, err := json.Marshal(map[string]any{
		"version": 1, "root": canonical,
		"changes": []drafttx.Change{{Path: "docs/TASKS.md", Before: before, After: after}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(dir, "pending.json")
	if err := drafttx.WriteLocal(pending, plan); err != nil {
		t.Fatal(err)
	}

	readLinked := func(root string) (string, error) { return cmdDepListJSON(root, "XR-001") }
	got, err := lockedJSONRead(t, linked, readLinked)
	if err == nil || !strings.Contains(err.Error(), "повторите после восстановления") || got != "" {
		t.Fatalf("чужой незавершённый снимок принят: %v\n%s", err, got)
	}
	got, err = lockedJSONRead(t, main, func(root string) (string, error) { return cmdShowJSON(root, "XR-001") })
	if err != nil || !strings.Contains(got, "После восстановления") {
		t.Fatalf("своё восстановление не завершено: %v\n%s", err, got)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("журнал остался после восстановления: %v", err)
	}
	if got, err := lockedJSONRead(t, linked, readLinked); err != nil || !strings.Contains(got, "XR-002") {
		t.Fatalf("связи недоступны после восстановления: %v\n%s", err, got)
	}
}

func TestJSONInProgressBatchesGitOutsideLock(t *testing.T) {
	main := setup(t)
	var extra strings.Builder
	for i := 10; i <= 18; i++ {
		fmt.Fprintf(&extra, "| XR-%03d | В работе %d | task | P2 | 30 (25+2+1+0+2) | - | - |\n", i, i)
	}
	board := strings.Replace(fixtureBoard, "\n## Check", extra.String()+"\n## Check", 1)
	if err := os.WriteFile(boardPath(main), []byte(board), 0644); err != nil {
		t.Fatal(err)
	}
	gitSetup(t, main)
	gitOut(t, main, "branch", "xr-005-wip")
	if err := os.WriteFile(filepath.Join(main, "code.txt"), []byte("работа"), 0644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, main, "add", "code.txt")
	gitOut(t, main, "commit", "-m", "work without a task ID")
	sha := gitOut(t, main, "rev-parse", "HEAD")
	linked := filepath.Join(t.TempDir(), "linked")
	gitOut(t, main, "worktree", "add", "-q", "--detach", linked)
	for tree, id := range map[string]string{main: "XR-010", linked: "XR-011"} {
		dir := filepath.Join(tree, "docs", "tasks", "archive", "2026")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		text := "## Выкат\n\n- Слияние: " + sha + "\n"
		if err := os.WriteFile(filepath.Join(dir, id+".md"), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "git-calls")
	probe := boardLockProbe(t, linked)
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$3\" in for-each-ref|log|cat-file|show)\n" +
		"printf '%s\\n' \"$3\" >>" + shQuote(trace) + "\n" + probe + "\n" +
		"printf 'unlocked:%s\\n' \"$3\" >>" + shQuote(trace) + "\n" +
		";; esac\nexec " + shQuote(git) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	t.Run("list", func(t *testing.T) {
		got, err := lockedJSONRead(t, linked, func(root string) (string, error) {
			return cmdListJSON(root, "in-progress", false)
		})
		if err != nil {
			t.Fatal(err)
		}
		var board jsonBoard
		if err := json.Unmarshal([]byte(got), &board); err != nil {
			t.Fatal(err)
		}
		if len(board.Sections) != 1 || len(board.Sections[0].Rows) != 10 {
			t.Fatalf("ожидались десять строк In progress: %s", got)
		}
		for _, row := range board.Sections[0].Rows {
			held := row.ID == "XR-005" || row.ID == "XR-010" || row.ID == "XR-011"
			if idle := strings.Contains(strings.Join(row.Notes, " "), "работы за строкой нет"); idle == held {
				t.Errorf("%s: неверная пометка: %q", row.ID, row.Notes)
			}
		}
		checkJSONInProgressGit(t, trace)
	})
	t.Run("show", func(t *testing.T) {
		if err := os.Remove(trace); err != nil {
			t.Fatal(err)
		}
		got, err := lockedJSONRead(t, linked, func(root string) (string, error) {
			return cmdShowJSON(root, "XR-010")
		})
		if err != nil || strings.Contains(got, "работы за строкой нет") {
			t.Fatalf("потеряна запись выката из основного дерева: %v\n%s", err, got)
		}
		checkJSONInProgressGit(t, trace)
	})
}

func checkJSONInProgressGit(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for _, command := range []string{"for-each-ref", "log", "cat-file", "show"} {
		count, unlocked := 0, 0
		for _, line := range lines {
			if line == command {
				count++
			}
			if line == "unlocked:"+command {
				unlocked++
			}
		}
		if count != 1 || unlocked != 1 {
			t.Errorf("для %s нужен один запуск без замка, получено %d вызовов, %d без замка", command, count, unlocked)
		}
	}
}

var jsonInProgressReads = []struct {
	name string
	run  func(string) (string, error)
}{
	{"list", func(root string) (string, error) { return cmdListJSON(root, "in-progress", false) }},
	{"show", func(root string) (string, error) { return cmdShowJSON(root, "XR-005") }},
}

func TestJSONInProgressRejectsSymlinkToOwnRecord(t *testing.T) {
	for _, command := range jsonInProgressReads {
		for _, checkout := range []string{"main", "linked"} {
			t.Run(command.name+"/"+checkout, func(t *testing.T) {
				main := setup(t)
				gitSetup(t, main)
				linked := filepath.Join(t.TempDir(), "linked")
				gitOut(t, main, "worktree", "add", "-q", "--detach", linked)
				tree := main
				if checkout == "linked" {
					tree = linked
				}
				archive := filepath.Join(tree, "docs", "tasks", "archive", "2026")
				if err := os.MkdirAll(archive, 0755); err != nil {
					t.Fatal(err)
				}
				outside := filepath.Join(t.TempDir(), "private.md")
				if err := os.WriteFile(outside, []byte("личный материал"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(archive, "XR-005.md")); err != nil {
					t.Fatal(err)
				}
				got, err := lockedJSONRead(t, linked, command.run)
				if err == nil || !strings.Contains(err.Error(), "символическая ссылка") || got != "" {
					t.Fatalf("небезопасный путь к записи выката принят: %v\n%s", err, got)
				}
			})
		}
	}
}

func TestJSONInProgressRejectsChangedOwnRecord(t *testing.T) {
	for _, command := range jsonInProgressReads {
		t.Run(command.name, func(t *testing.T) {
			main := setup(t)
			gitSetup(t, main)
			linked := filepath.Join(t.TempDir(), "linked")
			gitOut(t, main, "worktree", "add", "-q", "--detach", linked)
			archive := filepath.Join(main, "docs", "tasks", "archive", "2026")
			if err := os.MkdirAll(archive, 0755); err != nil {
				t.Fatal(err)
			}
			writeBetweenJSONLocks(t, linked, filepath.Join(archive, "XR-005.md"), "## Выкат\n\n- Слияние: abc1234\n")
			got, err := lockedJSONRead(t, linked, command.run)
			if !errors.Is(err, errDraftChanged) || got != "" {
				t.Fatalf("изменение записи выката принято: %v\n%s", err, got)
			}
		})
	}
}
