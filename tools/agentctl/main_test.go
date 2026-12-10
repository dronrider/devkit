package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/quotareport"
)

func TestSpendPeekPreservesGoalCarrier(t *testing.T) {
	home := t.TempDir()
	root := writeBoard(t)
	goalFile(t, root, "T-100", goalText("бюджет: week_all <= 25\n", ""))
	watchRegisterRoot := filepath.Join(home, ".devkit", "goals")
	if err := os.MkdirAll(watchRegisterRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(watchRegisterRoot, "T-100-"+watchSlug(root)+".watch")
	want := "goal = T-100\nsession = original\nmarker = over\nseen = 2026-08-07T12:00:00\n"
	if err := os.WriteFile(entry, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".", "-C", root, "spend", "--goal", "docs/tasks/T-100.md", "--peek")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "gate: ok\n") {
		t.Fatalf("spend --peek: %v\n%s", err, out)
	}
	got, err := os.ReadFile(entry)
	if err != nil || string(got) != want {
		t.Fatalf("опрос изменил носителя: %v\n%s", err, got)
	}
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("go", "run", ".", "-C", root, "spend", "--goal", "docs/tasks/T-100.md", "--peek")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("повторный опрос: %v\n%s", err, out)
	}
	if entries := watchEntries(t, home); len(entries) != 0 {
		t.Fatalf("опрос создал запись носителя: %v", entries)
	}
	cmd = exec.Command("go", "run", ".", "-C", root, "spend", "--goal", "docs/tasks/T-100.md", "--peek", "--record")
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "вместе не работают") {
		t.Fatalf("опрос с записью не отклонён: %v\n%s", err, out)
	}
}

func TestGlobalDirParse(t *testing.T) {
	cases := []struct {
		args []string
		dir  string
		rest string
	}{
		{[]string{"pick", "T-001"}, "", "pick T-001"},
		{[]string{"-C", "/tmp/x", "pick", "T-001"}, "/tmp/x", "pick T-001"},
		{[]string{"-C=/tmp/x", "pick", "T-001"}, "/tmp/x", "pick T-001"},
	}
	for _, c := range cases {
		dir, rest, err := globalDir(c.args)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		if dir != c.dir || strings.Join(rest, " ") != c.rest {
			t.Fatalf("%v: dir=%q rest=%q", c.args, dir, rest)
		}
	}
	if _, _, err := globalDir([]string{"-C"}); err == nil {
		t.Fatal("жду ошибку на -C без значения")
	}
}

// TestRunLog: запуск оставляет строку в журнале .devkit/log, без директории
// .devkit журнал не заводится.
func TestRunLog(t *testing.T) {
	root := writeBoard(t)
	if err := os.Mkdir(filepath.Join(root, ".devkit"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "run", ".", "-C", root, "pick", "T-001").CombinedOutput(); err != nil {
		t.Fatalf("pick: %v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(root, ".devkit", "log"))
	if err != nil {
		t.Fatalf("журнал не записан: %v", err)
	}
	if !strings.Contains(string(data), "\tagentctl\tpick\t0\tуспех\n") {
		t.Fatalf("строки журнала: %q", data)
	}

	root2 := writeBoard(t)
	if out, err := exec.Command("go", "run", ".", "-C", root2, "pick", "T-001").CombinedOutput(); err != nil {
		t.Fatalf("pick без .devkit: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root2, ".devkit", "log")); err == nil {
		t.Fatal("журнал не должен заводиться без .devkit")
	}
}

// TestHelpAfterSubcommand: -h/--help работает у подкоманды до поиска корня
// и доски, как у соседних инструментов.
func TestHelpAfterSubcommand(t *testing.T) {
	for _, args := range [][]string{
		{"pick", "--help"},
		{"pick", "-h"},
	} {
		out, err := exec.Command("go", append([]string{"run", "."}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: справка по подкоманде упала: %v\n%s", args, err, out)
		}
		if !strings.Contains(string(out), "agentctl: выбор исполнителя") {
			t.Fatalf("%v: вместо справки: %s", args, out)
		}
	}
}

// TestOldSixColumnBoard: доска без колонки «Цена» не превращается в «нет на
// доске», цена трактуется как неоценённая.
func TestOldSixColumnBoard(t *testing.T) {
	isolateQuota(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `# x

## Backlog

| ID | Задача | Тип | P | R | Ссылка |
|---|---|---|---|---|---|
| T-001 | старый формат | task | P3 | 6 (0+3+1+0+2) | - |
`
	if err := os.WriteFile(filepath.Join(root, "docs", "TASKS.md"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := cmdPick(root, "T-001", roleExec, "")
	if err != nil {
		t.Fatalf("pick на 6-колоночной доске: %v", err)
	}
	if !strings.HasPrefix(out, "model: opus") || !strings.Contains(out, "не оценена") {
		t.Fatalf("жду opus с пометкой про цену, получил %q", out)
	}
}

// TestQuotaWithoutSpec: команды quota читают и пишут снимок, и без объявления
// квоты им работать не с чем, поэтому тут честный отказ, а не прочерк с хвостом,
// как у pick. Гоняется процессом: развилка живёт в main, и из библиотечного
// вызова её не видно, а без неё в q.read() уходил бы nil, то есть паника вместо
// причины.
func TestQuotaWithoutSpec(t *testing.T) {
	home := t.TempDir()
	// Профиль сегодняшнего харнеса с пустой секцией [quota]: резолв прежний,
	// снимать остаток нечем.
	dk := t.TempDir()
	writeFile(t, dk, "kit/harness/claude-code.toml", "[detect]\nenv = \"CLAUDECODE\"\nvalue = \"1\"\nbin = \"claude\"\n\n"+
		"[rules]\nmode = \"embed\"\n\n[delegate]\nmode = \"native\"\n\n[hooks]\n\n[quota]\n")

	cases := []struct {
		name    string
		machine string
		want    string
	}{
		{"пустая секция quota", "", "секция [quota] пуста"},
		{"харнес не определён", "enabled = []\n", "харнес не определён"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			machine := filepath.Join(home, ".devkit", "harness.local")
			if c.machine == "" {
				os.Remove(machine)
			} else {
				writeFile(t, home, ".devkit/harness.local", c.machine)
			}
			for _, args := range [][]string{{"quota"}, {"quota", "refresh"}} {
				cmd := exec.Command("go", append([]string{"run", "."}, args...)...)
				cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+dk, "DEVKIT_HARNESS=")
				out, err := cmd.CombinedOutput()
				if err == nil {
					t.Fatalf("%v: команда без объявления квоты завершилась успехом:\n%s", args, out)
				}
				if code := cmd.ProcessState.ExitCode(); code != 1 {
					t.Fatalf("%v: код возврата %d при выводе:\n%s", args, code, out)
				}
				if strings.Contains(string(out), "panic") {
					t.Fatalf("%v: вместо причины паника:\n%s", args, out)
				}
				if !strings.HasPrefix(string(out), "ошибка: ") || !strings.Contains(string(out), c.want) {
					t.Fatalf("%v: причина отказа не человеческая:\n%s", args, out)
				}
			}
		})
	}
}

func TestQuotaDashboardCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentctl")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("сборка бинаря: %v\n%s", err, out)
	}
	const profile = `[detect]
env = "QUOTA_CLI_TEST"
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
	const rendezvous = `
: > "$HOME/$DEVKIT_HARNESS.started"
for attempt in $(seq 100); do
    [ -f "$HOME/$1.started" ] && break
    sleep 0.05
done
[ -f "$HOME/$1.started" ] || { echo 'соседний съём не начался' >&2; exit 1; }
`
	for _, tc := range []struct {
		name, enabled, codex, other, want string
	}{
		{"Codex первым", `"codex", "other"`, "set -- other\n" + rendezvous, "set -- codex\n" + rendezvous, "снято 2"},
		{"Codex вторым", `"other", "codex"`, "set -- other\n" + rendezvous, "set -- codex\n" + rendezvous, "снято 2"},
		{"отказ Codex", `"codex", "other"`, "echo 'источник Codex недоступен' >&2\nexit 1\n", "", "источник Codex недоступен"},
		{"Codex выключен", `"other"`, "exit 1\n", "", "снято 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, dk := t.TempDir(), t.TempDir()
			root := filepath.Join(dk, "kit", "harness")
			for _, name := range []string{"codex", "other"} {
				writeFile(t, root, name+".toml", profile+"script = \"snap/"+name+".sh\"\n")
			}
			writeFile(t, home, ".devkit/harness.local", "default = \"other\"\nenabled = ["+tc.enabled+"]\n")
			now := time.Now()
			newSnap := "taken = " + at(now) + "\nweek_all = 24%\n"
			for name, script := range map[string]string{"codex": tc.codex, "other": tc.other} {
				p := writeFile(t, root, "snap/"+name+".sh", "#!/bin/sh\n"+script+"printf '%s' '"+newSnap+"'\n")
				if err := os.Chmod(p, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			initial := "taken = " + at(now.Add(-10*time.Minute)) + "\nweek_all = 12%\n"
			codex := writeFile(t, home, ".devkit/quota/codex.local", initial)
			other := writeFile(t, home, ".devkit/quota/other.local", "taken = "+at(now.Add(-2*time.Hour))+"\nweek_all = 16%\n")
			run := func(args ...string) (string, error) {
				cmd := exec.Command(bin, args...)
				cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+dk, "DEVKIT_HARNESS=", "PATH=/usr/bin:/bin")
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			out, err := run("quota", "refresh", "--all", "--if-stale", "--dashboard")
			refused := tc.name == "отказ Codex"
			if (err != nil) != refused || !strings.Contains(out, tc.want) {
				t.Fatalf("тик: %v\n%s", err, out)
			}
			if tc.name == "Codex выключен" {
				out, err := run("quota", "refresh", "--all", "--if-stale", "--dashboard", "--dashboard-part=frequent")
				if err != nil || !strings.Contains(out, "подписок 0") {
					t.Fatalf("часть тика без Codex: %v\n%s", err, out)
				}
			}
			wantCodex := newSnap
			if refused || tc.name == "Codex выключен" {
				wantCodex = initial
			}
			for path, want := range map[string]string{codex: wantCodex, other: newSnap} {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Errorf("снимок %s: %q, %v, ждали %q", path, got, err, want)
				}
			}
		})
	}

	t.Run("границы флагов", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, home, ".devkit/harness.local", "default = \"codex\"\nenabled = [\"codex\"]\n")
		writeFile(t, home, ".devkit/quota/codex.local", "taken = "+at(time.Now())+"\nweek_all = 12%\n")
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"quota", "refresh", "--all", "--if-stale", "--always-refresh", "codxe"}, "flag provided but not defined: -always-refresh"},
			{[]string{"quota", "--always-refresh="}, "flag provided but not defined: -always-refresh"},
			{[]string{"quota", "--dashboard"}, "--dashboard идёт вместе с refresh --all --if-stale"},
			{[]string{"quota", "refresh", "--all", "--if-stale", "--dashboard-part=ordinary"}, "--dashboard-part идёт вместе с --dashboard"},
			{[]string{"quota", "refresh", "--all", "--if-stale", "--dashboard", "--dashboard-part="}, "неизвестная часть тика"},
			{[]string{"quota", "refresh", "--all", "--if-stale", "--dashboard", "--dashboard-json"}, "--dashboard-json идёт вместе с --dashboard-part"},
		} {
			cmd := exec.Command(bin, tc.args...)
			cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+repoRoot(t))
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), tc.want) {
				t.Errorf("%v: %v\n%s", tc.args, err, out)
			}
		}
	})

	t.Run("отмена освобождает замок", func(t *testing.T) {
		home, dk := t.TempDir(), t.TempDir()
		root := filepath.Join(dk, "kit", "harness")
		writeFile(t, root, "codex.toml", profile+"script = \"snap/codex.sh\"\n")
		writeFile(t, home, ".devkit/harness.local", "default = \"codex\"\nenabled = [\"codex\"]\n")
		now := time.Now()
		initial := "taken = " + at(now.Add(-10*time.Minute)) + "\nweek_all = 12%\n"
		updated := "taken = " + at(now) + "\nweek_all = 24%\n"
		snapshot := writeFile(t, home, ".devkit/quota/codex.local", initial)
		pipe := filepath.Join(home, "child.pipe")
		if err := syscall.Mkfifo(pipe, 0o600); err != nil {
			t.Fatal(err)
		}
		reader, err := syscall.Open(pipe, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer syscall.Close(reader)
		writer, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer writer.Close()
		script := writeFile(t, root, "snap/codex.sh", `#!/bin/sh
if [ ! -f "$HOME/child.pid" ]; then
    (printf .; exec sleep 60) > "$HOME/child.pipe" &
    printf '%s\n' "$!" > "$HOME/child.pid"
    wait
fi
printf '%s' '`+updated+`'
`)
		if err := os.Chmod(script, 0o755); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tick := func() *exec.Cmd {
			cmd := exec.CommandContext(ctx, bin, "quota", "refresh", "--all", "--if-stale", "--dashboard")
			cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+dk, "DEVKIT_HARNESS=", "PATH=/usr/bin:/bin")
			cmd.WaitDelay = time.Second
			return cmd
		}
		cmd := tick()
		cmd.Args = append(cmd.Args, "--dashboard-part=frequent", "--dashboard-json")
		var result, diagnostics bytes.Buffer
		cmd.Stdout, cmd.Stderr = &result, &diagnostics
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		var child int
		for child <= 0 {
			if data, err := os.ReadFile(filepath.Join(home, "child.pid")); err == nil {
				child, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			select {
			case err := <-done:
				t.Fatalf("тик завершился до сигнала: %v, %s", err, &diagnostics)
			case <-ctx.Done():
				<-done
				t.Fatal("съёмщик не запустил дочерний процесс")
			case <-time.After(10 * time.Millisecond):
			}
		}
		var ready [1]byte
		readPipe := func() (int, error) {
			for {
				n, err := syscall.Read(reader, ready[:])
				if err != syscall.EAGAIN && err != syscall.EINTR {
					return n, err
				}
				select {
				case <-ctx.Done():
					return 0, ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
		if n, err := readPipe(); err != nil || n != 1 || ready[0] != '.' {
			_ = syscall.Kill(child, syscall.SIGKILL)
			t.Fatalf("дочерний процесс не открыл трубу: %q, %v", ready, err)
		}
		lock, err := os.OpenFile(filepath.Join(home, ".devkit", "quota-refresh-codex.lock"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != syscall.EWOULDBLOCK {
			t.Fatalf("у запущенного съёмщика должен быть замок Codex: %v", err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err == nil || !strings.Contains(diagnostics.String(), "съём квоты отменён") {
			t.Errorf("причина отмены тика: %v, %s", err, &diagnostics)
		}
		var report quotareport.Result
		if err := json.Unmarshal(result.Bytes(), &report); err != nil || len(report.Failures) != 1 ||
			report.Failures[0].Harness != "codex" || !strings.HasPrefix(report.Failures[0].Reason, "съём квоты отменён") {
			t.Errorf("машинный отчёт об отмене: %s, %v", &result, err)
		}
		if n, err := readPipe(); n != 0 || err != nil {
			_ = syscall.Kill(child, syscall.SIGKILL)
			t.Fatalf("дочерний процесс не закрыл трубу: %v", err)
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatalf("после отмены замок должен быть свободен: %v", err)
		}
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		sameFile(t, snapshot, []byte(initial))
		if out, err := tick().CombinedOutput(); err != nil || !strings.Contains(string(out), "снято 1") {
			t.Fatalf("следующий тик: %v\n%s", err, out)
		}
		sameFile(t, snapshot, []byte(updated))
	})
}

// TestQuotaHarnessFlag: снимок второй подписки читается флагом --harness из
// чужой сессии. Активной glm-code бывает только внутри собственного подпроцесса,
// и без флага его остаток из сессии первой подписки недосягаем. Гоняется
// процессом, как TestQuotaWithoutSpec: развилка живёт в main.
func TestQuotaHarnessFlag(t *testing.T) {
	home := t.TempDir()
	writeFile(t, home, ".devkit/harness.local", `default = "claude-code"
enabled = ["claude-code", "glm-code"]

[claude-code]
mini = "haiku"
base = "sonnet"
pro = "opus"
max = "fable"

[glm-code]
home = "`+home+`"
`)
	// Профили и съёмщик берутся из репозитория: временный DEVKIT_HOME без snap/
	// проверял бы отсутствие съёмщика, а не его работу.
	cases := []struct {
		args    []string
		refused bool
		want    string
	}{
		{[]string{"quota", "--harness", "glm-code"}, false, "glm-code.local"},
		// refresh и правда зовёт съёмщика: без настроек клиента в пустом HOME он
		// честно отказывает, и в причине назван съёмщик второй подписки.
		{[]string{"quota", "refresh", "--harness", "glm-code"}, true, "glm-code.sh"},
	}
	for _, c := range cases {
		cmd := exec.Command("go", append([]string{"run", "."}, c.args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+repoRoot(t), "DEVKIT_HARNESS=")
		out, err := cmd.CombinedOutput()
		if (err != nil) != c.refused {
			t.Fatalf("%v: отказ %v при выводе:\n%s", c.args, err, out)
		}
		if strings.Contains(string(out), "claude-code") || !strings.Contains(string(out), c.want) {
			t.Fatalf("%v: флаг не привёл команду к снимку второй подписки:\n%s", c.args, out)
		}
	}
}

// TestQuotaRefreshAll: периодическому съёму (тик сторожка, демон дашборда)
// активный харнес не указ, и режим --all обходит обе подписки за один вызов
// (DK-633). Гоняется собранным бинарём с урезанным PATH: без tmux и claude
// панель первой подписки честно отказывает, а не поднимает живого клиента из
// теста. Проверяются три исхода: отказ обеих подписок не глушит друг друга и
// называет каждую, свежие снимки при --if-stale не переснимаются и не
// трогаются на диске, а занятый замок кончается тихим нулём.
func TestQuotaRefreshAll(t *testing.T) {
	home := t.TempDir()
	writeFile(t, home, ".devkit/harness.local", `default = "claude-code"
enabled = ["claude-code", "glm-code"]

[claude-code]
mini = "haiku"
base = "sonnet"
pro = "opus"
max = "fable"

[glm-code]
home = "`+home+`"
`)
	bin := filepath.Join(t.TempDir(), "agentctl")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("сборка бинаря: %v\n%s", err, out)
	}
	run := func(args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+repoRoot(t),
			"DEVKIT_HARNESS=", "PATH=/usr/bin:/bin")
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}

	out, code := run("quota", "refresh", "--all")
	if code != 1 {
		t.Fatalf("отказ обеих подписок должен кончаться кодом 1, а не %d:\n%s", code, out)
	}
	for _, part := range []string{"харнес claude-code", "харнес glm-code", "отказов 2"} {
		if !strings.Contains(out, part) {
			t.Fatalf("в разборе отказа нет %q:\n%s", part, out)
		}
	}

	taken := time.Now().Format("2006-01-02T15:04")
	claude := writeFile(t, home, ".devkit/quota/claude-code.local",
		"taken = "+taken+"\nweek_all = 10% сброс 2099-01-01T00:00\nweek_max = 5% сброс 2099-01-01T00:00\n")
	glm := writeFile(t, home, ".devkit/quota/glm-code.local",
		"taken = "+taken+"\nwindow5h_all = 0% сброс 2099-01-01T00:00\nweek_all = 7% сброс 2099-01-01T00:00\n")
	before := map[string]string{}
	for _, p := range []string{claude, glm} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		before[p] = string(data)
	}
	out, code = run("quota", "refresh", "--all", "--if-stale")
	if code != 0 {
		t.Fatalf("свежие снимки должны кончаться нулём, а не %d:\n%s", code, out)
	}
	for _, part := range []string{"свежих 2", "снято 0", "отказов 0"} {
		if !strings.Contains(out, part) {
			t.Fatalf("в счёте исходов нет %q:\n%s", part, out)
		}
	}
	for p, was := range before {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != was {
			t.Fatalf("свежий снимок %s переписан:\n%s", p, data)
		}
	}

	lock := filepath.Join(home, ".devkit", "quota-refresh.lock")
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	out, code = run("quota", "refresh", "--all")
	if code != 0 || !strings.Contains(out, "съём уже идёт") {
		t.Fatalf("занятый замок должен кончаться тихим нулём, код %d:\n%s", code, out)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("чужой замок снят: %v", err)
	}
}

// TestQuotaAllFlagGuards: --all не сочетается с --harness и без refresh не
// работает, причина в обоих случаях человеческая.
func TestQuotaAllFlagGuards(t *testing.T) {
	home := t.TempDir()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"quota", "refresh", "--all", "--harness", "glm-code"}, "--all и --harness вместе не работают"},
		{[]string{"quota", "--all"}, "--all идёт вместе с refresh"},
	}
	for _, c := range cases {
		cmd := exec.Command("go", append([]string{"run", "."}, c.args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+repoRoot(t), "DEVKIT_HARNESS=")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.want) {
			t.Fatalf("%v: жду отказ с %q, получил (%v):\n%s", c.args, c.want, err, out)
		}
	}
}

// TestQuotaStaleConfigured: порог свежести снимка настраивается строкой
// `stale = <минуты>` в ~/.devkit/quota.local (DK-633). Порог один на съём,
// корректор и подпись возраста, копий константы нет, а кривое значение валит
// команду с причиной, не съезжая молча на умолчание в 45 минут.
func TestQuotaStaleConfigured(t *testing.T) {
	home := t.TempDir()
	writeFile(t, home, ".devkit/harness.local", `default = "claude-code"
enabled = ["claude-code"]

[claude-code]
mini = "haiku"
base = "sonnet"
pro = "opus"
max = "fable"
`)
	run := func(args ...string) (string, error) {
		cmd := exec.Command("go", append([]string{"run", "."}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DEVKIT_HOME="+repoRoot(t), "DEVKIT_HARNESS=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// Прогрев: первый go run компилирует пакет, и на холодном кэше (свежий
	// worktree, ребейз) сборка идёт дольше минуты. Снимок, записанный до неё,
	// успевал состариться с 5м до 6м, и свежесть судилась по скорости
	// компиляции, а не по порогу (красный прогон на слиянии DK-642).
	run("quota")
	taken := time.Now().Add(-5 * time.Minute).Format("2006-01-02T15:04")
	writeFile(t, home, ".devkit/quota/claude-code.local",
		"taken = "+taken+"\nweek_all = 10% сброс 2099-01-01T00:00\n")

	// DK-908: свежесть проверяется фактом (нет слова «протух»), не цифрой
	// возраста. `run("quota")` сам не бесплатен: подпроцесс меряет возраст
	// собственным time.Now() в неизвестный момент после старта, и под нагрузкой
	// параллельного прогона (девять компонентов разом, находка при слиянии
	// DK-860) этот момент отодвигается на минуту и больше. Снимок,
	// записанный как пятиминутный, к проверке оказывался «возраст 6м» при том
	// же самом факте свежести, и жёсткое сравнение со строкой «возраст 5м»
	// красило зелёный код. Число минут ниже подтверждает только то, что
	// возраст вообще посчитан и не мог получиться меньше заложенных пяти,
	// а не конкретную стенную секунду.
	out, err := run("quota")
	if err != nil || strings.Contains(out, "протух") {
		t.Fatalf("пятиминутный снимок без настройки должен быть свежим (%v):\n%s", err, out)
	}
	if age := quotaAgeMinutes(t, out); age < 5 {
		t.Fatalf("возраст снимка меньше заложенных пяти минут: %dм\n%s", age, out)
	}

	writeFile(t, home, ".devkit/quota.local", "stale = 3\n")
	out, err = run("quota")
	if err != nil {
		t.Fatalf("quota с настроенным порогом: %v\n%s", err, out)
	}
	if !strings.Contains(out, "при пороге 3м") || !strings.Contains(out, "протух") {
		t.Fatalf("порог из quota.local не подействовал:\n%s", out)
	}

	writeFile(t, home, ".devkit/quota.local", "stale = сорок\n")
	out, err = run("quota")
	if err == nil {
		t.Fatalf("кривое значение stale прошло молча:\n%s", out)
	}
	for _, part := range []string{"quota.local", "минут"} {
		if !strings.Contains(out, part) {
			t.Fatalf("в причине отказа нет %q:\n%s", part, out)
		}
	}
}

// quotaAgeMinutes достаёт число минут из строки «возраст Nм» в выводе quota.
// Само число зависит от стенного времени подпроцесса и заведомо плавает под
// нагрузкой (DK-908), поэтому вызывающий тест сверяет его не с точной
// величиной, а с фактом (протух или нет) и, самое большее, с нижней границей,
// которую подмять стенным временем нельзя.
func quotaAgeMinutes(t *testing.T, out string) int {
	t.Helper()
	m := regexp.MustCompile(`возраст (\d+)м`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("в выводе нет возраста снимка:\n%s", out)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("возраст снимка не число %q: %v", m[1], err)
	}
	return n
}
