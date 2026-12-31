package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func perfBudget(t *testing.T) (context.Context, context.CancelFunc) {
	budget, cancel := chromeBudget(t)
	ctx, stop := signal.NotifyContext(budget, os.Interrupt, syscall.SIGTERM)
	return ctx, func() { stop(); cancel() }
}

func perfCommand(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func perfStopGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func TestPerfCommandStopsProcessGroup(t *testing.T) {
	for _, role := range []string{"node", "monitor"} {
		t.Run(role, func(t *testing.T) {
			program := filepath.Join(t.TempDir(), role)
			body := "#!/bin/sh\nsleep 300 >/dev/null 2>&1 &\necho $!\nwait\n"
			if err := os.WriteFile(program, []byte(body), 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := perfCommand(ctx, ".", program)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				perfStopGroup(cmd)
				if cmd.ProcessState == nil {
					_ = cmd.Wait()
				}
			})
			line, err := bufio.NewReader(out).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			child, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
			cancel()
			if err := cmd.Wait(); err == nil {
				t.Fatal("зависший процесс пережил отмену")
			}
			if !standGone(child) {
				t.Fatal("потомок остался после остановки группы")
			}
		})
	}
}

func TestPerfSignalHelper(t *testing.T) {
	if os.Getenv("DK1879_SIGNAL_HELPER") != "1" {
		return
	}
	ctx, cancel := perfBudget(t)
	defer cancel()
	for _, role := range []string{"node", "monitor"} {
		cmd := perfCommand(ctx, ".", "sh", "-c", "sleep 300 >/dev/null 2>&1 & echo $!; wait")
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { perfStopGroup(cmd); _ = cmd.Wait() }()
		line, err := bufio.NewReader(out).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("PERF_CHILD %s %d %s\n", role, cmd.Process.Pid, strings.TrimSpace(line))
	}
	<-ctx.Done()
}

func TestPerfSignalStopsSeparatedGroups(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := perfCommand(ctx, ".", os.Args[0], "-test.run=^TestPerfSignalHelper$")
	cmd.Env = append(os.Environ(), "DK1879_SIGNAL_HELPER=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var children []int
	t.Cleanup(func() {
		perfStopGroup(cmd)
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
		for _, pid := range children {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	reader := bufio.NewReader(out)
	for range 2 {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		var tag, role string
		var parent, child int
		if _, err := fmt.Sscanf(line, "%s %s %d %d", &tag, &role, &parent, &child); err != nil || tag != "PERF_CHILD" {
			t.Fatalf("неверный ответ помощника: %q %v", line, err)
		}
		children = append(children, parent, child)
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("помощник не завершился после сигнала: %v", err)
	}
	for _, pid := range children {
		if !standGone(pid) {
			t.Errorf("дочерний процесс %d остался после сигнала", pid)
		}
	}
}

type perfWriterResult struct {
	Writes int   `json:"writes"`
	Err    error `json:"-"`
}

func perfWriteLoop(path string, stop <-chan struct{}, done chan<- perfWriterResult, wrote chan<- struct{}) {
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	result := perfWriterResult{}
	defer func() { done <- result }()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				result.Err = err
				return
			}
			_, err = f.WriteString("\n")
			closeErr := f.Close()
			if err != nil {
				result.Err = err
				return
			}
			if closeErr != nil {
				result.Err = closeErr
				return
			}
			result.Writes++
			if wrote != nil {
				select {
				case wrote <- struct{}{}:
				default:
				}
			}
			timer.Reset(250 * time.Millisecond)
		}
	}
}

func TestPerfWriterStopsBeforeNextPreparation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	stop, done, wrote := make(chan struct{}), make(chan perfWriterResult, 1), make(chan struct{}, 1)
	go perfWriteLoop(path, stop, done, wrote)
	select {
	case <-wrote:
	case <-time.After(5 * time.Second):
		close(stop)
		<-done
		t.Fatal("запись не началась")
	}
	close(stop)
	result := <-done
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Writes < 1 || string(data) != "test"+strings.Repeat("\n", result.Writes) {
		t.Fatalf("записей %d, содержимое %q", result.Writes, data)
	}
	runtime.Gosched()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, after) {
		t.Fatal("после остановки содержимое изменилось")
	}
}

type perfServer struct {
	server  *server
	handler http.Handler
}

type perfTransferWriter struct {
	http.ResponseWriter
	delay func()
	first bool
}

func (w *perfTransferWriter) Write(p []byte) (int, error) {
	if w.first || len(p) < 2 {
		return w.ResponseWriter.Write(p)
	}
	w.first = true
	n, err := w.ResponseWriter.Write(p[:1])
	if err != nil {
		return n, err
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	w.delay()
	m, err := w.ResponseWriter.Write(p[1:])
	return n + m, err
}

func TestPerfTransferWriter(t *testing.T) {
	out := httptest.NewRecorder()
	calls := 0
	w := &perfTransferWriter{ResponseWriter: out, delay: func() { calls++ }}
	if _, err := w.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("ef")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || out.Body.String() != "abcdef" || !out.Flushed {
		t.Fatal("задержка не разделила ответ")
	}
}

type perfBoardEvent struct {
	InjectedMS  float64 `json:"injected_ms"`
	Target      bool    `json:"target"`
	StartMS     float64 `json:"start_ms"`
	EndMS       float64 `json:"end_ms"`
	QueueMS     float64 `json:"queue_ms"`
	ExecutionMS float64 `json:"execution_ms"`
}

func TestPerfStandBrowser(t *testing.T) {
	home := os.Getenv("DK1879_HOME")
	if home == "" {
		t.Skip("стенд включается через DK1879_HOME")
	}
	binary, chrome, modules := os.Getenv("DK1879_TASKCTL"), os.Getenv("DASHBOARD_CHROME"), os.Getenv("DK1879_NODE_MODULES")
	if binary == "" || chrome == "" || modules == "" {
		t.Fatal("не заданы бинарь taskctl, браузер или playwright")
	}
	swapClientHome(t, home)
	t.Setenv("HOME", home)
	t.Setenv("DEVKIT_BOARD_SYNC", "")
	tracePath := filepath.Join(home, "stages.jsonl")
	t.Setenv("DEVKIT_PERF_TRACE", tracePath)
	t.Setenv("DEVKIT_PERF_TARGET", filepath.Join(home, "projects", "project1"))
	old := taskctlBin
	taskctlBin = binary
	t.Cleanup(func() { taskctlBin = old })
	e := newTestEnvAt(t, home, filepath.Join(home, "projects", "project1"), "")
	useHeadHome(t, e)
	loginPause = 0
	load := os.Getenv("DK1879_LOAD")
	if load == "" {
		load = "idle"
	}
	if load != "idle" && load != "writer" && load != "slow" {
		t.Fatal("неизвестная нагрузка")
	}
	var writerMu sync.Mutex
	var writerStop chan struct{}
	var writerDone chan perfWriterResult
	startWriter := func() error {
		writerMu.Lock()
		defer writerMu.Unlock()
		if writerStop != nil {
			return errors.New("запись уже идёт")
		}
		stop, done := make(chan struct{}), make(chan perfWriterResult, 1)
		writerStop, writerDone = stop, done
		path := filepath.Join(e.proj, "docs", "tasks", "XR-0001.md")
		go perfWriteLoop(path, stop, done, nil)
		return nil
	}
	stopWriter := func() perfWriterResult {
		writerMu.Lock()
		if writerStop == nil {
			writerMu.Unlock()
			return perfWriterResult{}
		}
		stop, done := writerStop, writerDone
		writerStop, writerDone = nil, nil
		close(stop)
		writerMu.Unlock()
		return <-done
	}
	defer func() {
		if result := stopWriter(); result.Err != nil {
			t.Errorf("запись стенда: %v", result.Err)
		}
	}()
	ctx, cancel := perfBudget(t)
	defer cancel()
	monitor := perfCommand(ctx, ".", "python3", "testdata/perf/monitor.py", strconv.Itoa(os.Getpid()))
	monitorOut, err := monitor.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := monitor.Start(); err != nil {
		t.Fatal(err)
	}
	var resourceMu sync.Mutex
	var snapshots []json.RawMessage
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		scan := bufio.NewScanner(monitorOut)
		for scan.Scan() {
			line := append(json.RawMessage(nil), scan.Bytes()...)
			if !json.Valid(line) {
				continue
			}
			resourceMu.Lock()
			snapshots = append(snapshots, line)
			resourceMu.Unlock()
		}
	}()
	defer func() { perfStopGroup(monitor); _ = monitor.Wait(); <-monitorDone }()
	var mu sync.Mutex
	var events []perfBoardEvent
	var requestEvents []perfBoardEvent
	var signalMu sync.Mutex
	var started chan struct{}
	neighbor := filepath.Join(home, "projects", "project7")
	newMeasuredServer := func() perfServer {
		s := newServer(e.cfg, os.DirFS("static"), nil)
		s.probe = e.s.probe
		if load == "slow" {
			s.boardProbe = func(dir string) {
				if dir != neighbor {
					return
				}
				signalMu.Lock()
				if started != nil {
					close(started)
					started = nil
				}
				signalMu.Unlock()
				time.Sleep(500 * time.Millisecond)
			}
		}
		s.boardTiming = func(dir string, start time.Time, queue, execution time.Duration) {
			if dir != e.proj {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			events = append(events, perfBoardEvent{Target: true, StartMS: float64(start.UnixNano()) / 1e6, EndMS: float64(start.Add(queue+execution).UnixNano()) / 1e6, QueueMS: float64(queue) / 1e6, ExecutionMS: float64(execution) / 1e6})
		}
		return perfServer{s, s.handler()}
	}
	current := newMeasuredServer()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__perf_reset__", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current = newMeasuredServer()
		events = nil
		requestEvents = nil
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /__perf_writer_start__", func(w http.ResponseWriter, r *http.Request) {
		if load != "writer" {
			http.Error(w, "нет записи", http.StatusBadRequest)
			return
		}
		if err := startWriter(); err != nil {
			http.Error(w, "не удалось начать запись", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /__perf_writer_stop__", func(w http.ResponseWriter, r *http.Request) {
		result := stopWriter()
		if result.Err != nil {
			http.Error(w, "не удалось остановить запись", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("POST /__perf_queue__", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("DK1879_DELAY_STAGE") != "queue" {
			http.Error(w, "нет задержки", http.StatusBadRequest)
			return
		}
		g := taskctlGate
		for i := 0; i < cap(g.slots); i++ {
			g.enter()
		}
		go func() {
			time.Sleep(800 * time.Millisecond)
			for i := 0; i < cap(g.slots); i++ {
				g.leave()
			}
		}()
		w.WriteHeader(http.StatusNoContent)
	})
	var neighborMu sync.Mutex
	var neighborDone <-chan struct{}
	mux.HandleFunc("POST /__perf_neighbor__", func(w http.ResponseWriter, r *http.Request) {
		if load != "slow" {
			http.Error(w, "нет нагрузки", http.StatusBadRequest)
			return
		}
		neighborMu.Lock()
		defer neighborMu.Unlock()
		if neighborDone != nil {
			<-neighborDone
		}
		mu.Lock()
		target := current.server
		mu.Unlock()
		target.mu.Lock()
		flight := target.flights[neighbor]
		target.mu.Unlock()
		if flight != nil {
			<-flight.done
		}
		target.mu.Lock()
		delete(target.boards, neighbor)
		target.mu.Unlock()
		signal := make(chan struct{})
		signalMu.Lock()
		started = signal
		signalMu.Unlock()
		done := make(chan struct{})
		neighborDone = done
		go func() { _, _ = target.projectBoard(neighbor); close(done) }()
		select {
		case <-signal:
			w.WriteHeader(http.StatusNoContent)
		case <-time.After(10 * time.Second):
			http.Error(w, "сосед не запустился", http.StatusGatewayTimeout)
		}
	})
	mux.HandleFunc("GET /__perf_resources__", func(w http.ResponseWriter, r *http.Request) {
		start, e1 := strconv.ParseFloat(r.URL.Query().Get("start"), 64)
		end, e2 := strconv.ParseFloat(r.URL.Query().Get("end"), 64)
		if e1 != nil || e2 != nil || end < start {
			http.Error(w, "неверный интервал", http.StatusBadRequest)
			return
		}
		resourceMu.Lock()
		defer resourceMu.Unlock()
		var before json.RawMessage
		var out []json.RawMessage
		for _, snapshot := range snapshots {
			var stamp struct {
				TimeMS float64 `json:"time_ms"`
			}
			if json.Unmarshal(snapshot, &stamp) != nil {
				continue
			}
			if stamp.TimeMS < start {
				before = snapshot
				continue
			}
			if stamp.TimeMS <= end {
				out = append(out, snapshot)
			}
		}
		if before != nil {
			out = append([]json.RawMessage{before}, out...)
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /__perf_processes__", func(w http.ResponseWriter, r *http.Request) {
		type process struct {
			Target      bool  `json:"target"`
			PID         int   `json:"pid"`
			StartNS     int64 `json:"start_ns"`
			EndNS       int64 `json:"end_ns"`
			MaxRSS      int64 `json:"max_rss_bytes"`
			InputBlocks int64 `json:"input_blocks"`
			ExitCode    int   `json:"exit_code"`
		}
		var out []process
		f, err := os.Open(os.Getenv("DK1879_RESOURCE_LOG"))
		if err == nil {
			defer f.Close()
			scan := bufio.NewScanner(f)
			for scan.Scan() {
				var item process
				if json.Unmarshal(scan.Bytes(), &item) == nil && item.Target {
					out = append(out, item)
				}
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /__perf_git__", func(w http.ResponseWriter, r *http.Request) {
		type process struct {
			Target     bool  `json:"target"`
			StartNS    int64 `json:"start_ns"`
			EndNS      int64 `json:"end_ns"`
			ExitCode   int   `json:"exit_code"`
			InjectedNS int64 `json:"injected_ns"`
		}
		var out []process
		f, err := os.Open(os.Getenv("DK1879_GIT_LOG"))
		if err == nil {
			defer f.Close()
			scan := bufio.NewScanner(f)
			for scan.Scan() {
				var item process
				if json.Unmarshal(scan.Bytes(), &item) == nil && item.Target {
					out = append(out, item)
				}
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /__perf_stages__", func(w http.ResponseWriter, r *http.Request) {
		type rawStage struct {
			InjectedNS     int64  `json:"injected_ns"`
			PID            int    `json:"pid"`
			KnownReadBytes int64  `json:"known_read_bytes"`
			Target         bool   `json:"target"`
			Stage          string `json:"stage"`
			StartNS        int64  `json:"start_ns"`
			DurationNS     int64  `json:"duration_ns"`
		}
		type stage struct {
			InjectedMS     float64 `json:"injected_ms"`
			PID            int     `json:"pid"`
			KnownReadBytes int64   `json:"known_read_bytes"`
			Name           string  `json:"name"`
			StartMS        float64 `json:"start_ms"`
			EndMS          float64 `json:"end_ms"`
			DurationMS     float64 `json:"duration_ms"`
		}
		var out []stage
		f, err := os.Open(tracePath)
		if err == nil {
			defer f.Close()
			scan := bufio.NewScanner(f)
			for scan.Scan() {
				var item rawStage
				if json.Unmarshal(scan.Bytes(), &item) != nil || !item.Target {
					continue
				}
				switch item.Stage {
				case "board", "archive", "edges", "board_times", "stage_view", "render", "lock_wait", "lock_held", "docs_before", "docs_after":
				default:
					continue
				}
				out = append(out, stage{float64(item.InjectedNS) / 1e6, item.PID, item.KnownReadBytes, item.Stage, float64(item.StartNS) / 1e6, float64(item.StartNS+item.DurationNS) / 1e6, float64(item.DurationNS) / 1e6})
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("GET /__perf_server__", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(requestEvents)
	})
	mux.HandleFunc("GET /__perf_events__", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(events)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		s := current
		mu.Unlock()
		target := r.URL.Path == "/api/projects/project1/tasks/XR-0001" && r.Method == http.MethodGet
		var injected time.Duration
		if strings.HasPrefix(r.URL.Path, "/api/") {
			start := time.Now()
			defer func() {
				end := time.Now()
				mu.Lock()
				requestEvents = append(requestEvents, perfBoardEvent{Target: target, InjectedMS: float64(injected) / 1e6, StartMS: float64(start.UnixNano()) / 1e6, EndMS: float64(end.UnixNano()) / 1e6, ExecutionMS: float64(end.Sub(start)) / 1e6})
				mu.Unlock()
			}()
		}
		if target && os.Getenv("DK1879_DELAY_STAGE") == "server" {
			start := time.Now()
			time.Sleep(250 * time.Millisecond)
			injected = time.Since(start)
		}
		if target && os.Getenv("DK1879_DELAY_STAGE") == "transfer" {
			w = &perfTransferWriter{ResponseWriter: w, delay: func() { start := time.Now(); time.Sleep(250 * time.Millisecond); injected = time.Since(start) }}
		}
		s.handler.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cmd := perfCommand(ctx, ".", "node", "testdata/perf/browser.mjs", srv.URL, chrome, modules)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	out, err := cmd.Output()
	perfStopGroup(cmd)
	if err != nil {
		t.Fatalf("браузерный стенд: %v\n%s", err, diagnostic.String())
	}
	var result struct {
		Errors int `json:"errors"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("отчёт стенда: %v", err)
	}
	t.Logf("браузерный стенд: %s", out)
	if result.Errors != 0 {
		t.Logf("ошибок замера: %d", result.Errors)
	}
}
