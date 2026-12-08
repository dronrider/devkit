package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/uigate"
)

func TestUIConnectedProjectWithSeparateGitWorktree(t *testing.T) {
	board := setup(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gitRoot := t.TempDir()
	start := filepath.Join(gitRoot, "design")
	if err := os.Mkdir(start, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", gitRoot}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.name", "UI test")
	git("config", "user.email", "tester@example.invalid")
	git("config", "devkit.local", board)
	design := "design/mock.html"
	if err := os.WriteFile(filepath.Join(gitRoot, design), []byte("<button id=\"ok\">Подтвердить</button>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "design")
	git("commit", "-qm", "выбранный макет")

	bin := filepath.Join(t.TempDir(), "taskctl")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	run := func(status int, args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append([]string{"-C", start}, args...)...).CombinedOutput()
		if status != 0 {
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != status {
				t.Fatalf("%v: exit %d, получено %v\n%s", args, status, err, out)
			}
		} else if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	config := uigate.Classification{
		Version: 1, Role: uigate.Implementation, Basis: uigate.Design,
		Subject: &uigate.Subject{
			Summary:     "Подтвердить заказ",
			Scenarios:   map[string]string{"order": "Подтверждение заказа"},
			Elements:    map[string]string{"button": "Кнопка"},
			Constraints: map[string]string{"contrast": "Контраст"},
			Consumers:   map[string]string{"order": "Экран заказа"},
			Changes:     map[string]string{"color": "Оформление"},
		},
		Material: &uigate.Material{
			Commit: git("rev-parse", "HEAD"), Files: []string{design},
			Elements: map[string]string{"button": design + "#ok"},
			View:     "Экран из указанного коммита",
		},
	}
	source := filepath.Join(board, "classification.json")
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	const task = "XR-005"
	run(0, "ui", "set", task, "--file", source)
	check := func(exit int, want string) {
		t.Helper()
		var result uigate.Result
		out := run(exit, "ui", "check", task, "--json")
		if err := json.Unmarshal([]byte(out), &result); err != nil || result.Code != want {
			t.Fatalf("ожидался %s: %s\n%v", want, out, err)
		}
		readable := run(exit, "ui", "check", task)
		for _, value := range []string{result.Status, result.Code, result.Reason, result.Next} {
			if !strings.Contains(readable, value) {
				t.Fatalf("вывод не содержит %q: %s", value, readable)
			}
		}
	}
	check(1, "consent-required")
	var shown uigate.Snapshot
	if err := json.Unmarshal([]byte(run(0, "decide", task, "--ui-present", "--json")), &shown); err != nil || shown.ID == "" {
		t.Fatalf("снимок: %+v %v", shown, err)
	}
	before := readTask(t, board, task)
	answer := func(exit int, author string) {
		t.Helper()
		run(exit, "decide", task, "--ui-answer", shown.ID, "--ui-verdict", "approve",
			"--source", "сообщение пользователя 7", "--by", author, "Принимаю макет")
	}
	answer(1, "агент")
	if readTask(t, board, task) != before {
		t.Fatal("после отказа изменился файл задачи")
	}
	answer(0, "человек")
	check(0, "design-approved")
	if err := os.WriteFile(filepath.Join(gitRoot, design), []byte("изменённый макет\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	answer(1, "человек")
	check(1, "material-changed")

	future := strings.Replace(readTask(t, board, task), `"version": 1,`, `"version": 22, "future_field": "сохранить",`, 1)
	if err := os.WriteFile(taskFilePath(board, task), []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}
	check(2, "unknown-version")
	run(1, "ui", "set", task, "--file", source)
	if current := readTask(t, board, task); current != future {
		t.Fatal("ui set затёр данные неизвестной схемы")
	}
}
