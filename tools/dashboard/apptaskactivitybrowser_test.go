package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAppTaskActivityBrowser(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		t.Fatal("для проверки рабочего хода нужен Chromium")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		t.Fatal("для проверки рабочего хода нужен Playwright")
	}

	e, client := appTaskEnv(t, "mute")
	code, started := appTaskStart(t, e, client)
	if code != http.StatusOK {
		t.Fatalf("запуск задачи: %d %+v", code, started)
	}
	sid := started["session"]
	live := e.s.appLive(sid)
	if live == nil {
		t.Fatal("нет процесса конвейера")
	}
	live.mu.Lock()
	turn, task := live.turn, live.taskTurn
	live.mu.Unlock()
	if turn == "" || task == nil {
		t.Fatal("нет подтверждённого рабочего хода")
	}
	const action = "go test ./..."
	e.s.appNote(sid, "item/started", json.RawMessage(fmt.Sprintf(
		`{"threadId":%q,"turnId":%q,"item":{"type":"commandExecution","id":"task-action","command":%q}}`,
		live.thread, turn, action)))

	mux := http.NewServeMux()
	mux.HandleFunc("POST /__task_activity", func(w http.ResponseWriter, r *http.Request) {
		var notice json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e.s.appNote(sid, "thread/status/changed", notice)
		live.mu.Lock()
		ordinaryWaiting := live.waitingForUser
		owner := live.taskTurn
		live.mu.Unlock()
		if ordinaryWaiting || owner != task {
			http.Error(w, "ожидание затронуло обычный разговор или сменило рабочий ход", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", e.s.handler())
	stand := httptest.NewServer(mux)
	defer stand.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/apptask_activity_browser.mjs",
		stand.URL, chrome, sid, e.cfg.Token, live.thread, turn, action)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("рабочий ход в Chromium: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}
