package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func enableUITestPolicy(t *testing.T, root string) {
	t.Helper()
	policy, err := json.Marshal(uigate.Policy{Version: uigate.Version, BoardCommit: gitOut(t, root, "rev-parse", "HEAD")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, uigate.PolicyPath), policy, 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", uigate.PolicyPath)
	gitOut(t, root, "commit", "-qm", "Включаем проверку UI")
}

func commitUITestDesign(t *testing.T, root, id string) string {
	t.Helper()
	const material = "design.html"
	if err := os.WriteFile(filepath.Join(root, material), []byte("<button id=confirm>Подтвердить</button>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, root, "add", material)
	gitOut(t, root, "commit", "-qm", "Снимок макета")
	classification := uigate.Classification{
		Version: uigate.Version, Role: uigate.Implementation, Basis: uigate.Design,
		Subject: &uigate.Subject{
			Summary: "Подтвердить заказ", Scenarios: map[string]string{"order": "Подтверждение заказа"},
			Elements: map[string]string{"button": "Кнопка"}, Constraints: map[string]string{"contrast": "Контраст"},
			Consumers: map[string]string{"order": "Экран заказа"}, Changes: map[string]string{"color": "Оформление"},
		},
		Material: &uigate.Material{Commit: gitOut(t, root, "rev-parse", "HEAD"), Files: []string{material},
			Elements: map[string]string{"button": material + "#confirm"}, View: "Экран из указанного коммита"},
	}
	if _, err := cmdUISet(root, id, classification, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	out, err := runUIDecide(root, DecideParams{ID: id, UI: uiDecisionParams{Present: true, JSON: true}})
	if err != nil {
		t.Fatal(err)
	}
	var shown uigate.Snapshot
	if err := json.Unmarshal([]byte(out), &shown); err != nil || shown.ID == "" {
		t.Fatalf("снимок: %s, %v", out, err)
	}
	_, err = runUIDecide(root, DecideParams{ID: id, UI: uiDecisionParams{Answer: shown.ID, Verdict: uigate.Approve, Source: "Решение человека"},
		By: "человек", Text: "Принимаю показанный макет", Now: time.Now(), Commit: CommitOpts{Msg: "Согласован макет " + id}})
	if err != nil {
		t.Fatal(err)
	}
	return material
}

func TestUICheckClassificationLaunch(t *testing.T) {
	root := armStand(t, 3)
	enableUITestPolicy(t, root)
	const id = "XR-004"
	bin := buildTaskctl(t)
	run := func(want string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(string(out), want)) {
			t.Fatalf("%v: ожидается %q, получено %v\n%s", args, want, err, out)
		}
	}
	run("", "ui", "check", id, "--classify")
	run("classification-required", "ui", "check", id, "--work")
	run("classification-required", "move", id, "in-progress", "--dry-run")

	classification := filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(classification, []byte(`{"version":1,"role":"none","reason":"Меняется внутренний журнал","verification":"Сравнить строки журнала"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	run("", "ui", "set", id, "--file", classification)
	run("", "ui", "check", id, "--work")
	run("подготовка классификации требуется только", "ui", "check", id, "--classify")
	run("", "move", id, "in-progress", "--dry-run")
	if sect := sectOf(t, root, id); sect != SectBacklog {
		t.Fatalf("после проверок строка в %s", sect)
	}
}

func TestUIAdmissionMoveWritesBoardAndProofInOneCommit(t *testing.T) {
	root := armStand(t, 3)
	enableUITestPolicy(t, root)
	const id = "XR-004"
	bin := buildTaskctl(t)
	run := func(want string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(string(out), want)) {
			t.Fatalf("%v: ожидается %q, получено %v\n%s", args, want, err, out)
		}
	}
	run("classification-required", "move", id, "in-progress", "--dry-run")
	run("classification-required", "move", id, "in-progress")
	run("classification-required", "arm", id)
	if sect := sectOf(t, root, id); sect != SectBacklog {
		t.Fatalf("после отказов строка в %s", sect)
	}
	material := commitUITestDesign(t, root, id)
	approved := gitOut(t, root, "rev-parse", "HEAD")
	run("", "move", id, "in-progress", "--dry-run")
	run("admission-required", "move", id, "in-progress")
	if got := gitOut(t, root, "diff", "--name-only"); got != "" {
		t.Fatalf("отказ оставил изменения: %s", got)
	}
	run("", "move", id, "in-progress", "-m", "docs(tasks): XR-004 в работе")
	if got := gitOut(t, root, "show", "--name-only", "--pretty="); got != "docs/TASKS.md\ndocs/tasks/XR-004-plan.json\ndocs/tasks/XR-004.md" {
		t.Fatalf("коммит захвата содержит %s", got)
	}
	record, err := uigate.ReadRecord(gitOut(t, root, "show", "HEAD:docs/tasks/XR-004.md"))
	if err != nil || record == nil || len(record.Admissions) != 1 || record.Admissions[0].Commit != approved {
		t.Fatalf("допуск в коммите захвата: %+v, %v", record, err)
	}
	run("", "ui", "check", id, "--work")

	worktree := addWorktree(t, root, "xr-004")
	changedDesign := "В ветке задачи выбранный файл изменился\n"
	if err := os.WriteFile(filepath.Join(worktree, material), []byte(changedDesign), 0o644); err != nil {
		t.Fatal(err)
	}
	run("material-changed", "move", id, "check", "--dry-run")
	run("material-changed", "move", id, "check")
	run("material-changed", "ui", "check", id, "--work")
	if sect := sectOf(t, root, id); sect != SectInProgress {
		t.Fatalf("после отказов строка в %s", sect)
	}
	if data, err := os.ReadFile(filepath.Join(worktree, material)); err != nil || string(data) != changedDesign {
		t.Fatalf("отказ изменил работу в ветке: %q, %v", data, err)
	}
	gitOut(t, worktree, "add", material)
	gitOut(t, worktree, "commit", "-qm", "Изменён выбранный макет")
	gitOut(t, root, "worktree", "remove", worktree)
	run("material-changed", "move", id, "in-progress", "--dry-run")
	run("material-changed", "ui", "check", id, "--work")
	gitOut(t, root, "worktree", "add", worktree, "xr-004")

	classification := filepath.Join(t.TempDir(), "ui.json")
	if err := os.WriteFile(classification, []byte(`{"version":1,"role":"none","reason":"Меняется журнал","verification":"Сравнить журнал"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	worktreeCard := readTask(t, worktree, id)
	run("", "-C", worktree, "ui", "set", id, "--file", classification)
	if readTask(t, worktree, id) != worktreeCard {
		t.Fatal("классификация записана в копию карточки в рабочем дереве")
	}
	current, err := uigate.ReadRecord(readTask(t, root, id))
	if err != nil || current == nil || current.Role != uigate.None {
		t.Fatalf("классификация не записана в карточку доски: %+v, %v", current, err)
	}
}

func TestUIAdmissionWakeChecksAgainAndStartsIndependentTask(t *testing.T) {
	root := armStand(t, 3)
	fakeTmux(t, "", "")
	const first, next = "XR-002", "XR-004"
	for _, id := range []string{first, next} {
		if _, err := cmdSet(root, SetParams{ID: id, Cost: "S"}); err != nil {
			t.Fatal(err)
		}
	}
	gitOut(t, root, "add", "docs/TASKS.md")
	gitOut(t, root, "commit", "-qm", "Обе строки доступны планировщику")
	enableUITestPolicy(t, root)
	material := commitUITestDesign(t, root, first)
	if _, err := cmdUISet(root, next, uigate.Classification{Version: uigate.Version, Role: uigate.None,
		Reason: "Меняется внутренний журнал", Verification: "Сравнить содержимое журнала"}, CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, next} {
		if _, err := cmdArm(root, id, "", false, CommitOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := cmdSlot(root, 1, "slot"); err != nil || !strings.HasPrefix(out, "slot: "+first+"\n") {
		t.Fatalf("до смены материала слот: %q, %v", out, err)
	}

	previous := wakePreflight
	wakePreflight = func(_, id string, _ runOpts) error {
		if id == first {
			return os.WriteFile(filepath.Join(root, material), []byte("Сменился после отбора\n"), 0o644)
		}
		return nil
	}
	t.Cleanup(func() { wakePreflight = previous })
	calls := recordRaise(t)
	out, failed, err := cmdWake(root, nil, wakeOpts{commit: true})
	if err != nil || !failed || !strings.Contains(out, "material-changed") {
		t.Fatalf("пробуждение: %q, отказ %v, ошибка %v", out, failed, err)
	}
	if len(*calls) != 1 || (*calls)[0].ID != next || sectOf(t, root, next) != SectInProgress {
		t.Fatalf("независимая строка не запущена: %+v, %s", *calls, out)
	}
	if sectOf(t, root, first) != SectBacklog || !armed(armTitle(t, root, first)) {
		t.Fatalf("отклонённая строка изменилась: %s", out)
	}
	if out, err := cmdSlot(root, 3, "slot"); err != nil || !strings.HasPrefix(out, "slot: "+next+"\n") || !strings.Contains(out, "material-changed") {
		t.Fatalf("после смены материала слот: %q, %v", out, err)
	}
}
