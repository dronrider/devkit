package gitrun

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEnvClosesPrompt: окружение вызова закрывает все вопросы, на которые в
// сессии агента некому ответить, и не теряет родительское.
func TestEnvClosesPrompt(t *testing.T) {
	t.Setenv("GIT_ASKPASS", "/usr/bin/true")
	t.Setenv("SSH_ASKPASS", "/usr/bin/true")
	env := Env([]string{"fetch"})
	for _, want := range []string{"GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=never"} {
		if !slices.Contains(env, want) {
			t.Fatalf("нет %q: %v", want, env)
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_ASKPASS=") || strings.HasPrefix(kv, "SSH_ASKPASS=") {
			t.Fatalf("помощник ввода пароля остался: %q", kv)
		}
	}
	if !slices.Contains(env, "PATH="+os.Getenv("PATH")) {
		t.Fatalf("родительское окружение потерялось: %v", env)
	}
	if slices.Contains(env, "DEVKIT_PUSH_OK=1") {
		t.Fatal("разрешение на пуш выдано не пушу")
	}
	if !slices.Contains(Env([]string{"push"}), "DEVKIT_PUSH_OK=1") {
		t.Fatal("пуш без разрешения для pre-push")
	}
}

// TestEnvKeepsSSHCommand: своя команда ssh остаётся, к ней приписывается
// пакетный режим. Затирать её нельзя, ей ходят в репозитории с особым ключом.
func TestEnvKeepsSSHCommand(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /keys/id_ed25519")
	var got string
	for _, kv := range Env([]string{"push"}) {
		if strings.HasPrefix(kv, "GIT_SSH_COMMAND=") {
			got = kv
		}
	}
	if got != "GIT_SSH_COMMAND=ssh -i /keys/id_ed25519 -o BatchMode=yes" {
		t.Fatalf("команда ssh собрана не так: %q", got)
	}
}

func TestRunKeepsRepoSSHCommand(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(fmt.Sprintf("repo=%t", configured), func(t *testing.T) {
			root := initRepo(t)
			trace := filepath.Join(t.TempDir(), "ssh-args")
			ssh := filepath.Join(t.TempDir(), "ssh command")
			write(t, ssh, "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SSH_TRACE\"\nexit 1\n")
			if err := os.Chmod(ssh, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SSH_TRACE", trace)
			t.Setenv("GIT_SSH_VARIANT", "ssh")
			t.Setenv("GIT_SSH_COMMAND", "'"+ssh+"' --key environment")
			want := "environment"
			if configured {
				gitT(t, root, "config", "core.sshCommand", "'"+ssh+"' --key repository")
				want = "repository"
			}
			_, err := Run(root, []string{"ls-remote", "ssh://git@example.invalid/repo.git"}, time.Second)
			if err == nil {
				t.Fatal("подставной ssh должен отказать")
			}
			got, err := os.ReadFile(trace)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(got), "--key\n"+want+"\n-o\nBatchMode=yes\n") {
				t.Fatalf("ключ или пакетный режим потерялись: %s", got)
			}
		})
	}
}

// TestTimeout: без переменной действует умолчание, кривое значение это громкая
// ошибка, а не молчаливый возврат к умолчанию.
func TestTimeout(t *testing.T) {
	t.Setenv(TimeoutEnv, "")
	if d, err := Timeout(); err != nil || d != DefaultTimeout {
		t.Fatalf("без переменной ждал %s: %s %v", DefaultTimeout, d, err)
	}
	t.Setenv(TimeoutEnv, "2m")
	if d, err := Timeout(); err != nil || d != 2*time.Minute {
		t.Fatalf("переменная не прочитана: %s %v", d, err)
	}
	for _, bad := range []string{"скоро", "30", "0s", "-5m"} {
		t.Setenv(TimeoutEnv, bad)
		if _, err := Timeout(); err == nil {
			t.Fatalf("кривой предел %q должен быть ошибкой", bad)
		}
	}
}

// TestRunLocal: локальная команда отдаёт вывод и не задета пределом, отказ
// git приезжает обёрнутым именем команды.
func TestRunLocal(t *testing.T) {
	root := initRepo(t)
	out, err := Run(root, []string{"rev-parse", "--abbrev-ref", "HEAD"}, time.Second)
	if err != nil || out == "" {
		t.Fatalf("локальная команда: %q %v", out, err)
	}
	if _, err := Run(root, []string{"cat-file", "-p", "неттакого"}, time.Second); err == nil ||
		!strings.Contains(err.Error(), "git cat-file") {
		t.Fatalf("отказ git не назван командой: %v", err)
	}
}

// sleepyHelper поднимает remote, который просит представиться, и помощника
// учётки, который вместо ответа спит. Так себя ведёт связка ключей macOS в
// сессии без человека. Помощник отмечается стартом: пишет свой pid в файл, имя
// которого и возвращается.
func sleepyHelper(t *testing.T, root string) string {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "helper.pid")
	helper := filepath.Join(dir, "sleepy-helper.sh")
	write(t, helper, "#!/bin/sh\necho $$ > "+pidFile+"\nsleep 600\n")
	if err := os.Chmod(helper, 0o755); err != nil {
		t.Fatal(err)
	}
	// Сервер отвечает на запрос ссылок отказом с просьбой представиться:
	// ровно на этом ответе git и зовёт помощника учётки.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="devkit"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	gitT(t, root, "remote", "add", "origin", srv.URL+"/repo.git")
	gitT(t, root, "config", "credential.helper", helper)
	return pidFile
}

// waitFile ждёт отметки о старте помощника. Опрос тут не сон на глаз: файл
// появляется от чужого процесса, ждать его больше нечем, а срок стоит потолком
// на случай, когда помощник не позван вовсе.
func waitFile(t *testing.T, path string, limit time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		raw, err := os.ReadFile(path)
		if err == nil {
			pid, cerr := strconv.Atoi(strings.TrimSpace(string(raw)))
			if cerr == nil {
				return pid
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("помощник учётки не отметился стартом за %s", limit)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestPushTimeoutOnCredentials: главный дефект DK-697. Помощник учётки, который
// ждёт человека, вешал пуш навсегда, коммиты копились локально, а конвейер
// вставал. Теперь пуш кончается отказом по пределу, и отказ называет причину и
// ход руками.
//
// Гонки тут нет по устройству. Сервер представиться не даёт, помощник не
// отвечает никогда, так что выход из Run один, по пределу. Отметку помощника о
// старте этот тест не спрашивает, её проверяет TestKillsProcessGroup.
func TestPushTimeoutOnCredentials(t *testing.T) {
	root := initRepo(t)
	sleepyHelper(t, root)

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := Run(root, []string{"push", "origin", "HEAD:main"}, 2*time.Second)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("пуш к отказавшему серверу должен провалиться")
		}
		for _, want := range []string{"не кончился за 2s", "учётк", "связку ключей", TimeoutEnv} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("в отказе нет %q:\n%v", want, err)
			}
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("пуш не вернулся за %s: предел времени не сработал", time.Since(start))
	}
}

// TestKillsProcessGroup: обрыв уносит всю группу процессов, а не один git.
// Помощник учётки это потомок, и переживший обрыв помощник держал бы диалог
// связки ключей открытым дальше.
//
// Обрыв тут идёт контекстом, а не пределом времени. Предел и старт помощника
// иначе делили бы одно окно: SIGKILL успевал прилететь раньше, чем git доходил
// до вызова помощника, и тест краснел на ровном месте примерно в одном прогоне
// из шести. Порядок задан отметкой: сначала тест дожидается pid помощника,
// потом рвёт разговор.
func TestKillsProcessGroup(t *testing.T) {
	root := initRepo(t)
	pidFile := sleepyHelper(t, root)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := RunContext(ctx, root, []string{"push", "origin", "HEAD:main"}, 0)
		done <- err
	}()

	pid := waitFile(t, pidFile, 30*time.Second)
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("помощник %d умер сам, до обрыва", pid)
	}
	cancel()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "оборван") {
			t.Fatalf("обрыв по контексту не назван: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run не вернулся после обрыва контекста")
	}
	alive := func() bool { return syscall.Kill(pid, 0) == nil }
	for i := 0; i < 100 && alive(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if alive() {
		t.Fatalf("помощник %d пережил обрыв", pid)
	}
}

func TestSupervisedGitTimeoutKillsWorkerGroup(t *testing.T) {
	const workerFlag = "DEVKIT_TEST_SUPERVISED_GIT"
	if os.Getenv(workerFlag) != "" {
		if err := UseSupervisedProcessGroup(); err != nil {
			t.Fatal(err)
		}
		_, err := RunRaw("", []string{"status"}, 2*time.Second)
		t.Fatalf("остановившийся Git должен завершить наблюдателя: %v", err)
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "descendant.pid")
	script := "#!/bin/sh\n/bin/sleep 30 </dev/null >/dev/null 2>&1 &\necho $! > \"$DEVKIT_TEST_SUPERVISED_GIT\"\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	worker := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSupervisedGitTimeoutKillsWorkerGroup$")
	worker.Env = append(os.Environ(), workerFlag+"="+marker, "PATH="+dir)
	worker.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output, err := worker.CombinedOutput()
	pid := waitFile(t, marker, time.Second)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("ожидалось завершение группы при тайм-ауте Git: %v (%s)", err, output)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		state, _ := exec.Command("/bin/ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if syscall.Kill(pid, 0) != nil || strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("потомок Git %d пережил тайм-аут", pid)
}

func initRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(home, "gitconfig"))
	root := t.TempDir()
	gitT(t, root, "init", "-q", "-b", "main")
	gitT(t, root, "config", "user.email", "t@example.com")
	gitT(t, root, "config", "user.name", "t")
	write(t, filepath.Join(root, "a.txt"), "a\n")
	gitT(t, root, "add", "a.txt")
	gitT(t, root, "commit", "-qm", "init")
	return root
}

func gitT(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(fmt.Errorf("%s: %w", path, err))
	}
}

func TestRunRawPreservesBytesAndSeparatesDiagnostics(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "git")
	body := "#!/bin/sh\n[ \"$GIT_TERMINAL_PROMPT\" = 0 ] || exit 8\nprintf ' \\tvalue\\000 \\n'\nprintf 'diagnostic\\n' >&2\n"
	if e := os.WriteFile(script, []byte(body), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, e := RunRaw("", []string{"cat-file", "blob", "unused"}, time.Second)
	if e != nil || out != " \tvalue\x00 \n" {
		t.Fatalf("raw output %q, %v", out, e)
	}
	if e := os.WriteFile(script, []byte(body+"exit 3\n"), 0700); e != nil {
		t.Fatal(e)
	}
	_, e = RunRaw("", []string{"cat-file", "blob", "unused"}, time.Second)
	if e == nil || !strings.Contains(e.Error(), "diagnostic") {
		t.Fatalf("lost error context: %v", e)
	}
}

func TestRunRawEnvPreservesPartialOutputOnTimeout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\nprintf '  %s \n' \"$DEVKIT_GITRUN_RAW_TEST\"\nexec /bin/sleep 600\n"), 0700); err != nil {
		t.Fatal(err)
	}
	out, err := RunRawEnv(dir, []string{"commit"}, []string{"DEVKIT_GITRUN_RAW_TEST=raw"}, 2*time.Second)
	if err == nil || !strings.Contains(err.Error(), "не кончился") || out != "  raw \n" {
		t.Fatalf("вывод при таймауте = %q, ошибка = %v", out, err)
	}
}
