package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/taskstate"
)

func auditWaitGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Stand", "-c", "user.email=stand@example.invalid"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func auditWaitFixture(t *testing.T, failed bool) (*testEnv, taskstate.AuditWait, string) {
	t.Helper()
	e := newTestEnv(t)
	const id = "XR-005"
	putDoc(t, e.proj, "docs/tasks/XR-005.md", "# XR-005: Задача в работе\n")
	auditWaitGit(t, e.proj, "init", "-q", "-b", "main")
	auditWaitGit(t, e.proj, "add", "--", "docs")
	auditWaitGit(t, e.proj, "commit", "-qm", "исходный снимок")
	tree := filepath.Join(filepath.Dir(e.proj), "custom-review-worktree")
	auditWaitGit(t, e.proj, "worktree", "add", "-qb", "xr-005", tree)
	tree = auditWaitGit(t, tree, "rev-parse", "--show-toplevel")
	head := auditWaitGit(t, tree, "rev-parse", "HEAD")
	kit := t.TempDir()
	t.Setenv("DEVKIT_HOME", kit)
	putDoc(t, kit, "kit/skills/board-task/task-run.py", "# test")
	putDoc(t, kit, "RULES.architecture.md", "- **ARCH-001.** Проверяется инвариант.\n")
	putDoc(t, kit, "RULES.style.md", "- **STYLE-001.** Имя соответствует смыслу.\n")
	putDoc(t, kit, "RULES.md", "## Тесты обязательны\n\n- **TEST-001.** Тест различает поведения.\n")
	path, err := reviewaudit.Path(tree, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reviewaudit.Create(tree, path, id, head, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	wait := taskstate.AuditWait{
		Tree: tree, Head: head, ReportDigest: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Status: taskstate.AuditWaitStatus{
			Rule: "STYLE-001", Object: "handler.go:17#publishResult", Check: "writes",
			Reason: "Анализатору нужно независимое наблюдение публикации.",
			Next:   "После восстановления наблюдателя выполните agentctl attest XR-005 --required.",
			Closed: 3, TargetsTotal: 5, AnalyzerLimitedChecks: 2,
		},
	}
	if failed {
		wait.Status.Code = reviewaudit.NegativeControlRejected
		wait.Status.Reason = "Отрицательный контроль наблюдения отклонён."
		wait.Status.ObservationFailedChecks = 1
	}
	state, err := taskstate.Acquire(e.home, e.proj, id)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	state.State.Review = &taskstate.ReviewRecovery{AuditWait: &wait}
	if err = state.Save(); err != nil {
		t.Fatal(err)
	}
	return e, wait, path
}

func TestTaskAuditWaitDetail(t *testing.T) {
	e, wait, path := auditWaitFixture(t, false)
	client := e.loggedClient(t)
	get := func() *taskstate.AuditWaitStatus {
		t.Helper()
		resp := doReq(t, client, "GET", e.srv.URL+"/api/projects/demo/tasks/XR-005", "")
		raw := body(t, resp)
		var detail struct{ Row boardRow }
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(raw), &detail) != nil {
			t.Fatalf("экран задачи: %d %s", resp.StatusCode, raw)
		}
		if strings.Contains(raw, wait.ReportDigest) || strings.Contains(raw, wait.Tree) {
			t.Fatalf("экран задачи выдал служебное состояние: %s", raw)
		}
		return detail.Row.AuditWait
	}
	if got := get(); got == nil || *got != wait.Status {
		t.Fatalf("ожидание из отдельного дерева: %+v", got)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(original, &report); err != nil {
		t.Fatal(err)
	}
	report.Architecture.Result = "checked"
	updated, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, updated, 0600); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != nil {
		t.Fatalf("ожидание из прежнего отчёта осталось: %+v", got)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	auditWaitGit(t, wait.Tree, "commit", "--allow-empty", "-qm", "следующий снимок")
	if got := get(); got != nil {
		t.Fatalf("ожидание из прежнего снимка осталось: %+v", got)
	}
}

func TestTaskDetailReportsUnreadableFile(t *testing.T) {
	e, client, _ := tasksEnv(t)
	path := filepath.Join(e.proj, taskFileRel("XR-002"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	note := getTask(t, client, e, "XR-002")["note"]
	if note != "не удалось прочитать файл задачи docs/tasks/XR-002.md" {
		t.Fatalf("причина ошибки чтения: %q", note)
	}
}

func TestTaskAuditWaitBrowser(t *testing.T) {
	chrome := findChrome()
	node, err := exec.LookPath("node")
	if err != nil || chrome == "" || !needPlaywright(t, node) {
		t.Skip("для проверки карточки нужны Chrome и Playwright")
	}
	e, _, path := auditWaitFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/task_audit_wait_browser.mjs",
		e.srv.URL, chrome, e.cfg.Token, path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("состояние аудита в карточке: %v\n%s", err, out)
	}
}
