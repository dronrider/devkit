package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/taskstate"
)

func TestAppTaskUIClassificationInstalledArtifact(t *testing.T) {
	if os.Getenv("DEVKIT_TASK_RUN_ARTIFACT") == "" {
		t.Skip("DEVKIT_TASK_RUN_ARTIFACT не назван")
	}
	t.Run("сразу после ответа", func(t *testing.T) { checkAppTaskUIOrder(t, false, false) })
	t.Run("по тику после закрытия предпосылки", func(t *testing.T) { checkAppTaskUIOrder(t, true, false) })
	t.Run("после остановки задачи", func(t *testing.T) { checkAppTaskUIOrder(t, true, true) })
}

func checkAppTaskUIOrder(t *testing.T, late, stopped bool) {
	t.Helper()
	taskctl, err := exec.LookPath("taskctl")
	if err != nil {
		t.Fatal(err)
	}
	e, c, restart := appArtifactRestartable(t, "mute")
	writeScript(t, e.bin, "taskctl", "exec "+shQuote(taskctl)+` "$@"`)
	writeScript(t, e.bin, "agentctl", `case "$1" in
 exec) shift 4; exec "$@" ;;
 quota) printf '%s' '{"schema":"agentctl/quota","version":1,"harness":"codextest","fresh":true,"complete":true,"available":true}' ;;
 *) printf '%s' '`+appHarnessJSON+`' ;;
esac`)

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
	inputs := func() []string {
		t.Helper()
		var orders []string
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
				if part.Text != "" {
					orders = append(orders, part.Text)
				}
			}
		}
		return orders
	}
	const marker = "Перед выполнением заказа классифицируй задачу"
	order := strings.Join(inputs(), "\n")
	if !strings.Contains(order, marker) {
		t.Fatalf("в заказе нет классификации: %q", order)
	}
	if strings.Contains(order, "Выполни XR-002") {
		t.Fatalf("до допуска передан исходный заказ: %q", order)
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
	const subject = `{"summary":"Изменить меню","scenarios":{"open":"Пользователь открывает меню"},"elements":{"menu":"Меню"},"constraints":{"links":"Сохранить ссылки"},"consumers":{"user":"Пользователь"},"changes":{"items":"Переставить пункты"}}`
	const design = `{"version":1,"role":"implementation","basis":"design","consent_task":"XR-003","subject":` + subject
	const preparation = `{"version":1,"role":"preparation","reason":"Подготовить макет меню","verification":"Сверить сохранённые ссылки"`
	const noUI = `{"version":1,"role":"none","reason":"Проверяем данные","verification":"Сверить отчёт"}`
	const lldPath = "docs/lld/XR-003-menu.md"
	must("", taskctl, "add", "--title", "Подготовить меню", "--type", "LLD", "--rank", "25+4+2+0+1",
		"--cost", "S", "--accept", "user", "--barrier", "согласие", "--body-file", "task.md")
	must(preparation+`}`, taskctl, "ui", "set", "XR-003", "--file", "-")
	must(design+`}`, taskctl, "ui", "set", "XR-001", "--file", "-")
	must("", taskctl, "add", "--title", "Проверить данные меню", "--type", "task", "--rank", "25+4+2+0+1",
		"--cost", "S", "--accept", "agent", "--body-file", "task.md", "--defer-ui-classification")
	must(noUI, taskctl, "ui", "set", "XR-004", "--file", "-")
	for _, dep := range []string{"XR-003", "XR-004"} {
		must("", taskctl, "dep", "add", "XR-001", dep)
	}
	const lldCard = "docs/tasks/XR-003.md"
	putDoc(t, e.proj, lldCard, readFile(t, filepath.Join(e.proj, lldCard))+"\n[Макет меню](../lld/XR-003-menu.md)\n")
	git("add", "docs")
	git("commit", "-qm", "Подготовка меню и две предпосылки")
	appMode(t, e, "wait-before-final")
	const original = "Порядок пунктов из исходного заказа"
	rawReq := `{"id":"XR-001","harness":"codextest","tier":"pro","effort":"high","text":"` + original + `"}`
	resp = doReq(t, c, http.MethodPost, path, rawReq)
	var menu map[string]string
	raw := body(t, resp)
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(raw), &menu) != nil || menu["session"] == "" {
		t.Fatalf("HTTP подготовка изменения меню: %d %s", resp.StatusCode, raw)
	}
	waitOrder := func(want string) {
		t.Helper()
		g, err := taskstate.Acquire(e.home, e.proj, "XR-001")
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		if got := g.State.UIOrder; got != want {
			t.Fatalf("сохранённый заказ %q, ожидается %q", got, want)
		}
	}
	saved := "Выполни XR-001\n\nРеплика человека:\n" + original
	waitOrder(saved)
	if log := strings.Join(inputs(), "\n"); !strings.Contains(log, original) || strings.Contains(log, "Выполни XR-001") {
		t.Fatalf("ход подготовки должен получить уточнение для макета без заказа реализации:\n%s", log)
	}
	if out, err := run("", taskctl, "ui", "check", "XR-001", "--work"); err == nil || !strings.Contains(out, "design-required") {
		t.Fatalf("реализация до предъявления: %v\n%s", err, out)
	}

	must("", taskctl, "move", "XR-003", "in-progress", "-m", "XR-003 подготовка меню")
	lldTree := filepath.Join(t.TempDir(), "xr-003")
	git("worktree", "add", "-qb", "xr-003", lldTree)
	lldGit := func(args ...string) string {
		t.Helper()
		return must("", append([]string{"git", "-C", lldTree}, args...)...)
	}
	putDoc(t, lldTree, lldPath, "# Меню\n\n## Нарезка\n\n- XR-001 Переставить пункты меню.\n")
	lldGit("add", lldPath)
	lldGit("commit", "-qm", "XR-003 макет меню")
	material := `,"material":{"commit":"` + lldGit("rev-parse", "HEAD") +
		`","files":["` + lldPath + `"],"elements":{"menu":"` + lldPath + `#меню"},"view":"Откройте меню"}}`
	must(preparation+`,"basis":"design","subject":`+subject+material,
		taskctl, "ui", "set", "XR-003", "--file", "-")
	var snapshot struct {
		ID string `json:"snapshot"`
	}
	if raw := must("", taskctl, "decide", "XR-003", "--ui-present", "--json"); json.Unmarshal([]byte(raw), &snapshot) != nil || snapshot.ID == "" {
		t.Fatalf("предъявление: %s", raw)
	}
	putDoc(t, e.proj, "fake-app-release", "1")
	waitTaskStopped(t, e, menu["session"])
	before := readFile(t, logPath)
	resp = doReq(t, c, http.MethodPost, path, rawReq)
	if raw := body(t, resp); resp.StatusCode != http.StatusConflict || !strings.Contains(raw, snapshot.ID) {
		t.Fatalf("повтор во время ожидания: %d %s", resp.StatusCode, raw)
	}
	if after := readFile(t, logPath); after != before {
		t.Fatal("повтор во время ожидания поднял клиент")
	}
	waitOrder(saved)
	restart()
	c = e.loggedClient(t)
	if err := os.Remove(filepath.Join(e.proj, "fake-app-release")); err != nil {
		t.Fatal(err)
	}
	answer := "Согласовано в предъявленной редакции"
	code, raw = appTaskSay(t, e, c, menu["session"], answer, "approve-menu")
	if code != http.StatusOK {
		t.Fatalf("ответ по макету: %d %s", code, raw)
	}
	if log := strings.Join(inputs(), "\n"); !strings.Contains(log, answer) || !strings.Contains(log, "Сверь реплику с последним предъявленным снимком") || strings.Contains(log, "Выполни XR-001") {
		t.Fatalf("ход ответа вышел за рамки согласования:\n%s", log)
	}
	must("", taskctl, "decide", "XR-003", "--ui-answer", snapshot.ID, "--ui-verdict", "approve",
		"--source", "approve-menu", "--by", "человек", answer, "-m", "XR-003 согласован макет")
	git("merge", "--no-edit", "xr-003")
	must(design+material, taskctl, "ui", "set", "XR-001", "--file", "-", "-m", "XR-001 связать согласованный макет")
	if out, err := run("", taskctl, "ui", "check", "XR-001", "--work"); err == nil || !strings.Contains(out, "prerequisite-open") {
		t.Fatalf("согласие до закрытия LLD дало допуск: %v\n%s", err, out)
	}
	must("", taskctl, "move", "XR-003", "check", "-m", "XR-003 предъявить принятую редакцию")
	must("", taskctl, "debt-done", "XR-003", "пересечений нет", "-m", "XR-003 завершить разбор пересечений")
	must("", taskctl, "close", "XR-003", "-m", "XR-003 принять подготовку меню")
	must("", taskctl, "ui", "check", "XR-001", "--work")
	if out, err := run("", taskctl, "move", "XR-001", "in-progress", "--dry-run"); err == nil || !strings.Contains(out, "XR-004") {
		t.Fatalf("допуск UI пропустил техническую предпосылку: %v\n%s", err, out)
	}
	waitOrder(saved)
	if log := strings.Join(inputs(), "\n"); strings.Contains(log, "Выполни XR-001") {
		t.Fatalf("заказ ушёл до закрытия технической предпосылки:\n%s", log)
	}

	if late {
		putDoc(t, e.proj, "fake-app-release", "1")
		waitTaskStopped(t, e, menu["session"])
		waitOrder(saved)
		state, err := taskstate.Acquire(e.home, e.proj, "XR-001")
		if err != nil {
			t.Fatal(err)
		}
		run := state.State.Run
		state.Close()
		if run == nil || run.AppChat != menu["session"] || run.UIAfter == nil ||
			run.UIAfter.Snapshot != snapshot.ID || strings.Join(run.UIAfter.Tasks, ",") != "XR-004" {
			t.Fatalf("ожидание предпосылки не сохранилось: %+v", run)
		}
		restart()
		c = e.loggedClient(t)
	}

	must("", taskctl, "close", "XR-004", "-m", "XR-004 проверить данные меню")
	must("", taskctl, "move", "XR-001", "in-progress", "--dry-run")
	if !late {
		putDoc(t, e.proj, "fake-app-release", "1")
		waitTaskStopped(t, e, menu["session"])
	} else {
		before := readFile(t, logPath)
		if stopped {
			// Закрытие предпосылки не снимает явную остановку задачи.
			resp := doReq(t, c, http.MethodDelete, path+"/XR-001", "")
			body(t, resp)
			state, err := taskstate.Acquire(e.home, e.proj, "XR-001")
			if err != nil {
				t.Fatal(err)
			}
			halted := state.State.Stopped
			state.Close()
			if !halted {
				t.Fatal("ручная остановка не записалась")
			}
			if err := e.s.appTaskRecoveryTick(nil); err != nil {
				t.Fatal(err)
			}
			waitOrder(saved)
			if after := readFile(t, logPath); before != after {
				t.Fatalf("тик запустил остановленную задачу:\n%s", after)
			}
			return
		}
		putDoc(t, e.proj, lldPath, "# Другая редакция меню\n")
		if err := e.s.appTaskRecoveryTick(nil); err != nil {
			t.Fatal(err)
		}
		waitOrder(saved)
		if after := readFile(t, logPath); before != after {
			t.Fatalf("тик запустил задачу с устаревшим снимком:\n%s", after)
		}
		git("restore", "--", lldPath)
		var concurrent sync.WaitGroup
		for range 2 {
			concurrent.Go(func() {
				if err := e.s.appTaskRecoveryTick(nil); err != nil {
					t.Error(err)
				}
			})
		}
		putDoc(t, e.home, ".devkit/app-task-tick", "закрылась предпосылка меню\n")
		concurrent.Wait()
		waitAppUIOrderConsumed(t, e)
	}
	waitOrder("")
	count := 0
	for _, input := range inputs() {
		if input == saved {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("исходный заказ передан %d раз:\n%q", count, inputs())
	}
	t.Log("Проверены LLD в отдельном рабочем дереве, согласие в прежнем чате и однократная передача исходного заказа без дополнительной реплики.")
}

func waitAppUIOrderConsumed(t *testing.T, e *testEnv) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	limit := time.After(10 * time.Second)
	for {
		state, err := taskstate.Acquire(e.home, e.proj, "XR-001")
		if err != nil {
			t.Fatal(err)
		}
		consumed := state.State.UIOrder == ""
		state.Close()
		if consumed {
			return
		}
		select {
		case <-limit:
			t.Fatalf("тик не передал сохранённый заказ UI:\n%s", readFile(t, filepath.Join(e.home, "artifact.log")))
		case <-tick.C:
		}
	}
}
