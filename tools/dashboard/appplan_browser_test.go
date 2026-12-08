package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAppPlanBrowser(t *testing.T) {
	e, client := appEnv(t)
	checkAppPlanBrowser(t, e, client)
}

func TestAppPlanInstalledArtifact(t *testing.T) {
	e, client := appArtifactEnv(t, "")
	checkAppPlanBrowser(t, e, client)
}

func checkAppPlanBrowser(t *testing.T, e *testEnv, client *http.Client) {
	t.Helper()
	sid := appStartChat(t, e, client, "основной чат")
	other := appStartChat(t, e, client, "соседний чат")
	appWaitBusy(t, e, client, sid, false)
	appWaitBusy(t, e, client, other, false)
	native := func(id, plan string, at time.Time) error {
		path := e.s.appPlanPath(id)
		data := []byte(`{"threadId":"th-1","turnId":"turn-1","plan":` + plan + `}`)
		return writeBrowserPlan(path, data, at)
	}
	at := time.Now()
	if err := native(other, `[{"step":"План соседнего чата","status":"pending"}]`, at); err != nil {
		t.Fatal(err)
	}
	path := planPath(e.home, sid)
	advance := func(step int) error {
		switch step {
		case 1, 2:
			state := "pending"
			if step == 2 {
				if err := native(sid, `[{"step":"Устаревший пункт","status":"pending"}]`, at.Add(-time.Second)); err != nil {
					return err
				}
				state = "in_progress"
			}
			plan := fmt.Sprintf(`[{"text":"Снять показания","state":%q},{"text":"Сверить сумму","state":"pending"}]`, state)
			return writeBrowserPlan(path, []byte(plan), at)
		case 3, 4:
			state := "inProgress"
			if step == 4 {
				state = "completed"
			}
			plan := fmt.Sprintf(`[{"step":"Снять показания","status":"completed"},{"step":"Сверить сумму","status":%q}]`, state)
			return native(sid, plan, at.Add(time.Second))
		default:
			return fmt.Errorf("неизвестный шаг %d", step)
		}
	}
	runAppPlanBrowser(t, e, sid, other, advance)
}

func writeBrowserPlan(path string, data []byte, at time.Time) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".plan-stand-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chtimes(f.Name(), at, at); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func runAppPlanBrowser(t *testing.T, e *testEnv, sid, other string, advance func(int) error) {
	t.Helper()
	chrome := findChrome()
	if chrome == "" {
		t.Fatal("для проверки кружка нужен Chromium")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	if !needPlaywright(t, node) {
		t.Fatal("для проверки кружка нужен playwright")
	}
	backend, err := url.Parse(e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__app_plan_advance/{step}", func(w http.ResponseWriter, r *http.Request) {
		step, err := strconv.Atoi(r.PathValue("step"))
		if err == nil {
			err = advance(step)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", httputil.NewSingleHostReverseProxy(backend))
	stand := httptest.NewServer(mux)
	defer stand.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/appplan_browser.mjs", stand.URL, chrome, e.cfg.Token, sid, other)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("кружок плана в Chromium: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}
