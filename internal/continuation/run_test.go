package continuation

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/runsguard"
	"github.com/dronrider/devkit/internal/taskstate"
)

func TestMain(m *testing.M) { os.Exit(runsguard.Guard(m)) }

const taskID = "XR-005"

var dashboard = Source{"dashboard", "managed", "dashboard-root"}
var codex = Source{"codex", "standalone", "codex-root"}
var opencode = Source{"opencode", "standalone", "opencode-root"}

func fixture(t *testing.T, stages string) (Engine, string) {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	put := func(rel, contents string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("docs/TASKS.md", "# Доска\n\n## In progress\n\n"+
		"| ID | Задача | Тип | P | R | Цена | Ссылка |\n|----|--------|-----|---|---|------|-------|\n"+
		"| XR-005 | Стенд | task | P1 | 67 (50+10+3+0+4) | M | [tasks/XR-005.md](tasks/XR-005.md) |\n\n## Check\n\nНет.\n\n## Blocked\n\nНет.\n\n## Backlog\n\nНет.\n")
	put("docs/tasks/XR-005.md", "# Проверка продолжения\n")
	tpl, err := plans.Parse("task.toml", "name = \"task\"\ntitle = \"Стенд\"\n"+stages)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := plans.NewSnapshot(taskID, "task", "agent", tpl, time.Unix(1, 0))
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	path, err := plans.TaskPath(taskID)
	if err != nil {
		t.Fatal(err)
	}
	put(path, string(raw))
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	return Engine{Home: home}, root
}

func step(key, trace, confirm string) string {
	return fmt.Sprintf("\n[%s]\ntitle = %q\nby = \"сам\"\ntrace = %q\nconfirm = %q\n", key, key, trace, confirm)
}

func call(t *testing.T, engine Engine, root string, source Source, op string, b *Binding, ev *Event) Response {
	t.Helper()
	r, err := engine.Handle(root, taskID, Request{Version: 1, Source: source, Op: op, Binding: b, Event: ev})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func result(id, resultID string, a *Assignment) *Event {
	ev := &Event{Kind: "result", ID: id, ResultID: resultID, TurnID: "one-turn"}
	if a != nil {
		ev.AssignmentID, ev.Attempt = a.ID, a.Attempt
	}
	return ev
}

func TestDoubleResultAndUnknownDelivery(t *testing.T) {
	engine, root := fixture(t, step("migration", "слово", "auto"))
	b := call(t, engine, root, dashboard, "bind", nil, nil).Binding
	if b == nil {
		t.Fatal("no binding")
	}
	ch := make(chan Response, 2)
	var group sync.WaitGroup
	for _, id := range []string{"shell", "client"} {
		group.Go(func() {
			r, err := engine.Handle(root, taskID, Request{Version: 1, Op: "event", Source: dashboard, Binding: b, Event: result(id, "initial", nil)})
			if err != nil {
				t.Error(err)
			}
			ch <- r
		})
	}
	group.Wait()
	close(ch)
	var a *Assignment
	for r := range ch {
		if r.Outcome == "dispatch" {
			if a != nil || r.Stage != "migration" {
				t.Fatalf("extra or incorrect dispatch %+v", r)
			}
			a = r.Assignment
		}
	}
	if a == nil {
		t.Fatal("no assignment")
	}
	if r := call(t, engine, root, codex, "event", b, result("late", "initial", nil)); r.Outcome != "ignored" {
		t.Fatal(r)
	}
	lost := &Event{Kind: "delivery", ID: "lost", AssignmentID: a.ID, DeliveryState: "unknown"}
	if r := call(t, engine, root, dashboard, "event", b, lost); r.Outcome != "wait" {
		t.Fatal(r)
	}
	if r := call(t, engine, root, opencode, "resume", nil, nil); r.Outcome != "wait" || r.Binding != nil {
		t.Fatal(r)
	}
	lost.ID, lost.DeliveryState, lost.EvidenceID = "rejected", "not_delivered", "before-send"
	r := call(t, engine, root, dashboard, "event", b, lost)
	if r.Outcome != "dispatch" || r.Assignment.ID != a.ID || r.Assignment.Attempt != 2 {
		t.Fatal(r)
	}
	lost.ID = "late-rejected"
	if r := call(t, engine, root, dashboard, "event", b, lost); r.Outcome != "ignored" {
		t.Fatal(r)
	}
}

func TestHandoffKeepsQuestionAndStopFencesResult(t *testing.T) {
	engine, root := fixture(t, step("push", "merged", "manual"))
	d, err := plannext.Decide(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	op := plannext.Operation{
		StepKey: "push", PlanRevision: *d.PlanRevision, State: plannext.Question,
		Subject: &plannext.Subject{Kind: "publication", Ref: "fixture-candidate"},
		Code:    "approval_required", Message: "Опубликовать сохранённый состав?",
		Resume: "Ответить человеку.", Request: &plannext.Request{Kind: "publication", Ref: "publish-42"},
	}
	if err := plannext.SetOperation(root, taskID, op); err != nil {
		t.Fatal(err)
	}
	old := call(t, engine, root, codex, "bind", nil, nil).Binding
	before := call(t, engine, root, codex, "status", nil, nil)
	after := call(t, engine, root, opencode, "resume", nil, nil)
	if before.Question == nil || before.Question.Kind != "publication" || after.Question == nil || *before.Question != *after.Question || after.Binding == nil || after.Binding.RunID == old.RunID {
		t.Fatalf("question or run lost: %+v -> %+v", before, after)
	}
	reply := &Event{Kind: "reply", ID: "reply", QuestionID: before.Question.ID, MessageID: "user-1", Text: "  Да.\n"}
	if r := call(t, engine, root, codex, "event", old, reply); r.Outcome != "ignored" {
		t.Fatal(r)
	}
	if _, err := ReadReply(root, taskID, before.Question.ID, "user-1"); !os.IsNotExist(err) {
		t.Fatalf("foreign reply accepted: %v", err)
	}
	if r := call(t, engine, root, opencode, "event", after.Binding, reply); r.Outcome != "question" {
		t.Fatal(r)
	}
	got, err := ReadReply(root, taskID, before.Question.ID, "user-1")
	if err != nil || got.Text != reply.Text || got.Binding != *after.Binding {
		t.Fatalf("real reply lost: %+v %v", got, err)
	}
	call(t, engine, root, opencode, "stop", after.Binding, nil)
	for _, id := range []string{"completion", "completion", "replay"} {
		r := call(t, engine, root, opencode, "event", after.Binding, result(id, "late", nil))
		if r.Outcome != "stopped" {
			t.Fatal(r)
		}
	}
}

func TestProgressWithinSameTurnAndIdleLimit(t *testing.T) {
	var stages string
	for i := 1; i <= 8; i++ {
		stages += step(fmt.Sprintf("stage%d", i), "слово", "auto")
	}
	engine, root := fixture(t, stages)
	b := call(t, engine, root, codex, "bind", nil, nil).Binding
	var a *Assignment
	for i := 1; i <= 8; i++ {
		id := fmt.Sprintf("result%d", i)
		r := call(t, engine, root, codex, "event", b, result(id, id, a))
		if r.Outcome != "dispatch" || r.Stage != fmt.Sprintf("stage%d", i) {
			t.Fatalf("step %d: %+v", i, r)
		}
		a = r.Assignment
		if i == 8 {
			break
		}
		d, err := plannext.Decide(root, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if err := plannext.Record(root, taskID, plannext.Result{StepKey: *d.StepKey, Progress: d.Progress, Outcome: "passed", Note: "Проверено на стенде."}); err != nil {
			t.Fatal(err)
		}
	}
	r := call(t, engine, root, codex, "event", b, result("retry1", "retry1", a))
	if r.Outcome != "dispatch" {
		t.Fatal(r)
	}
	r = call(t, engine, root, codex, "event", b, result("retry2", "retry2", r.Assignment))
	if r.Outcome != "stopped" || r.ReasonCode != "no_progress" {
		t.Fatal(r)
	}
}

func TestProfileCanAddAdapterAndResumeAfterUnavailable(t *testing.T) {
	engine, root := fixture(t, step("check", "слово", "auto"))
	profiles := t.TempDir()
	data := []byte("[continuation]\nadapter = \"test-other\"\nmodes = [\"standalone\"]\n")
	if err := os.WriteFile(filepath.Join(profiles, "test-other.toml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	engine.Supported = func(_ string, source Source) (bool, error) { return Supports(profiles, source) }
	source := Source{"test-other", "standalone", "first"}
	first := call(t, engine, root, source, "bind", nil, nil)
	if first.Outcome != "bound" || first.Binding == nil {
		t.Fatal(first)
	}
	ev := &Event{Kind: "environment", ID: "dependency-missing", EnvironmentState: "unavailable", Reason: "Клиент отключён."}
	if r := call(t, engine, root, source, "event", first.Binding, ev); r.Outcome != "stopped" {
		t.Fatal(r)
	}
	second := call(t, engine, root, Source{"test-other", "standalone", "second"}, "resume", nil, nil)
	if second.Outcome != "dispatch" || second.Binding == nil || second.Binding.RunID == first.Binding.RunID {
		t.Fatal(second)
	}
	if r := call(t, engine, root, source, "event", first.Binding, result("late", "late", nil)); r.Outcome != "ignored" {
		t.Fatal(r)
	}
}

func TestManagedFirstTurnAndStopRetirement(t *testing.T) {
	engine, root := fixture(t, step("first", "слово", "auto"))
	b := call(t, engine, root, dashboard, "bind", nil, nil).Binding
	first := call(t, engine, root, dashboard, "event", b, &Event{Kind: "start_turn", ID: "first"})
	if first.Outcome != "dispatch" || first.Stage != "first" || first.Assignment == nil {
		t.Fatal(first)
	}
	turn := &Turn{ID: "current-turn", AssignmentID: first.Assignment.ID, Attempt: first.Assignment.Attempt}
	call(t, engine, root, dashboard, "event", b, &Event{Kind: "checkpoint", ID: "accepted", Turn: turn})
	if r := call(t, engine, root, dashboard, "event", b, result("different-turn", "foreign", first.Assignment)); r.Outcome != "ignored" {
		t.Fatal(r)
	}
	wrongEnd := &Event{Kind: "turn_end", ID: "wrong-end", TurnID: "different-turn",
		AssignmentID: first.Assignment.ID, Attempt: first.Assignment.Attempt}
	if r := call(t, engine, root, dashboard, "event", b, wrongEnd); r.Outcome != "ignored" {
		t.Fatal(r)
	}
	if r := call(t, engine, root, opencode, "resume", nil, nil); r.Outcome != "wait" {
		t.Fatal(r)
	}
	second := call(t, engine, root, dashboard, "event", b, &Event{Kind: "start_turn", ID: "other"})
	if second.Outcome != "ignored" {
		t.Fatal(second)
	}
	if r := call(t, engine, root, dashboard, "event", b, &Event{Kind: "retired", ID: "false-retirement"}); r.Outcome != "ignored" || r.Retired {
		t.Fatal(r)
	}
	call(t, engine, root, dashboard, "stop", b, nil)
	if r := call(t, engine, root, dashboard, "resume", nil, nil); r.Outcome != "wait" {
		t.Fatal(r)
	}
	call(t, engine, root, dashboard, "event", b, &Event{Kind: "retired", ID: "transport-dead"})
	resumed := call(t, engine, root, dashboard, "resume", nil, nil)
	if resumed.Outcome != "dispatch" || resumed.Binding.RunID == b.RunID || resumed.Assignment.ID == first.Assignment.ID {
		t.Fatal(resumed)
	}
	if r := call(t, engine, root, dashboard, "event", b, result("late", "late", first.Assignment)); r.Outcome != "ignored" {
		t.Fatal(r)
	}
}

func TestRepeatedRetirementDoesNotRepeatUnverifiedPublication(t *testing.T) {
	engine, root := fixture(t, step("push", "pushed", "manual"))
	d, err := plannext.Decide(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	op := plannext.Operation{
		StepKey: "push", PlanRevision: *d.PlanRevision, State: plannext.Ready,
		Code: "approval_recorded", Message: "Разрешён сохранённый состав.",
		Resume:  "Сверить состав перед операцией.",
		Subject: &plannext.Subject{Kind: "publication", Ref: "fixture-candidate"},
	}
	if err := plannext.SetOperation(root, taskID, op); err != nil {
		t.Fatal(err)
	}
	b := call(t, engine, root, dashboard, "bind", nil, nil).Binding
	if r := call(t, engine, root, dashboard, "event", b, &Event{Kind: "start_turn", ID: "first"}); r.Outcome != "dispatch" {
		t.Fatal(r)
	}
	call(t, engine, root, dashboard, "stop", b, nil)
	for _, id := range []string{"retired-1", "retired-1", "retired-2"} {
		call(t, engine, root, dashboard, "event", b, &Event{Kind: "retired", ID: id})
	}
	for i := 0; i < 2; i++ {
		r := call(t, engine, root, dashboard, "resume", nil, nil)
		if r.Outcome != "stopped" || r.ReasonCode != "unverified_result" {
			t.Fatal(r)
		}
	}
}

func TestStandaloneCannotResumeLiveManagedHeadBeforeBinding(t *testing.T) {
	engine, root := fixture(t, step("check", "слово", "auto"))
	g, err := taskstate.Acquire(engine.Home, root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	err = g.StartRun(taskstate.Run{AppChat: dashboard.SessionID, ID: "pending-dashboard", PID: os.Getpid()})
	g.Close()
	if err != nil {
		t.Fatal(err)
	}
	r := call(t, engine, root, codex, "resume", nil, nil)
	if r.Outcome != "wait" || r.ReasonCode != "managed_head_active" || r.Binding != nil || r.Assignment != nil {
		t.Fatal(r)
	}
}

func TestProfileNamesInvalidMode(t *testing.T) {
	dir := t.TempDir()
	data := []byte("[continuation]\nadapter = \"codex\"\nmodes = [\"standalnoe\"]\n")
	if err := os.WriteFile(filepath.Join(dir, "codex.toml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	supported, err := Supports(dir, codex)
	if err == nil || !strings.Contains(err.Error(), "modes") || !strings.Contains(err.Error(), "standalnoe") || supported {
		t.Fatalf("профиль: поддержка %t, ошибка %v", supported, err)
	}
}

func TestOpenCodeDefersOfferBeforeSending(t *testing.T) {
	engine, root := fixture(t, step("migration", "слово", "auto"))
	binding := call(t, engine, root, opencode, "bind", nil, nil).Binding
	first := call(t, engine, root, opencode, "event", binding, result("result", "completed", nil))
	if first.Outcome != "dispatch" {
		t.Fatal(first)
	}
	ev := &Event{Kind: "delivery", ID: "defer", AssignmentID: first.Assignment.ID, Attempt: first.Assignment.Attempt,
		DeliveryState: "not_delivered", EvidenceID: "preflight", Deferred: true}
	if got := call(t, engine, root, opencode, "event", binding, ev); got.Outcome != "bound" || got.Delivery != nil || got.Assignment != nil {
		t.Fatalf("unsent offer was retained or retried: %+v", got)
	}
	next := call(t, engine, root, opencode, "event", binding, result("next", "clarification", nil))
	if next.Outcome != "dispatch" || next.Assignment.ID == first.Assignment.ID {
		t.Fatalf("native clarification did not issue a fresh assignment: %+v", next)
	}
	call(t, engine, root, opencode, "event", binding, &Event{Kind: "delivery", ID: "lost",
		AssignmentID: next.Assignment.ID, Attempt: next.Assignment.Attempt, DeliveryState: "unknown"})
	ev.ID, ev.AssignmentID, ev.Attempt = "wrong-defer", next.Assignment.ID, next.Assignment.Attempt
	if got := call(t, engine, root, opencode, "event", binding, ev); got.Outcome != "ignored" {
		t.Fatalf("unknown HTTP acceptance treated as unsent: %+v", got)
	}
	if got := call(t, engine, root, opencode, "status", nil, nil); got.Delivery == nil || got.Delivery.State != "unknown" {
		t.Fatalf("unknown acceptance lost: %+v", got)
	}
}

func TestOpenCodeFailureClosesOnlyTheRecordedTurn(t *testing.T) {
	engine, root := fixture(t, step("tests", "слово", "auto"))
	binding := call(t, engine, root, opencode, "bind", nil, nil).Binding
	first := call(t, engine, root, opencode, "event", binding, result("first", "initial", nil))
	if first.Outcome != "dispatch" || first.Assignment == nil {
		t.Fatal(first)
	}
	assignment := first.Assignment
	call(t, engine, root, opencode, "event", binding, &Event{
		Kind: "delivery", ID: "accept", AssignmentID: assignment.ID, Attempt: assignment.Attempt,
		DeliveryState: "accepted", EvidenceID: "recorded",
	})
	call(t, engine, root, opencode, "event", binding, &Event{
		Kind: "environment", ID: "error", EnvironmentState: "unavailable", Reason: "Ошибка OpenCode.",
	})
	ended := &Event{Kind: "turn_end", ID: "foreign-end", TurnID: "foreign",
		AssignmentID: assignment.ID, Attempt: assignment.Attempt}
	if got := call(t, engine, root, opencode, "event", binding, ended); got.Delivery == nil {
		t.Fatalf("foreign turn closed the active delivery: %+v", got)
	}
	ended.ID, ended.TurnID = "recorded-end", "recorded"
	if got := call(t, engine, root, opencode, "event", binding, ended); got.Delivery != nil ||
		got.Outcome != "stopped" || got.ReasonCode != "environment_unavailable" {
		t.Fatalf("failed assigned turn did not settle in the stopped state: %+v", got)
	}
	if got := call(t, engine, root, opencode, "resume", nil, nil); got.Outcome != "dispatch" ||
		got.Stage != "tests" || got.Binding == nil || got.Binding.RunID == binding.RunID {
		t.Fatalf("explicit resume did not reissue the failed test stage: %+v", got)
	}
}

func TestOpenCodeRestoresOnlyUnclaimedOffer(t *testing.T) {
	engine, root := fixture(t, step("migration", "слово", "auto"))
	binding := call(t, engine, root, opencode, "bind", nil, nil).Binding
	first, err := engine.Handle(root, taskID, Request{Version: 1, Op: "event", Source: opencode,
		Binding: binding, ClaimDelivery: true, Event: result("result", "completed", nil)})
	if err != nil || first.Outcome != "dispatch" {
		t.Fatalf("first assignment: %+v %v", first, err)
	}
	status := call(t, engine, root, opencode, "status", nil, nil)
	if status.Delivery == nil || !status.Delivery.ClaimRequired || status.Delivery.State != "offered" {
		t.Fatalf("offer lacks durable delivery boundary: %+v", status)
	}
	recover := &Event{Kind: "delivery", ID: "recover-before", AssignmentID: first.Assignment.ID,
		Attempt: first.Assignment.Attempt, DeliveryState: "not_delivered", EvidenceID: "last-actual-answer"}
	second := call(t, engine, root, opencode, "event", binding, recover)
	if second.Outcome != "dispatch" || second.Assignment.ID != first.Assignment.ID || second.Assignment.Attempt != 2 {
		t.Fatalf("pre-SDK restart did not restore the same offer: %+v", second)
	}
	begin := &Event{Kind: "delivery", ID: "begin", AssignmentID: second.Assignment.ID, Attempt: second.Assignment.Attempt,
		DeliveryState: "unknown", EvidenceID: "sdk-message-id", BeginDelivery: true}
	claim := call(t, engine, root, opencode, "event", binding, begin)
	if claim.ReasonCode != "delivery_started" || claim.Delivery.State != "unknown" || !claim.Delivery.ClaimPending {
		t.Fatalf("started SDK request not recorded: %+v", claim)
	}
	last := call(t, engine, root, opencode, "status", nil, nil)
	if last.Delivery == nil || last.Delivery.EvidenceID != begin.EvidenceID {
		t.Fatalf("request intent not durable: %+v", last)
	}
	recover.ID, recover.Attempt = "recover-after", second.Assignment.Attempt
	if got := call(t, engine, root, opencode, "event", binding, recover); got.Outcome != "ignored" {
		t.Fatalf("started delivery retried without evidence: %+v", got)
	}
	begin.ID = "another-client"
	if got := call(t, engine, root, opencode, "event", binding, begin); got.Outcome != "ignored" {
		t.Fatalf("duplicate SDK request allowed: %+v", got)
	}
	if got := call(t, engine, root, opencode, "resume", nil, nil); got.Outcome != "wait" {
		t.Fatalf("unknown delivery should wait for actual history: %+v", got)
	}
}
