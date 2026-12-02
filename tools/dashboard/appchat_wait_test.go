package main

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

func TestAppChatWaitAfterFinal(t *testing.T) {
	for _, trigger := range []string{"signal", "timer", "process"} {
		t.Run(trigger, func(t *testing.T) {
			e, client := appEnv(t)
			now := time.Unix(1000, 0)
			e.s.now = func() time.Time { return now }
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "дождись результата")
			c := e.s.appLive(sid)
			if c == nil || c.wait.Root == "" {
				t.Fatal("обычный чат не получил таймер")
			}
			ticket, err := c.wait.Arm(c.thread, "501", "", now, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
				t.Fatal(err)
			}
			appWaitBusy(t, e, client, sid, false)
			var want string
			switch trigger {
			case "signal":
				if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
					t.Fatal(err)
				}
				want = "Сосед прислал сигнал."
			case "timer":
				e.s.appChatWaitTick(nil)
				log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
				if strings.Count(log, "turn ") != 1 {
					t.Fatalf("разбудил до срока: %s", log)
				}
				// Следующая проверка поднимает исходную нить без старого процесса.
				e.s.appDrop(sid, "упал процесс")
				e.s.now = func() time.Time { return now.Add(time.Minute) }
				want = "Наступил срок проверки."
			case "process":
				// Результат команды приходит после финального ответа. Чужая
				// нить и соседний процесс не занимают её место.
				for _, wrong := range [][2]string{{"child-thread", "501"}, {c.thread, "502"}} {
					e.s.appNote(sid, "item/completed", []byte(fmt.Sprintf(
						`{"threadId":%q,"turnId":"turn-1","item":{"type":"commandExecution","id":"unrelated","processId":%q,"status":"failed","exitCode":1}}`, wrong[0], wrong[1])))
				}
				e.s.appChatWaitTick(nil)
				log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
				if strings.Count(log, "turn ") != 1 {
					t.Fatalf("разбудил на чужом завершении: %s", log)
				}
				e.s.appNote(sid, "item/completed", []byte(fmt.Sprintf(
					`{"threadId":%q,"turnId":"turn-1","item":{"type":"commandExecution","id":"test-job","processId":"501","status":"failed","exitCode":1,"aggregatedOutput":"упавшая проверка"}}`, c.thread)))
				want = "Ожидаемая команда закончилась с кодом 1."
			}
			appMode(t, e, "")
			var ticks sync.WaitGroup
			for range 2 {
				ticks.Go(func() { e.s.appChatWaitTick(nil) })
			}
			ticks.Wait()
			appWaitBusy(t, e, client, sid, false)
			e.s.appChatWaitTick(nil)
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			if strings.Count(log, "turn ") != 2 || strings.Count(log, "start ") != 1 ||
				!strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) {
				t.Fatalf("не ровно одна проверка исходного чата: %s", log)
			}
			var note bool
			for _, item := range e.s.appFeedRead(sid) {
				if item.Note == "Проверка ожидания" && item.Text == want {
					note = true
				}
				if item.Role == "user" && strings.Contains(item.Text, "Служебная проверка") {
					t.Fatal("проверка записалась от имени человека")
				}
			}
			if !note {
				t.Fatalf("в ленте нет исхода %q", want)
			}
		})
	}
}

func TestAppChatWaitRespectsStopHumanAndNewMessage(t *testing.T) {
	for _, action := range []string{"stop", "question", "new message"} {
		t.Run(action, func(t *testing.T) {
			e, client := appEnv(t)
			now := e.s.now()
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "дождись результата")
			c := e.s.appLive(sid)
			ticket, err := c.wait.Arm(c.thread, "", "", now, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "stop":
				r := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/stop", "{}")
				if raw := body(t, r); r.StatusCode != http.StatusOK {
					t.Fatalf("стоп: %d %s", r.StatusCode, raw)
				}
			case "question":
				e.s.appNote(sid, "thread/status/changed", []byte(fmt.Sprintf(
					`{"threadId":%q,"status":{"type":"active","activeFlags":["waitingOnUserInput"]}}`, c.thread)))
				if !e.s.appChatNeedsUser(sid) {
					t.Fatal("не виден блокер человека")
				}
			case "new message":
				if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
					t.Fatal(err)
				}
				r := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"новое поручение","msg_id":"next"}`)
				if raw := body(t, r); r.StatusCode != http.StatusOK {
					t.Fatalf("новая реплика: %d %s", r.StatusCode, raw)
				}
			}
			if err := chatwait.Signal(c.wait.Root, ticket); err != chatwait.ErrNoWait {
				t.Fatalf("прежнее ожидание ещё доступно соседу: %v", err)
			}
			e.s.appChatWaitTick(nil)
			if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) {
				t.Fatalf("разбудил отменённое ожидание: %s", log)
			}
		})
	}
}

func TestAppChatWaitOnClosedTask(t *testing.T) {
	e, client := appTaskEnv(t, "mute")
	appTaskBoard(t, e, "done")
	sid := "asclosed-task"
	st := chatStore{Project: "demo", Task: "XR-002", Model: "модель-codex", Harness: "codextest",
		Protocol: "codex", Thread: "th-1", TaskRunID: "past-run", TaskRunPID: 2999}
	if err := e.s.chatStoreWrite(sid, st); err != nil {
		t.Fatal(err)
	}
	if code, raw := appTaskSay(t, e, client, sid, "дождись проверки завершённой задачи", "closed-wait"); code != http.StatusOK {
		t.Fatalf("обычный разговор закрытой задачи: %d %s", code, raw)
	}
	c := e.s.appLive(sid)
	if c == nil || c.wait.Root == "" {
		t.Fatal("у обычного разговора закрытой задачи нет таймера")
	}
	ticket, err := c.wait.Arm(c.thread, "", "", e.s.now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
		t.Fatal(err)
	}
	e.s.appDrop(sid, "проверка возобновления")
	if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
		t.Fatal(err)
	}
	appMode(t, e, "")
	e.s.appChatWaitTick(nil)
	appWaitBusy(t, e, client, sid, false)
	log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
	if strings.Count(log, "turn ") != 2 || strings.Count(log, "resume th-1") != 2 ||
		!strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) || e.s.appTaskFind(sid, "", "") != nil {
		t.Fatalf("ожидание открыто мимо обычного чата закрытой задачи: %s", log)
	}
}

func TestAppChatWaitChecksLastAttempt(t *testing.T) {
	for _, outcome := range []struct {
		name   string
		note   string
		failed bool
	}{
		{name: "accepted", note: "Codex подтвердил доставку проверки по истории нити."},
		{name: "absent", note: "В истории нити нет подтверждения доставки", failed: true},
		{name: "read declined", note: "history temporarily unreadable", failed: true},
	} {
		t.Run(outcome.name, func(t *testing.T) {
			e, client := appEnv(t)
			now := time.Unix(1000, 0)
			e.s.now = func() time.Time { return now }
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "дождись результата")
			c := e.s.appLive(sid)
			ticket, err := c.wait.Arm(c.thread, "", "", now, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
				t.Fatal(err)
			}
			if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
				t.Fatal(err)
			}
			mark, err := chatwait.Read(c.wait.Root, sid)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				ok, err := chatwait.Attempt(c.wait.Root, sid, mark, now)
				if err != nil || !ok {
					t.Fatalf("не записана предыдущая попытка: %v", err)
				}
			}

			appMode(t, e, "wait-missing-ack")
			e.s.appChatWaitTick(nil)
			mark, err = chatwait.Read(c.wait.Root, sid)
			if err != nil || mark.Attempts != 3 {
				t.Fatalf("отметка после третьей попытки: %+v %v", mark, err)
			}
			switch outcome.name {
			case "absent":
				putDoc(t, e.proj, "fake-app-history", "[]")
			case "read declined":
				appMode(t, e, "wait-history-refused")
			}
			e.s.now = func() time.Time { return now.Add(time.Minute) }
			e.s.appChatWaitTick(nil)
			e.s.appChatWaitTick(nil)

			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			reads := strings.Count(log, "read "+c.thread)
			wakes := strings.Count(log, `"turnTrigger": "devkit-chat-wait"`)
			if reads != 2 || wakes != 1 {
				t.Fatalf("после третьей попытки нужна сверка истории без повторной отправки, получено %d чтений и %d проверочных ходов", reads, wakes)
			}
			mark, err = chatwait.Read(c.wait.Root, sid)
			if err != nil || mark.Generation != "" {
				t.Fatalf("сверка оставила ожидание: %+v %v", mark, err)
			}
			var notes []reply
			for _, item := range e.s.appFeedRead(sid) {
				if item.Note == "Проверка ожидания" {
					notes = append(notes, item)
				}
			}
			if len(notes) != 2 || !notes[0].Fail ||
				!strings.Contains(notes[0].Text, "Доставка проверки ожидания не подтверждена: Codex не подтвердил ID") {
				t.Fatalf("потерянное подтверждение третьей попытки не записано в ленте: %+v", notes)
			}
			if notes[1].Fail != outcome.failed || !strings.Contains(notes[1].Text, outcome.note) {
				t.Fatalf("исход сверки %q не записан в ленте: %+v", outcome.note, notes[1])
			}
		})
	}
}
