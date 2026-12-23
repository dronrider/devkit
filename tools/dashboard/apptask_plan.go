package main

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"time"

	"github.com/dronrider/devkit/internal/continuation"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/publication"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
)

const appTaskPlanTurn = 76
const appTaskPlanSettled = 77
const appTaskPlanWait = 78

func (a *appTask) continuation(op string, binding *continuation.Binding, event *continuation.Event) (continuation.Response, error) {
	engine := continuation.Engine{Home: a.home, Supported: func(root string, source continuation.Source) (bool, error) {
		devkit := taskhead.Devkit(root, a.home)
		return continuation.Supports(filepath.Join(devkit, "kit", "harness"), source)
	}}
	return engine.Handle(a.root, a.task, continuation.Request{
		Version: 1, Op: op, Binding: binding, Event: event,
		Source: continuation.Source{Adapter: "dashboard", Mode: "managed", SessionID: a.sid},
	})
}

func (a *appTask) checkpoint(id string, completed bool, assignment *continuation.Assignment) error {
	turn := &continuation.Turn{ID: id, Completed: completed}
	a.lastTurn = id
	if a.planBinding == nil {
		return nil
	}
	if assignment != nil {
		turn.AssignmentID, turn.Attempt = assignment.ID, assignment.Attempt
	}
	_, err := a.continuation("event", a.planBinding, &continuation.Event{
		Kind: "checkpoint", ID: fmt.Sprintf("turn:%s:%t", id, completed), Turn: turn,
	})
	return err
}

func (s *server) appTaskPlanOrder(a *appTask, c *appChat, order string, queued appTaskMessage) (string, *continuation.Assignment, error) {
	snapshot, err := plans.ReadTask(a.root, a.task)
	if err != nil {
		return "", nil, err
	}
	if snapshot == nil {
		if a.planBinding != nil {
			return "", nil, fmt.Errorf("сохранённый план задачи %s отсутствует", a.task)
		}
		return order, nil, nil
	}
	a.planPass = true
	res, err := a.continuation("status", nil, nil)
	if err != nil {
		return "", nil, err
	}
	if res.Outcome == "ignored" {
		res, err = a.continuation("bind", nil, nil)
		if err == nil && res.Outcome == "ignored" && a.explicitPlan && a.lastTurn == "" {
			res, err = a.continuation("resume", nil, nil)
		}
		if err != nil {
			return "", nil, err
		}
		if res.Outcome == "bound" && res.Binding != nil {
			res, err = a.continuation("status", nil, nil)
			if err != nil {
				return "", nil, err
			}
			if res.Outcome == "bound" && !a.recover && a.lastTurn == "" && queued.ID == "" {
				a.planBinding = res.Binding
				started, err := a.continuation("event", res.Binding, &continuation.Event{
					Kind: "start_turn", ID: "first:" + res.Binding.RunID,
				})
				if err != nil {
					return "", nil, err
				}
				if started.Outcome == "dispatch" {
					return started.Assignment.Instruction + "\n\n" + order, started.Assignment, nil
				}
				s.appTaskPlanNote(a, started)
				return "", nil, nil
			}
		}
	}
	a.planBinding = res.Binding
	if res.Outcome == "dispatch" {
		return res.Assignment.Instruction + "\n\n" + order, res.Assignment, nil
	}
	if res.Binding == nil {
		s.appTaskPlanNote(a, res)
		return "", nil, nil
	}
	turn, err := a.reconcilePlanTurn(c, res)
	if err != nil {
		return "", nil, err
	}
	if queued.ID != "" && (res.Delivery == nil || turn != nil && turn.Completed) {
		if queued.Sent {
			s.appTaskRecoveryNote(a.sid, "Доставка реплики ещё не подтверждена в исходной нити.", false, "plan-input-"+queued.ID)
			return "", nil, nil
		}
		if turn != nil && turn.Completed {
			_, err := a.continuation("event", res.Binding, &continuation.Event{
				Kind: "turn_end", ID: "queued-after:" + turn.ID, TurnID: turn.ID,
				AssignmentID: turn.AssignmentID, Attempt: turn.Attempt,
			})
			if err != nil {
				return "", nil, err
			}
		}
		if question := appTaskReplyQuestion(res, queued); question != "" {
			_, err := a.continuation("event", res.Binding, &continuation.Event{
				Kind: "reply", ID: "queued:" + queued.ID, MessageID: queued.ID,
				QuestionID: question, Text: queued.Text,
			})
			if err != nil {
				return "", nil, err
			}
		}
		input, err := a.continuation("event", res.Binding, &continuation.Event{
			Kind: "input_start", ID: "input:" + queued.ID, MessageID: queued.ID,
		})
		if err != nil {
			return "", nil, err
		}
		if input.Outcome == "ignored" || input.Outcome == "stopped" || input.Outcome == "done" {
			s.appTaskPlanNote(a, input)
			return "", nil, nil
		}
		return order, nil, nil
	}
	resuming := a.resumePlan
	if resuming {
		a.resumePlan = false
		if turn != nil && turn.Completed && res.Turn != nil && !res.Turn.Completed {
			if err := a.checkpoint(turn.ID, true, &continuation.Assignment{ID: turn.AssignmentID, Attempt: turn.Attempt}); err != nil {
				return "", nil, err
			}
		}
		res, err = a.continuation("resume", nil, nil)
		if err != nil {
			return "", nil, err
		}
		a.planBinding = res.Binding
	} else if turn != nil && turn.Completed {
		res, err = a.continuation("event", res.Binding, &continuation.Event{
			Kind: "result", ID: "result:" + turn.ID, ResultID: turn.ID, TurnID: turn.ID,
			AssignmentID: turn.AssignmentID, Attempt: turn.Attempt,
		})
		if err != nil {
			return "", nil, err
		}
	}
	if res.Outcome == "bound" && res.WaitID != "" {
		res, err = a.continuation("event", res.Binding, &continuation.Event{
			Kind: "wake", ID: "wake:" + res.WaitID, WaitID: res.WaitID,
		})
		if err != nil {
			return "", nil, err
		}
	}
	if res.Outcome == "dispatch" {
		if resuming {
			return res.Assignment.Instruction + "\n\n" + order, res.Assignment, nil
		}
		return res.Assignment.Instruction, res.Assignment, nil
	}
	a.planWaiting = res.Outcome == "wait" && res.WaitID != "" && res.Delivery == nil
	s.appTaskPlanNote(a, res)
	return "", nil, nil
}

func (a *appTask) reconcilePlanTurn(c *appChat, res continuation.Response) (*continuation.Turn, error) {
	if a.resumePlan && res.Retired {
		// The dashboard verified process exit after a manual stop. The client
		// can still show the interrupted turn as active in its saved history.
		return nil, nil
	}
	if res.Turn != nil && res.Turn.Completed {
		return res.Turn, nil
	}
	if !a.recover && !a.resumePlan {
		if res.Turn == nil && a.lastTurn != "" && res.Delivery == nil {
			return &continuation.Turn{ID: a.lastTurn, Completed: true}, nil
		}
		return nil, nil
	}
	thread, err := appTaskReadThread(c)
	if err != nil {
		return nil, err
	}
	for _, turn := range thread.Turns {
		if turn.Status != "completed" {
			continue
		}
		if res.Turn != nil && turn.ID == res.Turn.ID {
			match := *res.Turn
			match.Completed = true
			return &match, nil
		}
		if res.Delivery == nil {
			continue
		}
		for _, item := range turn.Items {
			if item.Type == "userMessage" && item.ClientID == res.Delivery.AssignmentID {
				return &continuation.Turn{
					ID: turn.ID, AssignmentID: res.Delivery.AssignmentID,
					Attempt: res.Delivery.Attempt, Completed: true,
				}, nil
			}
		}
	}
	return nil, nil
}

func (s *server) appTaskPlanNote(a *appTask, res continuation.Response) {
	if res.Question != nil && res.Question.Kind == "question" {
		// The existing ask marker is already rendered in the conversation.
		return
	}
	text := res.Reason
	if res.Question != nil {
		text = res.Question.Text
	}
	if res.Stage != "" {
		text = "[" + res.Stage + "] " + text
	}
	if res.Question != nil && res.Question.Kind == "publication" && res.Binding != nil {
		code := rand.Text()[:12]
		text += "\nОтветьте «да " + code + "» или «нет " + code + "» в этом чате."
		it := reply{Role: "note", Text: text, Time: s.now().UTC().Format(time.RFC3339),
			App: &appFeedEvent{Method: "devkit/publicationQuestion", Item: map[string]any{
				"id": res.Binding.RunID + "/" + res.Question.ID, "question": res.Question.ID, "code": code,
			}}}
		if err := s.appFeedAppend(a.sid, []reply{it}); err != nil {
			s.logf("запрос публикации %s не записался в разговор %s: %v", res.Question.ID, a.sid, err)
		}
		return
	}
	if res.Resume != "" {
		text += " " + res.Resume
	}
	if res.Outcome == "bound" || res.Outcome == "ignored" && a.recover {
		text = "Продолжение ждёт подтверждённого результата прежнего хода."
	}
	s.appTaskRecoveryNote(a.sid, text, res.Outcome == "stopped", "plan-"+a.task)
}

func (s *server) appTaskPlanPause(a *appTask) error {
	state, err := taskstate.Acquire(a.home, a.root, a.task)
	if err != nil {
		return err
	}
	defer state.Close()
	run := state.State.Run
	if run != nil && run.AppChat == a.sid && run.PID == a.pid {
		run.AppRecovery = false
		return state.Save()
	}
	return nil
}

// A typed code in the original chat refers to the notice already in its feed.
func (s *server) appTaskPublicationQuestion(sid, text string) string {
	_, code := publication.AddressedReply(text)
	if code == "" {
		return ""
	}
	notice := ""
	for _, item := range s.appFeedRead(sid) {
		if item.Role != "note" || item.App == nil || item.App.Method != "devkit/publicationQuestion" ||
			item.App.Item["code"] != code {
			continue
		}
		id, _ := item.App.Item["id"].(string)
		if notice != "" || id == "" {
			return ""
		}
		notice = id
	}
	return notice
}

func appTaskReplyQuestion(res continuation.Response, queued appTaskMessage) string {
	if res.Question == nil {
		return ""
	}
	if res.Question.Kind == "publication" {
		if res.Binding == nil || queued.PublicationQuestion != res.Binding.RunID+"/"+res.Question.ID {
			return ""
		}
	} else if queued.PublicationQuestion != "" {
		return ""
	}
	return res.Question.ID
}
