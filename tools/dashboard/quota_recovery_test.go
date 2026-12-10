package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQuotaRecoveryWhileOrdinaryRefreshRuns(t *testing.T) {
	home, kit := t.TempDir(), t.TempDir()
	bin := filepath.Join(t.TempDir(), "agentctl")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	build.Dir = "../agentctl"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка agentctl: %v\n%s", err, out)
	}
	t.Setenv("DEVKIT_DASH_HOME", home)
	t.Setenv("DEVKIT_HOME", kit)
	swapClientHome(t, home)
	s := newServer(&Config{Home: home}, os.DirFS("static"), nil)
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
if [ ! -e "$HOME/recover" ]; then
    echo 'источник Codex недоступен' >&2
    exit 1
fi
printf '%s' '`+snapshot(now, 24)+`'
`)
	writeScript(t, filepath.Join(root, "snap"), "other", `
if [ -e "$HOME/recover" ]; then
    : > "$HOME/other-started"
    for attempt in $(seq 300); do
        [ ! -e "$HOME/release" ] || break
        sleep 0.05
    done
    echo 'соседний источник недоступен' >&2
    exit 1
fi
printf '%s' '`+snapshot(now, 20)+`'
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
	if first.Fail == nil || !strings.HasPrefix(first.Fail.Detail, "харнес codex:") ||
		len(first.Harnesses) != 2 || first.Harnesses[0].Buckets[0].Used != 12 {
		t.Fatalf("после первого тика ждали 12%% и отказ Codex: %+v, %+v", first.Harnesses, first.Fail)
	}
	writeQuota(t, home, "other", snapshot(now.Add(-2*time.Hour), 20))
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
				len(during.Harnesses) == 2 && during.Harnesses[0].Buckets[0].Used == 24 && during.Fail == nil {
				break recovered
			}
		case <-done:
			t.Fatal("тик завершился до освобождения соседнего съёмщика")
		case <-deadline.C:
			t.Fatalf("во время соседнего съёма ждали 24%% без отказа Codex: %+v, %+v", during.Harnesses, during.Fail)
		}
	}
	write(release, "")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("соседний съёмщик не завершился после снятия барьера")
	}
	if after := read(); after.Fail == nil || !strings.HasPrefix(after.Fail.Detail, "харнес other:") ||
		after.Harnesses[0].Buckets[0].Used != 24 {
		t.Fatalf("после тика ждали 24%% и отказ соседа: %+v, %+v", after.Harnesses, after.Fail)
	}
}
