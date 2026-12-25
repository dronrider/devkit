package continuation

import (
	"github.com/dronrider/devkit/internal/plannext"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
)

func TestLinkedPathAliases(t *testing.T) {
	_, a := fixture(t, step("plan", "слово", "auto"))
	t.Setenv("CODEX_THREAD_ID", "")
	b := filepath.Join(t.TempDir(), "B")
	if output, err := exec.Command("git", "-C", a, "clone", "--no-local", "--template=", a, b).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, output)
	}
	aliasA, aliasB := filepath.Join(t.TempDir(), "chat"), filepath.Join(t.TempDir(), "clone")
	for alias, root := range map[string]string{aliasA: a, aliasB: b} {
		if err := os.Symlink(root, alias); err != nil {
			t.Fatal(err)
		}
	}
	initial, err := plannext.Decide(a, taskID)
	if err != nil || initial.ProjectID == "" {
		t.Fatal(initial, err)
	}
	if _, err := tasklink.Prepare(a, aliasA, taskID, codex.SessionID); err == nil {
		t.Fatal("один каталог принят за два клона")
	}
	pair, err := tasklink.Prepare(aliasA, aliasB, taskID, codex.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := tasklink.Prepare(a, b, taskID, codex.SessionID)
	if err != nil || retry != pair {
		t.Fatal("повтор через прямой путь создал другой запуск", err)
	}
	rel, _ := plans.TaskPath(taskID)
	data, err := os.ReadFile(filepath.Join(b, rel))
	if err != nil {
		t.Fatal(err)
	}
	if err := tasklink.Expect(b, taskID, pair.Token, data); err != nil {
		t.Fatal(err)
	}
	if err := pair.Activate(); err != nil {
		t.Fatal(err)
	}
	for _, returned := range []bool{false, true} {
		pair.Returned = returned
		if err := pair.Save(); err != nil {
			t.Fatal(err)
		}
		for _, root := range []string{a, aliasA, b, aliasB} {
			l, err := tasklink.Lookup(root, taskID)
			if err != nil || l == nil || *l != pair {
				t.Fatalf("%s: %+v %v", root, l, err)
			}
			d, err := plannext.Decide(root, taskID)
			if err != nil || d.ProjectID != initial.ProjectID || d.StepKey == nil || *d.StepKey != "plan" {
				t.Fatalf("путь %s изменил проект %s или этап: %+v %v", root, initial.ProjectID, d, err)
			}
		}
	}
}

func TestLinkedOwner(t *testing.T) {
	for _, initial := range []string{"offered", "unknown", "late_confirmation"} {
		t.Run(initial, func(t *testing.T) {
			checkLinkedOwner(t, initial)
		})
	}
}

func checkLinkedOwner(t *testing.T, initial string) {
	engine, a := fixture(t, step("plan", "слово", "auto")+step("review", "слово", "auto"))
	t.Setenv("CODEX_THREAD_ID", "")
	b := filepath.Join(t.TempDir(), "B")
	if out, err := exec.Command("git", "-C", a, "clone", "--no-local", "--template=", a, b).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	l, err := tasklink.Prepare(a, b, taskID, codex.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := plans.TaskPath(taskID)
	raw, err := os.ReadFile(filepath.Join(b, rel))
	if err != nil {
		t.Fatal(err)
	}
	if err := tasklink.Expect(b, taskID, l.Token, raw); err != nil {
		t.Fatal(err)
	}
	if err := l.Activate(); err != nil {
		t.Fatal(err)
	}
	claim := call(t, engine, a, codex, "bind", nil, nil).Binding
	if claim == nil || claim.RunID != l.RunID {
		t.Fatal("нет владельца")
	}
	for _, root := range []string{a, b} {
		for _, source := range []Source{dashboard, opencode, {"codex", codex.Mode, "other"}} {
			for _, op := range []string{"status", "bind", "resume", "stop"} {
				res := call(t, engine, root, source, op, claim, nil)
				if res.Outcome != "ignored" || res.Binding != nil || res.Assignment != nil {
					t.Fatalf("%s %s получил задачу: %+v", source.Adapter, op, res)
				}
			}
		}
		g, err := taskstate.Acquire(engine.Home, root, taskID)
		if err != nil {
			t.Fatal(err)
		}
		err = g.Start("managed", "codex", "fixture", "one")
		g.Close()
		if err == nil {
			t.Fatal("второй управляемый исполнитель")
		}
	}
	file, err := location(a, taskID)
	if err != nil {
		t.Fatal(err)
	}
	r, err := read(file)
	if err != nil {
		t.Fatal(err)
	}
	state := "offered"
	if initial == "unknown" {
		state = initial
	}
	r.Delivery = &Delivery{AssignmentID: "uncertain", State: state, Attempt: 1}
	r.Dispatch = &Assignment{ID: "uncertain", Attempt: 1}
	if err = write(file, r); err != nil {
		t.Fatal(err)
	}
	if err := CheckReturn(l, codex.SessionID); initial == "unknown" && err == nil {
		t.Fatal("передача без сверки приёма")
	}
	stop := &Event{Kind: "codex_stop", ID: "repeat", TurnID: "first"}
	if initial == "unknown" {
		for _, op := range []string{"event", "resume"} {
			res := call(t, engine, a, codex, op, claim, stop)
			if res.Assignment != nil || res.Outcome != "wait" {
				t.Fatalf("выдача без подтверждения: %+v", res)
			}
		}
	}
	if got := call(t, engine, a, codex, "stop", claim, nil); got.Outcome != "stopped" {
		t.Fatal(got)
	}
	receipt := &Event{Kind: "delivery", ID: "history", AssignmentID: "uncertain", Attempt: 1,
		DeliveryState: "not_delivered", EvidenceID: "verified"}
	if initial == "late_confirmation" {
		unknown := &Event{Kind: "delivery", ID: "unclear", AssignmentID: "uncertain", Attempt: 1, DeliveryState: "unknown"}
		got := call(t, engine, a, codex, "event", claim, unknown)
		if got.Outcome != "stopped" || got.Delivery == nil || got.Delivery.State != "unknown" || got.Assignment != nil {
			t.Fatal(got)
		}
		if err := CheckReturn(l, codex.SessionID); err == nil {
			t.Fatal("нет подтверждения доставки при ручной остановке")
		}
		receipt.DeliveryState = "accepted"
	}
	got := call(t, engine, a, codex, "event", claim, receipt)
	if got.Outcome != "stopped" || got.Delivery != nil || got.Assignment != nil {
		t.Fatalf("сверка во время остановки: %+v", got)
	}
	if got := call(t, engine, a, codex, "event", claim, stop); got.Outcome != "stopped" || got.Assignment != nil {
		t.Fatal(got)
	}
	l.Returned = true
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if got := call(t, engine, a, codex, "status", nil, nil); got.Outcome != "stopped" {
		t.Fatal(got)
	}
	if got := call(t, engine, b, codex, "event", claim, stop); got.Assignment != nil || got.Outcome != "ignored" {
		t.Fatal(got)
	}
	if got := call(t, engine, a, codex, "resume", nil, nil); got.Binding == nil || got.Binding.RunID == claim.RunID {
		t.Fatal(got)
	}
	if got := call(t, engine, a, codex, "event", claim, stop); got.Assignment != nil || got.Outcome != "ignored" {
		t.Fatal(got)
	}
}
