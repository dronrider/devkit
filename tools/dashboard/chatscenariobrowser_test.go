package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestChatChoiceComposer(t *testing.T) {
	scenarioBrowser(t, "testdata/chat_choice_browser.mjs", true)
}

func TestChatChoiceComposerPollRecovery(t *testing.T) {
	scenarioBrowser(t, "testdata/chat_choice_poll_browser.mjs", true)
}

func TestScenarioBrowserEmbedded(t *testing.T) {
	scenarioBrowser(t, "testdata/scenario_browser.mjs", false)
}

func TestSelectionRealQuestionCleanup(t *testing.T) {
	scenarioBrowser(t, "testdata/selection_cleanup_browser.mjs", true)
}

func TestSelectionHistoryWithoutOriginalReply(t *testing.T) {
	scenarioBrowser(t, "testdata/selection_history_browser.mjs", true)
}

func scenarioBrowser(t *testing.T, script string, realQuestion bool) {
	t.Helper()
	chrome := findChrome()
	if chrome == "" {
		t.Skip("браузер стенда не найден; задать DASHBOARD_CHROME")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		if os.Getenv("DASHBOARD_ACCEPT_BIN") != "" {
			t.Fatal("playwright недоступен; задать NODE_PATH")
		}
		t.Skip("playwright недоступен; задать NODE_PATH")
	}
	st := newScenarioStand(t)
	putDoc(t, st.e.proj, "docs/TASKS-archive.md", "# Архив задач\n")
	shown := st.ask(t)
	transcript := plainTalk
	writeQuestion := func(ask agentAsk, at time.Time) {
		block := ask.Text + "\n"
		if ask.Scenario != nil {
			block = ask.Scenario.Block
		} else {
			for i, option := range ask.Options {
				block += fmt.Sprintf("%d. %s\n", i+1, option.Text)
			}
		}
		data, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": at.UTC().Format(time.RFC3339Nano), "message": map[string]any{"role": "assistant", "content": block}})
		transcript += string(data) + "\n"
		writeSession(t, st.e.home, st.e.proj, "", scenarioPanelSID, transcript, time.Now())
	}
	if realQuestion {
		writeQuestion(shown, time.Now())
	}
	bin := buildDashboard(t)
	if os.Getenv("DASHBOARD_ACCEPT_BIN") == "" {
		// Сервер ищет настоящий taskctl рядом со своим бинарем, поэтому
		// общая сборка ложится в каталог стенда жёсткой ссылкой.
		seat := filepath.Join(filepath.Dir(st.bin), "dashboard")
		if bin != seat {
			if _, err := os.Lstat(seat); err != nil {
				if err := os.Link(bin, seat); err != nil {
					t.Fatal(err)
				}
			}
			bin = seat
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_, port, _ := net.SplitHostPort(address)
	listener.Close()
	config := "root = " + filepath.Dir(st.e.proj) + "\naddr = 127.0.0.1\nport = " + port + "\ntoken = test-token\n"
	if err := os.WriteFile(filepath.Join(st.e.home, ".devkit/dashboard.local"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	// И установленный сервер находит настоящий CLI, фикстуры прочих утилит остаются в PATH.
	writeScript(t, st.e.bin, "taskctl", "exec '"+strings.ReplaceAll(st.bin, "'", "'\\''")+"' \"$@\"")
	log, err := os.Create(filepath.Join(t.TempDir(), "dashboard.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(bin, "serve")
	cmd.Dir = st.e.proj
	cmd.Env = os.Environ()
	cmd.Stdout, cmd.Stderr = log, log
	startBrowserDashboard(t, cmd)
	base := "http://" + address
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+"/healthz", nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("сервер не поднялся: " + readFile(t, log.Name()))
		case <-time.After(30 * time.Millisecond):
		}
	}
	target, _ := url.Parse(base)
	proxy := httputil.NewSingleHostReverseProxy(target)
	mux := http.NewServeMux()
	mux.HandleFunc("/__scenario", func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch r.URL.Query().Get("do") {
		case "resume":
			doc := readFile(t, st.path)
			cards := "### СЦ-4\n\n"
			for _, field := range []string{"Ситуация", "Действие", "Результат", "Польза", "Рекомендация", "Ограничение", "Источник"} {
				cards += field + ": свой сценарий\n"
			}
			doc = strings.Replace(doc, "## Развилки", cards+"\n## Развилки", 1)
			err = os.WriteFile(st.path, []byte(doc), 0o644)
			st.run(t, "--ask", "срок", "--hint", "30 дней: достаточно", "сколько хранить?")
			st.run(t, "срок", "--by", "человек", "30 дней")
			doc = readFile(t, st.path) + "  - требует сверки 2026-10-28: сверить после перерыва\n"
			err = os.WriteFile(st.path, []byte(doc), 0o644)
			st.ask(t)
		case "reorder":
			doc := readFile(t, st.path)
			a := "вариант: СЦ-1 (слово пользователя): выбрать"
			b := "вариант: СЦ-2 (вывод из примера): собрать"
			doc = strings.Replace(doc, a, "вариант: СЦ-99 (слово пользователя): временно", 1)
			doc = strings.Replace(doc, b, a, 1)
			doc = strings.Replace(doc, "вариант: СЦ-99 (слово пользователя): временно", b, 1)
			err = os.WriteFile(st.path, []byte(doc), 0o644)
		case "ordinary":
			st.run(t, "--ask", "срок", "--hint", "30 дней: достаточно", "--option", "7 дней", "сколько хранить?")
			st.run(t, "--ask", "вывод", "--hint", "полный: нужен", "--option", "краткий", "какой вывод?")
			st.publish(t, false)
		case "next-real":
			st.run(t, "--ask", "доставка", "--hint", "сокет: основной", "--option", "очередь", "куда отправлять?")
			ask := st.publish(t, false)
			if ask.Since <= 0 {
				http.Error(w, "next-real: missing ask timestamp", http.StatusInternalServerError)
				return
			}
			// The synthetic repeat is one second newer than this question.
			writeQuestion(ask, time.Unix(ask.Since, 0))
		case "fresh":
			ask := st.ask(t)
			if realQuestion {
				writeQuestion(ask, time.Now())
			}
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		waiting, _ := os.ReadFile(filepath.Join(st.e.proj, ".devkit/chat/task-XR-4.ask"))
		writeJSON(w, 200, map[string]string{"doc": readFile(t, st.path), "waiting": string(waiting)})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.WriteHeader(204)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	px := httptest.NewServer(mux)
	defer px.Close()
	probe := exec.Command(node, script, px.URL, chrome, st.e.cfg.Token, strconv.FormatBool(realQuestion))
	probe.Dir = "."
	probe.Env = os.Environ()
	out, err := probe.CombinedOutput()
	if err != nil {
		t.Fatalf("живой браузер со вшитой статикой: %v\n%s\nсервер:\n%s", err, out, readFile(t, log.Name()))
	}
	var got map[string]any
	if json.Unmarshal(out, &got) != nil {
		t.Fatalf("итог браузера: %s", out)
	}
	t.Logf("вшитый бинарь %s, CLI %s: %s", bin, st.bin, out)
}

func startBrowserDashboard(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Незавершённый taskctl может создать файл посреди очистки TempDir.
		group := -cmd.Process.Pid
		if err := syscall.Kill(group, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			t.Errorf("остановка группы dashboard: %v", err)
		}
		cmd.Wait()
		var groupErr error
		for range 100 {
			groupErr = syscall.Kill(group, 0)
			if groupErr == syscall.ESRCH {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("группа dashboard не исчезла: %v", groupErr)
	})
}

func TestBrowserDashboardCleanup(t *testing.T) {
	var child int
	t.Cleanup(func() {
		if child > 0 {
			syscall.Kill(child, syscall.SIGKILL)
		}
	})
	if !t.Run("stand", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", `sleep 30 & printf "%s\n" "$!"; wait`)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		startBrowserDashboard(t, cmd)
		ready, err := bufio.NewReader(out).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		child, err = strconv.Atoi(strings.TrimSpace(ready))
		if err != nil {
			t.Fatal(err)
		}
	}) {
		return
	}
	if err := syscall.Kill(child, 0); err != syscall.ESRCH {
		t.Fatalf("дочерний процесс пережил стенд: %v", err)
	}
	child = 0
}
