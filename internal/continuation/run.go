package continuation

import (
	"fmt"
	"strings"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/taskstate"
)

const maxReceipts = 4096

type Engine struct {
	Home      string
	Supported func(root string, source Source) (bool, error)
}

func (s Source) valid() bool {
	if s.SessionID == "" || s.Adapter == "" || len(s.Adapter) > 64 {
		return false
	}
	for i, c := range s.Adapter {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && c == '-' {
			continue
		}
		return false
	}
	if s.Adapter == "dashboard" {
		return s.Mode == "managed"
	}
	return s.Mode == "standalone"
}

func (q Request) validate() error {
	if q.Version != 1 || !q.Source.valid() || len(q.Source.SessionID) > 512 {
		return fmt.Errorf("нужны версия 1, адаптер, способ запуска и корневая сессия")
	}
	switch q.Op {
	case "bind", "status", "resume":
		return nil
	case "stop", "event":
		if q.Binding == nil || q.Binding.RunID == "" || q.Binding.ProjectID == "" {
			return fmt.Errorf("нужна привязка запуска")
		}
		if q.Op == "stop" {
			return nil
		}
		return q.Event.validate()
	}
	return fmt.Errorf("неизвестная команда продолжения %q", q.Op)
}

func (e *Event) validate() error {
	if e == nil || e.ID == "" {
		return fmt.Errorf("нужен идентификатор события")
	}
	ok := false
	switch e.Kind {
	case "result":
		ok = e.ResultID != ""
	case "start_turn", "retired":
		ok = true
	case "input_start":
		ok = e.MessageID != ""
	case "checkpoint":
		ok = e.Turn != nil && e.Turn.ID != ""
	case "turn_end", "codex_stop", "codex_recover":
		ok = e.TurnID != ""
	case "wake":
		ok = e.WaitID != ""
	case "reply":
		ok = e.QuestionID != "" && e.MessageID != "" && strings.TrimSpace(e.Text) != ""
	case "delivery":
		ok = e.AssignmentID != "" && (e.DeliveryState == "accepted" || e.DeliveryState == "unknown" ||
			e.DeliveryState == "not_delivered" && e.EvidenceID != "")
	case "environment":
		ok = strings.TrimSpace(e.Reason) != "" && (e.EnvironmentState == "blocked" || e.EnvironmentState == "unavailable")
	}
	if !ok || e.Deferred && (e.Kind != "delivery" || e.DeliveryState != "not_delivered") ||
		e.BeginDelivery && (e.Kind != "delivery" || e.DeliveryState != "unknown" || e.EvidenceID == "") {
		return fmt.Errorf("неполное или неизвестное событие %q", e.Kind)
	}
	return nil
}

func answer(outcome, reason string) Response {
	return Response{Version: 1, Outcome: outcome, Reason: reason}
}

func ignored(reason string) Response { return answer("ignored", reason) }

func (r *run) view(d plannext.Decision) Response {
	res := answer("bound", d.Reason.Message)
	res.ReasonCode = d.Reason.Code
	res.Stage, res.WaitID = r.Stage, r.WaitID
	if r.RunID != "" {
		res.Binding = &r.Binding
		res.Turn, res.Retired = r.Turn, r.Retired
	}
	if d.StepKey != nil {
		res.Stage = *d.StepKey
	}
	if d.Resume != nil {
		res.Resume = *d.Resume
	}
	switch d.State {
	case plannext.Waiting:
		res.Outcome = "wait"
		if d.Request != nil && d.Request.Ref != "" {
			res.WaitID = d.Request.Ref
		} else if res.WaitID == "" {
			res.WaitID = "plan-" + d.Progress
		}
	case plannext.Question:
		res.Outcome = "question"
		if d.Request != nil {
			text := d.Request.Text
			if text == "" {
				text = d.Reason.Message
			}
			res.Question = &Question{Kind: d.Request.Kind, ID: d.Request.Ref, Text: text}
		}
	case plannext.Stopped, plannext.Done:
		res.Outcome = d.State
	}
	if r.Hold != nil && (d.State == plannext.Ready || d.State == plannext.Waiting && res.WaitID == "") {
		res = *r.Hold
		res.Binding = &r.Binding
		res.Stage = r.Stage
	}
	if r.Delivery != nil {
		res.Delivery = r.Delivery
		if res.Outcome == "bound" {
			res.Outcome, res.Reason, res.Resume = "wait", "Поручение уже выдано.", "Сверить приём и дождаться результата в исходной сессии."
		}
	}
	return res
}

func (r *run) bind(d plannext.Decision, source Source, first bool) Response {
	*r = run{Binding: Binding{ProjectID: d.ProjectID, RunID: token()}, Owner: source, Active: first && d.State == plannext.Ready}
	if d.StepKey != nil {
		r.Stage = *d.StepKey
	}
	if first && source.Adapter == "codex" {
		r.Progress = d.Progress
	}
	res := r.view(d)
	if res.Outcome == "wait" {
		r.WaitID = res.WaitID
	}
	return res
}

func (r *run) hold(outcome, code, reason, resume string) {
	res := answer(outcome, reason)
	res.ReasonCode, res.Resume = code, resume
	if outcome == "wait" {
		res.WaitID = token()
	}
	r.Hold = &res
}

func (r *run) issue(d plannext.Decision) Response {
	res := r.view(d)
	if res.Outcome == "wait" && res.WaitID != "" && r.Delivery == nil {
		r.WaitID = res.WaitID
	}
	if res.Outcome != "bound" || d.State != plannext.Ready || d.Instruction == nil || d.StepKey == nil {
		return res
	}
	if d.Progress == r.Progress {
		if operation(d) {
			r.hold("stopped", "operation_unverified", "Выполнение операции ещё не подтверждено.", "Сверить факт операции по её штатному журналу.")
			return r.view(d)
		}
		r.Idle++
	} else {
		r.Progress, r.Idle = d.Progress, 0
	}
	r.Stage, r.WaitID = *d.StepKey, ""
	if r.Idle >= 2 {
		r.hold("stopped", "no_progress", "Этап повторяется без подтверждённого продвижения.", "Сверить фактический результат и явно возобновить задачу.")
		return r.view(d)
	}
	r.Dispatch = &Assignment{ID: token(), Instruction: instruction(d), Attempt: 1}
	r.Delivery = &Delivery{AssignmentID: r.Dispatch.ID, State: "offered", Attempt: 1}
	r.Active = false
	return r.dispatch(res)
}

func operation(d plannext.Decision) bool {
	if d.Instruction == nil {
		return false
	}
	switch d.Instruction.Trace {
	case "merged", "pushed", "deployed":
		return true
	}
	return false
}

func instruction(d plannext.Decision) string {
	step := d.Instruction
	order := fmt.Sprintf("Продолжи задачу %s в исходной рабочей сессии. Этап [%s] «%s», исполнитель: %s. %s",
		d.Task, *d.StepKey, step.Title, step.By, d.Reason.Message)
	if d.WorkRoot != "" {
		order += fmt.Sprintf(" Рабочая копия задачи: %q.", d.WorkRoot)
	}
	if step.Agent != "" {
		order += " Определение исполнителя: " + step.Agent + "."
	}
	if step.Skill != "" {
		order += " Скилл: " + step.Skill + "."
	}
	if d.Resume != nil && *d.Resume != "" {
		order += " " + strings.ReplaceAll(*d.Resume, "<отпечаток>", d.Progress)
	}
	return order
}

func (r *run) dispatch(res Response) Response {
	res.Outcome, res.Assignment, res.Delivery = "dispatch", r.Dispatch, nil
	return res
}

// Handle serializes ownership, result receipts and stop with the existing task
// run guard. Transport calls and board writes by the executor happen outside it.
func (e Engine) Handle(root, id string, q Request) (Response, error) {
	if err := q.validate(); err != nil {
		return Response{}, err
	}
	root, id = plans.BoardRoot(root), strings.ToUpper(strings.TrimSpace(id))
	guard, err := taskstate.Acquire(e.Home, root, id)
	if err != nil {
		return Response{}, err
	}
	defer guard.Close()
	link, err := tasklink.Lookup(root, id)
	if err != nil {
		return Response{}, err
	}
	if link != nil {
		root, err = tasklink.Canonical(root)
		if err != nil {
			return Response{}, err
		}
	}
	if link != nil && (root != link.Chat.Root || !link.Accepts(q.Source.Adapter, q.Source.Mode, q.Source.SessionID)) {
		return ignored("Владельцем остаётся исходный чат."), nil
	}
	path, err := location(root, id)
	if err != nil {
		return Response{}, err
	}
	r, err := read(path)
	if err != nil {
		return Response{}, err
	}
	if link != nil {
		if (r.RunID != "" && (r.Launch != link.RunID || r.Owner != q.Source)) || (r.RunID == "" && q.Op != "bind") {
			return ignored("Сверьте владельца и номер запуска в исходной копии."), nil
		}
	}
	owner := r.RunID != "" && r.Owner == q.Source
	if (q.Op == "event" || q.Op == "stop") && (!owner || r.Binding != *q.Binding) ||
		q.Op == "status" && !owner || q.Op == "bind" && r.RunID != "" && !owner {
		return ignored("Запуск или корневая сессия не владеют задачей."), nil
	}
	d, err := plannext.Decide(root, id)
	if err != nil {
		return Response{}, err
	}
	if r.RunID != "" && d.ProjectID != r.ProjectID {
		return ignored("Запись продолжения относится к другому проекту."), nil
	}
	if q.Op == "status" {
		return r.view(d), nil
	}
	codexStop := q.Op == "event" && q.Event.Kind == "codex_stop" && q.Source.Adapter == "codex"
	if q.Op == "bind" || q.Op == "resume" || codexStop {
		if e.Supported != nil {
			ok, err := e.Supported(root, q.Source)
			if !ok || err != nil {
				res := r.view(d)
				res.Binding, res.Turn, res.Delivery, res.Question, res.Retired = nil, nil, nil, nil, false
				res.Outcome, res.ReasonCode = "stopped", "adapter_unsupported"
				res.Reason = "В профиле нет продолжения для этого способа запуска."
				if err != nil {
					res.ReasonCode, res.Reason = "profile_invalid", err.Error()
				}
				res.Resume = "Проверить профиль адаптера и явно возобновить задачу."
				if codexStop && r.Active {
					r.Active = false
					return res, write(path, r)
				}
				return res, nil
			}
		}
	}
	// Stop can race the first receipt before an adapter ever reports unknown.
	// Settle that attempt without executing the normal retry path while paused.
	awaitingReceipt := r.Delivery != nil && (r.Delivery.State == "offered" || r.Delivery.State == "unknown")
	if link != nil && guard.State.Stopped && q.Op == "event" && q.Event.Kind == "delivery" && !q.Event.Deferred {
		ev := q.Event
		if !awaitingReceipt || !r.matches(ev) || ev.BeginDelivery || !r.remember("event", ev.ID) {
			return ignored("Сверка относится к другому поручению или уже записана."), nil
		}
		if ev.DeliveryState == "unknown" {
			r.Delivery.State, r.Delivery.EvidenceID = ev.DeliveryState, ev.EvidenceID
		} else {
			if ev.DeliveryState == "accepted" {
				r.Retired = true
			} else {
				r.Progress = ""
			}
			r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
		}
		if err := write(path, r); err != nil {
			return Response{}, err
		}
		return r.view(d), nil
	}
	if link != nil && !guard.State.Stopped && r.Delivery != nil && (r.Delivery.State == "unknown" || r.Delivery.ClaimPending) &&
		q.Op != "stop" && (q.Op != "event" || q.Event.Kind != "delivery") {
		res := r.view(d)
		res.Outcome, res.ReasonCode, res.Reason, res.Resume = "wait", "delivery_uncertain", "Приём поручения не подтверждён.", "Сверить приём в исходном чате до повторной выдачи."
		return res, nil
	}
	if link != nil && guard.State.Stopped && q.Op == "resume" && awaitingReceipt {
		res := r.view(d)
		res.Resume = fmt.Sprintf("Сверьте доставку %s. Запишите accepted или not_delivered с доказательством и явно возобновите работу.", r.Delivery.AssignmentID)
		return res, nil
	}
	if link != nil && q.Op == "resume" && r.Delivery != nil && (r.Turn == nil || !r.Turn.Completed) {
		return r.view(d), nil
	}
	newLocalOwner := link == nil && r.RunID == "" && q.Op == "bind" && q.Source.Adapter == "codex"
	res, err := e.apply(root, id, q, d, &r, guard)
	if link != nil && r.RunID != "" && r.Launch == "" {
		if q.Op == "bind" {
			r.RunID = link.RunID
		}
		r.Launch = link.RunID
		if res.Binding != nil {
			res.Binding = &r.Binding
		}
	}
	if err != nil {
		return Response{}, err
	}
	if q.Source.Adapter == "opencode" && q.ClaimDelivery && res.Outcome == "dispatch" && r.Delivery != nil {
		r.Delivery.ClaimRequired = true
	}
	if r.RunID != "" && res.Outcome != "ignored" {
		if newLocalOwner {
			if err := tasklink.RememberOrigin(root, id, r.Owner.SessionID, r.RunID); err != nil {
				return Response{}, err
			}
		}
		err = write(path, r)
	}
	return res, err
}

func (e Engine) apply(root, id string, q Request, d plannext.Decision, r *run, guard *taskstate.Guard) (Response, error) {
	switch q.Op {
	case "bind":
		if physical := guard.State.Run; physical != nil && physical.AppChat != "" && q.Source.Mode == "standalone" && r.RunID == "" {
			return ignored("Задача уже запущена через дашборд."), nil
		}
		if q.Binding != nil && *q.Binding != r.Binding {
			return ignored("Привязка относится к прежнему запуску."), nil
		}
		if r.RunID != "" {
			return r.view(d), nil
		}
		if d.State == plannext.Stopped || d.State == plannext.Done {
			return r.view(d), nil
		}
		res := r.bind(d, q.Source, d.State != plannext.Question)
		res.Outcome = "bound"
		return res, nil
	case "stop":
		guard.State.Stopped = true
		if guard.State.Handoff != nil {
			guard.State.Handoff.Cancelled = true
		}
		r.Active = false
		res := r.view(d)
		res.Outcome, res.Reason, res.ReasonCode, res.Resume = "stopped", "Работа остановлена пользователем.", "explicit_stop", "Явно возобновить задачу."
		return res, guard.Save()
	case "resume":
		physical := guard.State.Run
		if physical != nil && physical.AppChat != "" &&
			(q.Source.Mode != "managed" || q.Source.SessionID != physical.AppChat) &&
			(taskhead.Alive(physical.PID) || taskhead.Working(taskhead.LockPath(e.Home, id))) {
			res := answer("wait", "Управляемый конвейер ещё работает.")
			res.Stage, res.ReasonCode, res.Resume = r.view(d).Stage, "managed_head_active", "Дождаться завершения запуска дашборда."
			return res, nil
		}
		if r.Active || r.Delivery != nil && (r.Turn == nil || !r.Turn.Completed) {
			res := r.view(d)
			res.Binding, res.Turn, res.Delivery, res.Question = nil, nil, nil, nil
			if r.Owner == q.Source {
				res.Binding, res.Delivery, res.Turn = &r.Binding, r.Delivery, r.Turn
			}
			res.Outcome, res.Reason, res.Resume = "wait", "Прежний запуск ещё работает или доставка не сверена.", "Дождаться завершения и сверить исходную сессию."
			return res, nil
		}
		if guard.State.Stopped {
			guard.State.Stopped = false
			if err := guard.Save(); err != nil {
				return Response{}, err
			}
			var err error
			d, err = plannext.Decide(root, id)
			if err != nil {
				return Response{}, err
			}
		}
		previous := r.Progress
		outstanding := r.Delivery != nil
		retired := r.Retired
		r.bind(d, q.Source, false)
		if d.State == plannext.Ready && d.Progress == previous && (outstanding || retired && operation(d)) {
			r.Progress, r.Retired = previous, true
			r.hold("stopped", "unverified_result", "Прежний клиент принял поручение, но результат этапа не подтверждён.", "Сверить фактический результат и явно возобновить задачу.")
		}
		return r.issue(d), nil
	case "event":
		if q.Event.Kind == "codex_stop" || q.Event.Kind == "codex_recover" {
			if q.Source.Adapter != "codex" || q.Source.Mode != "standalone" {
				return ignored("Stop относится к самостоятельному Codex."), nil
			}
			if q.Event.Kind == "codex_recover" {
				// A restored client can release a lost initial turn. A previous
				// dispatch still needs a verified result or delivery evidence.
				if r.Delivery == nil {
					r.Active = false
				}
				return r.view(d), nil
			}
			return r.noteQuestion(r.codexStop(d), q.Event), nil
		}
		if (q.Event.Kind == "checkpoint" || q.Event.Kind == "input_start" || q.Event.Kind == "start_turn" || q.Event.Kind == "retired") && q.Source.Mode != "managed" {
			return ignored("Отметку транспорта принимает только управляемый запуск."), nil
		}
		if q.Event.Kind == "retired" {
			if !guard.State.Stopped {
				return ignored("Запуск не остановлен."), nil
			}
			r.Retired = true
			r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
			return r.view(d), nil
		}
		res, err := e.event(root, id, q.Event, d, r)
		if err == nil && (q.Event.Kind == "result" || q.Event.Kind == "wake") {
			res = r.noteQuestion(res, q.Event)
		}
		return res, err
	default:
		return Response{}, fmt.Errorf("неподдерживаемая операция")
	}
}
