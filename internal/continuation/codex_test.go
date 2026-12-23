package continuation

import (
	"testing"

	"github.com/dronrider/devkit/internal/plannext"
)

func TestCodexStopUsesSavedProgressInSameTurn(t *testing.T) {
	engine, root := fixture(t, step("tests", "слово", "auto")+step("review", "слово", "auto")+
		step("merge_fixture", "слово", "auto")+step("publish", "слово", "manual"))
	binding := call(t, engine, root, codex, "bind", nil, nil).Binding
	stop := &Event{Kind: "codex_stop", ID: "same-stop", TurnID: "same-turn"}
	if got := call(t, engine, root, codex, "event", binding, stop); got.ReasonCode != "no_progress" {
		t.Fatal(got)
	}
	record := func(key string) {
		t.Helper()
		d, err := plannext.Decide(root, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if err := plannext.Record(root, taskID, plannext.Result{StepKey: key, Progress: d.Progress, Outcome: "passed", Note: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []struct{ result, next string }{{"tests", "review"}, {"review", "merge_fixture"}} {
		record(entry.result)
		if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "dispatch" || got.Stage != entry.next {
			t.Fatal(got)
		}
		if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome == "dispatch" {
			t.Fatal(got)
		}
	}
	record("merge_fixture")
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "question" {
		t.Fatal(got)
	}
	other := call(t, engine, root, opencode, "resume", nil, nil)
	if other.Outcome != "question" || other.Binding == nil {
		t.Fatal(other)
	}
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "ignored" {
		t.Fatal(got)
	}
}

func TestCodexStopLeavesManagedOwner(t *testing.T) {
	engine, root := fixture(t, step("tests", "слово", "auto"))
	binding := call(t, engine, root, dashboard, "bind", nil, nil).Binding
	stop := &Event{Kind: "codex_stop", ID: "stop", TurnID: "turn"}
	if got := call(t, engine, root, codex, "bind", nil, nil); got.Outcome != "ignored" {
		t.Fatal(got)
	}
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "ignored" {
		t.Fatal(got)
	}
	if got := call(t, engine, root, dashboard, "event", binding, stop); got.Outcome != "ignored" {
		t.Fatal(got)
	}
}

func TestCodexRestoreReleasesOnlyLostInitialTurn(t *testing.T) {
	engine, root := fixture(t, step("tests", "слово", "auto"))
	binding := call(t, engine, root, codex, "bind", nil, nil).Binding
	if got := call(t, engine, root, codex, "resume", nil, nil); got.Outcome != "wait" {
		t.Fatal(got)
	}
	recover := &Event{Kind: "codex_recover", ID: "restore", TurnID: "lost-turn"}
	if got := call(t, engine, root, codex, "event", binding, recover); got.Outcome != "bound" {
		t.Fatal(got)
	}
	got := call(t, engine, root, codex, "resume", nil, nil)
	if got.Outcome != "dispatch" || got.Binding == nil || *got.Binding == *binding {
		t.Fatal(got)
	}
	if ack := call(t, engine, root, codex, "event", got.Binding, recover); ack.Delivery == nil {
		t.Fatal(ack)
	}
	if again := call(t, engine, root, codex, "resume", nil, nil); again.Outcome != "wait" {
		t.Fatal(again)
	}
}
