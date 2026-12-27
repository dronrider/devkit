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
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "начало разговора")
			appWaitBusy(t, e, client, sid, true)
			plan := json.RawMessage(`{"threadId":"th-1","turnId":"turn-1","plan":[{"step":"Сверить показания","status":"inProgress"}]}`)
			if err := e.s.appPlanUpdate(sid, plan); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
			var history []reply
			for i := range 45 {
				history = append(history, reply{Role: "assistant", Text: fmt.Sprintf("Сообщение из истории №%d", i), Time: at})
			}
			if err := e.s.appFeedAppend(sid, history); err != nil {
				t.Fatal(err)
			}
			c := e.s.appLive(sid)
			long := "go test " + strings.Repeat("package", 35)
			action := func(id, command string) {
				e.s.appNote(sid, "item/started", json.RawMessage(fmt.Sprintf(
					`{"threadId":"th-1","turnId":"turn-1","item":{"type":"commandExecution","id":%q,"command":%q}}`,
					id, command)))
			}
			action("first", "git status --short")
			advance := func(stage string) error {
				switch stage {
				case "action":
					action("second", long)
					return nil
				case "waiting", "resumed":
					flags := map[string]string{"waiting": `["waitingOnUserInput"]`, "resumed": "[]"}
					e.s.appNote(sid, "thread/status/changed", json.RawMessage(
						`{"threadId":"th-1","status":{"type":"active","activeFlags":`+flags[stage]+`}}`))
					return nil
				case "finished":
					_, err := c.proc.call("test/finish", map[string]any{"keepOpen": true})
					return err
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
