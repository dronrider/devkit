package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppTaskUIClassificationInstalledArtifact(t *testing.T) {
	if os.Getenv("DEVKIT_TASK_RUN_ARTIFACT") == "" {
		t.Skip("DEVKIT_TASK_RUN_ARTIFACT не назван")
	}
	taskctl, err := exec.LookPath("taskctl")
	if err != nil {
		t.Fatal(err)
	}
	e, c := appArtifactEnv(t, "mute")
	writeScript(t, e.bin, "taskctl", "exec "+shQuote(taskctl)+` "$@"`)

	run := func(input string, args ...string) (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Dir = e.proj
		cmd.Env = standSpawnEnv("HOME="+e.home, "GIT_CONFIG_NOSYSTEM=1", "DEVKIT_HOME="+filepath.Join(filepath.Dir(e.proj), "devkit"))
		cmd.Stdin = strings.NewReader(input)
		raw, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(raw)), err
	}
	must := func(input string, args ...string) string {
		t.Helper()
		out, err := run(input, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	git := func(args ...string) string {
		t.Helper()
		return must("", append([]string{"git", "-C", e.proj}, args...)...)
	}
	if err := os.Remove(filepath.Join(e.proj, "docs", "TASKS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.proj, "docs", "tasks", "XR-002.md")); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "DK-1810 smoke")
	git("config", "user.email", "dk1810@example.invalid")
	must("", taskctl, "init", "--prefix", "XR", "--here")
	git("add", "docs")
	git("commit", "-qm", "Начальная доска")
	putDoc(t, e.proj, "docs/.ui-policy.json", `{"version":1,"board_commit":"`+git("rev-parse", "HEAD")+`"}`)
	git("add", "docs/.ui-policy.json")
	git("commit", "-qm", "Политика UI")
	putDoc(t, e.proj, "task.md", `## Что происходит

Нужно проверить возможности проекта.

## Чего хотим

Проверить выбранный сценарий на временной доске.

## DoD

Записан результат проверки.

## Ранг

- Серьёзность 25. Пример.
- Ценность 4. Пример.
- Неопределённость 2. Пример.
- Поправка на баг 0. Пример.
- Рычаг 1. Пример.
`)
	for _, title := range []string{"Изменение меню", "Проверка сервера"} {
		must("", taskctl, "add", "--title", title, "--type", "task", "--rank", "25+4+2+0+1",
			"--cost", "S", "--accept", "agent", "--body-file", "task.md", "--defer-ui-classification")
	}

	path := e.srv.URL + "/api/projects/demo/runs"
	code, got := appTaskStart(t, e, c)
	if code != http.StatusOK || got["session"] == "" {
		t.Fatalf("HTTP запуск задачи из Backlog: %d %+v", code, got)
	}
	logPath := filepath.Join(e.proj, "fake-app-log")
	const marker = "Перед выполнением заказа классифицируй задачу"
	var order string
	for _, line := range strings.Split(readFile(t, logPath), "\n") {
		raw, ok := strings.CutPrefix(line, "input ")
		if !ok {
			continue
		}
		var parts []struct{ Text string }
		if err := json.Unmarshal([]byte(raw), &parts); err != nil {
			t.Fatal(err)
		}
		for _, part := range parts {
			order += part.Text
		}
	}
	if !strings.Contains(order, marker) {
		t.Fatalf("в заказе нет классификации: %q", order)
	}

	out, err := run("", taskctl, "move", "XR-002", "in-progress", "-m", "XR-002 старт без допуска")
	if err == nil || !strings.Contains(out, "classification-required") {
		t.Fatalf("перевод без классификации: %v\n%s", err, out)
	}
	must("", taskctl, "guard", "XR-002")
	if out := must("", taskctl, "show", "XR-002"); !strings.Contains(out, "XR-002 в backlog") {
		t.Fatalf("задача покинула Backlog: %s", out)
	}
	must(`{"version":1,"role":"none","reason":"Проверяем возможности сервера","verification":"Сверить ответы сервера"}`,
		taskctl, "ui", "set", "XR-002", "--file", "-")
	must("", taskctl, "ui", "check", "XR-002", "--work")
	must("", taskctl, "move", "XR-002", "in-progress", "--dry-run")

	resp := doReq(t, c, http.MethodDelete, path+"/XR-002", "")
	if raw := body(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("стоп тестового запуска: %d %s", resp.StatusCode, raw)
	}
	waitAppTaskLockGone(t, e)
	before := readFile(t, logPath)
	must(`{"version":1,"role":"implementation","basis":"design","subject":{"summary":"Изменить меню","scenarios":{"open":"Пользователь открывает меню"},"elements":{"menu":"Меню"},"constraints":{"links":"Сохранить ссылки"},"consumers":{"user":"Пользователь"},"changes":{"items":"Переставить пункты"}}}`,
		taskctl, "ui", "set", "XR-001", "--file", "-")
	resp = doReq(t, c, http.MethodPost, path, `{"id":"XR-001","harness":"codextest","tier":"pro","effort":"high"}`)
	if raw := body(t, resp); resp.StatusCode != http.StatusBadGateway || !strings.Contains(raw, "design-required") {
		t.Fatalf("HTTP запуск изменения меню без дизайна: %d %s", resp.StatusCode, raw)
	}
	if after := readFile(t, logPath); after != before {
		t.Fatal("клиент получил заказ на изменение меню без дизайна")
	}
	t.Log("Запрос кнопки «Выполнить» передал заказ на классификацию. Перевод разрешён после заполнения none. Для задачи без дизайна получен design-required.")
}
