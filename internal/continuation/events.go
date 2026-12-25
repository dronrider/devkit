package continuation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
)

func (e Engine) event(root, id string, ev *Event, d plannext.Decision, r *run) (Response, error) {
	if (d.State == plannext.Done || d.State == plannext.Stopped && d.Reason.Code == "explicit_stop") &&
		!(ev.Kind == "delivery" && ev.Deferred) {
		if (ev.Kind == "turn_end" || ev.Kind == "result") && r.matchesTurn(ev) {
			r.Retired = r.Retired || r.Delivery != nil
			r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
		}
		return r.view(d), nil
	}
	if len(r.Seen) >= maxReceipts {
		r.hold("stopped", "receipt_limit", "Достигнут предел записей запуска.", "Сверить исполнителя и явно возобновить задачу.")
		return r.view(d), nil
	}
	if !r.remember("event", ev.ID) {
		return ignored("Событие уже обработано."), nil
	}
	switch ev.Kind {
	case "start_turn":
		if r.Turn != nil || r.Delivery != nil || r.Progress != "" || !r.Active {
			return ignored("Первый рабочий ход уже выдан."), nil
		}
		return r.issue(d), nil
	case "result":
		if !r.matchesTurn(ev) || !r.remember("result", ev.ResultID) {
			return ignored("Результат уже обработан либо относится к другому поручению."), nil
		}
		r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
		return r.issue(d), nil
	case "input_start":
		if r.Delivery != nil {
			return ignored("Сначала завершить доставку действующего поручения."), nil
		}
		r.Active = true
		r.Turn = nil
		return r.view(d), nil
	case "checkpoint":
		turn := ev.Turn
		if !r.matches(&Event{AssignmentID: turn.AssignmentID, Attempt: turn.Attempt}) {
			return ignored("Ход относится к другому поручению."), nil
		}
		if r.Turn != nil && (r.Turn.ID != turn.ID || r.Turn.Completed) {
			return ignored("Отметка относится к прежнему или завершённому ходу."), nil
		}
		r.Turn, r.Active = turn, !turn.Completed
		if r.Delivery != nil {
			r.Delivery.State, r.Delivery.EvidenceID = "accepted", turn.ID
		}
		return r.view(d), nil
	case "turn_end":
		if !r.matchesTurn(ev) {
			return ignored("Окончание относится к другому ходу или поручению."), nil
		}
		failedOpenCodeTurn := r.Owner.Adapter == "opencode" && r.Hold != nil &&
			r.Hold.ReasonCode == "environment_unavailable" && r.Delivery != nil &&
			r.Delivery.EvidenceID == ev.TurnID
		if r.Turn != nil && r.Turn.Completed || failedOpenCodeTurn {
			r.Retired = r.Retired || failedOpenCodeTurn
			r.Turn, r.Delivery, r.Dispatch = nil, nil, nil
		}
		r.Active = false
		return r.view(d), nil
	case "delivery":
		return r.delivered(d, ev), nil
	case "wake":
		view := r.view(d)
		if view.WaitID == "" || ev.WaitID != view.WaitID {
			return ignored("Ожидание уже сменилось."), nil
		}
		r.Hold, r.WaitID = nil, ""
		return r.issue(d), nil
	case "environment":
		if ev.EnvironmentState == "blocked" {
			r.hold("wait", "environment_blocked", ev.Reason, "Устранить препятствие и дождаться события.")
		} else {
			if r.Delivery == nil {
				r.Active = false
			}
			r.hold("stopped", "environment_unavailable", ev.Reason, "Восстановить среду и явно возобновить задачу.")
		}
		return r.view(d), nil
	case "reply":
		res := r.view(d)
		if res.Outcome != "question" || res.Question == nil || res.Question.ID != ev.QuestionID {
			return ignored("Ответ относится к недействующему вопросу."), nil
		}
		if !r.remember("reply", ev.MessageID) {
			return ignored("Ответ уже получен."), nil
		}
		if res.ReasonCode == "publication_confirmation" && res.Question.Kind == "publication" {
			return r.publicationReply(root, id, ev, res)
		}
		if err := writeReply(root, id, r.Binding, r.Owner, *ev); err != nil {
			return Response{}, err
		}
		if r.Launch != "" && res.Question.Kind == "question" && res.ReasonCode == "open_question" {
			if err := plannext.AnswerLinked(root, id, ev.QuestionID, r.Owner.SessionID); err != nil {
				return Response{}, err
			}
			next, err := plannext.Decide(root, id)
			if err != nil {
				return Response{}, err
			}
			return r.view(next), nil
		}
		return res, nil
	}
	return Response{}, fmt.Errorf("неподдерживаемое событие")
}

func (r *run) matchesTurn(ev *Event) bool {
	return r.matches(ev) && (r.Turn == nil || r.Turn.ID == ev.TurnID)
}

func (r *run) matches(ev *Event) bool {
	if r.Delivery == nil {
		return ev.AssignmentID == ""
	}
	return ev.AssignmentID == r.Delivery.AssignmentID &&
		(ev.Attempt == r.Delivery.Attempt || ev.Attempt == 0 && r.Delivery.Attempt == 1)
}

func (r *run) delivered(d plannext.Decision, ev *Event) Response {
	if r.Delivery == nil || !r.matches(ev) || r.Delivery.State == "accepted" && ev.DeliveryState != "accepted" {
		return ignored("Подтверждение относится к недействующему поручению.")
	}
	if ev.BeginDelivery {
		if r.Owner.Adapter != "opencode" || !r.Delivery.ClaimRequired || r.Delivery.State != "offered" ||
			d.State != plannext.Ready || r.Progress != d.Progress || r.Hold != nil {
			return ignored("Начало доставки не относится к действующему поручению OpenCode.")
		}
		r.Delivery.State, r.Delivery.EvidenceID, r.Delivery.ClaimPending = "unknown", ev.EvidenceID, true
		res := r.view(d)
		res.ReasonCode = "delivery_started"
		return res
	}
	if ev.Deferred {
		cancelledClaim := r.Delivery.ClaimPending && ev.EvidenceID == r.Delivery.EvidenceID
		if r.Owner.Adapter != "opencode" || r.Delivery.State != "offered" && !cancelledClaim {
			return ignored("Отложить можно только ещё не отправленное поручение OpenCode.")
		}
		// This offer never started. The next native result may request the
		// same saved stage, including an operation with side effects.
		r.Dispatch, r.Delivery, r.Progress = nil, nil, ""
		return r.view(d)
	}
	if r.Delivery.ClaimRequired && ev.DeliveryState == "not_delivered" && r.Delivery.State != "offered" {
		return ignored("Начатую доставку OpenCode нужно сверить по исходной истории.")
	}
	r.Delivery.State = ev.DeliveryState
	r.Delivery.EvidenceID = ev.EvidenceID
	r.Delivery.ClaimPending = false
	if ev.DeliveryState != "not_delivered" {
		return r.view(d)
	}
	res := r.view(d)
	if d.State != plannext.Ready || r.Hold != nil || d.Progress != r.Progress {
		r.Dispatch, r.Delivery = nil, nil
		return r.view(d)
	}
	if r.Delivery.Attempt >= 2 {
		r.Dispatch, r.Delivery = nil, nil
		r.hold("stopped", "delivery_limit", "Клиент повторно не принял поручение.", "Проверить клиент и явно возобновить задачу.")
		return r.view(d)
	}
	r.Delivery = &Delivery{AssignmentID: r.Dispatch.ID, Attempt: 2, State: "offered",
		ClaimRequired: r.Delivery.ClaimRequired}
	r.Dispatch.Attempt = 2
	if d.WorkRoot != "" && d.Instruction != nil && d.StepKey != nil {
		r.Dispatch.Instruction = instruction(d)
	}
	return r.dispatch(res)
}

// Reply contains an authenticated delivery of user's text. The question owner
// decides whether it answers the question and what facts or approvals to record.
type Reply struct {
	Binding    Binding `json:"binding"`
	Source     Source  `json:"source"`
	QuestionID string  `json:"question_id"`
	MessageID  string  `json:"message_id"`
	Text       string  `json:"text"`
}

func replyPath(root, id, questionID, messageID string) (string, error) {
	if _, err := plans.TaskPath(id); err != nil {
		return "", err
	}
	common, err := drafttx.ServiceDir(plans.BoardRoot(root))
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "continuation-replies", id, receipt(questionID, messageID)+".json"), nil
}

// ReadReply returns the original reply addressed to an exact question.
func ReadReply(root, id, questionID, messageID string) (Reply, error) {
	path, err := replyPath(root, id, questionID, messageID)
	if err != nil {
		return Reply{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Reply{}, err
	}
	var reply Reply
	err = json.Unmarshal(raw, &reply)
	return reply, err
}

func writeReply(root, id string, b Binding, source Source, ev Event) error {
	path, err := replyPath(root, id, ev.QuestionID, ev.MessageID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.Marshal(Reply{
		Binding: b, Source: source, QuestionID: ev.QuestionID, MessageID: ev.MessageID,
		Text: ev.Text,
	})
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, data)
}
