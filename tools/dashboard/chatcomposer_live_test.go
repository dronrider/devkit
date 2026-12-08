//go:build dashboard_live_acceptance

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Этот прогон требует явного включения и авторизованного клиента машины.
func realCodexEnv(t *testing.T) (*testEnv, *http.Client, string) {
	t.Helper()
	if os.Getenv("DASHBOARD_REAL_CODEX") != "1" {
		t.Skip("живая приёмка: DASHBOARD_REAL_CODEX=1")
	}
	agent, err := exec.LookPath("agentctl")
	if err != nil {
		t.Fatal(err)
	}
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	e := newTestEnv(t)
	t.Setenv("DEVKIT_HOME", checkout)
	writeScript(t, e.bin, "agentctl", "exec "+shQuote(agent)+" \"$@\"")
	t.Cleanup(func() {
		e.srv.Close()
		e.s.appMu.Lock()
		var ids []string
		for sid := range e.s.appChats {
			ids = append(ids, sid)
		}
		e.s.appMu.Unlock()
		for _, sid := range ids {
			e.s.appDrop(sid, "конец живой приёмки Codex")
		}
		e.s.appWorkers.Wait()
	})
	return e, e.loggedClient(t), codex
}

func TestChatComposerRealCodex(t *testing.T) {
	e, client, codex := realCodexEnv(t)
	proxy := filepath.Join(e.bin, "codex-proxy.py")
	capture := filepath.Join(e.home, "codex-wire.jsonl")
	code := `import json, subprocess, sys, threading
p=subprocess.Popen([` + quoteJSON(codex) + `]+sys.argv[1:],stdin=subprocess.PIPE,stdout=subprocess.PIPE)
def forward():
 for line in sys.stdin.buffer:
  try:
   x=json.loads(line)
   if x.get("method")=="turn/start":
    params=x.get("params",{})
    with open(` + quoteJSON(capture) + `,"a") as f:
     f.write(json.dumps({k:params.get(k) for k in ("threadId","model","effort")})+"\n")
  except Exception: pass
  p.stdin.write(line);p.stdin.flush()
threading.Thread(target=forward,daemon=True).start()
for line in p.stdout:
 try:
  x=json.loads(line)
  if "plan" in x.get("method","").lower() or x.get("method")=="turn/started" or x.get("method", "").startswith("item/"):
   with open(` + quoteJSON(capture) + `,"a") as f: f.write(json.dumps(x)+"\n")
 except Exception: pass
 sys.stdout.buffer.write(line);sys.stdout.buffer.flush()
`
	if err := os.WriteFile(proxy, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	writeScript(t, e.bin, "codex", "exec python3 "+shQuote(proxy)+" \"$@\"")
	start := func(marker string) string {
		prompt := "Составь содержательный план и реши задачу. Нужно независимо проверить сумму квадратов целых чисел от 1 до 40 двумя способами, прямым подсчётом и формулой. Сначала обязательно вызови инструмент update_plan с двумя шагами: «Факты " + marker + "» и «Проверка " + marker + "». Покажи последовательный переход pending -> in_progress -> completed вызовами инструмента. Выполни вычисления через python3 в shell, без чтения и изменения файлов. После проверки оба шага отметь completed. Последним ответом напиши только " + marker + "."
		data, _ := json.Marshal(map[string]string{"text": prompt, "model": "gpt-6.2-sol", "harness": "codex", "effort": "low"})
		resp := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats", string(data))
		raw := body(t, resp)
		if resp.StatusCode != 200 {
			t.Fatalf("живой запуск: %d %s", resp.StatusCode, raw)
		}
		var got map[string]string
		json.Unmarshal([]byte(raw), &got)
		return got["session"]
	}
	wait := func(sid, marker string) {
		until := time.After(240 * time.Second)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			if live := e.s.appLive(sid); live != nil && !live.busyNow() {
				feed := e.s.appFeedRead(sid)
				found := false
				for _, it := range feed {
					if it.Role == "assistant" && strings.Contains(it.Text, marker) {
						found = true
					}
				}
				if found {
					return
				}
			}
			select {
			case <-until:
				t.Fatalf("живой ответ не завершён: %+v", e.s.appFeedRead(sid))
			case <-tick.C:
			}
		}
	}
	sid := start("LIVE_A")
	live := e.s.appLive(sid)
	if live == nil || !live.busyNow() {
		t.Fatal("нет живого первого хода")
	}
	resp := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/model", `{"model":"gpt-6.2-astra","harness":"codex"}`)
	raw := body(t, resp)
	if resp.StatusCode != 200 {
		t.Fatalf("живой выбор: %d %s", resp.StatusCode, raw)
	}
	if e.s.appLive(sid) != live || live.proc.gone() {
		t.Fatal("выбор снял живого клиента")
	}
	wait(sid, "LIVE_A")
	plan, _ := e.s.appPlanRead(sid)
	if len(plan) != 2 || plan[0].Text != "Факты LIVE_A" || plan[0].State != "completed" || plan[1].State != "completed" {
		captureData, _ := os.ReadFile(capture)
		t.Fatalf("живой план: %+v; feed=%+v; wire=%s", plan, e.s.appFeedRead(sid), captureData)
	}
	resp = doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats/"+sid+"/say", `{"text":"Ответь только LIVE_NEXT. Не вызывай инструменты.","effort":"high"}`)
	raw = body(t, resp)
	if resp.StatusCode != 200 {
		t.Fatalf("живой следующий ход: %d %s", resp.StatusCode, raw)
	}
	wait(sid, "LIVE_NEXT")
	other := start("LIVE_B")
	wait(other, "LIVE_B")
	otherPlan, _ := e.s.appPlanRead(other)
	if len(otherPlan) != 2 || otherPlan[0].Text != "Факты LIVE_B" {
		t.Fatalf("второй живой план: %+v", otherPlan)
	}
	if kept, _ := e.s.appPlanRead(sid); len(kept) != 2 || kept[0].Text != "Факты LIVE_A" {
		t.Fatalf("планы двух чатов смешались: %+v", kept)
	}
	restarted := &server{cfg: e.cfg}
	if got, _ := restarted.appPlanRead(sid); len(got) != 2 {
		t.Fatalf("план после рестарта: %+v", got)
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	var turns []map[string]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var v map[string]string
		if json.Unmarshal([]byte(line), &v) == nil && v["model"] != "" {
			turns = append(turns, v)
		}
	}
	if len(turns) != 3 || turns[0]["model"] != "gpt-6.2-sol" || turns[1]["model"] != "gpt-6.2-astra" || turns[1]["effort"] != "high" || turns[1]["threadId"] != turns[0]["threadId"] {
		t.Fatalf("живые turn/start: %+v", turns)
	}
	t.Logf("DK-1741 live Codex: 2 чата, 3 turn/start; следующий ход model=%s effort=%s, прежняя нить сохранена; оба плана 2/2, состояния пережили чтение новым сервером", turns[1]["model"], turns[1]["effort"])
}

func TestAppPlanRealCodex(t *testing.T) {
	e, client, _ := realCodexEnv(t)
	const fixture = `set -eu
test -n "${DEVKIT_CHAT_SESSION_ID:-}"
export HOME="$PWD/ring-plan-home"
unset DEVKIT_DELEGATE_PLAN_SID DEVKIT_PLAN_LABEL DEVKIT_TASK

wait_for_browser() {
    while [ ! -f "ring-plan-stage-$1" ]; do sleep 0.2; done
}

wait_for_browser 1
agentctl plan set 'Снять показания
Сверить сумму'
wait_for_browser 2
agentctl plan step 1
printf '%s\n' "$((1 + 2 + 3 + 4))"
wait_for_browser 3
agentctl plan step 2
printf '%s\n' "$((4 * (4 + 1) / 2))"
wait_for_browser 4
agentctl plan done 2
`
	putDoc(t, e.proj, "ring-plan-acceptance.sh", fixture)
	planHome := filepath.Join(e.proj, "ring-plan-home")
	if err := os.MkdirAll(planDir(planHome), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(planDir(planHome), planDir(e.home)); err != nil {
		t.Fatal(err)
	}
	// Настоящий клиент авторизуется в своём доме, а команды внутри хода
	// пишут файл плана в рабочем каталоге тестового чата.
	data, err := json.Marshal(map[string]string{
		"text": "Выполни только команду /bin/sh ./ring-plan-acceptance.sh в текущем каталоге. " +
			"Это проверка работы плана, сценарий сам ждёт разрешений от тестового браузера. " +
			"Запусти команду один раз и дождись завершения. Встроенный update_plan в этой проверке не вызывай.",
		"model": "gpt-6.2-sol", "harness": "codex", "effort": "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := doReq(t, client, "POST", e.srv.URL+"/api/projects/demo/chats", string(data))
	raw := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("живой запуск: %d %s", resp.StatusCode, raw)
	}
	var started struct {
		Session string `json:"session"`
	}
	if err := json.Unmarshal([]byte(raw), &started); err != nil || started.Session == "" {
		t.Fatalf("ответ на запуск: %s (%v)", raw, err)
	}
	states := [][2]string{
		{"pending", "pending"},
		{"in_progress", "pending"},
		{"completed", "in_progress"},
		{"completed", "completed"},
	}
	advance := func(step int) error {
		path := filepath.Join(e.proj, fmt.Sprintf("ring-plan-stage-%d", step))
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			return err
		}
		want := states[step-1]
		deadline := time.After(75 * time.Second)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		path = planPath(planHome, started.Session)
		for {
			plan, _, _, _ := readPlanFile(path)
			if len(plan) == 2 && plan[0].Text == "Снять показания" && plan[1].Text == "Сверить сумму" &&
				plan[0].State == want[0] && plan[1].State == want[1] {
				t.Logf("файл agentctl plan, шаг %d: %s, %s", step, plan[0].State, plan[1].State)
				return nil
			}
			if live := e.s.appLive(started.Session); live == nil || !live.busyNow() {
				return fmt.Errorf("ход завершился до шага %d: %+v", step, e.s.appFeedRead(started.Session))
			}
			select {
			case <-tick.C:
			case <-deadline:
				return fmt.Errorf("нет шага %d в файле плана: %+v; лента: %+v", step, plan, e.s.appFeedRead(started.Session))
			}
		}
	}
	runAppPlanBrowser(t, e, started.Session, "", advance)
	appWaitBusy(t, e, client, started.Session, false)
}

func quoteJSON(s string) string { data, _ := json.Marshal(s); return string(data) }
