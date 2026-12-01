package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
)

func seedAppHandoff(t *testing.T, e *testEnv) (*taskstate.Guard, string) {
	t.Helper()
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
	return state, sid
}

func TestAppTaskHandoffRestartsBeforeFirstPass(t *testing.T) {
	e, _ := appTaskEnv(t, "mute")
	appTaskRecoveryFixture(t, e)
	state, sid := seedAppHandoff(t, e)
	h := state.State.Handoff
	const runID = "before-first-pass"
	state.State.Handoff.Run = runID
	err := state.StartRun(taskstate.Run{ID: runID, Harness: "codextest", Model: "codex-model",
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

func TestAppTaskHandoffRaisesOnFreshDashboardHome(t *testing.T) {
	e, _ := appTaskEnv(t, "mute")
	appTaskRecoveryFixture(t, e)
	state, sid := seedAppHandoff(t, e)
	state.Close()
	if err := os.Remove(chatStoreDir(e.s.cfg.Home)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := e.s.appTaskRecoveryTick(nil); err != nil {
		t.Fatal(err)
	}
	if st := e.s.chatStoreRead(sid); st.Thread != "th-1" || st.TaskRunID == "" {
		t.Fatalf("первый тик не поднял конвейер: %+v", st)
	}
}

func TestAppTaskHandoffRestoresOwnerOfExistingThread(t *testing.T) {
	for _, moved := range []bool{false, true} {
		name := "missing"
		if moved {
			name = "changed"
		}
		t.Run(name, func(t *testing.T) {
			e, _ := appTaskEnv(t, "mute")
			appTaskRecoveryFixture(t, e)
			state, sid := seedAppHandoff(t, e)
			const runID = "first-thread"
			pid := 999999
			if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
				t.Fatalf("pid для старого владельца должен отсутствовать: %v", err)
			}
			state.State.Handoff.Run = runID
			st := chatStore{Task: state.State.Task, Project: "demo", Harness: "codextest",
				Protocol: "codex", Thread: "th-1", Model: "модель-codex",
				TaskRun: true, TaskRunRoot: state.State.Root, TaskRunID: runID, TaskRunPID: pid, TaskRunSession: sid}
			err := state.StartRun(taskstate.Run{ID: runID, Harness: st.Harness, Model: st.Model,
				PID: pid, Handoff: state.State.Handoff.Work, AppChat: sid, AppRecovery: true})
			state.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err := e.s.chatStoreWrite(sid, st); err != nil {
				t.Fatal(err)
			}
			if moved {
				e.s.mainChatMove(st.Task, "as-new-owner", sid, "demo")
			}
			if err := e.s.appTaskRecoveryTick(nil); err != nil {
				t.Fatal(err)
			}
			bind := e.s.mainChatBind(st.Task)
			if moved {
				if bind.Chat != "as-new-owner" || e.s.appTaskFind(sid, e.proj, st.Task) != nil {
					t.Fatalf("восстановление обошло новый адрес: %+v", bind)
				}
				return
			}
			after := e.s.chatStoreRead(sid)
			if bind.Chat != sid || after.Thread != st.Thread || after.TaskRunID == runID {
				t.Fatalf("владелец нити или продолжение потерялись: %+v, %+v", bind, after)
			}
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			if strings.Contains(log, "start ") || strings.Count(log, "resume th-1") != 1 {
				t.Fatalf("восстановление должно подавать проход в существующую нить: %s", log)
			}
		})
	}
}
