package main

import (
	"bytes"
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
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chat"
)

func TestProposalBrowserRealProcesses(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		if os.Getenv("DASHBOARD_ACCEPT_BIN") != "" || os.Getenv("TASKCTL_ACCEPT_BIN") != "" {
			t.Fatal("нет браузера")
		}
		t.Skip("нет браузера")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		if os.Getenv("DASHBOARD_ACCEPT_BIN") != "" || os.Getenv("TASKCTL_ACCEPT_BIN") != "" {
			t.Fatal("playwright недоступен; задать NODE_PATH")
		}
		t.Skip("нет playwright")
	}
	st := newScenarioStand(t)
	kit, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVKIT_HOME", kit)
	putDoc(t, st.e.proj, "docs/TASKS-archive.md", "# Архив\n\n| ID | Задача | Тип | P | Закрыто | Ссылка |\n|--------|--------|-----|---|---------|--------|\n")
	cli := func(input string, args ...string) (string, error) {
		cmd := exec.Command(st.bin, append([]string{"-C", st.e.proj}, args...)...)
		cmd.Env = append(os.Environ(), "CLAUDE_CODE_SESSION_ID="+scenarioPanelSID, "DEVKIT_TMUX=task-test")
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	raw, err := cli("", "draft", "prepared", "XR-4")
	if err != nil {
		t.Fatal(raw, err)
	}
	var view struct {
		Snapshot string `json:"snapshot"`
	}
	if err = json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	raw, err = cli(`{"complete":true,"conclusion":"Удалить устаревший фрагмент и лишнее.","proposals":[{"id":"p1","revision":1,"outcome":"drop","text":"карточка один","reason":"устарело"},{"id":"p2","revision":1,"outcome":"drop","text":"карточка два","reason":"лишнее"}]}`, "draft", "prepared", "save", "XR-4", "--base", view.Snapshot)
	if err != nil {
		t.Fatal(raw, err)
	}
	putDoc(t, st.e.proj, "docs/tasks/drafts/XR-5.md", "# XR-5: другая запись\n")
	raw, err = cli("", "draft", "prepared", "XR-5")
	if err != nil || json.Unmarshal([]byte(raw), &view) != nil {
		t.Fatalf("second source: %s %v", raw, err)
	}
	raw, err = cli(`{"complete":true,"conclusion":"Удалить лишнее из другой записи.","proposals":[{"id":"p3","revision":1,"outcome":"drop","text":"карточка третья","reason":"лишнее"}]}`, "draft", "prepared", "save", "XR-5", "--base", view.Snapshot)
	if err != nil {
		t.Fatal(raw, err)
	}
	publish := func(which string) error {
		args := []string{"draft", "prepared", "ask", "XR-4"}
		if which == "both" {
			args = append(args, "--also", "XR-5")
		}
		if which == "second" {
			args[3] = "XR-5"
		}
		out, err := cli("", args...)
		if err != nil {
			return fmt.Errorf("%s: %w", out, err)
		}
		return nil
	}
	if err = publish("both"); err != nil {
		t.Fatal(err)
	}
	bin := buildDashboard(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_, port, _ := net.SplitHostPort(address)
	listener.Close()
	cfg := "root = " + filepath.Dir(st.e.proj) + "\naddr = 127.0.0.1\nport = " + port + "\ntoken = test-token\n"
	if err = os.WriteFile(filepath.Join(st.e.home, ".devkit/dashboard.local"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	writeScript(t, st.e.bin, "taskctl", "exec '"+strings.ReplaceAll(st.bin, "'", "'\\''")+"' \"$@\"")
	log, err := os.Create(filepath.Join(t.TempDir(), "dashboard.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	server := exec.Command(bin, "serve")
	server.Dir = st.e.proj
	server.Env = os.Environ()
	server.Stdout = log
	server.Stderr = log
	startBrowserDashboard(t, server)
	base := "http://" + address
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(readFile(t, log.Name()))
		}
		time.Sleep(30 * time.Millisecond)
	}
	target, _ := url.Parse(base)
	proxy := httputil.NewSingleHostReverseProxy(target)
	mux := http.NewServeMux()
	mux.HandleFunc("/__delivery", func(w http.ResponseWriter, r *http.Request) {
		path := chat.Path(st.e.proj, chat.TaskName("XR-4"))
		switch r.URL.Query().Get("mode") {
		case "break":
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				http.Error(w, err.Error(), 500)
				return
			}
			if err := os.Mkdir(path, 0700); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		case "restore":
			if err := os.Remove(path); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			// Применённый ответ снимает признак сам, к повтору сценария
			// файла уже может не быть.
			if err := os.Remove(chat.AskPath(st.e.proj, chat.TaskName("XR-4"))); err != nil && !os.IsNotExist(err) {
				http.Error(w, err.Error(), 500)
				return
			}
		default:
			http.Error(w, "mode", 400)
		}
	})
	mux.HandleFunc("/__proposal", func(w http.ResponseWriter, r *http.Request) {
		if which := r.URL.Query().Get("fresh"); which != "" {
			if err := publish(which); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
		}
		id := r.URL.Query().Get("id")
		if id == "" {
			id = "XR-4"
		}
		if id != "XR-4" && id != "XR-5" {
			http.Error(w, "id", 400)
			return
		}
		out, err := cli("", "draft", "prepared", id)
		if err != nil {
			http.Error(w, out, 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, out)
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
	probe := exec.Command(node, "testdata/proposal_browser.mjs", px.URL, chrome, "test-token", scenarioPanelSID)
	probe.Env = os.Environ()
	var stderr bytes.Buffer
	probe.Stderr = &stderr
	out, err := probe.Output()
	if err != nil {
		t.Fatalf("browser: %v\n%s\n%s\nserver: %s", err, out, &stderr, readFile(t, log.Name()))
	}
	var result struct {
		CleanDelivery bool `json:"cleanDelivery"`
		NetworkRetry  bool `json:"networkRetry"`
		Unknown       bool `json:"unknown"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("не удалось прочитать итог браузерного сценария: %v\n%s\n%s", err, out, &stderr)
	}
	if !result.CleanDelivery || !result.NetworkRetry || !result.Unknown {
		t.Fatalf("браузерный сценарий не подтвердил доставку, повтор и неизвестный исход: %s\n%s", out, &stderr)
	}
	t.Logf("%s", out)
}
