package plannext

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/trace"
)

func TestRecoverCustomPlanAndTestProof(t *testing.T) {
	stages := step("inventory", trace.WordWord, plans.ConfirmAuto) + step("exercise", trace.WordTests, plans.ConfirmAuto) + step("publish_notes", trace.WordWord, plans.ConfirmAuto)
	b, tree := fixture(t, stages, true)
	put(t, tree, "calc_test.go", "package calc\n")
	d := want(t, b, Ready, "inventory")
	if err := Record(b, sampleID, Result{StepKey: "inventory", Progress: d.Progress, Outcome: "passed", Note: "Сверены таблицы схемы"}); err != nil {
		t.Fatal(err)
	}
	want(t, b, Ready, "exercise")
	if err := RunTests(b, sampleID, "exercise", []string{"test", "-f", "calc_test.go"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	want(t, b, Ready, "publish_notes")
	a := filepath.Join(t.TempDir(), "origin")
	g(t, b, "init", "-q", a)
	a, err := tasklink.Canonical(a)
	if err != nil {
		t.Fatal(err)
	}
	b, err = tasklink.Canonical(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := tasklink.RememberOrigin(b, sampleID, "owner", "abcdef0123456789abcdef0123456789"); err != nil {
		t.Fatal(err)
	}
	l, _, _, err := tasklink.PrepareRecovery(a, b, sampleID, "owner", "abcdef0123456789abcdef0123456789")
	if err != nil {
		t.Fatal(err)
	}
	if err := StageRecovery(l); err != nil {
		t.Fatal(err)
	}
	if err := l.CommitRecovery(); err != nil {
		t.Fatal(err)
	}
	want(t, a, Ready, "publish_notes")
	put(t, tree, "src.txt", "changed\n")
	want(t, a, Ready, "exercise")
}

func TestRecordDuringBoardTransaction(t *testing.T) {
	root, _ := fixture(t, step("inventory", trace.WordWord, plans.ConfirmAuto), false)
	d := want(t, root, Ready, "inventory")
	result := Result{StepKey: "inventory", Progress: d.Progress, Outcome: "passed", Note: "Проверен состав"}
	board, err := drafttx.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	defer board.Close()
	saved := make(chan error, 1)
	go func() { saved <- Record(root, sampleID, result) }()
	select {
	case err := <-saved:
		if err == nil || !strings.Contains(err.Error(), "Повторите после завершения записи") {
			t.Fatalf("ожидался отказ при занятой доске, получен %v", err)
		}
	case <-time.After(5 * time.Second):
		board.Close()
		<-saved
		t.Fatal("запись результата ждёт блокировку доски под блокировкой задачи")
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Record(root, sampleID, result); err != nil {
		t.Fatalf("повтор после записи доски: %v", err)
	}
}
