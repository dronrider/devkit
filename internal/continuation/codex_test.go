package continuation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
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
	if late := call(t, engine, root, codex, "bind", binding, nil); late.Outcome != "ignored" || late.Binding != nil {
		t.Fatalf("stale run rebound: %+v", late)
	}
	if ack := call(t, engine, root, codex, "event", got.Binding, recover); ack.Delivery == nil {
		t.Fatal(ack)
	}
	if again := call(t, engine, root, codex, "resume", nil, nil); again.Outcome != "wait" {
		t.Fatal(again)
	}
}

func TestCodexWaitsForLiveReviewWithoutCreditingIt(t *testing.T) {
	plan := strings.Replace(step("review", "review", "auto"), "by = \"сам\"", "by = \"субагент\"", 1)
	engine, root := fixture(t, plan)
	binding := call(t, engine, root, codex, "bind", nil, nil).Binding
	const work = "review-worker"
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := stage.OpenWork(engine.Home, canonical, taskID, stage.Review, "independent", work, time.Now()); err != nil {
		t.Fatal(err)
	}
	stop := &Event{Kind: "codex_stop", ID: "review-stop", TurnID: "one-turn"}
	if got := call(t, engine, root, codex, "event", binding, stop); got.ReasonCode != "worker_unverified" {
		t.Fatal(got)
	}
	if err := taskstate.RegisterHandoff(engine.Home, root, taskID, taskstate.Handoff{
		Work: work, Kind: stage.Review, Round: 1, Tree: root, Harness: "codex", WorkerPID: os.Getpid(),
	}); err != nil {
		t.Fatal(err)
	}
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "wait" || got.ReasonCode != "worker_running" || got.WaitID == "" {
		t.Fatal(got)
	}
	if err := taskstate.ReturnHandoff(engine.Home, root, taskID, work, taskstate.HandoffReturn{}); err != nil {
		t.Fatal(err)
	}
	d, err := plannext.Decide(root, taskID)
	if err != nil || d.State != plannext.Ready || d.Reason.Code != "review_required" {
		t.Fatalf("review without a verdict must still be required: %+v %v", d, err)
	}
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome == "dispatch" {
		t.Fatal(got)
	}
}

func TestCodexProfileDisabledWhileStopWaits(t *testing.T) {
	engine, root := fixture(t, step("tests", "слово", "auto")+step("review", "слово", "auto"))
	enabled := true
	engine.Supported = func(string, Source) (bool, error) { return enabled, nil }
	binding := call(t, engine, root, codex, "bind", nil, nil).Binding
	stop := &Event{Kind: "codex_stop", ID: "same-stop", TurnID: "same-turn"}
	record := func(outcome string) {
		t.Helper()
		d, err := plannext.Decide(root, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if err := plannext.Record(root, taskID, plannext.Result{StepKey: "tests", Progress: d.Progress, Outcome: outcome, Note: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	record("started")
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "wait" || got.ReasonCode != "step_running" {
		t.Fatal(got)
	}
	enabled = false
	record("passed")
	if got := call(t, engine, root, codex, "event", binding, stop); got.Outcome != "stopped" || got.ReasonCode != "adapter_unsupported" || got.Assignment != nil {
		t.Fatal(got)
	}
	if status := call(t, engine, root, codex, "status", nil, nil); status.Delivery != nil || status.Stage != "review" {
		t.Fatal(status)
	}
}

func TestCodexBound(t *testing.T) {
	valid := &Binding{ProjectID: "project", RunID: "run"}
	for _, c := range []struct {
		outcome string
		binding *Binding
		want    bool
	}{
		{"bound", valid, true}, {"wait", valid, true}, {"question", valid, true},
		{"bound", nil, false}, {"bound", &Binding{RunID: "run"}, false}, {"bound", &Binding{ProjectID: "project"}, false},
		{"ignored", valid, false}, {"stopped", valid, false}, {"done", valid, false}, {"dispatch", valid, false}, {"", valid, false},
	} {
		if got := (Response{Outcome: c.outcome, Binding: c.binding}).CodexBound(); got != c.want {
			t.Errorf("%s %+v: got %v", c.outcome, c.binding, got)
		}
	}
}
