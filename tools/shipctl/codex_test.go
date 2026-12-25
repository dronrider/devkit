package main

import (
	"encoding/json"
	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/stage"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodexStartRejectsFalseSuccess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DEVKIT_RUN_DEPTH", "")
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	t.Setenv("CODEX_THREAD_ID", "aaaaaaaa-1111-2222-3333-444444444444")
	for _, body := range []string{
		`echo '{"task":"XR-001","session_id":"aaaaaaaa-1111-2222-3333-444444444444","turn":"old","outcome":"bound","binding":{"project_id":"wrong","run_id":"stale"}}'`,
		"exit 1", "echo bound", "echo 'Запуск уже занят.'", "echo '{}'", `echo '{"outcome":"ignored","reason":"busy"}'`, `echo '{"outcome":"bound","binding":{"project_id":"wrong","run_id":"old"}}'`} {
		if err := os.WriteFile(filepath.Join(dir, "agentctl"), []byte("#!/bin/sh\n"+body+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := bindCodexStart(dir, "XR-001"); err == nil || !strings.Contains(err.Error(), "agentctl codex bind XR-001") || !strings.Contains(err.Error(), "сохранён") {
			t.Fatalf("%s: %s", body, err)
		}
	}
}

func TestCodexSkipsNestedStart(t *testing.T) {
	t.Setenv("DEVKIT_RUN_DEPTH", "")
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	t.Setenv("CODEX_THREAD_ID", "")
	for _, name := range []string{"", "DEVKIT_RUN_DEPTH", "DEVKIT_TASK_HEAD_SESSION"} {
		if name != "" {
			t.Setenv("CODEX_THREAD_ID", "aaaa")
			t.Setenv(name, "nested")
		}
		if got, err := bindCodexStart(t.TempDir(), "XR-001"); got != "" || err != nil {
			t.Fatalf("%s %q %v", name, got, err)
		}
		if name != "" {
			t.Setenv(name, "")
		}
	}
}

func TestCodexStartRejectsStaleRun(t *testing.T) {
	root, _ := setup(t, rowInProg, "")
	write(t, root, ".devkit/deploy.local", "deploy = echo катим\nautonomous = true\n")
	tpl, err := plans.Parse("bug.toml", "title = \"Проба\"\n[unusual]\ntitle = \"Сверка\"\nby = \"сам\"\ntrace = \"слово\"\nconfirm = \"manual\"\n")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(plans.NewSnapshot("XR-001", "bug", "agent", tpl, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	path, _ := plans.TaskPath("XR-001")
	write(t, root, path, string(data))

	const id = "aaaaaaaa-1111-2222-3333-444444444444"
	engine := continuation.Engine{Home: stage.Home()}
	res, err := engine.Handle(root, "XR-001", continuation.Request{Version: 1, Op: "bind", Source: continuation.Source{Adapter: "codex", Mode: "standalone", SessionID: id}})
	if err != nil || res.Binding == nil {
		t.Fatalf("%+v %v", res, err)
	}
	receipt := continuation.CodexReceipt{Task: "XR-001", Session: id, Turn: "turn", Outcome: res.Outcome, Binding: *res.Binding}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEX_THREAD_ID", id)
	t.Setenv("DEVKIT_RUN_DEPTH", "")
	t.Setenv("DEVKIT_TASK_HEAD_SESSION", "")
	for _, run := range []string{res.Binding.RunID, "old"} {
		receipt.Binding.RunID = run
		raw, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "agentctl"), []byte("#!/bin/sh\necho '"+string(raw)+"'\n"), 0755); err != nil {
			t.Fatal(err)
		}
		got, err := bindCodexStart(root, "XR-001")
		if (err == nil) != (run == res.Binding.RunID) {
			t.Fatalf("%s got %s err %v", run, got, err)
		}
	}
}
