package taskstate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/dronrider/devkit/internal/tasklink"
)

type Run struct {
	Handoff             string `json:"handoff,omitempty"`
	HandoffPending      bool   `json:"handoffPending,omitempty"`
	ID                  string `json:"id"`
	Harness             string `json:"harness"`
	Model               string `json:"model"`
	PID                 int    `json:"pid"`
	Group               int    `json:"group"`
	Started             string `json:"started"`
	Attempt             string `json:"attempt,omitempty"`
	AppChat             string `json:"appChat,omitempty"`
	AppRecovery         bool   `json:"appRecovery,omitempty"`
	AppRecoveryAttempts int    `json:"appRecoveryAttempts,omitempty"`
	AppRecoveryTerminal bool   `json:"appRecoveryTerminal,omitempty"`
	AppRecoveryWhy      string `json:"appRecoveryWhy,omitempty"`
}

type State struct {
	Version             int                        `json:"version"`
	Root                string                     `json:"root"`
	Task                string                     `json:"task"`
	Stopped             bool                       `json:"stopped"`
	Run                 *Run                       `json:"run,omitempty"`
	Handoff             *Handoff                   `json:"handoff,omitempty"`
	Review              *ReviewRecovery            `json:"reviewRecovery,omitempty"`
	ObservationFailures *ReviewObservationFailures `json:"observationFailures,omitempty"`
}

// ReviewRecovery keeps the retry budget across review workers and restarts.
type ReviewRecovery struct {
	Attempts     int                        `json:"attempts"`
	Stalled      int                        `json:"stalled"`
	Best         int                        `json:"best"`
	OpenFindings int                        `json:"openFindings"`
	Scope        string                     `json:"scope,omitempty"`
	Observations *ReviewObservationRecovery `json:"observations,omitempty"`
	AuditWait    *AuditWait                 `json:"auditWait,omitempty"`
}

// ReviewObservationFailures contains the last unsuccessful attempts in one audit scope.
type ReviewObservationFailures struct {
	Tree         string                     `json:"tree"`
	Head         string                     `json:"head"`
	ReportDigest string                     `json:"report"`
	PolicyStamp  string                     `json:"policy"`
	Scope        string                     `json:"scope"`
	Items        []ReviewObservationFailure `json:"items"`
	Status       AuditWaitStatus            `json:"status"`
}

type ReviewObservationFailure struct {
	Target      ReviewObservationTarget `json:"target"`
	Observation string                  `json:"observation"`
	Code        string                  `json:"code"`
}

// AuditWait ties the display to the snapshot that reached observer wait.
type AuditWait struct {
	Tree         string          `json:"tree"`
	Head         string          `json:"head"`
	ReportDigest string          `json:"report"`
	Status       AuditWaitStatus `json:"status"`
}

// AuditWaitStatus is the part of the wait state shown on the task screen.
type AuditWaitStatus struct {
	Rule                    string `json:"rule"`
	Object                  string `json:"object"`
	Check                   string `json:"check"`
	Reason                  string `json:"reason"`
	Code                    string `json:"code,omitempty"`
	Next                    string `json:"next"`
	Closed                  int    `json:"closed"`
	TargetsTotal            int    `json:"targets_total"`
	AnalyzerLimitedChecks   int    `json:"analyzer_limited_checks"`
	ObservationFailedChecks int    `json:"observation_failed_checks,omitempty"`
}

type ReviewObservationRecovery struct {
	Scope  string                               `json:"scope"`
	Causes map[string][]ReviewObservationTarget `json:"causes"`
}

type ReviewObservationTarget struct {
	Object   string `json:"object"`
	Check    string `json:"check"`
	Location string `json:"location"`
}

type Guard struct {
	State State
	path  string
	lock  *os.File
}

var taskID = regexp.MustCompile(`^[A-ZА-Я][A-ZА-Я0-9]*-[0-9]+$`)

func Path(home, root, task string) (string, string, error) {
	task = strings.ToUpper(strings.TrimSpace(task))
	if home == "" || !taskID.MatchString(task) {
		return "", "", fmt.Errorf("нет дома либо неверный ID задачи")
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(canonical))
	return filepath.Join(home, ".devkit", "task-state", hex.EncodeToString(sum[:]), task+".json"), canonical, nil
}

// Read читает состояние запуска без создания каталога или замка.
func Read(home, root, task string) (State, error) {
	path, canonical, err := Path(home, root, task)
	if err != nil {
		return State{}, err
	}
	state, err := read(path)
	if os.IsNotExist(err) {
		return State{}, nil
	}
	if err == nil && (state.Root != canonical || state.Task != task) {
		return State{}, fmt.Errorf("состояние относится к другой задаче")
	}
	return state, err
}

// Acquire держит общий для остановки и нового запуска замок вне task-*.lock.
func Acquire(home, root, task string) (*Guard, error) {
	return acquire(home, root, task, 30*time.Second)
}

// TryAcquire leaves a busy guard untouched. Use it when the caller
// already holds a lock needed by a board or continuation operation.
func TryAcquire(home, root, task string) (*Guard, error) {
	return acquire(home, root, task, 0)
}

// ReadSnapshot reads the atomically published state without creating a lock
// or task record. It is intended for read-only status displays.
func ReadSnapshot(home, root, task string) (State, error) {
	path, canonical, err := Path(home, root, task)
	if err != nil {
		return State{}, err
	}
	state, err := read(path)
	if err != nil {
		return State{}, err
	}
	if state.Root != canonical || state.Task != strings.ToUpper(strings.TrimSpace(task)) {
		return State{}, fmt.Errorf("чужое состояние задачи")
	}
	return state, nil
}

func acquire(home, root, task string, wait time.Duration) (*Guard, error) {
	path, canonical, err := Path(home, root, task)
	if err != nil {
		return nil, err
	}
	if err = mkdirDurable(filepath.Dir(path)); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path+".lock", syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(fd), path+".lock")
	deadline := time.Now().Add(wait)
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			lock.Close()
			return nil, err
		}
		if !time.Now().Before(deadline) {
			lock.Close()
			return nil, fmt.Errorf("замок состояния задачи занят")
		}
		time.Sleep(10 * time.Millisecond)
	}

	g := &Guard{path: path, lock: lock, State: State{Version: 1, Root: canonical, Task: strings.ToUpper(strings.TrimSpace(task))}}
	state, err := read(path)
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err == nil && (state.Root != canonical || state.Task != g.State.Task) {
		err = fmt.Errorf("чужое состояние задачи")
	}
	if err != nil {
		g.Close()
		return nil, err
	}
	g.State = state
	return g, nil
}

func read(path string) (State, error) {
	var state State
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return state, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(raw) > 65536 {
		return state, fmt.Errorf("состояние не прочитано либо слишком велико")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&state); err == nil {
		var extra any
		if dec.Decode(&extra) != io.EOF {
			err = fmt.Errorf("лишние данные состояния")
		}
	}
	if err == nil && state.Version != 1 {
		err = fmt.Errorf("неизвестное состояние задачи")
	}
	if err != nil {
		return state, fmt.Errorf("состояние задачи не прочитано: %w", err)
	}
	var required map[string]json.RawMessage
	if err = json.Unmarshal(raw, &required); err != nil || len(required["stopped"]) == 0 || string(required["stopped"]) == "null" {
		return state, fmt.Errorf("нет явного признака остановки")
	}
	return state, nil
}

func (g *Guard) Close() error {
	if g.lock == nil {
		return nil
	}
	f := g.lock
	g.lock = nil
	return f.Close()
}

func (g *Guard) Save() error {
	if g.lock == nil {
		return fmt.Errorf("замок состояния уже закрыт")
	}
	data, err := json.Marshal(g.State)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(g.path), ".state-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, g.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(g.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func SetStopped(home, root, task string, stopped bool) error {
	link, err := tasklink.Lookup(root, task)
	if err != nil {
		return err
	}
	if link != nil {
		if !stopped {
			return fmt.Errorf("возобновите %s в исходном чате", task)
		}
		root = link.Chat.Root
	}
	g, err := Acquire(home, root, task)
	if err != nil {
		return err
	}
	defer g.Close()
	if link == nil {
		current, err := tasklink.Lookup(root, task)
		if err != nil {
			return err
		}
		if current != nil {
			g.Close()
			return SetStopped(home, root, task, stopped)
		}
	}
	if g.State.Stopped && !stopped {
		g.State.Run = nil
	}
	g.State.Stopped = stopped
	if stopped && g.State.Handoff != nil {
		g.State.Handoff.Cancelled = true
	}
	return g.Save()
}

func (g *Guard) Start(id, harness, model, attempt string) error {
	return g.StartRun(Run{ID: id, Harness: harness, Model: model, Attempt: attempt})
}

func (g *Guard) StartRun(run Run) error {
	link, err := tasklink.Lookup(g.State.Root, g.State.Task)
	if err != nil {
		return err
	}
	if link != nil {
		return fmt.Errorf("поручение %s ведёт исходный чат. Сверьте его в %s", g.State.Task, link.Chat.Root)
	}
	if g.State.Stopped {
		return fmt.Errorf("задача остановлена пользователем; требуется явное продолжение")
	}
	run.Started = time.Now().UTC().Format(time.RFC3339Nano)
	g.State.Run = &run
	return g.Save()
}

func Invalidate(home, root, task string) error {
	g, err := Acquire(home, root, task)
	if err != nil {
		return err
	}
	defer g.Close()
	g.State.Run = nil
	return g.Save()
}

func mkdirDurable(path string) error {
	if info, err := os.Stat(path); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s не каталог", path)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	if err := mkdirDurable(parent); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
