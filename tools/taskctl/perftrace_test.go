package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
)

func TestPerfStageRecordsOnlyNumbersAndStage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	finish := perfStage("", "board")
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record perfStageRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Stage != "board" || record.PID != os.Getpid() || record.StartNS <= 0 || record.DurationNS < 0 {
		t.Fatalf("неверный замер: %+v", record)
	}
	if strings.Contains(string(data), path) {
		t.Fatal("путь попал в запись")
	}
}

func TestPerfStageRejectsUnwritableTrace(t *testing.T) {
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "absent", "trace"))
	if err := perfStage("", "board")(); err == nil {
		t.Fatal("ошибка записи потеряна")
	}
}

func TestPerfListPreservesAnswerAndRecordsStages(t *testing.T) {
	root := setup(t)
	t.Setenv("DEVKIT_PERF_TRACE", "")
	before, err := cmdListJSON(root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	t.Setenv("DEVKIT_PERF_TARGET", root)
	after, err := cmdListJSON(root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("замер изменил ответ списка")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{"board", "archive", "edges", "board_times", "stage_view", "render"}
	if len(lines) != len(want) {
		t.Fatalf("этапов %d, ожидалось %d", len(lines), len(want))
	}
	for i, line := range lines {
		var record perfStageRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if !record.Target {
			t.Fatal("целевой проект не отмечен")
		}
		if record.KnownReadBytes == 0 {
			t.Fatal("не учтено чтение доски")
		}
		if record.Stage != want[i] {
			t.Fatalf("этап %d: %q вместо %q", i, record.Stage, want[i])
		}
	}
}

func TestPerfStageDelayAppearsInTrace(t *testing.T) {
	for _, name := range []string{"board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "trace")
			t.Setenv("DEVKIT_PERF_TRACE", path)
			t.Setenv("DEVKIT_PERF_DELAY", name+"=20")
			if err := perfStage("", name)(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record perfStageRecord
			if err := json.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			if time.Duration(record.DurationNS) < 20*time.Millisecond || time.Duration(record.InjectedNS) < 20*time.Millisecond { // стенной порог: измеряется заданная задержка
				t.Fatal("задержка не попала в замер")
			}
		})
	}
}

func TestPerfCountKnownReads(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0755); err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(docs, "TASKS.md")
	archive := filepath.Join(docs, "TASKS-archive.md")
	if err := os.WriteFile(board, []byte(fixtureBoard), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte(fixtureArchive), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(root, "trace"))
	perfReadBytes.Store(0)
	if _, err := LoadBoard(board); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadArchive(archive); err != nil {
		t.Fatal(err)
	}
	if _, err := collectDocs(root); err != nil {
		t.Fatal(err)
	}
	want := int64(2 * (len(fixtureBoard) + len(fixtureArchive)))
	if got := perfReadBytes.Load(); got != want {
		t.Fatalf("учтено %d байт, ожидалось %d", got, want)
	}
}

func TestPerfDelayOnlyTarget(t *testing.T) {
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
	t.Setenv("DEVKIT_PERF_TARGET", "target")
	t.Setenv("DEVKIT_PERF_DELAY", "board=20")
	old := perfSleep
	var sleeps int
	perfSleep = func(time.Duration) { sleeps++ }
	t.Cleanup(func() { perfSleep = old })
	if err := perfStage("neighbor", "board")(); err != nil {
		t.Fatal(err)
	}
	if err := perfStage("target", "board")(); err != nil {
		t.Fatal(err)
	}
	if sleeps != 1 {
		t.Fatalf("задержек %d, ожидалась одна", sleeps)
	}
}

func TestPerfLockAndDocumentPhases(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	t.Setenv("DEVKIT_PERF_TARGET", root)
	oldReadOnly, oldReview, oldLinked := cliReadOnly, cliReviewFiles, cliIsLinkedWorktree
	cliReadOnly, cliReviewFiles, cliIsLinkedWorktree = false, false, false
	t.Cleanup(func() { cliReadOnly, cliReviewFiles, cliIsLinkedWorktree = oldReadOnly, oldReview, oldLinked })
	lock, err := acquireCLILock(root)
	if err != nil {
		t.Fatal(err)
	}
	read := func(string) (map[string]drafttx.Image, error) {
		return map[string]drafttx.Image{"a": {Exists: true, Data: []byte("fixture")}}, nil
	}
	lock, err = draftReadOutsideWith(root, "", lock, read, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := perfCloseLock(lock); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{"lock_wait", "docs_before", "lock_held", "lock_wait", "docs_after", "lock_held"}
	if len(lines) != len(want) {
		t.Fatalf("этапов %d, ожидалось %d", len(lines), len(want))
	}
	for i, line := range lines {
		var record perfStageRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if !record.Target || record.Stage != want[i] || record.DurationNS < 0 {
			t.Fatalf("этап %d: %+v", i, record)
		}
	}
}
