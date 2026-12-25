package continuation

import (
	"errors"

	"github.com/dronrider/devkit/internal/plannext"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/tasklink"
)

type questionBoundary struct {
	ID        string `json:"id"`
	MessageID string `json:"message_id,omitempty"`
	TurnID    string `json:"turn_id,omitempty"`
}

func (r *run) noteQuestion(res Response, ev *Event) Response {
	if res.ReasonCode == "publication_confirmation" && res.Question != nil &&
		res.Question.Kind == "publication" && res.Question.ID != "" &&
		(r.QuestionBoundary == nil || r.QuestionBoundary.ID != res.Question.ID) {
		r.QuestionBoundary = &questionBoundary{ID: res.Question.ID, MessageID: ev.MessageID, TurnID: ev.TurnID}
	}
	return res
}

func (r *run) publicationReply(root, task string, ev *Event, res Response) (Response, error) {
	if b := r.QuestionBoundary; b != nil && b.ID == ev.QuestionID &&
		(ev.MessageID == b.MessageID || b.TurnID != "" && (ev.TurnID == b.TurnID || ev.MessageID == b.TurnID)) {
		return ignored("Нужна новая реплика после показа запроса публикации."), nil
	}
	answer := ev.Text
	if r.Owner.Adapter == "dashboard" || r.Owner.Adapter == "codex" {
		var code string
		answer, code = publication.AddressedReply(answer)
		if code == "" {
			res.Resume = "Ответить с кодом из показанного запроса публикации."
			return res, nil
		}
	}
	if err := writeReply(root, task, r.Binding, r.Owner, *ev); err != nil {
		return Response{}, err
	}
	reply, err := ReadReply(root, task, ev.QuestionID, ev.MessageID)
	if err != nil {
		return Response{}, err
	}
	if reply.Binding != r.Binding || reply.Source != r.Owner || reply.QuestionID != ev.QuestionID ||
		reply.MessageID != ev.MessageID || reply.Text != ev.Text {
		return ignored("Реплика уже записана с другим источником или текстом."), nil
	}
	link, err := tasklink.Lookup(root, task)
	if err != nil {
		return Response{}, err
	}
	if link != nil {
		root = link.Work()
	}
	if err := publication.Reply(root, reply.QuestionID, reply.MessageID, answer); err != nil {
		if errors.Is(err, publication.ErrExplicitDecision) {
			res.Resume = "Ответить новой репликой «да» или «нет» на указанный состав."
			return res, nil
		}
		return Response{}, err
	}
	next, err := plannext.Decide(root, task)
	if err != nil {
		return Response{}, err
	}
	return r.view(next), nil
}
