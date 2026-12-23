package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plans"
)

func TestAppTaskPlanOrderReservesFirst(t *testing.T) {
	home, project, devkit := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DEVKIT_HOME", devkit)
	putDoc(t, devkit, "kit/skills/board-task/task-run.py", "")
	putDoc(t, devkit, "kit/harness/managed/dashboard.toml", "[continuation]\nadapter = \"dashboard\"\nmodes = [\"managed\"]\n")
	const id = "XR-005"
	putDoc(t, project, "docs/TASKS.md", `# Доска

## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|----|--------|-----|---|---|------|-------|
| XR-005 | Стенд | task | P1 | 67 (50+10+3+0+4) | M | [tasks/XR-005.md](tasks/XR-005.md) |

## Check

Нет.

## Blocked

Нет.

## Backlog

Нет.
`)
	putDoc(t, project, "docs/tasks/XR-005.md", "# Стенд\n")
	template, err := plans.Parse("task.toml", `title = "Проверка"

[migration]
title = "Проверка миграции"
by = "сам"
trace = "слово"
confirm = "auto"
`)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(plans.NewSnapshot(id, "task", "agent", template, time.Unix(1, 0)))
	if err != nil {
		t.Fatal(err)
	}
	path, err := plans.TaskPath(id)
	if err != nil {
		t.Fatal(err)
	}
	putDoc(t, project, path, string(snapshot))
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + os.DevNull,
			"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	a := &appTask{sid: "root-005", root: project, task: id, home: home}
	s := &server{}
	order, assignment, err := s.appTaskPlanOrder(a, nil, "Исходный заказ", appTaskMessage{})
	if err != nil || assignment == nil || !strings.Contains(order, "Этап [migration]") ||
		!strings.Contains(order, "Исходный заказ") || a.planBinding == nil {
		t.Fatalf("первый заказ %q, поручение %+v, ошибка %v", order, assignment, err)
	}
	status, err := a.continuation("status", nil, nil)
	if err != nil || status.Outcome != "wait" || status.Assignment != nil ||
		status.Delivery == nil || status.Delivery.AssignmentID != assignment.ID {
		t.Fatalf("состояние после выдачи %+v, ошибка %v", status, err)
	}
}

func TestAppTaskResumeRecognizesRetiredTransport(t *testing.T) {
	a := &appTask{resumePlan: true}
	turn, err := a.reconcilePlanTurn(nil, continuation.Response{Retired: true})
	if err != nil || turn != nil {
		t.Fatalf("остановленный транспорт на явном продолжении: %+v, %v", turn, err)
	}
}
