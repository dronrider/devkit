package main

import (
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var perfReadBytes atomic.Int64
var perfSleep = time.Sleep

func perfCountRead(n int) {
	if os.Getenv("DEVKIT_PERF_TRACE") != "" {
		perfReadBytes.Add(int64(n))
	}
}

type perfStageRecord struct {
	KnownReadBytes int64  `json:"known_read_bytes"`
	Target         bool   `json:"target"`
	Stage          string `json:"stage"`
	PID            int    `json:"pid"`
	StartNS        int64  `json:"start_ns"`
	DurationNS     int64  `json:"duration_ns"`
}

func perfStage(root, stage string) func() error {
	path := os.Getenv("DEVKIT_PERF_TRACE")
	if path == "" {
		return func() error { return nil }
	}
	start := time.Now()
	if name, value, ok := strings.Cut(os.Getenv("DEVKIT_PERF_DELAY"), "="); ok && name == stage && (os.Getenv("DEVKIT_PERF_TARGET") == "" || os.Getenv("DEVKIT_PERF_TARGET") == root) {
		millis, err := strconv.Atoi(value)
		if err != nil || millis < 0 || millis > 30000 {
			return func() error { return errors.New("неверная задержка замера") }
		}
		perfSleep(time.Duration(millis) * time.Millisecond)
	}
	return func() error {
		record := perfStageRecord{KnownReadBytes: perfReadBytes.Load(), Target: root != "" && root == os.Getenv("DEVKIT_PERF_TARGET"), Stage: stage, PID: os.Getpid(), StartNS: start.UnixNano(), DurationNS: time.Since(start).Nanoseconds()}
		data, err := json.Marshal(record)
		if err != nil {
			return errors.New("не записан след замера")
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			return errors.New("не записан след замера")
		}
		_, err = f.Write(append(data, '\n'))
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return errors.New("не записан след замера")
		}
		return nil
	}
}
