package main

import (
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/chatwait"
)

func TestChatWaitCLI(t *testing.T) {
	home := t.TempDir()
	root := chatwait.Root(home)
	local := chatwait.New(root, "asowner")
	if err := local.Open("own-thread", "turn"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(500, 0)
	env := map[string]string{"HOME": home, chatwait.Env: local.Value(), "CODEX_THREAD_ID": "own-thread"}
	getenv := func(name string) string { return env[name] }
	ticket, err := chatWaitRun([]string{"arm", "42s", "--command", "12345"}, getenv, now)
	if err != nil || !strings.HasPrefix(ticket, "asowner.") {
		t.Fatalf("билет не выдан: %q %v", ticket, err)
	}
	mark, err := chatwait.Read(root, local.Chat)
	if err != nil || mark.Process != "12345" || !mark.Due.Equal(now.Add(42*time.Second)) {
		t.Fatalf("регистрация из CLI неверна: %+v %v", mark, err)
	}
	env["CODEX_THREAD_ID"] = "sub-thread"
	if _, err := chatWaitRun([]string{"clear"}, getenv, now); err == nil {
		t.Fatal("субагент подменил нить-владельца")
	}
	delete(env, chatwait.Env)
	delete(env, "CODEX_THREAD_ID")
	if _, err := chatWaitRun([]string{"signal", ticket, "чужой текст"}, getenv, now); err == nil {
		t.Fatal("signal принял произвольный текст")
	}
	if _, err := chatWaitRun([]string{"signal", ticket}, getenv, now); err != nil {
		t.Fatal(err)
	}
	if mark, _ := chatwait.Read(root, local.Chat); mark.Signal != "neighbor" {
		t.Fatalf("сигнал CLI потерян: %+v", mark)
	}
	env["HOME"] = t.TempDir()
	env["DEVKIT_DASH_HOME"] = " " + home + " "
	if _, err := chatWaitRun([]string{"signal", ticket}, getenv, now); err != nil {
		t.Fatalf("не учтён домашний каталог соседнего дашборда: %v", err)
	}
	delete(env, "DEVKIT_DASH_HOME")
	env[chatwait.Env], env["CODEX_THREAD_ID"] = local.Value(), "own-thread"
	if _, err := chatWaitRun([]string{"signal", ticket}, getenv, now); err != nil {
		t.Fatalf("не учтён каталог из настроек управляемого чата: %v", err)
	}
	if _, err := chatWaitRun([]string{"clear"}, getenv, now); err != nil {
		t.Fatal(err)
	}
	if mark, _ := chatwait.Read(root, local.Chat); mark.Generation != "" {
		t.Fatal("clear оставил ожидание")
	}
}
