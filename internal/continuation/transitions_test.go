package continuation

import (
	"testing"

	"github.com/dronrider/devkit/internal/plannext"
)

func readyDecision(step string) plannext.Decision {
	return plannext.Decision{
		Task: taskID, State: plannext.Ready, StepKey: &step,
		Progress: "fresh-progress", Reason: plannext.Reason{Message: "Этап доступен."},
		Instruction: &plannext.Instruction{Title: step, By: "сам"},
	}
}

func TestRunRejectsDifferentTurn(t *testing.T) {
	engine := Engine{}
	d := readyDecision("migration")
	run := run{Active: true, Turn: &Turn{ID: "current"}}
	for _, event := range []*Event{
		{Kind: "turn_end", ID: "other-end", TurnID: "past"},
		{Kind: "result", ID: "other-result", TurnID: "past", ResultID: "past"},
	} {
		res, err := engine.event("", taskID, event, d, &run)
		if err != nil || res.Outcome != "ignored" || !run.Active || run.Turn.ID != "current" {
			t.Fatalf("чужой ход изменил запуск: %+v, %+v, %v", res, run, err)
		}
	}
	res, err := engine.event("", taskID, result("current-result", "current-outcome", nil), d, &run)
	if err != nil || res.Outcome != "ignored" {
		t.Fatalf("другой turn_id прошёл: %+v, %v", res, err)
	}
	completion := &Event{Kind: "result", ID: "good-end", ResultID: "good-outcome", TurnID: "current"}
	res, err = engine.event("", taskID, completion, d, &run)
	if err != nil || res.Outcome != "dispatch" || run.Active || run.Turn != nil {
		t.Fatalf("действующий ход не дал поручение: %+v, %+v, %v", res, run, err)
	}
}

func TestRunWakeUsesSavedWaitAfterFactsAdvance(t *testing.T) {
	engine := Engine{}
	d := readyDecision("migration")
	run := run{}
	waiting := d
	waiting.State = plannext.Waiting
	waiting.Request = &plannext.Request{Kind: "job", Ref: "job-1"}
	if res := run.issue(waiting); res.Outcome != "wait" || run.WaitID != "job-1" {
		t.Fatal(res)
	}
	wrong := &Event{Kind: "wake", ID: "old-event", WaitID: "job-0"}
	res, err := engine.event("", taskID, wrong, d, &run)
	if err != nil || res.Outcome != "ignored" || run.WaitID != "job-1" {
		t.Fatalf("чужое событие сняло ожидание: %+v, %v", res, err)
	}
	right := &Event{Kind: "wake", ID: "job-finished", WaitID: "job-1"}
	res, err = engine.event("", taskID, right, d, &run)
	if err != nil || res.Outcome != "dispatch" || run.WaitID != "" || res.Stage != "migration" {
		t.Fatalf("событие не продолжило этап: %+v, %v", res, err)
	}
}
