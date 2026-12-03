package main

import (
	"encoding/json"
	"errors"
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
