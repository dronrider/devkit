package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
)

func TestAppTaskHandoffRestartsBeforeFirstPass(t *testing.T) {
	e, _ := appTaskEnv(t, "mute")
	appTaskRecoveryFixture(t, e)
	id := "XR-002"
	h := taskstate.Handoff{Work: "returned-job", Kind: stage.Dev, Round: 1,
		Harness: "codextest", App: true}
	root := stage.MainRoot(e.proj)
	now := e.s.now()
	if err := stage.Put(e.home, root, id, stage.Stage{Kind: stage.Dev, Work: h.Work, Start: now, End: now}); err != nil {
		t.Fatal(err)
	}
	if err := taskstate.RegisterHandoff(e.home, root, id, h); err != nil {
		t.Fatal(err)
	}
	if err := taskstate.ReturnHandoff(e.home, root, id, h.Work, taskstate.HandoffReturn{}); err != nil {
		t.Fatal(err)
	}
	state, err := taskstate.Acquire(e.home, root, id)
	if err != nil {
		t.Fatal(err)
	}
	sid := appTaskHandoffChatID(state.State)
	const runID = "before-first-pass"
	state.State.Handoff.Run = runID
	err = state.StartRun(taskstate.Run{ID: runID, Harness: "codextest", Model: "codex-model",
		Handoff: h.Work, AppChat: sid, AppRecovery: true})
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.appTaskHandoffTick(nil); err != nil {
		t.Fatal(err)
	}
	chat := e.s.chatStoreRead(sid)
	if chat.Thread == "" || chat.TaskRunID != runID || chat.TaskRunPID <= 0 {
		t.Fatalf("квитанция или рабочий чат потерялись: %+v", chat)
	}
	if err := e.s.appTaskHandoffTick(nil); err != nil {
		t.Fatal(err)
	}
	log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
	if strings.Count(log, "start ") != 1 {
		t.Fatalf("ожидался один первый проход: %s", log)
	}
}
