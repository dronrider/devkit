package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plans"
)

const chatID = "aaaaaaaa-1111-2222-3333-444444444444"

func codexBoard(t *testing.T) (string, string, continuation.Engine) {
	t.Helper()
	root, _ := planKit(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_THREAD_ID", chatID)
	t.Setenv("DEVKIT_RUN_DEPTH", "")
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	planBoard(t, root, "XR-001 | Проба | task | P2 | 39 (25+8+1+0+4) | M | -",
		"XR-002 | Сосед | task | P2 | 39 (25+8+1+0+4) | M | -")
	tpl, err := plans.Parse("task.toml", `title = "План"
[custom]
title = "Проверка"
by = "сам"
trace = "слово"
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"XR-001", "XR-002"} {
		raw, err := json.Marshal(plans.NewSnapshot(id, "task", "agent", tpl, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		rel, err := plans.TaskPath(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0755); err != nil {
			t.Fatal(err)
		}
		planWriteFile(t, filepath.Join(root, rel), string(raw))
	}
	planGitRepo(t, root)
	path, err := codexSessionPath(root, chatID)
	if err != nil {
		t.Fatal(err)
	}
	if err := (codexSession{Turn: "first"}).save(path); err != nil {
		t.Fatal(err)
	}
	return root, path, continuation.Engine{Home: home}
}

func TestCodexBindRestoresAfterLostWrite(t *testing.T) {
	root, path, engine := codexBoard(t)
	const task = "XR-001"
	// Deny the second write after reading the turn but before committing the owner.
	engine.Supported = func(string, continuation.Source) (bool, error) {
		if err := os.Rename(path, path+".before"); err != nil {
			return false, err
		}
		return true, os.Mkdir(path, 0700)
	}
	if text, err := codexAttach(root, "bind", task, true, engine); err == nil || text != "" {
		t.Fatalf("write failure confirmed: %s %v", text, err)
	}
	engine.Supported = nil
	owner, err := engine.Handle(root, task, codexRequest(chatID, "status", nil))
	if err != nil || owner.Binding == nil {
		t.Fatalf("owner %+v: %v", owner, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".before", path); err != nil {
		t.Fatal(err)
	}
	if _, err := codexAttach(root, "bind", "XR-002", true, engine); err == nil || !strings.Contains(err.Error(), task) {
		t.Fatalf("second task stole pending bind %v", err)
	}
	if got, err := engine.Handle(root, "XR-002", codexRequest(chatID, "status", nil)); err != nil || got.Binding != nil {
		t.Fatalf("second owner %+v %v", got, err)
	}
	if _, err := codexAttach(root, "bind", task, true, engine); err != nil {
		t.Fatal(err)
	}
	session, err := readCodexSession(path)
	if err != nil || session.Binding == nil || *session.Binding != *owner.Binding {
		t.Fatalf("restored %+v: %v", session, err)
	}
	session.Question, session.Shown, session.PublicationCode = "open", "open", "code"
	if err := session.save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := codexAttach(root, "bind", task, false, engine); err != nil {
		t.Fatal(err)
	}
	saved, err := readCodexSession(path)
	if err != nil || saved.Binding == nil || *saved.Binding != *owner.Binding || saved.Question != "open" || saved.Shown != "open" || saved.PublicationCode != "code" {
		t.Fatalf("duplicate %+v: %v", saved, err)
	}
	session.Client = os.Getpid()
	if err := session.save(path); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := codexAttach(root, "bind", task, false, engine); err == nil || !strings.Contains(err.Error(), "ps") {
		t.Fatalf("unknown client: %v", err)
	}
}

func TestCodexOneChatBindsOnlyOneTask(t *testing.T) {
	root, path, engine := codexBoard(t)
	start := make(chan struct{})
	winners := make(chan string, 2)
	var group sync.WaitGroup
	for _, task := range []string{"XR-001", "XR-002"} {
		group.Go(func() {
			<-start
			if _, err := codexAttach(root, "bind", task, true, engine); err == nil {
				winners <- task
			}
		})
	}
	close(start)
	group.Wait()
	close(winners)
	winner := <-winners
	if winner == "" || len(winners) != 0 {
		t.Fatalf("winner %s, more %d", winner, len(winners))
	}
	session, err := readCodexSession(path)
	if err != nil || session.Task != winner || session.Binding == nil {
		t.Fatalf("%+v %v", session, err)
	}
	for _, id := range []string{"XR-001", "XR-002"} {
		res, err := engine.Handle(root, id, codexRequest(chatID, "status", nil))
		if err != nil || (res.Binding != nil) != (id == winner) {
			t.Fatalf("%s %+v %v", id, res, err)
		}
	}
}

func TestCodexReplayedStartAndPromptSerialize(t *testing.T) {
	home := fakeKit(t)
	writeProfile(t, home, "codex", echoProfile+`
[continuation]
adapter = "codex"
modes = ["standalone"]
`)
	writeMachine(t, home, `enabled = ["codex"]`)
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	planBoard(t, root)
	planGitRepo(t, root)
	path, err := codexSessionPath(root, chatID)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			<-start
			input := codexInput{Cwd: root, Session: chatID, Event: "SessionStart"}
			if i%2 == 1 {
				input.Event, input.Turn = "UserPromptSubmit", "first"
			}
			if out, err := codexHook(input); err != nil || out != (codexOutput{}) {
				t.Errorf("%+v %v", out, err)
			}
		})
	}
	close(start)
	group.Wait()
	session, err := readCodexSession(path)
	if err != nil || session.Turn != "first" || session.Binding != nil || session.Task != "" {
		t.Fatalf("concurrent start %+v %v", session, err)
	}
}

func TestCodexDelayedStopKeepsCurrentBinding(t *testing.T) {
	_, path, _ := codexBoard(t)
	original := codexSession{Task: "XR-001", Turn: "prompt", Binding: &continuation.Binding{ProjectID: "project", RunID: "first"}}
	for _, update := range []func(*codexSession){
		func(s *codexSession) { s.Turn = "next" },
		func(s *codexSession) { s.Binding = &continuation.Binding{ProjectID: "project", RunID: "next"} },
		func(s *codexSession) { s.Client = 323 },
	} {
		current := original
		update(&current)
		current.Question = "new"
		if err := current.save(path); err != nil {
			t.Fatal(err)
		}
		if out, err := showCodexQuestion(path, original, continuation.Response{Question: &continuation.Question{ID: "old", Text: "late"}}, ""); err != nil || out != (codexOutput{}) {
			t.Fatalf("stale Stop: %+v %v", out, err)
		}
		saved, err := readCodexSession(path)
		if err != nil || !current.matches(saved) || saved.Question != "new" {
			t.Fatalf("stale Stop wrote %+v %v", saved, err)
		}
	}
}

func TestCodexBindRejectsReplacedGeneration(t *testing.T) {
	root, path, engine := codexBoard(t)
	const task = "XR-001"
	if _, err := codexAttach(root, "bind", task, false, engine); err != nil {
		t.Fatal(err)
	}
	old, err := readCodexSession(path)
	if err != nil || old.Binding == nil {
		t.Fatalf("%+v %v", old, err)
	}
	if _, err := engine.Handle(root, task, codexRequest(chatID, "stop", old.Binding)); err != nil {
		t.Fatal(err)
	}
	newer, err := engine.Handle(root, task, codexRequest(chatID, "resume", nil))
	if err != nil || newer.Binding == nil || *newer.Binding == *old.Binding {
		t.Fatalf("new generation: %+v %v", newer, err)
	}
	if _, err := codexAttach(root, "bind", task, true, engine); err == nil {
		t.Fatal("old client rebound updated run")
	}
	if got, err := readCodexSession(path); err != nil || !old.matches(got) {
		t.Fatalf("stale claim changed session: %+v %v", got, err)
	}
	if got, err := engine.Handle(root, task, codexRequest(chatID, "status", nil)); err != nil || got.Binding == nil || *got.Binding != *newer.Binding {
		t.Fatalf("stale bind displaced current owner: %+v %v", got, err)
	}
}
