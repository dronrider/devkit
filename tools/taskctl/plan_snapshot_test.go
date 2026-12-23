package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/plans"
)

const migrationPlan = `title = "План проекта"
types = ["task"]

[work]
title = "разработка"
by = "сам"
trace = "слово"

[migration]
title = "проверка миграции"
by = "субагент"
trace = "tests"
paths = ["migrations/**"]
confirm = "auto"

[accept]
title = "приёмка"
by = "человек"
trace = "слово"
accept = ["user", "mixed"]
confirm = "manual"
`

func writeMigrationPlan(t *testing.T, root, text string) {
	t.Helper()
	dir := plans.ProjectDir(root)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "task.toml"), []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestMoveKeepsPlanAcrossReturnAndExplicitRevision(t *testing.T) {
	root := setup(t)
	writeMigrationPlan(t, root, migrationPlan)
	const id = "XR-004"
	if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	first, err := plans.ReadTask(root, id)
	if err != nil || first == nil {
		t.Fatalf("snapshot: %v, %v", first, err)
	}
	s := first.Current().Template.Stages
	if len(s) != 3 || s[1].Key != "migration" || s[1].Confirm != "auto" ||
		strings.Join(s[1].After, ",") != "work" || s[2].By != "человек" {
		t.Fatalf("initial plan: %+v", s)
	}

	writeMigrationPlan(t, root, strings.Replace(migrationPlan, `confirm = "auto"`, `confirm = "manual"`, 1))
	if _, err := cmdSet(root, SetParams{ID: id, Title: "Переименованная задача", Type: "bug"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, id, SectBlocked, "Ждём проверку", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	again, err := plans.ReadTask(root, id)
	if err != nil || again == nil || again.Current().Digest != first.Current().Digest ||
		len(again.Revisions) != 1 || again.TaskType != "task" {
		t.Fatalf("plan after returning: %v, %v", again, err)
	}
	if _, err := cmdPlan(root, id, PlanParams{Name: "poc"}); err == nil {
		t.Fatal("snapshot replacement without a reason passed")
	}
	if _, err := cmdPlan(root, id, PlanParams{Revise: "Нужна ручная проверка миграции"}); err != nil {
		t.Fatal(err)
	}
	revised, err := plans.ReadTask(root, id)
	if err != nil || revised == nil || len(revised.Revisions) != 2 || revised.Revisions[0].Digest != first.Current().Digest {
		t.Fatalf("revised plan: %v, %v", revised, err)
	}
	migration, _ := revised.Current().Template.Stage("migration")
	if migration.Confirm != "manual" || revised.Current().Reason == "" {
		t.Fatalf("missing revision: %+v", revised.Current())
	}
}

func TestMoveRejectsInvalidConfirmBeforeSaving(t *testing.T) {
	root := setup(t)
	const id = "XR-004"
	writeMigrationPlan(t, root, strings.Replace(migrationPlan, `confirm = "auto"`, `confirm = "atuo"`, 1))

	for _, move := range []func() (string, error){
		func() (string, error) { return cmdMoveDry(root, id, SectInProgress) },
		func() (string, error) { return cmdMove(root, id, SectInProgress, "", CommitOpts{}) },
	} {
		if _, err := move(); err == nil || !strings.Contains(err.Error(), "[migration] confirm") {
			t.Fatalf("wrong error: %v", err)
		}
	}
	if got := sect(t, root, id); got != SectBacklog {
		t.Fatalf("row moved to %s", got)
	}
	if snapshot, err := plans.ReadTask(root, id); snapshot != nil || err != nil {
		t.Fatalf("snapshot after failed move: %v, %v", snapshot, err)
	}
	writeMigrationPlan(t, root, migrationPlan)
	if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := plans.ReadTask(root, id); snapshot == nil || err != nil {
		t.Fatalf("snapshot after retry: %v, %v", snapshot, err)
	}
}

func TestLegacyMoveCheckRejectsInvalidConfirm(t *testing.T) {
	root := setup(t)
	writeMigrationPlan(t, root, strings.Replace(migrationPlan, `confirm = "auto"`, `confirm = "atuo"`, 1))
	const id = "XR-005"
	if _, err := cmdMoveDry(root, id, SectCheck); err == nil || !strings.Contains(err.Error(), "[migration] confirm") {
		t.Fatalf("wrong error for a task without a snapshot: %v", err)
	}
	if got := sect(t, root, id); got != SectInProgress {
		t.Fatalf("row moved to %s", got)
	}
}

func TestMoveRecordsPlanWithCyrillicID(t *testing.T) {
	root := setup(t)
	data, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath(root), []byte(strings.ReplaceAll(string(data), "XR-004", "ИРК-004")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(taskFileAbs(root, "XR-004"), taskFileAbs(root, "ИРК-004")); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMove(root, "ИРК-004", SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if plan, err := plans.ReadTask(root, "ИРК-004"); plan == nil || err != nil {
		t.Fatalf("plan for a Cyrillic ID: %v, %v", plan, err)
	}
}

func TestPlanKeepsLiveHumanAcceptanceAtGate(t *testing.T) {
	root := setup(t)
	writeMigrationPlan(t, root, strings.Replace(migrationPlan,
		"trace = \"слово\"\naccept =", "trace = \"review\"\ngate = [\"check\"]\naccept =", 1))
	const id = "XR-004"
	if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMoveDry(root, id, SectCheck); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdSet(root, SetParams{ID: id, Accept: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cmdMoveDry(root, id, SectCheck); err == nil || !strings.Contains(err.Error(), "этап «приёмка»") {
		t.Fatalf("gate ignored explicit human acceptance: %v", err)
	}
	if snapshot, err := plans.ReadTask(root, id); snapshot == nil || err != nil || snapshot.Accept != "agent" {
		t.Fatalf("original plan changed: %v, %v", snapshot, err)
	}
}

func TestPlanRetriesStartCommitWithoutOtherBoardEdits(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	const id = "XR-004"
	before := gitOut(t, root, "rev-parse", "HEAD")
	writeHook(t, root, "pre-commit", "#!/bin/sh\nexit 1\n")
	start := func() (string, error) {
		return runCLI(t, "-C", root, "move", id, "in-progress", "-m", "docs(tasks): XR-004 в работу")
	}
	if out, err := start(); err == nil {
		t.Fatalf("commit hook did not interrupt start: %s", out)
	}
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	board, err := os.ReadFile(boardPath(root))
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(board), "Задача в работе", "Чужая правка", 1)
	if err := os.WriteFile(boardPath(root), []byte(edited), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := start(); err == nil || !strings.Contains(string(out), "автоматический коммит старта требует сверки") {
		t.Fatalf("foreign board change was not refused: %v, %s", err, out)
	}
	if got := gitOut(t, root, "rev-parse", "HEAD"); got != before {
		t.Fatalf("refusal moved HEAD: %s -> %s", before, got)
	}
	if err := os.WriteFile(boardPath(root), board, 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := start(); err != nil {
		t.Fatalf("retry failed: %v, %s", err, out)
	}
	if paths := gitOut(t, root, "show", "--pretty=", "--name-only", "HEAD"); paths != "docs/TASKS.md\ndocs/tasks/XR-004-plan.json" {
		t.Fatalf("retry committed unexpected paths: %s", paths)
	}
}

func TestPlanNeighborDoesNotCommitAnUnfinishedStart(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	head := gitOut(t, root, "rev-parse", "HEAD")
	writeHook(t, root, "pre-commit", "#!/bin/sh\nexit 1\n")

	move := func(id string) (string, error) {
		return runCLI(t, "-C", root, "move", id, "in-progress", "-m", "docs(tasks): "+id+" в работу")
	}
	if out, err := move("XR-004"); err == nil {
		t.Fatalf("commit hook did not interrupt first start: %s", out)
	}
	if err := os.Remove(filepath.Join(root, ".git", "hooks", "pre-commit")); err != nil {
		t.Fatal(err)
	}
	if out, err := move("XR-002"); err == nil || !strings.Contains(out, "доска ждёт коммит старта XR-004") {
		t.Fatalf("second start did not report the first one: %v, %s", err, out)
	}
	if got := gitOut(t, root, "rev-parse", "HEAD"); got != head {
		t.Fatalf("second start committed the unfinished board: %s -> %s", head, got)
	}
	if got := sect(t, root, "XR-002"); got != SectBacklog {
		t.Fatalf("second start changed the board: %s", got)
	}
	if snapshot, err := plans.ReadTask(root, "XR-002"); snapshot != nil || err != nil {
		t.Fatalf("second start created a plan: %v, %v", snapshot, err)
	}

	for _, id := range []string{"XR-004", "XR-002"} {
		if out, err := move(id); err != nil {
			t.Fatalf("retry %s: %v, %s", id, err, out)
		}
		if got := gitOut(t, root, "show", "--format=", "--name-only", "HEAD"); got != "docs/TASKS.md\ndocs/tasks/"+id+"-plan.json" {
			t.Fatalf("retry %s committed unexpected files: %s", id, got)
		}
	}
}

func TestPlanNeighborsCanMoveWithoutCommit(t *testing.T) {
	root := setup(t)
	gitSetup(t, root)
	head := gitOut(t, root, "rev-parse", "HEAD")
	for _, id := range []string{"XR-004", "XR-002"} {
		if _, err := cmdMove(root, id, SectInProgress, "", CommitOpts{}); err != nil {
			t.Fatal(err)
		}
		if snapshot, err := plans.ReadTask(root, id); snapshot == nil || err != nil {
			t.Fatalf("%s: snapshot %v, %v", id, snapshot, err)
		}
	}
	if _, err := (CommitOpts{Msg: "docs(tasks): обновить доску"}).apply(root, []string{startBoard}); err == nil ||
		!strings.Contains(err.Error(), "XR-002, XR-004") {
		t.Fatalf("board-only commit did not report both uncommitted plans: %v", err)
	}
	if got := gitOut(t, root, "rev-parse", "HEAD"); got != head {
		t.Fatalf("unexpected commit: %s -> %s", head, got)
	}
}
