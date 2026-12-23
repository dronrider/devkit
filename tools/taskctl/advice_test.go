package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/plans"
)

// writeDeploy кладёт обвязку выката проекта с нужным значением флага
// автономии: подсказка перед слиянием читает её живьём.
func writeDeploy(t *testing.T, root, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".devkit"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, deployConfigPath), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAutonomousFlag: флаг читается из плоского конфига, а без файла, без
// ключа и на мусорном значении остаётся снятым, как у shipctl.
func TestAutonomousFlag(t *testing.T) {
	root := setup(t)
	if autonomousFlag(root) {
		t.Fatal("без файла флаг поднят")
	}
	cases := []struct {
		body string
		want bool
	}{
		{"autonomous = true\n", true},
		{"# autonomous = true\ndeploy = echo\n", false},
		{"autonomous = false\n", false},
		{"autonomous = \"true\"\n", true},
		// Несимметричные кавычки не значение, а опечатка: снимать их с концов
		// независимо нельзя, иначе taskctl прочитает true там, где shipctl
		// остался на false, и утилиты назовут разные ветки развилки слияния.
		{"autonomous = 'true\"\n", false},
		{"autonomous = \"true\n", false},
		{"autonomous = ага\n", false},
		{"deploy = echo катим\n", false},
	}
	for _, c := range cases {
		writeDeploy(t, root, c.body)
		if got := autonomousFlag(root); got != c.want {
			t.Errorf("конфиг %q: жду %v, получил %v", c.body, c.want, got)
		}
	}
}

// TestNextAfterMove checks the advisory for older in-progress tasks without a snapshot.
func TestNextAfterMove(t *testing.T) {
	root := setup(t)
	const id = "XR-005"
	missing := nextAfterMove(root, id, SectInProgress)
	if !strings.HasPrefix(missing, "следующий шаг: ") || strings.Contains(missing, "\n") ||
		!strings.Contains(missing, "taskctl plan XR-005 --restore") {
		t.Fatalf("подсказка восстановления: %q", missing)
	}
	board, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cmdPlan(root, id, PlanParams{Restore: "Задача начата до сохранения плана"}); err != nil {
		t.Fatal(err)
	}
	restored, err := plans.ReadTask(root, id)
	if err != nil || restored == nil || restored.Current().Reason == "" {
		t.Fatalf("восстановленный снимок: %+v, %v", restored, err)
	}
	after, err := os.ReadFile(boardPath(root))
	if err != nil || string(board) != string(after) {
		t.Fatalf("восстановление изменило строку доски: %v", err)
	}
	if _, err := cmdPlan(root, id, PlanParams{Restore: "Повторный ввод"}); err == nil {
		t.Fatal("восстановление перезаписало существующий план")
	}
	next := nextAfterMove(root, id, SectInProgress)
	if !strings.Contains(next, "agentctl plan next "+id) || !strings.Contains(next, "[plan]") {
		t.Fatalf("после восстановления не показан этап: %q", next)
	}
}

// TestMoveAndClosePrintNextStep: подсказка доезжает до вывода самих команд
// перехода, а не только до своей функции.
func TestMoveAndClosePrintNextStep(t *testing.T) {
	root := setup(t)
	msg, err := cmdMove(root, "XR-002", SectInProgress, "", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	last := msg[strings.LastIndex(msg, "\n")+1:]
	if !strings.HasPrefix(last, "следующий шаг: XR-002 [") || !strings.Contains(last, "agentctl plan next XR-002") {
		t.Fatalf("move не печатает следующий шаг: %q", msg)
	}

	msg, err = cmdMove(root, "XR-002", SectCheck, "", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	last = msg[strings.LastIndex(msg, "\n")+1:]
	if !strings.HasPrefix(last, "следующий шаг: XR-002 [") || !strings.Contains(last, "agentctl plan next XR-002") {
		t.Fatalf("перевод в Check без подсказки: %q", msg)
	}

	if _, err := cmdDebtDone(root, "XR-002", DebtDoneParams{Note: "пересечений нет"}); err != nil {
		t.Fatal(err)
	}
	msg, err = cmdClose(root, CloseParams{ID: "XR-002", Date: "2026-08-09"})
	if err != nil {
		t.Fatal(err)
	}
	last = msg[strings.LastIndex(msg, "\n")+1:]
	if !strings.HasPrefix(last, "следующий шаг: очередь выката свободна") {
		t.Fatalf("close не печатает следующий шаг: %q", msg)
	}
}
