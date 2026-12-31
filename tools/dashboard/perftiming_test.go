package main

import (
	"fmt"
	"testing"
	"time"
)

func TestPerfBoardTimingSeparatesQueueAndExecution(t *testing.T) {
	e := newTestEnv(t)
	writeScript(t, e.bin, "taskctl", fmt.Sprintf("sleep 0.10\necho '%s'", boardFixtureJSON))
	free := narrowGate(t)
	type timing struct{ queue, execution time.Duration }
	measurements := make(chan timing, 1)
	e.s.boardTiming = func(dir string, start time.Time, queue, execution time.Duration) {
		if dir != e.proj || start.IsZero() {
			t.Errorf("не передано начало замера нужного проекта")
		}
		measurements <- timing{queue, execution}
	}
	done := make(chan error, 1)
	go func() { _, err := e.s.projectBoard(e.proj); done <- err }()
	awaitQueue(t, 1)
	time.Sleep(100 * time.Millisecond)
	free()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := <-measurements
	if got.queue < 100*time.Millisecond || got.execution < 100*time.Millisecond { // стенной порог: проверяется видимость заданных задержек
		t.Fatalf("queue=%v execution=%v: ожидались обе задержки", got.queue, got.execution)
	}
}
