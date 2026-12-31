package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
)

var perfReadBytes atomic.Int64
var perfSleep = time.Sleep
var perfLocks sync.Map

type perfTraceFile interface {
	Write([]byte) (int, error)
	Close() error
}

var perfOpenTrace = func(path string) (perfTraceFile, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
}

func perfTraceError(stage string, err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return fmt.Errorf("след замера: %s: %w", stage, err)
}

func perfJoinErrors(primary, trace error) error {
	if primary == nil {
		return trace
	}
	if trace == nil {
		return primary
	}
	var pathErr *os.PathError
	if errors.As(primary, &pathErr) {
		primary = fmt.Errorf("основная операция: %w", pathErr.Err)
	}
	return errors.Join(primary, trace)
}

func perfWriteTrace(path string, data []byte) error {
	f, err := perfOpenTrace(path)
	if err != nil {
		return perfTraceError("открытие", err)
	}
	n, writeErr := f.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	closeErr := f.Close()
	var problems []error
	if writeErr != nil {
		problems = append(problems, perfTraceError("запись", writeErr))
	}
	if closeErr != nil {
		problems = append(problems, perfTraceError("закрытие", closeErr))
	}
	return errors.Join(problems...)
}

type perfHeld struct {
	root  string
	start time.Time
}

func perfTrackLock(lock *drafttx.Lock, root string, start time.Time) {
	if lock != nil && os.Getenv("DEVKIT_PERF_TRACE") != "" {
		perfLocks.Store(lock, perfHeld{root: root, start: start})
	}
}

func perfCloseLock(lock *drafttx.Lock) error {
	value, ok := perfLocks.LoadAndDelete(lock)
	if !ok {
		return lock.Close()
	}
	held := value.(perfHeld)
	finish := perfStageFrom(held.root, "lock_held", held.start)
	err := lock.Close()
	traceErr := finish()
	return perfJoinErrors(err, traceErr)
}

func perfCountRead(n int) {
	if os.Getenv("DEVKIT_PERF_TRACE") != "" {
		perfReadBytes.Add(int64(n))
	}
}

type perfStageRecord struct {
	InjectedNS     int64  `json:"injected_ns"`
	KnownReadBytes int64  `json:"known_read_bytes"`
	Target         bool   `json:"target"`
	Stage          string `json:"stage"`
	PID            int    `json:"pid"`
	StartNS        int64  `json:"start_ns"`
	DurationNS     int64  `json:"duration_ns"`
}

func perfDelaySetting(value string) (string, int, error) {
	if value == "" {
		return "", 0, nil
	}
	name, number, ok := strings.Cut(value, "=")
	if !ok || name == "" || number == "" || strings.Contains(number, "=") {
		return "", 0, errors.New("DEVKIT_PERF_DELAY: укажите этап=миллисекунды")
	}
	switch name {
	case "board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after", "git", "queue", "server", "transfer", "browser":
	default:
		return "", 0, errors.New("DEVKIT_PERF_DELAY: неизвестный этап; выберите этап из описания стенда")
	}
	millis, err := strconv.Atoi(number)
	if err != nil || millis < 0 || millis > 30000 {
		return "", 0, errors.New("DEVKIT_PERF_DELAY: укажите число миллисекунд от 0 до 30000")
	}
	return name, millis, nil
}

func perfStage(root, stage string) func() error {
	if os.Getenv("DEVKIT_PERF_TRACE") == "" {
		return func() error { return nil }
	}
	return perfStageFrom(root, stage, time.Now())
}

func perfStageFrom(root, stage string, start time.Time) func() error {
	path := os.Getenv("DEVKIT_PERF_TRACE")
	if path == "" {
		return func() error { return nil }
	}
	name, millis, err := perfDelaySetting(os.Getenv("DEVKIT_PERF_DELAY"))
	if err != nil {
		return func() error { return err }
	}
	var injected time.Duration
	if name == stage && (os.Getenv("DEVKIT_PERF_TARGET") == "" || os.Getenv("DEVKIT_PERF_TARGET") == root) {
		delayStart := time.Now()
		perfSleep(time.Duration(millis) * time.Millisecond)
		injected = time.Since(delayStart)
	}
	return func() error {
		record := perfStageRecord{InjectedNS: injected.Nanoseconds(), KnownReadBytes: perfReadBytes.Load(), Target: root != "" && root == os.Getenv("DEVKIT_PERF_TARGET"), Stage: stage, PID: os.Getpid(), StartNS: start.UnixNano(), DurationNS: time.Since(start).Nanoseconds()}
		data, err := json.Marshal(record)
		if err != nil {
			return perfTraceError("кодирование", err)
		}
		return perfWriteTrace(path, append(data, '\n'))
	}
}
