package continuation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/plans"
)

func (e Engine) event(root, id string, ev *Event, d plannext.Decision, r *run) (Response, error) {
	if d.State == plannext.Done || d.State == plannext.Stopped && d.Reason.Code == "explicit_stop" {
		if ev.Kind == "retired" {
			r.Retired = r.Retired || r.Delivery != nil
			r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
		}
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
	case "retired":
		return ignored("Запуск не остановлен."), nil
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
		if r.Turn != nil && r.Turn.Completed {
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
		return res, writeReply(root, id, r.Binding, r.Owner, *ev)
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
	r.Delivery.State = ev.DeliveryState
	r.Delivery.EvidenceID = ev.EvidenceID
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
	r.Delivery = &Delivery{AssignmentID: r.Dispatch.ID, Attempt: 2, State: "offered"}
	r.Dispatch.Attempt = 2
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
		Text: strings.TrimSpace(ev.Text),
	})
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, data)
}
