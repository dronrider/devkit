package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
)

func TestPerfStageRecordsNumbersAndTargetFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	t.Setenv("DEVKIT_PERF_TARGET", "target")
	finish := perfStage("target", "board")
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
	if !record.Target || record.Stage != "board" || record.PID != os.Getpid() || record.StartNS <= 0 || record.DurationNS < 0 || record.KnownReadBytes < 0 || record.InjectedNS < 0 {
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

func TestPerfDelaySettingRejectsInvalidValues(t *testing.T) {
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
	for _, value := range []string{"boar=200", "board", "board=bogus", "board=", "board=1=2", "board=-1", "board=30001", "board=1_0", "board=\uff11\uff12"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("DEVKIT_PERF_DELAY", value)
			err := perfStage("", "board")()
			if err == nil || !strings.Contains(err.Error(), "DEVKIT_PERF_DELAY") {
				t.Fatalf("значение %q: %v", value, err)
			}
		})
	}
}

func TestPerfDelaySettingAcceptsAllStandStages(t *testing.T) {
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
	old := perfSleep
	var calls int
	perfSleep = func(time.Duration) { calls++ }
	t.Cleanup(func() { perfSleep = old })
	for _, name := range []string{"board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after", "git", "queue", "server", "transfer", "browser"} {
		t.Setenv("DEVKIT_PERF_DELAY", name+"=1")
		if err := perfStage("", "board")(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if calls != 1 {
		t.Fatalf("задержек %d, ожидалась одна", calls)
	}
}

func TestPerfDelayIgnoredWhenTracingDisabled(t *testing.T) {
	t.Setenv("DEVKIT_PERF_TRACE", "")
	t.Setenv("DEVKIT_PERF_DELAY", "boar=200")
	if err := perfStage("", "board")(); err != nil {
		t.Fatal(err)
	}
}

type perfBrokenFile struct {
	writeErr, closeErr error
	short              bool
}

func (f perfBrokenFile) Write(p []byte) (int, error) {
	if f.short {
		return 0, nil
	}
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}
func (f perfBrokenFile) Close() error { return f.closeErr }

func TestPerfTracePreservesCauseWithoutPath(t *testing.T) {
	private := "/private/secret/path"
	old := perfOpenTrace
	t.Cleanup(func() { perfOpenTrace = old })
	for _, tc := range []struct {
		name                        string
		openErr, writeErr, closeErr error
		short                       bool
		want                        error
	}{
		{"открытие", &os.PathError{Op: "open", Path: private, Err: syscall.EACCES}, nil, nil, false, syscall.EACCES},
		{"запись", nil, &os.PathError{Op: "write", Path: private, Err: syscall.ENOSPC}, nil, false, syscall.ENOSPC},
		{"закрытие", nil, nil, &os.PathError{Op: "close", Path: private, Err: syscall.EIO}, false, syscall.EIO},
		{"запись", nil, nil, nil, true, io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			perfOpenTrace = func(string) (perfTraceFile, error) {
				if tc.openErr != nil {
					return nil, tc.openErr
				}
				return perfBrokenFile{tc.writeErr, tc.closeErr, tc.short}, nil
			}
			err := perfWriteTrace(private, []byte("x"))
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.name) || strings.Contains(err.Error(), private) {
				t.Fatalf("неверная ошибка: %v", err)
			}
		})
	}
}

func TestPerfReadPreservesBothErrorsWithoutPath(t *testing.T) {
	private := "/private/secret/path"
	t.Setenv("DEVKIT_PERF_TRACE", private)
	t.Setenv("DEVKIT_PERF_DELAY", "")
	old := perfOpenTrace
	perfOpenTrace = func(string) (perfTraceFile, error) {
		return nil, &os.PathError{Op: "open", Path: private, Err: syscall.ENOSPC}
	}
	t.Cleanup(func() { perfOpenTrace = old })
	read := func(string) (map[string]drafttx.Image, error) {
		return nil, &os.PathError{Op: "read", Path: private, Err: syscall.EACCES}
	}
	_, err := perfReadDocuments("", "docs_before", read)
	if !errors.Is(err, syscall.ENOSPC) || !errors.Is(err, syscall.EACCES) || strings.Contains(err.Error(), private) {
		t.Fatalf("ошибки чтения и следа не сохранены: %v", err)
	}
}

func TestPerfListPreservesBothErrorsWithoutPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(root, "trace"))
	t.Setenv("DEVKIT_PERF_DELAY", "")
	old := perfOpenTrace
	perfOpenTrace = func(string) (perfTraceFile, error) {
		return nil, &os.PathError{Op: "open", Path: root, Err: syscall.ENOSPC}
	}
	t.Cleanup(func() { perfOpenTrace = old })
	_, err := cmdListJSON(root, "", false)
	if !errors.Is(err, syscall.ENOENT) || !errors.Is(err, syscall.ENOSPC) || strings.Contains(err.Error(), root) {
		t.Fatalf("ошибки доски и следа не сохранены: %v", err)
	}
}

func TestPerfLockPreservesBothErrorsWithoutPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(t.TempDir(), "trace"))
	t.Setenv("DEVKIT_PERF_DELAY", "")
	old := perfOpenTrace
	perfOpenTrace = func(string) (perfTraceFile, error) {
		return nil, &os.PathError{Op: "open", Path: root, Err: syscall.ENOSPC}
	}
	t.Cleanup(func() { perfOpenTrace = old })
	_, err := acquireCLILock(root)
	if !errors.Is(err, syscall.ENOENT) || !errors.Is(err, syscall.ENOSPC) || strings.Contains(err.Error(), root) {
		t.Fatalf("ошибки замка и следа не сохранены: %v", err)
	}
}

func TestPerfEmergencyClosePreservesBothErrors(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DEVKIT_PERF_TRACE", filepath.Join(root, "trace"))
	t.Setenv("DEVKIT_PERF_TARGET", root)
	t.Setenv("DEVKIT_PERF_DELAY", "")
	old := perfOpenTrace
	calls := 0
	perfOpenTrace = func(string) (perfTraceFile, error) {
		calls++
		if calls == 3 {
			return nil, &os.PathError{Op: "open", Path: root, Err: syscall.ENOSPC}
		}
		return perfBrokenFile{}, nil
	}
	t.Cleanup(func() { perfOpenTrace = old })
	lock, err := acquireCLILock(root)
	if err != nil {
		t.Fatal(err)
	}
	read := func(string) (map[string]drafttx.Image, error) {
		return nil, &os.PathError{Op: "read", Path: root, Err: syscall.EACCES}
	}
	_, err = draftReadOutsideWith(root, "", lock, read, func() error { return nil })
	if !errors.Is(err, syscall.EACCES) || !errors.Is(err, syscall.ENOSPC) || strings.Contains(err.Error(), root) {
		t.Fatalf("ошибки чтения и аварийного закрытия не сохранены: %v", err)
	}
}
