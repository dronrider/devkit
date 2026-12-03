package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

func TestAppChatWaitPlainQuestionWithoutClear(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "дождись проверки и спроси меня при блокере")
	c := e.s.appLive(sid)
	ticket, err := c.wait.Arm(c.thread, "", "", e.s.now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	const question = "Для продолжения нужен ваш выбор сборки"
	payload, err := json.Marshal(map[string]any{"threadId": c.thread, "turnId": c.turn,
		"item": map[string]string{"type": "agentMessage", "phase": "final_answer", "id": "question", "text": question}})
	if err != nil {
		t.Fatal(err)
	}
	e.s.appNote(sid, "item/completed", payload)
	if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
		t.Fatal(err)
	}
	appWaitFeed(t, e, sid, question)
	appWaitBusy(t, e, client, sid, false)
	if err := chatwait.Signal(c.wait.Root, ticket); err != nil && !errors.Is(err, chatwait.ErrNoWait) {
		t.Fatal(err)
	}
	appMode(t, e, "")
	e.s.appChatWaitTick(nil)
	if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) {
		t.Fatalf("старый билет продолжил разговор до ответа человека: %s", log)
	}
}

func TestAppChatWaitManualReplyWhenTimersUnavailable(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "дождись соседа")
	c := e.s.appLive(sid)
	ticket, err := c.wait.Arm(c.thread, "", "", e.s.now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	appFinishWithWait(t, c)
	appWaitBusy(t, e, client, sid, false)

	// Keep the old ticket, as on a temporary outage of the timer store.
	pending := filepath.Join(c.wait.Root, "pending")
	saved := pending + ".unavailable"
	if err := os.Rename(pending, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pending, nil, 0600); err != nil {
		t.Fatal(err)
	}
	appMode(t, e, "")
	response := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"операция больше не нужна","msg_id":"manual"}`)
	if raw := body(t, response); response.StatusCode != http.StatusOK {
		t.Fatalf("ручная реплика при отказе таймера: HTTP %d, %s", response.StatusCode, raw)
	}
	appWaitFeed(t, e, sid, "операция больше не нужна")
	appWaitBusy(t, e, client, sid, false)
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, pending); err != nil {
		t.Fatal(err)
	}
	if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
		t.Fatal(err)
	}
	if err := e.s.appConversationRecoveryTick(nil); err != nil {
		t.Fatal(err)
	}
	e.s.appChatWaitTick(nil)
	if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "turn ") != 2 || strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) {
		t.Fatalf("просроченный билет вызвал лишний ход: %s", log)
	}
}
