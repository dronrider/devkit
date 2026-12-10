package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildQuotaTestAgentctl(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agentctl")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	build.Dir = "../agentctl"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка agentctl: %v\n%s", err, out)
	}
	return bin
}

func TestQuotaRecoveryWhileOrdinaryRefreshRuns(t *testing.T) {
	bin := buildQuotaTestAgentctl(t)
	for _, tc := range []struct{ name, dir string }{
		{"обычный путь", "kit"},
		{"перенос строки", "kit\narchive"},
		{"длинный путь", strings.Repeat("kit", 65)},
		{"разделитель в пути", "kit отказал (архив): старый"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testQuotaRecovery(t, bin, filepath.Join(t.TempDir(), tc.dir), tc.dir == "kit")
		})
	}
}

func testQuotaRecovery(t *testing.T, bin, kit string, testDeadline bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("DEVKIT_DASH_HOME", home)
	t.Setenv("DEVKIT_HOME", kit)
	swapClientHome(t, home)
	s := newServer(&Config{Home: home}, os.DirFS("static"), nil)
	var logMu sync.Mutex
	var log strings.Builder
	s.logf = func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(&log, format+"\n", args...)
	}
	root := filepath.Join(kit, "kit", "harness")
	if err := os.MkdirAll(filepath.Join(root, "snap"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const profile = `[detect]
env = "QUOTA_TEST"
value = "1"
bin = "stub"
[rules]
mode = "embed"
[delegate]
mode = "native"
[hooks]
[quota]
snap = "script"
buckets = ["week_all"]
required = "week_all"
spend_mini = ["week_all"]
spend_base = ["week_all"]
spend_pro = ["week_all"]
spend_max = ["week_all"]
`
	for _, name := range []string{"codex", "other"} {
		write(filepath.Join(root, name+".toml"), profile+"script = \"snap/"+name+"\"\n")
	}
	now := time.Now()
	snapshot := func(at time.Time, used int) string {
		return fmt.Sprintf("taken = %s\nweek_all = %d%%\n", at.Format(quotaTimeLayout), used)
	}
	writeQuota(t, home, "codex", snapshot(now.Add(-10*time.Minute), 12))
	writeQuota(t, home, "other", snapshot(now.Add(-2*time.Hour), 16))
	write(filepath.Join(home, ".devkit", "harness.local"), "default = \"other\"\nenabled = [\"codex\", \"other\"]\n")
	writeScript(t, filepath.Join(root, "snap"), "codex", `
[ ! -e "$HOME/fail-silently" ] || exit 1
if [ ! -e "$HOME/recover" ]; then
    echo 'источник Codex недоступен' >&2
    echo 'подробности источника Codex' >&2
    exit 1
fi
printf '%s' '`+snapshot(now, 24)+`'
`)
	writeScript(t, filepath.Join(root, "snap"), "other", `
if [ -e "$HOME/other-recover" ]; then
    printf '%s' '`+snapshot(now, 20)+`'
    exit 0
fi
if [ -e "$HOME/recover" ]; then
    : > "$HOME/other-started"
    for attempt in $(seq 300); do
        [ ! -e "$HOME/release" ] || break
        sleep 0.05
    done
fi
echo 'соседний источник недоступен' >&2
exit 1
`)
	read := func() QuotaView {
		t.Helper()
		response := httptest.NewRecorder()
		s.handleQuota(response, httptest.NewRequest(http.MethodGet, "/api/quota", nil))
		var view QuotaView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	s.quotaRefresh(bin)
	first := read()
	if first.Fail == nil || len(first.Harnesses) != 2 || first.Harnesses[0].Buckets[0].Used != 12 {
		t.Fatalf("после первого тика ждали 12%% и оба отказа: %+v, %+v", first.Harnesses, first.Fail)
	}
	reasons := strings.Split(first.Fail.Detail, "\n")
	if len(reasons) != 2 || reasons[0] != "харнес codex: источник Codex недоступен" ||
		reasons[1] != "харнес other: соседний источник недоступен" {
		t.Fatalf("после первого тика ждали разные причины отказа: %q", first.Fail.Detail)
	}
	for _, want := range []string{filepath.Join(root, "snap", "codex"), filepath.Join(root, "snap", "other"),
		"exit status 1", "подробности источника Codex"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("в журнале тика нет %q: %s", want, &log)
		}
	}
	write(filepath.Join(home, "recover"), "")
	release := filepath.Join(home, "release")
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.quotaRefresh(bin)
	}()
	t.Cleanup(func() {
		write(release, "")
		<-done
	})
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	check := time.NewTicker(10 * time.Millisecond)
	defer check.Stop()
	var during QuotaView
recovered:
	for {
		select {
		case <-check.C:
			during = read()
			if _, err := os.Stat(filepath.Join(home, "other-started")); err == nil &&
				len(during.Harnesses) == 2 && during.Harnesses[0].Buckets[0].Used == 24 &&
				during.Fail != nil && during.Fail.Detail == reasons[1] {
				break recovered
			}
		case <-done:
			t.Fatal("тик завершился до освобождения соседнего съёмщика")
		case <-deadline.C:
			t.Fatalf("во время соседнего съёма ждали 24%% и только отказ соседа: %+v, %+v", during.Harnesses, during.Fail)
		}
	}
	write(release, "")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("соседний съёмщик не завершился после снятия барьера")
	}
	if after := read(); after.Fail == nil || after.Fail.Detail != reasons[1] ||
		after.Harnesses[0].Buckets[0].Used != 24 {
		t.Fatalf("после тика ждали 24%% и отказ соседа: %+v, %+v", after.Harnesses, after.Fail)
	}
	write(filepath.Join(home, "other-recover"), "")
	s.quotaRefresh(bin)
	if last := read(); last.Fail != nil || last.Harnesses[1].Buckets[0].Used != 20 {
		t.Fatalf("после восстановления соседа ждали 20%% без отказа: %+v, %+v", last.Harnesses, last.Fail)
	}
	write(filepath.Join(home, "fail-silently"), "")
	s.quotaRefresh(bin)
	if silent := read(); silent.Fail == nil || silent.Fail.Detail != "харнес codex: причины в stderr нет" ||
		silent.Harnesses[0].Buckets[0].Used != 24 {
		t.Fatalf("после отказа без stderr ждали 24%% и запасную причину: %+v, %+v", silent.Harnesses, silent.Fail)
	}

	codexScript := filepath.Join(root, "snap", "codex")
	if err := os.Remove(codexScript); err != nil {
		t.Fatal(err)
	}
	write(codexScript, "#!/bin/sh\nexit 1\n")
	writeQuota(t, home, "other", snapshot(now.Add(-2*time.Hour), 20))
	if err := os.Remove(filepath.Join(home, "other-recover")); err != nil {
		t.Fatal(err)
	}
	s.quotaRefresh(bin)
	denied := read()
	wantDenied := "харнес codex: permission denied\nхарнес other: соседний источник недоступен"
	if denied.Fail == nil || denied.Fail.Detail != wantDenied ||
		denied.Harnesses[0].Buckets[0].Used != 24 || denied.Harnesses[1].Buckets[0].Used != 20 {
		t.Fatalf("после запрета запуска ждали прежние снимки и оба отказа: %+v, %+v", denied.Harnesses, denied.Fail)
	}

	if err := os.Remove(codexScript); err != nil {
		t.Fatal(err)
	}
	log.Reset()
	s.quotaRefresh(bin)
	missing := read()
	wantMissing := "харнес codex: файл съёмщика недоступен: no such file or directory\nхарнес other: соседний источник недоступен"
	if missing.Fail == nil || missing.Fail.Detail != wantMissing ||
		missing.Harnesses[0].Buckets[0].Used != 24 || missing.Harnesses[1].Buckets[0].Used != 20 {
		t.Fatalf("после удаления съёмщика ждали прежние снимки и оба отказа: %+v, %+v", missing.Harnesses, missing.Fail)
	}
	if !strings.Contains(log.String(), codexScript) {
		t.Fatalf("в журнале нет пути отсутствующего съёмщика: %s", &log)
	}

	log.Reset()
	s.quotaRefresh(bin)
	if log.Len() != 0 {
		t.Fatalf("повтор того же отказа записан: %s", &log)
	}
	const nextScript = "snap/codex-moved"
	write(filepath.Join(root, "codex.toml"), profile+"script = \""+nextScript+"\"\n")
	s.quotaRefresh(bin)
	if !strings.Contains(log.String(), filepath.Join(root, nextScript)) {
		t.Fatalf("в журнале нет нового пути отсутствующего съёмщика: %s", &log)
	}
	if afterMove := read(); afterMove.Fail == nil || afterMove.Fail.Detail != wantMissing {
		t.Fatalf("после смены пути ожидалась та же причина: %+v", afterMove.Fail)
	}

	longFailure := func(marker string) {
		t.Helper()
		padding := strings.Repeat("line-payload ", 3200)
		writeScript(t, filepath.Join(root, "snap"), "codex-moved",
			"printf '%s\\n' 'источник Codex недоступен' '"+padding+"' '"+marker+"' '"+padding+"' >&2\nexit 1\n")
		log.Reset()
		s.quotaRefresh(bin)
		if view := read(); view.Fail == nil || view.Fail.Detail != strings.Join(reasons, "\n") {
			t.Fatalf("после длинного stderr ожидались обе краткие причины: %+v", view.Fail)
		}
	}
	for _, marker := range []string{"LONG-STDERR-FIRST", "LONG-STDERR-SECOND"} {
		longFailure(marker)
		if !strings.Contains(log.String(), marker) {
			t.Errorf("журнал потерял строку %q в середине stderr", marker)
		}
	}
	longFailure("LONG-STDERR-SECOND")
	if log.Len() != 0 {
		t.Fatal("повтор длинного stderr записан в журнал")
	}

	if !testDeadline {
		return
	}
	write(filepath.Join(home, ".devkit", "harness.local"), "default = \"other\"\nenabled = [\"codex\", \"other\", \"stall\"]\n")
	write(filepath.Join(root, "stall.toml"), profile+"script = \"snap/stall\"\n")
	writeScript(t, filepath.Join(root, "snap"), "other", "echo 'отказ до таймаута' >&2\nexit 1\n")
	writeQuota(t, home, "stall", snapshot(now.Add(-2*time.Hour), 18))
	writeScript(t, filepath.Join(root, "snap"), "stall", `
printf '%s\n' 'диагностика отменённого съёмщика' >&2
: > "$HOME/stall-started"
exec sleep 30
`)
	ctx, cancel := context.WithCancelCause(t.Context())
	was := quotaRefreshRun
	t.Cleanup(func() { quotaRefreshRun = was })
	quotaRefreshRun = func(dir, bin string, part quotaRefreshPart) (string, string, error) {
		if part == quotaOrdinary {
			return runQuotaRefresh(ctx, dir, bin, part, 30*time.Second)
		}
		return was(dir, bin, part)
	}
	log.Reset()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.quotaRefresh(bin)
	}()
	t.Cleanup(func() {
		cancel(context.DeadlineExceeded)
		<-finished
	})
	ready := filepath.Join(home, "stall-started")
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	watchdog := time.NewTimer(20 * time.Second)
	defer watchdog.Stop()
waitForStall:
	for {
		select {
		case <-tick.C:
			if _, err := os.Stat(ready); err == nil {
				cancel(context.DeadlineExceeded)
				break waitForStall
			}
		case <-finished:
			t.Fatal("тик завершился до готовности второго съёмщика")
		case <-watchdog.C:
			t.Fatal("второй съёмщик не сообщил о готовности")
		}
	}
	select {
	case <-finished:
	case <-watchdog.C:
		t.Fatal("тик не завершился после отмены")
	}

	after := read()
	const confirmed = "харнес other: отказ до таймаута"
	const timeout = "снят по сроку"
	if after.Fail == nil || !strings.Contains(after.Fail.Detail, timeout) ||
		!strings.Contains(after.Fail.Detail, confirmed) ||
		len(after.Harnesses) != 3 || after.Harnesses[0].Buckets[0].Used != 24 ||
		after.Harnesses[1].Buckets[0].Used != 20 || after.Harnesses[2].Buckets[0].Used != 18 {
		t.Errorf("после таймаута ожидались таймаут, подтверждённый отказ и прежние снимки: %+v, %+v", after.Fail, after.Harnesses)
	}
	for _, want := range []string{timeout, "отказ до таймаута", "диагностика отменённого съёмщика"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("журнал потерял %q", want)
		}
	}
}

func TestQuotaPanelFailureWithFallback(t *testing.T) {
	bin := buildQuotaTestAgentctl(t)
	for _, cache := range []string{"missing", "stale", "fresh", "older", "future", "blocked", "blocked-older"} {
		t.Run(cache, func(t *testing.T) {
			home, kit, stub := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("DEVKIT_DASH_HOME", home)
			t.Setenv("DEVKIT_HOME", kit)
			t.Setenv("PATH", stub+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("PANEL_TEST_DIR", stub)
			swapClientHome(t, home)
			write := func(path, data string, mode os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(kit, "kit/harness/claude.toml"), `[detect]
env = "QUOTA_TEST"
value = "1"
bin = "claude"
[rules]
mode = "embed"
[delegate]
mode = "native"
[hooks]
[quota]
snap = "usage-pane"
buckets = ["week_all"]
required = "week_all"
spend_mini = ["week_all"]
spend_base = ["week_all"]
spend_pro = ["week_all"]
spend_max = ["week_all"]
`, 0o644)
			write(filepath.Join(home, ".devkit/harness.local"), "default = \"claude\"\nenabled = [\"claude\"]\n", 0o644)
			now := time.Now()
			previous := now.Add(-4 * time.Hour)
			if cache == "future" {
				previous = now.Add(time.Hour)
			}
			writeQuota(t, home, "claude", fmt.Sprintf("taken = %s\nweek_all = 12%%\n", previous.Format(quotaTimeLayout)))
			var cacheFetched time.Time
			if cache != "missing" {
				cacheFetched = now.Add(-3 * time.Hour)
				if cache == "older" || cache == "blocked-older" {
					cacheFetched = now.Add(-5 * time.Hour)
				}
				if cache == "fresh" {
					cacheFetched = now.Add(-time.Minute)
				}
				write(filepath.Join(home, ".claude.json"), fmt.Sprintf(`{"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{"limits":[{"kind":"weekly_all","percent":18,"resets_at":%q}]}}}`, cacheFetched.UnixMilli(), now.Add(24*time.Hour).Format(time.RFC3339)), 0o644)
			}
			if cache == "blocked" || cache == "blocked-older" {
				quotaDir := filepath.Join(home, ".devkit", "quota")
				if err := os.Chmod(quotaDir, 0o555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(quotaDir, 0o755) })
				if probe, err := os.CreateTemp(quotaDir, "writable"); err == nil {
					probe.Close()
					os.Remove(probe.Name())
					t.Skip("запись доступна в каталоге без права записи")
				}
			}

			ready, err := os.ReadFile("../agentctl/testdata/pane-ready.txt")
			if err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(stub, "ready"), string(ready), 0o644)
			write(filepath.Join(stub, "claude"), "#!/bin/sh\nexit 0\n", 0o755)
			write(filepath.Join(stub, "tmux"), `#!/bin/sh
case "$1" in
  send-keys)
    for key do
      case "$key" in
        -l) : > "$PANEL_TEST_DIR/typed";;
        Enter) : > "$PANEL_TEST_DIR/entered";;
        r)
          : > "$PANEL_TEST_DIR/retried"
          echo 'DK1802-TMUX: target disappeared' >&2
          exit 9;;
      esac
    done;;
  capture-pane)
    if [ -f "$PANEL_TEST_DIR/entered" ]; then
      case "$(cat "$PANEL_TEST_DIR/captures" 2>/dev/null)" in
        '') echo 1 > "$PANEL_TEST_DIR/captures";;
        *) echo 2 > "$PANEL_TEST_DIR/captures";;
      esac
      echo 'Usage endpoint is rate limited'
    else
      cat "$PANEL_TEST_DIR/ready"
      if [ -f "$PANEL_TEST_DIR/typed" ]; then echo /usage; fi
    fi;;
esac
exit 0
`, 0o755)
			s := newServer(&Config{Home: home}, os.DirFS("static"), nil)
			logs := make(chan string, 10)
			s.logf = func(format string, args ...any) { logs <- fmt.Sprintf(format, args...) }
			s.quotaRefresh(bin)
			close(logs)
			var log strings.Builder
			for line := range logs {
				fmt.Fprintln(&log, line)
			}
			response := httptest.NewRecorder()
			s.handleQuota(response, httptest.NewRequest(http.MethodGet, "/api/quota", nil))
			var view QuotaView
			if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			if len(view.Harnesses) != 1 || len(view.Harnesses[0].Buckets) < 1 {
				t.Fatalf("неожиданный ответ API: %s / %s", response.Body, &log)
			}
			used := view.Harnesses[0].Buckets[0].Used
			if cache == "fresh" {
				if used != 18 || view.Fail != nil || view.Harnesses[0].Stale ||
					view.Harnesses[0].Taken != cacheFetched.Format(quotaTimeLayout) {
					t.Fatalf("свежий кеш должен стать снимком без отказа: %d, %+v", used, view.Fail)
				}
				if _, err := os.Stat(filepath.Join(stub, "entered")); !os.IsNotExist(err) {
					t.Fatalf("со свежим кешем открылась панель: %v", err)
				}
				return
			}
			frames, err := os.ReadFile(filepath.Join(stub, "captures"))
			if err != nil || string(frames) != "2\n" {
				t.Fatalf("ждали два отказных кадра: %q, %v", frames, err)
			}
			if _, err := os.Stat(filepath.Join(stub, "retried")); err != nil {
				t.Fatal(err)
			}
			stage := "не удалось повторить запрос панели /usage"
			want := 12
			wantTaken := previous
			if cache == "stale" || cache == "future" {
				want = 18
				wantTaken = cacheFetched
			}
			if cache == "blocked" || cache == "blocked-older" {
				writeFailure := "не удалось записать резервный снимок"
				if cache == "blocked-older" {
					writeFailure = "не удалось записать прежний снимок"
				}
				stage += ", затем " + writeFailure
				if !strings.Contains(log.String(), "permission denied") || !strings.Contains(log.String(), writeFailure) {
					t.Error("журнал потерял причину отказа записи")
				}
			}
			if used != want || !view.Harnesses[0].Stale || view.Harnesses[0].Taken != wantTaken.Format(quotaTimeLayout) || view.Fail == nil || view.Fail.Detail != "харнес claude: "+stage || !strings.Contains(log.String(), "DK1802-TMUX:") {
				t.Fatalf("снимок %d%% от %s, ждали %d%% от %s. Отказ API %+v, ждали этап %q. Журнал %s",
					used, view.Harnesses[0].Taken, want, wantTaken.Format(quotaTimeLayout), view.Fail, stage, &log)
			}
		})
	}
}
