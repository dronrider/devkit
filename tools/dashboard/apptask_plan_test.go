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

func TestAppTaskPublicationIntakeKeepsRenderedQuestion(t *testing.T) {
	s := &server{cfg: &Config{Home: t.TempDir()}, now: time.Now}
	a := &appTask{sid: "root-005", task: "XR-005"}
	binding := &continuation.Binding{RunID: "run", ProjectID: "project"}
	q1 := continuation.Response{Outcome: "question", Binding: binding,
		Question: &continuation.Question{ID: "q1", Kind: "publication", Text: "Первый состав"}}
	q2 := continuation.Response{Outcome: "question", Binding: binding,
		Question: &continuation.Question{ID: "q2", Kind: "publication", Text: "Новый состав"}}
	queue := func(claim, text string) appTaskMessage {
		t.Helper()
		entry, err := s.appTaskQueueReply(a.sid, appTaskMessage{Claim: claim, Text: text,
			PublicationQuestion: s.appTaskPublicationQuestion(a.sid, text)})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	code := func(index int) string {
		t.Helper()
		feed := s.appFeedRead(a.sid)
		if len(feed) != index+1 || feed[index].App == nil {
			t.Fatalf("missing notice %d: %+v", index, feed)
		}
		value, _ := feed[index].App.Item["code"].(string)
		if value == "" || !strings.Contains(feed[index].Text, value) {
			t.Fatalf("code missing from rendered text: %+v", feed[index])
		}
		return value
	}

	early := queue("early", "да")
	s.appTaskPlanNote(a, q1)
	oldText := "да " + code(0)
	old := queue("on-q1", oldText)
	if got := appTaskReplyQuestion(q1, old); got != "q1" {
		t.Fatalf("reply did not attach to Q1: %q", got)
	}
	if got := s.appTaskPublicationQuestion("foreign", oldText); got != "" {
		t.Fatalf("neighboring chat gained an address: %q", got)
	}
	if got := appTaskReplyQuestion(q2, queue("before-q2", oldText)); got != "" {
		t.Fatalf("old code was reassigned before Q2: %q", got)
	}

	s.appTaskPlanNote(a, q2)
	newText := "да " + code(1)
	s.appTaskPlanNote(a, q2)
	_ = code(1)
	for _, entry := range []appTaskMessage{early, old, queue("old-after-q2", oldText), queue("early", "да")} {
		if got := appTaskReplyQuestion(q2, entry); got != "" {
			t.Fatalf("queued reply %+v was reassigned to %q", entry, got)
		}
	}
	if got := appTaskReplyQuestion(q2, queue("on-q2", newText)); got != "q2" {
		t.Fatalf("fresh reply did not attach to Q2: %q", got)
	}
}
