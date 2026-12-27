package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
)

func oldCodexRun(t *testing.T) (string, string, string, continuation.Engine) {
	t.Helper()
	b, pathB, engine := codexBoard(t)
	home := fakeKit(t)
	writeProfile(t, home, "codex", echoProfile+"\n[continuation]\nadapter = \"codex\"\nmodes = [\"standalone\"]\n")
	writeMachine(t, home, "enabled = [\"codex\"]")
	a, _ := planKit(t)
	planBoard(t, a, "XR-002 | Сосед | task | P2 | 39 (25+8+1+0+4) | M | -")
	planGitRepo(t, a)
	path, err := codexSessionPath(a, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if err := (codexSession{Turn: "original"}).save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := codexAttach(b, "bind", "XR-001", false, engine); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_HOME", home)
	engine = continuationEngine()
	return a, b, pathB, engine
}

func TestCodexRecover(t *testing.T) {
	a, b, pathB, engine := oldCodexRun(t)
	const id = "XR-001"
	prior, err := readCodexSession(pathB)
	if err != nil {
		t.Fatal(err)
	}
	board := filepath.Join(a, "docs", "TASKS.md")
	planWriteFile(t, board, "местная правка\n")
	stop := codexInput{Event: "Stop", Session: chatID, Turn: "original", Cwd: a}
	if got, err := codexHook(stop); err != nil || got.Decision != "" {
		t.Fatal(got, err)
	}
	// Two commands in the same live turn must observe the same launch.
	type result struct {
		message string
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			msg, err := cmdCodex(a, []string{"recover", id, "--from", b}, nil)
			results <- result{msg, err}
		}()
	}
	for range 2 {
		got := <-results
		if got.err != nil || !strings.Contains(got.message, prior.Binding.RunID) || !strings.Contains(got.message, "custom") {
			t.Fatal(got.message, got.err)
		}
	}
	for i := range 2 {
		if i == 1 {
			if _, err := codexRecover(a, b, id, engine); err != nil {
				t.Fatal(err)
			}
		}
		got, err := codexHook(stop)
		if err != nil || (got.Decision == "block") != (i == 0) || i == 0 && !strings.Contains(got.Reason, "custom") {
			t.Fatal(i, got, err)
		}
	}
	raw, err := os.ReadFile(board)
	if err != nil || string(raw) != "местная правка\n" {
		t.Fatal(string(raw), err)
	}
	if got, err := engine.Handle(b, id, codexRequest(chatID, "status", nil)); err != nil || got.Binding != nil {
		t.Fatal(got, err)
	}
}

func TestCodexRecoveryNeedsProof(t *testing.T) {
	for _, kind := range []string{"missing", "broken_turn", "wrong", "plan", "archived", "other", "copied", "revision", "replaced", "occupied", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			a, b, path, engine := oldCodexRun(t)
			const id = "XR-001"
			old, err := readCodexSession(path)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "missing":
				err = os.Remove(path)
			case "broken_turn":
				planWriteFile(t, path, "{")
			case "wrong":
				old.Binding.RunID = "wrong"
				err = old.save(path)
			case "plan", "archived":
				rel, _ := plans.TaskPath(id)
				if kind == "archived" {
					rel = filepath.Join(filepath.Dir(rel), "archive", "2026", filepath.Base(rel))
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Join(a, rel)), 0755); err != nil {
					t.Fatal(err)
				}
				original, _ := plans.TaskPath(id)
				raw, e := os.ReadFile(filepath.Join(b, original))
				if e != nil {
					t.Fatal(e)
				}
				planWriteFile(t, filepath.Join(a, rel), string(raw))
			case "other":
				const other = "bbbbbbbb-1111-2222-3333-444444444444"
				t.Setenv("CODEX_THREAD_ID", other)
				p, _ := codexSessionPath(a, other)
				err = (codexSession{Turn: "other"}).save(p)
			case "copied":
				target := filepath.Join(t.TempDir(), "copy")
				if data, e := exec.Command("cp", "-R", b, target).CombinedOutput(); e != nil {
					t.Fatal(string(data), e)
				}
				b = target
			case "revision":
				rel, _ := plans.TaskPath(id)
				name := filepath.Join(b, rel)
				raw, e := os.ReadFile(name)
				if e != nil {
					t.Fatal(e)
				}
				planWriteFile(t, name, string(raw)+"\n")
			case "replaced":
				if err := os.Rename(b, b+".old"); err != nil {
					t.Fatal(err)
				}
				if data, e := exec.Command("cp", "-R", b+".old", b).CombinedOutput(); e != nil {
					t.Fatal(string(data), e)
				}
			case "occupied":
				p, _ := codexSessionPath(a, chatID)
				err = (codexSession{Turn: "original", Task: id, Binding: old.Binding}).save(p)
			case "unknown":
				common := filepath.Dir(filepath.Dir(path))
				file := filepath.Join(common, "continuation", id+".json")
				data, e := os.ReadFile(file)
				if e != nil {
					t.Fatal(e)
				}
				planWriteFile(t, file, `{"delivery":{"assignment_id":"lost","state":"unknown"},"dispatch":{"id":"lost"},`+string(data[1:]))
			}
			if err != nil {
				t.Fatal(err)
			}
			if msg, err := codexRecover(a, b, id, engine); err == nil {
				t.Fatal("присвоен запуск", msg)
			} else if kind == "broken_turn" && !strings.Contains(err.Error(), "не удалось прочитать запись хода") {
				t.Fatal(err)
			}
			for _, root := range []string{a, b} {
				if exists, err := tasklink.Exists(root, id); err != nil || exists {
					t.Fatal(root, err)
				}
			}
		})
	}
}

func TestCodexRecoveryStop(t *testing.T) {
	a, b, _, engine := oldCodexRun(t)
	const id = "XR-001"
	if err := taskstate.SetStopped(engine.Home, b, id, true); err != nil {
		t.Fatal(err)
	}
	if msg, err := codexRecover(a, b, id, engine); err != nil || !strings.Contains(msg, "останов") {
		t.Fatal(msg, err)
	}
	d, err := plannext.Decide(a, id)
	if err != nil || d.Reason.Code != "explicit_stop" {
		t.Fatal(d, err)
	}
	if _, err := codexAttach(a, "resume", id, false, engine); err != nil {
		t.Fatal(err)
	}
	state, err := taskstate.Read(engine.Home, a, id)
	if err != nil || state.Stopped {
		t.Fatal(state, err)
	}

}

func TestCodexRecoveryCommitRetry(t *testing.T) {
	a, b, _, engine := oldCodexRun(t)
	const id = "XR-001"
	// Save the original turn to reproduce an interrupted activation.
	p, _ := codexSessionPath(a, chatID)
	original, err := readCodexSession(p)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := tasklink.Canonical(a)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(engine.Home, ".devkit", "task-links", fmt.Sprintf("%x", sha256.Sum256([]byte(canonical))), id+".json")
	if err := os.MkdirAll(filepath.Dir(marker), 0755); err != nil {
		t.Fatal(err)
	}
	// The service lock and the index live together. A directory obstructs
	// activation and is rejected during preflight, before any authority changes.
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := codexRecover(a, b, id, engine); err == nil {
		t.Fatal("confirmed a failed write")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if _, err := codexRecover(a, b, id, engine); err != nil {
		t.Fatal(err)
	}
	// Model a lost chat index immediately after staging by removing only
	// the activation marker, then replay the original request.
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := original.save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := tasklink.Lookup(b, id); err == nil {
		t.Fatal("clone accepted a partial transfer")
	}
	if _, err := codexRecover(a, b, id, engine); err != nil {
		t.Fatal(err)
	}
}

func TestCodexRecoveryDuringBoardMove(t *testing.T) {
	a, b, _, engine := oldCodexRun(t)
	const id = "XR-001"
	unlock, err := tasklink.BoardFence(b)
	if err != nil {
		t.Fatal(err)
	}
	_, err = codexRecover(a, b, id, engine)
	unlock()
	if err == nil || !strings.Contains(err.Error(), "записи доски") {
		t.Fatal(err)
	}
	if _, err := codexRecover(a, b, id, engine); err != nil {
		t.Fatal(err)
	}
}

func TestCodexRecoveryDuringTaskStateWrite(t *testing.T) {
	a, b, _, engine := oldCodexRun(t)
	const id = "XR-001"
	guard, err := taskstate.Acquire(engine.Home, b, id)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	result := make(chan error, 1)
	go func() {
		_, err := codexRecover(a, b, id, engine)
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "записи запуска") {
			t.Fatalf("ожидался отказ при занятом состоянии задачи, получен %v", err)
		}
	case <-time.After(5 * time.Second):
		guard.Close()
		<-result
		t.Fatal("восстановление ждёт состояние задачи под замком связи")
	}
	if err := guard.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := codexRecover(a, b, id, engine); err != nil {
		t.Fatalf("повтор после записи состояния: %v", err)
	}
}

func TestCodexRecoveryDuringPlanRestore(t *testing.T) {
	a, b, _, engine := oldCodexRun(t)
	const id = "XR-001"
	// A plan restore uses the board transaction lock even without a BoardFence.
	board, err := drafttx.Acquire(a)
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	if _, err := codexRecover(a, b, id, engine); err == nil || !strings.Contains(err.Error(), "доска") {
		t.Fatalf("ожидался отказ при записи плана A, получен %v", err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := codexRecover(a, b, id, engine); err != nil {
		t.Fatalf("повтор после записи доски: %v", err)
	}
}
