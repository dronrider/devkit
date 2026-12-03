package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

const recoveryInterruptedHistory = `[{"id":"turn-1","status":"interrupted","itemsView":"full","items":[]}]`

func TestAppConversationRecoveryOnlyInterruptedLatestTurn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		history string
		resume  bool
	}{
		{"interrupted", recoveryInterruptedHistory, true},
		{"in progress in idle thread", `[{"id":"turn-1","status":"inProgress","items":[]}]`, true},
		{"completed", `[{"id":"turn-1","status":"completed","items":[]}]`, false},
		{"failed", `[{"id":"turn-1","status":"failed","items":[]}]`, false},
		{"final answer", `[{"id":"turn-1","status":"interrupted","items":[{"type":"agentMessage","phase":"final_answer"}]}]`, false},
		{"superseded", `[{"id":"turn-1","status":"interrupted","items":[]},{"id":"later","status":"completed","items":[]}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Исходное поручение")
			e.s.appDrop(sid, "тест перезапуска")
			putDoc(t, e.proj, "fake-app-history", tc.history)
			appMode(t, e, "")
			if tc.name == "interrupted" {
				putDoc(t, e.s.appActiveDir(), "00-old.json", `{"id":"old","thread":"old","attempts":-2}`)
			}
			err := e.s.appConversationRecoveryTick(nil)
			if (err != nil) != (tc.name == "interrupted") {
				t.Fatalf("ошибка отдельной записи не изолирована: %v", err)
			}
			wantedTurns := 1
			if tc.resume {
				wantedTurns++
				appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
				appWaitBusy(t, e, client, sid, false)
			}
			e.s.appConversationRecoveryTick(nil)
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			if strings.Count(log, "start модель-codex") != 1 || strings.Count(log, "resume th-1") != 1 {
				t.Fatalf("проверка ушла в чужую нить либо повторилась:\n%s", log)
			}
			if got := strings.Count(log, "\nturn "); got != wantedTurns {
				t.Fatalf("подачи хода для %s: %d\n%s", tc.name, got, log)
			}
			feed := readFile(t, e.s.appFeedFile(sid))
			if strings.Count(feed, `"role":"user"`) != 1 || e.s.appConversationActive(sid) {
				t.Fatalf("исходная реплика продублирована либо завершённый ход ещё активен:\n%s", feed)
			}
		})
	}
}

func TestAppConversationRecoveryWaitAndExplicitStop(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		name := "стоп"
		if waiting {
			name = "вопрос"
		}
		t.Run(name, func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Исходный ход")
			if !e.s.appConversationActive(sid) {
				t.Fatal("принятый ход не отмечен на диске")
			}
			if waiting {
				e.s.appNote(sid, "thread/status/changed", json.RawMessage(`{"threadId":"th-1","status":{"type":"active","activeFlags":["waitingOnApproval"]}}`))
				if !e.s.appConversationActive(sid) {
					t.Fatal("автоматическая проверка принята за паузу человека")
				}
				if _, err := e.s.appLive(sid).proc.call("test/ask", nil); err != nil {
					t.Fatal(err)
				}
				if e.s.appConversationActive(sid) || !e.s.appChatNeedsUser(sid) {
					t.Fatal("вопрос человека не остановил автовосстановление")
				}
				feed := readFile(t, e.s.appFeedFile(sid))
				if strings.Count(feed, "Какую синтетическую сборку выбрать?") != 1 ||
					!strings.Contains(feed, "Нажмите «Стоп»") || strings.Contains(feed, "закрытое поле стенда") {
					t.Fatalf("вопрос не виден, задублирован либо показано закрытое поле:\n%s", feed)
				}
				e.s.appNote(sid, "thread/status/changed", json.RawMessage(`{"threadId":"th-1","status":{"type":"active","activeFlags":[]}}`))
				if !e.s.appConversationActive(sid) {
					t.Fatal("принятый ответ не вернул право восстановления тому же ходу")
				}
				e.s.appNote(sid, "item/tool/requestUserInput", json.RawMessage(`{"threadId":"th-1","turnId":"turn-1","isBlocking":true}`))
			} else {
				r := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/stop", "{}")
				if raw := body(t, r); r.StatusCode != http.StatusOK || !strings.Contains(raw, `"way":"stopped"`) {
					t.Fatalf("ID хода не дошёл до RPC прерывания: %d %s", r.StatusCode, raw)
				}
			}
			e.s.appDrop(sid, "тест перезапуска")
			putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
			e.s.appConversationRecoveryTick(nil)
			if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "\nturn ") != 1 || strings.Contains(log, "resume th-1") {
				t.Fatalf("остановленный или ждущий человека ход поднялся сам:\n%s", log)
			}
		})
	}
}

func TestAppConversationRecoveryRetriesFailedRead(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "Исходный ход")
	e.s.appDrop(sid, "тест перезапуска")
	putDoc(t, e.proj, "fake-app-history", `{"wrong":"history"}`)
	var now atomic.Int64
	now.Store(e.s.now().Unix())
	e.s.now = func() time.Time { return time.Unix(now.Load(), 0) }
	e.s.appConversationRecoveryTick(nil)
	marker, err := e.s.appActiveRead(sid)
	if err != nil || marker.Attempts != 1 || marker.Failure == "" || e.s.appLive(sid) != nil {
		t.Fatalf("ошибка сверки оставила загруженного клиента или потерялась: %+v, %v", marker, err)
	}
	putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
	appMode(t, e, "")
	e.s.appConversationRecoveryTick(nil)
	logPath := filepath.Join(e.proj, "fake-app-log")
	if got := strings.Count(readFile(t, logPath), "resume th-1"); got != 1 {
		t.Fatalf("повтор раньше срока: %d", got)
	}
	now.Store(marker.RetryAt)
	e.s.appConversationRecoveryTick(nil)
	appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
	appWaitBusy(t, e, client, sid, false)
	if got := strings.Count(readFile(t, logPath), "resume th-1"); got != 2 {
		t.Fatalf("повтор после срока: %d", got)
	}
}

func TestAppConversationRecoveryRetriesUnacceptedTurn(t *testing.T) {
	for _, mode := range []string{"rejected-model", "ordinary-crash-before-accept"} {
		t.Run(mode, func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Исходный ход")
			e.s.appDrop(sid, "тест перезапуска")
			putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
			var now atomic.Int64
			now.Store(e.s.now().Unix())
			e.s.now = func() time.Time { return time.Unix(now.Load(), 0) }
			appMode(t, e, mode)
			e.s.appConversationRecoveryTick(nil)
			marker, err := e.s.appActiveRead(sid)
			if err != nil || marker.ID == "" || marker.Attempts != 1 || marker.Turn != "turn-1" && marker.Parent != "turn-1" {
				t.Fatalf("прерванный ход потерялся после отказа turn/start: %+v, %v", marker, err)
			}
			appMode(t, e, "")
			now.Store(marker.RetryAt)
			e.s.appConversationRecoveryTick(nil)
			appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
			appWaitBusy(t, e, client, sid, false)
		})
	}
}

func TestAppConversationRecoveryContinuesAfterHistoryOutage(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "Исходный ход")
	e.s.appDrop(sid, "тест перезапуска")
	marker, err := e.s.appActiveRead(sid)
	if err != nil || marker.ID == "" {
		t.Fatalf("квитанция не прочиталась: %+v, %v", marker, err)
	}
	marker.Attempts, marker.Failure = appConversationRecoveryLimit, "исходная нить не прочиталась"
	if _, err := e.s.appActiveUpdate(sid, marker.ID, &marker); err != nil {
		t.Fatal(err)
	}
	appMode(t, e, "wait-history-refused")
	e.s.appConversationRecoveryTick(nil)
	delayed, err := e.s.appActiveRead(sid)
	if err != nil || delayed.RetryAt <= e.s.now().Unix() {
		t.Fatalf("отказ истории не назначил следующую проверку: %+v, %v", delayed, err)
	}
	e.s.appConversationRecoveryTick(nil)
	if feed := readFile(t, e.s.appFeedFile(sid)); strings.Count(feed, "Следующая проверка через пять минут") != 1 {
		t.Fatalf("нет однократного сообщения об автоматическом повторе: %s", feed)
	}
	e.s.now = func() time.Time { return time.Unix(delayed.RetryAt, 0) }
	appMode(t, e, "")
	putDoc(t, e.proj, "fake-app-history", "[]")
	e.s.appConversationRecoveryTick(nil)
	next, err := e.s.appActiveRead(sid)
	if err != nil || next.ID != marker.ID || next.RetryAt <= delayed.RetryAt {
		t.Fatalf("пустая история потеряла повтор: %+v, %v", next, err)
	}
	e.s.now = func() time.Time { return time.Unix(next.RetryAt, 0) }
	putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
	e.s.appConversationRecoveryTick(nil)
	appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
	appWaitBusy(t, e, client, sid, false)
}

func TestAppConversationRecoveryAdoptsActiveTurn(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "Исходный ход")
	e.s.appDrop(sid, "тест перезапуска")
	putDoc(t, e.proj, "fake-app-history", `[{"id":"turn-1","status":"inProgress","items":[]}]`)
	appMode(t, e, "ordinary-history-active")
	e.s.appConversationRecoveryTick(nil)
	appWaitBusy(t, e, client, sid, true)
	if _, err := e.s.appLive(sid).proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
		t.Fatal(err)
	}
	appWaitBusy(t, e, client, sid, false)
	if e.s.appConversationActive(sid) {
		t.Fatal("завершение уже идущего хода не сняло квитанцию")
	}
	if log := readFile(t, filepath.Join(e.proj, "fake-app-log")); strings.Count(log, "\nturn ") != 1 {
		t.Fatalf("продолжение подано поверх уже идущего хода:\n%s", log)
	}
}

func TestAppConversationRecoveryDoesNotSpendAttemptsOnLocalStart(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "Исходный ход")
	e.s.appDrop(sid, "тест перезапуска")
	putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
	var now atomic.Int64
	now.Store(e.s.now().Unix())
	e.s.now = func() time.Time { return time.Unix(now.Load(), 0) }
	e.s.appMu.Lock()
	e.s.appStarting[sid] = make(chan struct{})
	e.s.appMu.Unlock()
	for range appConversationRecoveryLimit + 2 {
		e.s.appConversationRecoveryTick(nil)
		marker, err := e.s.appActiveRead(sid)
		if err != nil || marker.Attempts != 0 || marker.RetryAt <= now.Load() {
			t.Fatalf("локальная занятость потратила попытку: %+v, %v", marker, err)
		}
		now.Store(marker.RetryAt)
	}
	e.s.appMu.Lock()
	delete(e.s.appStarting, sid)
	e.s.appMu.Unlock()
	appMode(t, e, "")
	e.s.appConversationRecoveryTick(nil)
	appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
	appWaitBusy(t, e, client, sid, false)
}

func TestAppConversationRecoveryShowsAcceptedTurnFailure(t *testing.T) {
	for _, suffix := range []string{"-object", "-legacy", "-early"} {
		t.Run(suffix, func(t *testing.T) {
			e, client := appEnv(t)
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Исходный ход")
			e.s.appDrop(sid, "тест перезапуска")
			putDoc(t, e.proj, "fake-app-history", recoveryInterruptedHistory)
			appMode(t, e, "ordinary-recovery-failed"+suffix)
			e.s.appConversationRecoveryTick(nil)
			appWaitFeed(t, e, sid, "Исчерпана синтетическая квота")
			appWaitBusy(t, e, client, sid, false)
			feed := readFile(t, e.s.appFeedFile(sid))
			if strings.Count(feed, "Исчерпана синтетическая квота") != 1 ||
				!strings.Contains(feed, "отправьте новую реплику") || strings.Contains(feed, "ошибка чуж") || e.s.appConversationActive(sid) {
				t.Fatalf("в ленте скрыт отказ, попало чужое событие либо остался активный ход:\n%s", feed)
			}
		})
	}
}

func TestAppConversationOldUserRequestKeepsCurrentTimer(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "Первый ход")
	old := e.s.appLive(sid)
	e.s.appDrop(sid, "техническая смена процесса")
	resp := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"Теперь жди другую операцию"}`)
	if raw := body(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("не удалось поднять новый клиент: %d %s", resp.StatusCode, raw)
	}
	current := e.s.appLive(sid)
	if old == current || !old.busyNow() || !current.busyNow() {
		t.Fatal("стенд должен сохранить ссылку на прежнего владельца активного хода")
	}
	if _, err := current.wait.Arm(current.thread, "", "", e.s.now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	before, err := chatwait.Read(current.wait.Root, sid)
	if err != nil || before.Generation == "" {
		t.Fatalf("таймер нового клиента не взведён: %+v, %v", before, err)
	}
	e.s.appConversationNotice(old, "item/tool/requestUserInput",
		json.RawMessage(`{"threadId":"th-1","turnId":"turn-1","questions":[{"question":"Вопрос от снятого клиента"}]}`))
	after, err := chatwait.Read(current.wait.Root, sid)
	if err != nil || after.Generation != before.Generation || e.s.appChatNeedsUser(sid) {
		t.Fatalf("снятый клиент изменил ожидание нового клиента: %+v -> %+v, %v", before, after, err)
	}
	if feed := readFile(t, e.s.appFeedFile(sid)); strings.Contains(feed, "Вопрос от снятого клиента") {
		t.Fatalf("в ленту попал вопрос снятого клиента:\n%s", feed)
	}
}

func TestAppConversationRecoversTransportTimeoutFromLiveClient(t *testing.T) {
	for _, mode := range []string{"ordinary-timeout-interrupted", "ordinary-timeout-completed"} {
		t.Run(mode, func(t *testing.T) {
			e, client := appEnv(t)
			var clock atomic.Int64
			clock.Store(e.s.now().Unix())
			e.s.now = func() time.Time { return time.Unix(clock.Load(), 0) }
			appMode(t, e, "mute")
			sid := appStartChat(t, e, client, "Ожидаю результат")
			old := e.s.appLive(sid)
			proofID := "lost-ordinary-ack"
			withTimer := mode == "ordinary-timeout-completed"
			retryAt := e.s.now().Add(time.Minute)
			if withTimer {
				ticket, err := old.wait.Arm(old.thread, "", "", e.s.now(), time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				if err := chatwait.Signal(old.wait.Root, ticket); err != nil {
					t.Fatal(err)
				}
				mark, err := chatwait.Read(old.wait.Root, sid)
				if err != nil {
					t.Fatal(err)
				}
				proofID = "devkit-chat-wait-" + mark.Generation
				if ok, err := chatwait.Attempt(old.wait.Root, sid, mark, retryAt); err != nil || !ok {
					t.Fatalf("не началась доставка ожидания: %v", err)
				}
			}
			if withTimer {
				appFinishWithWait(t, old)
			} else {
				if _, err := old.proc.call("test/finish", map[string]any{"keepOpen": true}); err != nil {
					t.Fatal(err)
				}
			}
			appWaitBusy(t, e, client, sid, false)
			appMode(t, e, mode)
			start, err := old.beginTurn(e.s.now(), nil)
			if err != nil {
				t.Fatal(err)
			}
			params := e.s.appConversationTurnParams(old, "Первичная доставка")
			params["clientUserMessageId"] = proofID
			if _, err := e.s.appRequestTurnWithin(old, start, params, nil, 500*time.Millisecond); err == nil || !strings.Contains(err.Error(), "не ответил за") {
				t.Fatalf("ожидался транспортный таймаут: %v", err)
			}
			if got := e.s.appLive(sid); got != nil || !old.proc.gone() {
				t.Fatal("живой клиент без подтверждения оставлен в реестре")
			}
			active, err := e.s.appActiveRead(sid)
			if err != nil || active.ID != proofID || active.Thread != old.thread || active.Turn != "" {
				t.Fatalf("потеряна исходная квитанция для сверки: %+v, %v", active, err)
			}
			appMode(t, e, "")
			clock.Store(retryAt.Unix())
			e.s.appChatWaitTick(nil)
			e.s.appConversationRecoveryTick(nil)
			wantTurns := 2
			if withTimer {
				e.s.appChatWaitTick(nil)
				mark, err := chatwait.Read(old.wait.Root, sid)
				if err != nil || mark.Generation != "" {
					t.Fatalf("сверка не закрыла доставленное ожидание: %+v, %v", mark, err)
				}
				appWaitFeed(t, e, sid, "Codex подтвердил доставку проверки по истории нити.")
			} else {
				wantTurns++
				appWaitFeed(t, e, sid, "Продолжи работу по предыдущему поручению")
				appWaitBusy(t, e, client, sid, false)
			}
			e.s.appConversationRecoveryTick(nil)
			log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
			turns := strings.Count(log, "\nturn ")
			starts := strings.Count(log, "start модель-codex")
			resumed := strings.Contains(log, "resume "+old.thread)
			activeNow := e.s.appConversationActive(sid)
			if turns != wantTurns || starts != 1 || !resumed || activeNow {
				t.Fatalf("ожидалось %d ходов в прежней нити: ходов %d, новых нитей %d, resume %v, квитанция активна %v",
					wantTurns, turns, starts, resumed, activeNow)
			}
		})
	}
}

func TestAppChatArchiveKeepsStateOnDisarmFailure(t *testing.T) {
	e, client := appEnv(t)
	appMode(t, e, "mute")
	sid := appStartChat(t, e, client, "дождись результата")
	// A regular file where the marker lock directory should be prevents disarming.
	locks := filepath.Join(e.s.appActiveDir(), "locks")
	save := locks + ".saved"
	if err := os.Rename(locks, save); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(locks, nil, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := e.s.chatArchive(sid, true)
	if err != nil || !strings.Contains(result.message, "не удалось снять ожидание") || !e.s.chatStoreRead(sid).Archived || e.s.appLive(sid) != nil {
		t.Fatalf("результат архивирования %q: %v", result.message, err)
	}
	if _, err := e.s.chatArchive(sid, false); err == nil || !e.s.chatStoreRead(sid).Archived {
		t.Fatal("возврат с неснятым ожиданием должен оставить чат в архиве")
	}
	if err := os.Remove(locks); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(save, locks); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.chatArchive(sid, false); err != nil || e.s.appConversationActive(sid) {
		t.Fatalf("возврат после восстановления хранилища: %v", err)
	}
}
