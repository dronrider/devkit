package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

type appFinishReceiptMismatch struct {
	keepOpen bool
	final    *appChatFinal
}

func (e *appFinishReceiptMismatch) Error() string {
	return fmt.Sprintf("квитанция test/finish расходится с запросом: keepOpen=%t, финал %+v", e.keepOpen, e.final)
}

func appFinishWithWait(t *testing.T, c *appChat) {
	t.Helper()
	final := appChatFinal{Status: appChatWaitStatus, Text: "Проверка ещё идёт."}
	if err := appFinishWithReceipt(c, final); err != nil {
		t.Fatal(err)
	}
}

func appFinishWithReceipt(c *appChat, final appChatFinal) error {
	data, err := c.proc.call("test/finish", map[string]any{"keepOpen": true, "final": final})
	if err != nil {
		return err
	}
	var receipt struct {
		KeepOpen bool          `json:"keepOpen"`
		Final    *appChatFinal `json:"final"`
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return fmt.Errorf("прочитать квитанцию test/finish: %w", err)
	}
	if !receipt.KeepOpen || receipt.Final == nil || *receipt.Final != final {
		return &appFinishReceiptMismatch{keepOpen: receipt.KeepOpen, final: receipt.Final}
	}
	return nil
}

func TestAppFinishReceipt(t *testing.T) {
	for _, test := range []struct {
		name      string
		mode      string
		replyText string
	}{
		{name: "processed final"},
		{name: "different final in reply", mode: "wrong-finish-receipt", replyText: "Чужой ответ."},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Обработай финальный ответ")
			chat := e.s.appLive(sid)
			if chat == nil {
				t.Fatal("тестовый дочерний процесс не зарегистрирован")
			}
			appMode(t, e, test.mode)
			final := appChatFinal{Status: "done", Text: "Результат дочернего процесса."}
			err := appFinishWithReceipt(chat, final)
			if test.replyText == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var mismatch *appFinishReceiptMismatch
				reply := appChatFinal{Status: final.Status, Text: test.replyText}
				if !errors.As(err, &mismatch) || !mismatch.keepOpen || mismatch.final == nil || *mismatch.final != reply {
					t.Fatalf("квитанция дочернего процесса: получено %v, ожидался финал %+v", err, reply)
				}
			}
			appWaitFeed(t, e, sid, final.Text)
		})
	}
}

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
			appFinishWithWait(t, c)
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
				resumed, err := e.s.appChatWaitClient(nil, sid, e.s.chatStoreRead(sid), nil)
				if resumed != nil {
					t.Cleanup(resumed.proc.kill)
				}
				if err != nil || resumed == nil || resumed == c || e.s.appLive(sid) != resumed || resumed.thread != c.thread {
					t.Fatalf("возобновлённый клиент исходной нити не зарегистрирован: %p, %v", resumed, err)
				}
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

func TestAppChatWaitDoesNotResumeAfterFinalAnswer(t *testing.T) {
	const reply = "Для продолжения нужен ваш выбор сборки"
	for _, test := range []struct {
		name    string
		final   any
		restart bool
		signal  bool
	}{
		{name: "structured question", final: appChatFinal{Status: "needs_user", Text: reply}, signal: true, restart: true},
		{name: "done", final: appChatFinal{Status: "done", Text: reply}, restart: true},
	} {
		t.Run(test.name, func(t *testing.T) {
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
			if test.signal {
				if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
					t.Fatal(err)
				}
			}
			// Чужой итог в той же нити не может подтвердить билет нашего хода.
			e.s.appNote(sid, "item/completed", []byte(fmt.Sprintf(
				`{"threadId":%q,"turnId":"other-turn","item":{"type":"agentMessage","id":"foreign-final","phase":"final_answer","text":"{\"status\":\"waiting_for_operation\",\"text\":\"Чужая проверка\"}"}}`, c.thread)))
			e.s.appNote(sid, "turn/completed", []byte(fmt.Sprintf(
				`{"threadId":%q,"turn":{"id":"other-turn","status":"completed"}}`, c.thread)))
			if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true, "final": test.final}); err != nil {
				t.Fatal(err)
			}
			appWaitBusy(t, e, client, sid, false)
			appWaitFeed(t, e, sid, reply)
			if raw := readFile(t, e.s.appFeedFile(sid)); strings.Contains(raw, "needs_user") || strings.Contains(raw, "waiting_for_operation") {
				t.Fatalf("машинный итог попал в ленту: %s", raw)
			}
			if test.restart {
				e.s.appDrop(sid, "перезапуск после ответа")
				if err := e.s.appConversationRecoveryTick(nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := chatwait.Signal(c.wait.Root, ticket); !errors.Is(err, chatwait.ErrNoWait) {
				t.Fatalf("прежний билет всё ещё принимает сигнал: %v", err)
			}
			e.s.now = func() time.Time { return now.Add(time.Minute) }
			e.s.appChatWaitTick(nil)
			appMode(t, e, "")
			r := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"выбираю сборку","msg_id":"user-choice"}`)
			if raw := body(t, r); r.StatusCode != http.StatusOK {
				t.Fatalf("ответ человека: %d %s", r.StatusCode, raw)
			}
			appWaitBusy(t, e, client, sid, false)
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			if strings.Count(log, "\nturn ") != 2 || strings.Count(log, "start модель-codex") != 1 ||
				strings.Contains(log, `"turnTrigger": "devkit-chat-`) || e.s.chatStoreRead(sid).Thread != c.thread {
				t.Fatalf("поручение продолжилось без ответа человека или сменило нить: %s", log)
			}
		})
	}
}

func TestAppChatWaitRestoresFinalFromHistory(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  string
		arm     bool
		legacy  bool
		replays bool
	}{
		{name: "confirmed wait", status: appChatWaitStatus, arm: true, replays: true},
		{name: "fallback wait", status: appChatWaitStatus, replays: true},
		{name: "question", status: "needs_user", arm: true},
		{name: "legacy wait", status: appChatWaitStatus, arm: true, legacy: true, replays: true},
		{name: "legacy question", status: "needs_user", arm: true, legacy: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, client := appEnv(t)
			now := time.Unix(1000, 0)
			e.s.now = func() time.Time { return now }
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "дождись результата")
			c := e.s.appLive(sid)
			var ticket string
			if test.arm {
				var err error
				ticket, err = c.wait.Arm(c.thread, "", "", now, time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
					t.Fatal(err)
				}
			}
			const text = "Итог в истории исходной нити"
			if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true, "historyOnly": true,
				"final": appChatFinal{Status: test.status, Text: text}}); err != nil {
				t.Fatal(err)
			}
			e.s.appDrop(sid, "не доставлено уведомление о конце хода")
			if test.legacy {
				// У установленной версии были таймеры без ID хода и
				// подтверждения, а закрытый ход больше не имел владельца.
				mark, err := chatwait.Read(c.wait.Root, sid)
				if err != nil {
					t.Fatal(err)
				}
				mark.Turn = ""
				raw, err := json.Marshal(mark)
				if err != nil {
					t.Fatal(err)
				}
				putDoc(t, c.wait.Root, filepath.Join("pending", sid+".json"), string(raw))
				if err := os.Remove(filepath.Join(c.wait.Root, "owners", sid+".json")); err != nil {
					t.Fatal(err)
				}
				if _, err := e.s.appActiveUpdate(sid, "", nil); err != nil {
					t.Fatal(err)
				}
				history := readFile(t, filepath.Join(e.proj, "fake-app-history"))
				putDoc(t, e.proj, "fake-app-history", "[]")
				e.s.appChatWaitTick(nil)
				pending, err := chatwait.Read(c.wait.Root, sid)
				if err != nil || pending.Generation != mark.Generation || !pending.RetryAt.After(now) {
					t.Fatalf("пустая история потеряла проверку старого билета: %+v, %v", pending, err)
				}
				putDoc(t, e.proj, "fake-app-history", history)
			}
			if err := e.s.appConversationRecoveryTick(nil); err != nil {
				t.Fatal(err)
			}
			if !test.legacy {
				appWaitFeed(t, e, sid, text)
				count := 0
				for _, reply := range e.s.appFeedRead(sid) {
					if reply.Role == "assistant" && reply.Text == text {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("восстановленный итог записан %d раз", count)
				}
			}
			appMode(t, e, "")
			if !test.arm {
				e.s.appChatWaitTick(nil)
				if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "\nturn ") != 1 {
					t.Fatalf("запасная проверка отправлена до срока: %s", log)
				}
			}
			e.s.now = func() time.Time { return now.Add(time.Minute) }
			e.s.appChatWaitTick(nil)
			e.s.appChatWaitTick(nil)
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			want := 1
			if test.replays {
				want++
			}
			if strings.Count(log, "\nturn ") != want || strings.Count(log, "start модель-codex") != 1 ||
				(test.replays && !strings.Contains(log, "resume "+c.thread)) {
				t.Fatalf("ожидалось %d ходов в исходной нити: %s", want, log)
			}
		})
	}
}

func TestAppChatWaitAsksForMissingBlocker(t *testing.T) {
	e, client := appEnv(t)
	now := time.Unix(1000, 0)
	e.s.now = func() time.Time { return now }
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "проверь сборку")
	c := e.s.appLive(sid)
	if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true, "final": appChatFinal{Status: "needs_user", Text: "  "}}); err != nil {
		t.Fatal(err)
	}
	appWaitBusy(t, e, client, sid, false)
	appWaitFeed(t, e, sid, "Дашборд автоматически запросит причину")
	e.s.appDrop(sid, "перезапуск после пустого вопроса")
	e.s.now = func() time.Time { return now.Add(time.Minute) }
	appMode(t, e, "")
	e.s.appChatWaitTick(nil)
	appWaitBusy(t, e, client, sid, false)
	log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
	if strings.Count(log, "\nturn ") != 2 || !strings.Contains(log, `"turnTrigger": "devkit-chat-wait"`) {
		t.Fatalf("уточнение причины не доставлено в прежнюю нить: %s", log)
	}
}

func TestAppChatWaitRetriesFinalAfterStorageFailure(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "дождись результата")
	c := e.s.appLive(sid)
	ticket, err := c.wait.Arm(c.thread, "", "", e.s.now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(c.wait.Root, "pending")
	if err := os.Rename(dir, dir+"-saved"); err != nil {
		t.Fatal(err)
	}
	putDoc(t, c.wait.Root, "pending", "")
	if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true,
		"final": appChatFinal{Status: "needs_user", Text: "Нужен ответ"}}); err != nil {
		t.Fatal(err)
	}
	appWaitBusy(t, e, client, sid, false)
	if !e.s.appConversationActive(sid) {
		t.Fatal("после ошибки диска потеряна квитанция исхода")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+"-saved", dir); err != nil {
		t.Fatal(err)
	}
	if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
		t.Fatal(err)
	}
	e.s.appChatWaitTick(nil)
	if err := e.s.appConversationRecoveryTick(nil); err != nil {
		t.Fatal(err)
	}
	e.s.appChatWaitTick(nil)
	if e.s.appConversationActive(sid) || !errors.Is(chatwait.Signal(c.wait.Root, ticket), chatwait.ErrNoWait) {
		t.Fatal("повторная запись не закрыла ожидание человека")
	}
	if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "\nturn ") != 1 {
		t.Fatalf("сбой диска разбудил прежний ход: %s", log)
	}
}

func TestAppChatWaitRetriesFinalFeed(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "дождись результата")
	c := e.s.appLive(sid)
	ticket, err := c.wait.Arm(c.thread, "", "", e.s.now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	path := e.s.appFeedFile(sid)
	if err := os.Rename(path, path+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	const question = "Требуется ваш выбор"
	if _, err := c.proc.call("test/finish", map[string]any{"keepOpen": true,
		"final": appChatFinal{Status: "needs_user", Text: question}}); err != nil {
		t.Fatal(err)
	}
	appWaitBusy(t, e, client, sid, false)
	if !e.s.appConversationActive(sid) {
		t.Fatal("исход потерян при отказе записи вопроса в ленту")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+"-saved", path); err != nil {
		t.Fatal(err)
	}
	if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
		t.Fatal(err)
	}
	e.s.appChatWaitTick(nil)
	if err := e.s.appConversationRecoveryTick(nil); err != nil {
		t.Fatal(err)
	}
	appWaitFeed(t, e, sid, question)
	e.s.appChatWaitTick(nil)
	if e.s.appConversationActive(sid) || !errors.Is(chatwait.Signal(c.wait.Root, ticket), chatwait.ErrNoWait) {
		t.Fatal("запись вопроса при повторе не сняла ожидание")
	}
	if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "\nturn ") != 1 {
		t.Fatalf("отказ записи вопроса разбудил прежний ход: %s", log)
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
	appFinishWithWait(t, c)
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
	for _, outcome := range []string{"accepted", "absent", "read declined"} {
		t.Run(outcome, func(t *testing.T) {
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
			appFinishWithWait(t, c)
			if err := chatwait.Signal(c.wait.Root, ticket); err != nil {
				t.Fatal(err)
			}
			mark, err := chatwait.Read(c.wait.Root, sid)
			if err != nil {
				t.Fatal(err)
			}
			original := mark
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
			history := readFile(t, filepath.Join(e.proj, "fake-app-history"))
			switch outcome {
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
			if err != nil {
				t.Fatal(err)
			}
			if outcome != "accepted" {
				if mark.Generation != original.Generation || mark.Signal != "neighbor" || !mark.RetryAt.After(e.s.now()) {
					t.Fatalf("отказ сверки снял автоматический повтор: %+v", mark)
				}
				appMode(t, e, "")
				putDoc(t, e.proj, "fake-app-history", history)
				e.s.now = func() time.Time { return mark.RetryAt }
				e.s.appChatWaitTick(nil)
			}
			after, err := chatwait.Read(c.wait.Root, sid)
			if err != nil || after.Generation != "" {
				t.Fatalf("после подтверждения в истории билет остался: %+v %v", after, err)
			}
			log = readFile(t, filepath.Join(e.proj, "fake-app-log"))
			if strings.Count(log, `"turnTrigger": "devkit-chat-wait"`) != 1 {
				t.Fatalf("после восстановления истории подтверждённое сообщение отправлено повторно: %s", log)
			}
			appWaitFeed(t, e, sid, "Codex подтвердил доставку проверки по истории нити.")
		})
	}
}
