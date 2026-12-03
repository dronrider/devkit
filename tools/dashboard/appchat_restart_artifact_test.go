package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A deploy stops the dashboard in the middle of an ordinary chat, outside a task run.
func TestAppChatRestartInstalledArtifact(t *testing.T) {
	e, client, restart := appArtifactRestartable(t, "mute")
	const order = "Дождись результата запущенной проверки"
	sid := appStartChat(t, e, client, order)
	appWaitBusy(t, e, client, sid, true)
	before := e.s.chatStoreRead(sid)
	if before.Thread == "" || before.TaskRunPID != 0 {
		t.Fatalf("ожидался обычный чат с нитью: %+v", before)
	}

	putDoc(t, e.proj, "fake-app-history", `[{"id":"turn-1","status":"interrupted","itemsView":"full","items":[]}]`)
	appMode(t, e, "")
	restart()
	putDoc(t, e.home, ".devkit/app-task-tick", "тик после выката\n")
	appWaitFeed(t, e, sid, "ответ на реплику")
	appWaitBusy(t, e, e.loggedClient(t), sid, false)

	after := e.s.chatStoreRead(sid)
	if after.Thread != before.Thread || after.Harness != before.Harness || after.Model != before.Model {
		t.Fatalf("после выката поменялись нить или подписка: %+v -> %+v", before, after)
	}
	log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
	if strings.Count(log, "start модель-codex") != 1 || strings.Count(log, "resume "+before.Thread) != 1 || strings.Count(log, "\nturn ") != 2 {
		t.Fatalf("ожидались исходный ход и одно продолжение в той же нити:\n%s", log)
	}
}

// Use the same tool environment the dashboard supplied to the model's shell.
func artifactChatWait(t *testing.T, e *testEnv, sid, bin string, args ...string) string {
	t.Helper()
	for _, line := range strings.Split(readFile(t, filepath.Join(e.proj, "fake-app-log")), "\n") {
		raw, ok := strings.CutPrefix(line, "effective-env ")
		if !ok {
			continue
		}
		var policy map[string]string
		if err := json.Unmarshal([]byte(raw), &policy); err != nil {
			t.Fatal(err)
		}
		if policy["DEVKIT_CHAT_SESSION_ID"] != sid {
			continue
		}
		thread := e.s.chatStoreRead(sid).Thread
		env := []string{"HOME=" + e.home, "DEVKIT_DASH_HOME=" + e.home, "CODEX_THREAD_ID=" + thread}
		for key, value := range policy {
			env = append(env, key+"="+value)
		}
		cmd := exec.Command(bin, append([]string{"chat-wait"}, args...)...)
		cmd.Env, cmd.Dir = standSpawnEnv(env...), e.proj
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agentctl chat-wait %s: %v: %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Fatalf("стенд не получил окружение чата %s", sid)
	return ""
}

func TestAppChatWaitInstalledArtifacts(t *testing.T) {
	bin := os.Getenv("DEVKIT_AGENTCTL_BIN")
	if bin == "" {
		t.Skip("DEVKIT_AGENTCTL_BIN не назван: проверка установленной команды ожидания")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("DEVKIT_AGENTCTL_BIN должен быть абсолютным путём")
	}
	for _, event := range []string{"signal", "timer", "process"} {
		t.Run(event, func(t *testing.T) {
			e, client := appArtifactEnv(t, "")
			var peer string
			if event == "signal" {
				peer = appStartChat(t, e, client, "Подготовь результат соседу")
				appWaitBusy(t, e, client, peer, false)
			}
			rearm := event != "process"
			if rearm {
				putDoc(t, e.proj, "fake-app-rearm", "первая проверка застанет операцию в работе")
				t.Cleanup(func() {
					_ = os.WriteFile(filepath.Join(e.proj, "fake-app-rearm-release"), nil, 0600)
				})
			}
			appMode(t, e, "wait-before-final")
			sid := appStartChat(t, e, client, "Дождись результата и продолжи работу")
			args := []string{"arm", "5m"}
			wantReason := "Сосед прислал сигнал"
			switch event {
			case "timer":
				args[1] = "1s"
				wantReason = "Наступил срок проверки"
			case "process":
				args = append(args, "--command", "51943")
				wantReason = "закончилась с кодом 1"
			}
			ticket := artifactChatWait(t, e, sid, bin, args...)
			if event == "signal" {
				artifactChatWait(t, e, peer, bin, "signal", ticket)
			}
			appMode(t, e, "")
			putDoc(t, e.proj, "fake-app-release", "первый ход может завершиться")
			want := 2
			if peer != "" {
				want++
			}
			appWaitArtifactTurns(t, e, want)
			appWaitFeed(t, e, sid, wantReason)
			wantAnswers := 2
			if rearm {
				appWaitFeed(t, e, sid, "операция ещё идёт, назначаю следующую проверку")
				appWaitBusy(t, e, client, sid, true)
				if next := artifactChatWait(t, e, sid, bin, "arm", args[1], ticket); next != ticket {
					t.Fatal("перевзвод поменял билет ожидания")
				}
				if peer != "" {
					artifactChatWait(t, e, peer, bin, "signal", ticket)
				}
				putDoc(t, e.proj, "fake-app-rearm-release", "первый проверочный ход может завершиться")
				appWaitArtifactTurns(t, e, want+1)
				wantAnswers++
			}
			appWaitBusy(t, e, client, sid, false)
			answers, checks := 0, 0
			for _, item := range e.s.appFeedRead(sid) {
				if item.Note == "Проверка ожидания" && !item.Fail && strings.Contains(item.Text, wantReason) {
					checks++
				}
				if item.Role == "assistant" && strings.HasPrefix(item.Text, "ответ на реплику:") {
					answers++
				}
			}
			if answers != wantAnswers || checks != wantAnswers-1 {
				t.Fatalf("в исходном чате получено %d ответов и %d проверок, ожидалось %d и %d", answers, checks, wantAnswers, wantAnswers-1)
			}
		})
	}
}

func appWaitArtifactTurns(t *testing.T, e *testEnv, want int) {
	t.Helper()
	deadline := time.After(12 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		log := readFile(t, filepath.Join(e.proj, "fake-app-log"))
		count := strings.Count(log, "\nturn ")
		if count == want {
			return
		}
		if count > want {
			t.Fatalf("лишнее продолжение: %s", log)
		}
		select {
		case <-deadline:
			t.Fatalf("ожидалось %d ходов, получено %d: %s", want, count, log)
		case <-tick.C:
		}
	}
}
