package main

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskctlReadWarningsReachServerLog(t *testing.T) {
	e := newTestEnv(t)
	logf, closeLog := openLog(e.home)
	defer closeLog()
	e.s.logf = logf
	taskctl := buildTaskctl(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	board := `# Доска (префикс XR)

## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|--------|--------|-----|---|---|------|--------|
| XR-005 | В работе [после XR-002] | task | P2 | 30 (25+2+1+0+2) | - | - |

## Check

Нет.

## Backlog

| ID | Задача | Тип | P | R | Цена | Ссылка |
|--------|--------|-----|---|---|------|--------|
| XR-002 | Предпосылка | task | P2 | 30 (25+2+1+0+2) | - | - |

## Blocked

Нет.
`
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.proj, "docs", name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("TASKS.md", board)
	write("TASKS-archive.md", "# Архив\n\n| ID | Задача | Тип | P | Закрыто | Ссылка |\n|---|---|---|---|---|---|\n")
	runGitAt(t, e.proj, "init", "-q", "-b", "main")
	runGitAt(t, e.proj, "add", "docs")
	runGitAt(t, e.proj, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "Board")

	writeScript(t, e.bin, "taskctl", "exec "+shQuote(taskctl)+` "$@"`)
	client := e.loggedClient(t)
	readBoard := func() {
		t.Helper()
		resp := doReq(t, client, "GET", e.srv.URL+"/api/projects/demo/board", "")
		text := body(t, resp)
		if resp.StatusCode != http.StatusOK || !json.Valid([]byte(text)) ||
			!strings.Contains(text, "XR-005") || strings.Contains(text, "PRIVATE_STDERR") {
			t.Fatalf("изменился ответ доски: %d\n%s", resp.StatusCode, text)
		}
	}
	logText := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(e.home, logRel))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	readBoard()
	if strings.Contains(logText(), "taskctl list: предупреждение Git") {
		t.Fatal("пустой stderr распознан как предупреждение")
	}

	writeScript(t, e.bin, "taskctl", `printf '%s\n' 'предупреждение: Git не прочитал сведения о слиянии задач PRIVATE_STDERR' >&2
printf '%65540s%s\n' '' 'предупреждение: Git не прочитал сведения о слиянии задач' >&2
exec `+shQuote(taskctl)+` "$@"`)
	e.s.forgetBoard(e.proj)
	readBoard()
	if text := logText(); strings.Contains(text, "предупреждение Git") || strings.Contains(text, "PRIVATE_STDERR") {
		t.Fatalf("неизвестное сообщение попало в журнал: %s", text)
	}

	faults := []struct {
		command, warning string
		operations       []string
	}{
		{"log", "сведения о слиянии задач недоступны", []string{"list", "show", "dep list"}},
		{"for-each-ref", "список веток недоступен", []string{"list", "show"}},
	}
	for _, fault := range faults {
		writeScript(t, e.bin, "git", `case "$3" in
`+shQuote(fault.command)+`) printf 'PRIVATE_STDERR: %s\n' "$2" >&2; exit 75 ;;
esac
exec `+shQuote(git)+` "$@"`)
		e.s.forgetBoard(e.proj)
		readBoard()
		task := getTask(t, client, e, "XR-005")
		if got := depIDs(t, task, "after"); len(got) != 1 || got[0] != "XR-002 Предпосылка" {
			t.Fatalf("изменился ответ карточки при отказе git %s: %v", fault.command, got)
		}
		shown, code, err := e.s.taskctlDo(e.proj, "show", "XR-005", "--json")
		if err != nil || code != 0 || !json.Valid([]byte(shown)) ||
			!strings.Contains(shown, "XR-005") || strings.Contains(shown, "PRIVATE_STDERR") {
			t.Fatalf("изменился ответ show при отказе git %s: %d %v\n%s", fault.command, code, err, shown)
		}

		text := logText()
		for _, op := range fault.operations {
			want := "taskctl " + op + ": предупреждение Git: " + fault.warning
			if !strings.Contains(text, want) {
				t.Errorf("отказ git %s не виден для %s:\n%s", fault.command, op, text)
			}
		}
	}
	text := logText()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "предупреждение Git") &&
			(strings.Contains(line, e.proj) || strings.Contains(line, "XR-005")) {
			t.Errorf("служебные данные в предупреждении: %s", line)
		}
	}
	if strings.Contains(text, "PRIVATE_STDERR") {
		t.Fatalf("исходный stderr попал в журнал: %s", text)
	}
}

func TestTaskctlReadNonzeroExitKeepsStderr(t *testing.T) {
	e := newTestEnv(t)
	logf, closeLog := openLog(e.home)
	defer closeLog()
	e.s.logf = logf
	writeScript(t, e.bin, "taskctl", `printf '%s\n' 'REFUSAL_BEGIN' 'предупреждение: Git не прочитал сведения о слиянии задач' >&2
printf '%90000s\n' '' >&2
printf '%s\n' 'REFUSAL_END' >&2
exit 23`)
	out, code, err := e.s.taskctlDo(e.proj, "show", "XR-005", "--json")
	if code != http.StatusBadRequest || err == nil || out != "" {
		t.Fatalf("изменился исход отказа: %d, %v, %q", code, err, out)
	}
	text := err.Error()
	if !strings.HasPrefix(text, "REFUSAL_BEGIN\n") || !strings.HasSuffix(text, "\nREFUSAL_END") ||
		!strings.Contains(text, "... omitting ") || len(text) > (64<<10)+100 {
		t.Fatalf("потеряна ограниченная диагностика отказа, байт %d", len(text))
	}
	if data, err := os.ReadFile(filepath.Join(e.home, logRel)); err != nil || strings.Contains(string(data), "предупреждение Git") {
		t.Fatalf("отказ протоколируется как успешное чтение: %v\n%s", err, data)
	}
}
