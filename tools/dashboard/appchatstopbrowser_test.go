package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"testing"
	"time"
)

func TestAppChatStopBrowser(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		t.Fatal("для проверки кнопки «Стоп» нужен браузер стенда")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		t.Fatal("для проверки кнопки «Стоп» нужен Playwright")
	}
	check := func(t *testing.T, e *testEnv, client *http.Client, sid string) {
		t.Helper()
		appWaitBusy(t, e, client, sid, false)
		appMode(t, e, "mute")
		ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		out, err := exec.CommandContext(ctx, node, "testdata/appchat_stop_browser.mjs",
			e.srv.URL, chrome, sid, e.cfg.Token).CombinedOutput()
		if err != nil {
			t.Fatalf("остановка хода из панели: %v\n%s", err, out)
		}
		appWaitBusy(t, e, client, sid, false)
	}
	t.Run("ordinary", func(t *testing.T) {
		e, client := appEnv(t)
		sid := appStartChat(t, e, client, "начало разговора")
		check(t, e, client, sid)
	})
	t.Run("closed-task", func(t *testing.T) {
		e, client := appTaskEnv(t, "task-done")
		code, got := appTaskStart(t, e, client)
		if code != http.StatusOK {
			t.Fatalf("запуск задачи: %d %+v", code, got)
		}
		sid := got["session"]
		waitTaskStopped(t, e, sid)
		appTaskBoard(t, e, "done")
		appMode(t, e, "")
		if code, raw := appTaskSay(t, e, client, sid, "начало разговора", "closed-task"); code != http.StatusOK {
			t.Fatalf("разговор закрытой задачи: %d %s", code, raw)
		}
		st := e.s.chatStoreRead(sid)
		if st.TaskRun || !st.appTaskRecorded() {
			t.Fatalf("в фикстуре потеряна история рабочего запуска: %+v", st)
		}
		check(t, e, client, sid)
	})
}

func TestAppChatStatusDisallowsTurnInterruptDuringTaskRun(t *testing.T) {
	e, client := appTaskEnv(t, "mute")
	code, got := appTaskStart(t, e, client)
	if code != http.StatusOK {
		t.Fatalf("запуск задачи: %d %+v", code, got)
	}
	sid := got["session"]
	appWaitBusy(t, e, client, sid, true)
	resp := doReq(t, client, "GET", e.srv.URL+"/api/projects/demo/chats/"+sid+"/status", "")
	var status struct {
		Busy         bool `json:"busy"`
		CanInterrupt bool `json:"canInterrupt"`
	}
	raw := body(t, resp)
	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Busy || status.CanInterrupt {
		t.Fatalf("состояние действующего конвейера: %s", raw)
	}
}
