package main

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestAppTaskSilenceProbe(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		fail           bool
		want           string
	}{
		{"running", `{"thread":{"id":"main","turns":[{"id":"ours","status":"inProgress"}]}}`, false, "running"},
		{"active without projection", `{"thread":{"id":"main","status":{"type":"active"},"turns":[]}}`, false, "running"},
		{"active another turn", `{"thread":{"id":"main","status":{"type":"active"},"turns":[{"id":"other","status":"inProgress"}]}}`, false, "running"},
		{"missed completion", `{"thread":{"id":"main","turns":[{"id":"ours","status":"completed"}]}}`, false, "completed"},
		{"failed turn", `{"thread":{"id":"main","turns":[{"id":"ours","status":"failed","error":{"message":"broken"}}]}}`, false, "failed"},
		{"probe failure", ``, true, "провер"},
		{"foreign turn", `{"thread":{"id":"main","turns":[{"id":"other","status":"inProgress"}]}}`, false, "провер"},
		{"foreign thread", `{"thread":{"id":"other","turns":[{"id":"ours","status":"inProgress"}]}}`, false, "провер"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				turn := &appTaskTurn{thread: "main", last: time.Now(), early: map[string]appTaskActivity{}, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 128)}
				c := &appChat{thread: "main", busy: true, proc: &appServer{dead: make(chan struct{})}}
				calls := make(chan struct{}, 2)
				done := make(chan error, 1)
				var probes atomic.Int32
				probe := func() (json.RawMessage, error) {
					count := probes.Add(1)
					calls <- struct{}{}
					if tc.want == "running" && count == 2 {
						return json.RawMessage(`{"thread":{"id":"main","turns":[{"id":"ours","status":"completed"}]}}`), nil
					}
					if tc.fail {
						return nil, errors.New("offline")
					}
					return json.RawMessage(tc.response), nil
				}
				var confirmations atomic.Int32
				confirm := func() { confirmations.Add(1) }
				go func() { done <- c.waitTaskTurnProbe(turn, "ours", nil, 30*time.Minute, confirm, probe) }()
				time.Sleep(30 * time.Minute)
				synctest.Wait()
				select {
				case <-calls:
				default:
					select {
					case err := <-done:
						t.Fatalf("остановка до проверки: %v", err)
					default:
						t.Fatal("проверка не вызвана")
					}
				}
				if tc.want == "running" {
					select {
					case err := <-done:
						t.Fatalf("active stopped: %v", err)
					default:
					}
					if confirmations.Load() != 0 {
						t.Fatalf("активность из сверки преждевременно подтвердила восстановление: %d", confirmations.Load())
					}
					time.Sleep(29 * time.Minute)
					synctest.Wait()
					select {
					case <-calls:
						t.Fatal("renewed window too short")
					default:
					}
					time.Sleep(time.Minute)
					synctest.Wait()
					select {
					case <-calls:
					default:
						t.Fatal("повторная проверка не вызвана")
					}
					if err := <-done; err != nil || confirmations.Load() != 1 {
						t.Fatalf("завершение по повторной сверке: %v, подтверждений: %d", err, confirmations.Load())
					}
					return
				}
				err := <-done
				if tc.want == "completed" {
					if err != nil || confirmations.Load() != 1 {
						t.Fatalf("завершение по сверке: %v, подтверждений: %d", err, confirmations.Load())
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), tc.want) || confirmations.Load() != 0 {
					t.Fatalf("ожидали %s, получили %v, подтверждений: %d", tc.want, err, confirmations.Load())
				}
			})
		})
	}
}

func TestAppTaskSilenceProbeEventRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turn := &appTaskTurn{thread: "main", last: time.Now(), early: map[string]appTaskActivity{}, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 128)}
		c := &appChat{thread: "main", busy: true, proc: &appServer{dead: make(chan struct{})}}
		entered := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		probe := func() (json.RawMessage, error) { close(entered); <-release; return nil, errors.New("offline") }
		go func() { done <- c.waitTaskTurnProbe(turn, "ours", nil, 30*time.Minute, nil, probe) }()
		time.Sleep(30 * time.Minute)
		<-entered
		c.mu.Lock()
		turn.note("turn/completed", json.RawMessage(`{"threadId":"main","turn":{"id":"ours","status":"completed"}}`), time.Now())
		c.mu.Unlock()
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("completion lost to probe failure: %v", err)
		}
	})
}

func TestAppTaskSilenceProbeStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turn := &appTaskTurn{thread: "main", last: time.Now(), early: map[string]appTaskActivity{}, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 128)}
		c := &appChat{thread: "main", proc: &appServer{dead: make(chan struct{})}}
		entered := make(chan struct{})
		release := make(chan struct{})
		stop := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- c.waitTaskTurnProbe(turn, "ours", stop, 30*time.Minute, nil, func() (json.RawMessage, error) { close(entered); <-release; return nil, errors.New("offline") })
		}()
		time.Sleep(30 * time.Minute)
		<-entered
		close(stop)
		if err := <-done; err == nil || !strings.Contains(err.Error(), "остановлен") {
			t.Fatalf("stop: %v", err)
		}
		close(release)
	})
}

func TestAppTaskSilenceProbeProgressRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turn := &appTaskTurn{thread: "main", last: time.Now(), early: map[string]appTaskActivity{}, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 128)}
		c := &appChat{thread: "main", proc: &appServer{dead: make(chan struct{})}}
		entered := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		var confirmations atomic.Int32
		confirm := func() { confirmations.Add(1) }
		go func() {
			done <- c.waitTaskTurnProbe(turn, "ours", nil, 30*time.Minute, confirm, func() (json.RawMessage, error) { close(entered); <-release; return nil, errors.New("offline") })
		}()
		time.Sleep(30 * time.Minute)
		<-entered
		c.mu.Lock()
		turn.note("item/agentMessage/delta", json.RawMessage(`{"threadId":"main","turnId":"ours"}`), time.Now())
		c.mu.Unlock()
		close(release)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("progress lost: %v", err)
		default:
		}
		if confirmations.Load() != 1 {
			t.Fatalf("рабочее событие должно подтвердить восстановление один раз: %d", confirmations.Load())
		}
		time.Sleep(29 * time.Minute)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("renewed window lost: %v", err)
		default:
		}
		c.mu.Lock()
		turn.note("turn/completed", json.RawMessage(`{"threadId":"main","turn":{"id":"ours","status":"completed"}}`), time.Now())
		c.mu.Unlock()
		if err := <-done; err != nil || confirmations.Load() != 1 {
			t.Fatalf("завершение после рабочего события: %v, подтверждений: %d", err, confirmations.Load())
		}
	})
}

func TestAppTaskSilenceProbeStopAndCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turn := &appTaskTurn{thread: "main", last: time.Now(), early: map[string]appTaskActivity{}, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 128)}
		turn.ends <- json.RawMessage(`{"threadId":"main","turn":{"id":"ours","status":"completed"}}`)
		c := &appChat{thread: "main", proc: &appServer{dead: make(chan struct{})}}
		stop := make(chan struct{})
		close(stop)
		confirm := func() { t.Error("остановленный ход подтвердил восстановление") }
		err := c.waitTaskTurnProbe(turn, "ours", stop, 30*time.Minute, confirm, func() (json.RawMessage, error) { t.Fatal("unexpected probe"); return nil, nil })
		if err == nil || !strings.Contains(err.Error(), "остановлен") {
			t.Fatalf("stop lost: %v", err)
		}
	})
}

// thread/read may keep reporting active even after Codex stops doing work.
func TestAppTaskSilenceProbeBoundsActive(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		steer          bool
	}{
		{"matching active turn", `{"thread":{"id":"main","turns":[{"id":"ours","status":"inProgress"}]}}`, false},
		{"active thread without projection", `{"thread":{"id":"main","status":{"type":"active"},"turns":[]}}`, false},
		{"active thread with new user input", `{"thread":{"id":"main","status":{"type":"active"},"turns":[]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				turn := &appTaskTurn{thread: "main", last: start, wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 1)}
				c := &appChat{proc: &appServer{dead: make(chan struct{})}}
				done := make(chan error, 1)
				var calls atomic.Int32
				stop := make(chan struct{})
				defer close(stop)
				go func() {
					done <- c.waitTaskTurnProbe(turn, "ours", stop, 30*time.Minute, func() {
						t.Error("проверка активного состояния подтвердила восстановление")
					}, func() (json.RawMessage, error) {
						calls.Add(1)
						return json.RawMessage(tc.response), nil
					})
				}()
				time.Sleep(45 * time.Minute)
				synctest.Wait()
				if got := calls.Load(); got != 1 {
					t.Fatalf("за первые 45 минут ожидалась одна сверка, получено %d", got)
				}
				if tc.steer {
					c.mu.Lock()
					turn.note("item/completed", json.RawMessage(`{"threadId":"main","turnId":"ours","item":{"type":"userMessage","id":"steer"}}`), time.Now())
					c.mu.Unlock()
				}
				time.Sleep(15 * time.Minute)
				synctest.Wait()
				select {
				case err := <-done:
					if err == nil || !strings.Contains(err.Error(), "60 минут") || !strings.Contains(err.Error(), "активным") {
						t.Fatalf("причина остановки отсутствует: %v", err)
					}
				default:
					t.Fatal("ход остался занят через 60 минут без работы")
				}
				if got := calls.Load(); got != 2 {
					t.Fatalf("ожидалось две сверки, получено %d", got)
				}
				if !turn.last.Equal(start) {
					t.Fatalf("сверка или уточнение обновили время работы: %s", turn.last)
				}
			})
		})
	}
}

func TestAppTaskSilenceProbeRenewsAfterWork(t *testing.T) {
	for _, event := range []struct {
		method, params string
	}{
		{"item/commandExecution/outputDelta", `{"threadId":"main","turnId":"ours","itemId":"command","delta":"working"}`},
		{"turn/plan/updated", `{"threadId":"main","turnId":"ours","plan":[{"step":"test","status":"inProgress"}]}`},
	} {
		t.Run(event.method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				turn := &appTaskTurn{thread: "main", last: time.Now(), wake: make(chan struct{}, 1), ends: make(chan json.RawMessage, 1)}
				c := &appChat{proc: &appServer{dead: make(chan struct{})}}
				done := make(chan error, 1)
				stop := make(chan struct{})
				defer close(stop)
				var calls atomic.Int32
				go func() {
					done <- c.waitTaskTurnProbe(turn, "ours", stop, 30*time.Minute, nil, func() (json.RawMessage, error) {
						calls.Add(1)
						return json.RawMessage(`{"thread":{"id":"main","status":{"type":"active"},"turns":[]}}`), nil
					})
				}()
				time.Sleep(55 * time.Minute)
				c.mu.Lock()
				turn.note(event.method, json.RawMessage(event.params), time.Now())
				c.mu.Unlock()
				time.Sleep(59 * time.Minute)
				synctest.Wait()
				if got := calls.Load(); got != 2 {
					t.Fatalf("ожидались первая сверка и одна после нового события, получено %d", got)
				}
				select {
				case err := <-done:
					t.Fatalf("ход завершился в новом окне: %v", err)
				default:
				}
				c.mu.Lock()
				turn.note("turn/completed", json.RawMessage(`{"threadId":"main","turn":{"id":"ours","status":"completed"}}`), time.Now())
				c.mu.Unlock()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
