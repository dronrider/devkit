package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppChatActivityBrowser(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		t.Fatal("для проверки активности нужен Chromium")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		t.Fatal("для проверки активности нужен Playwright")
	}
	for _, width := range []int{390, 1280} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "activity")
			at := time.Now().Truncate(time.Second)
			var advanceClock atomic.Int64
			e.s.now = func() time.Time { return at.Add(time.Duration(advanceClock.Load())) }
			sid := appStartChat(t, e, client, "начало разговора")
			appWaitBusy(t, e, client, sid, true)
			c := e.s.appLive(sid)
			currentTurn := func() string {
				c.mu.Lock()
				defer c.mu.Unlock()
				return c.turn
			}
			firstTurn := currentTurn()
			plan := json.RawMessage(fmt.Sprintf(
				`{"threadId":"th-1","turnId":%q,"plan":[{"step":"Сверить показания","status":"inProgress"}]}`, firstTurn))
			if err := e.s.appPlanUpdate(sid, plan); err != nil {
				t.Fatal(err)
			}
			historyAt := at.Add(-time.Hour).UTC().Format(time.RFC3339)
			var history []reply
			for i := range 45 {
				history = append(history, reply{Role: "assistant", Text: fmt.Sprintf("Сообщение из истории №%d", i), Time: historyAt})
			}
			if err := e.s.appFeedAppend(sid, history); err != nil {
				t.Fatal(err)
			}
			long := "go test " + strings.Repeat("package", 35)
			action := func(turn, id, command string) {
				e.s.appNote(sid, "item/started", json.RawMessage(fmt.Sprintf(
					`{"threadId":"th-1","turnId":%q,"item":{"type":"commandExecution","id":%q,"command":%q}}`,
					turn, id, command)))
			}
			action(firstTurn, "first", "git status --short")
			advance := func(stage string) error {
				switch stage {
				case "action":
					action(currentTurn(), "second", long)
					return nil
				case "waiting", "resumed":
					flags := map[string]string{"waiting": `["waitingOnUserInput"]`, "resumed": "[]"}
					e.s.appNote(sid, "thread/status/changed", json.RawMessage(
						`{"threadId":"th-1","status":{"type":"active","activeFlags":`+flags[stage]+`}}`))
					return nil
				case "late":
					action(firstTurn, "late", "echo старая команда")
					return nil
				case "next-action":
					action(currentTurn(), "next", "echo новая команда")
					return nil
				case "finished":
					e.s.appNote(sid, "turn/completed", json.RawMessage(fmt.Sprintf(
						`{"threadId":"th-1","turn":{"id":%q,"status":"completed"}}`, currentTurn())))
					advanceClock.Add(int64(100 * time.Millisecond))
					return nil
				default:
					return fmt.Errorf("неизвестное состояние %s", stage)
				}
			}
			mux := http.NewServeMux()
			mux.HandleFunc("POST /__activity/{stage}", func(w http.ResponseWriter, r *http.Request) {
				if err := advance(r.PathValue("stage")); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			})
			mux.Handle("/", e.s.handler())
			stand := httptest.NewServer(mux)
			defer stand.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, node, "testdata/appchat_activity_browser.mjs",
				stand.URL, chrome, sid, e.cfg.Token, strconv.Itoa(width), long)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("текущее действие в Chromium: %v\n%s", err, out)
			}
			t.Log(strings.TrimSpace(string(out)))
		})
	}
}
