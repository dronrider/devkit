package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPerfStageRecordsOnlyNumbersAndStage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	finish := perfStage("board")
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
	if err := perfStage("board")(); err == nil {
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
		if record.Stage != want[i] {
			t.Fatalf("этап %d: %q вместо %q", i, record.Stage, want[i])
		}
	}
}

func TestPerfStageDelayAppearsInTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace")
	t.Setenv("DEVKIT_PERF_TRACE", path)
	t.Setenv("DEVKIT_PERF_DELAY", "board=20")
	if err := perfStage("board")(); err != nil {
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
	if time.Duration(record.DurationNS) < 20*time.Millisecond { // стенной порог: измеряется заданная задержка
		t.Fatal("задержка не попала в замер")
	}
}
