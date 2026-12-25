package continuation

import "github.com/dronrider/devkit/internal/plannext"

// codexStop evaluates the durable plan under the run lock. Codex can deliver
// multiple Stop calls per turn, including two with the same assistant text.
func (r *run) codexStop(d plannext.Decision) Response {
	res := r.view(d)
	if r.Launch != "" && d.State == plannext.Stopped && d.Reason.Code == "explicit_stop" {
		return res
	}
	switch res.Outcome {
	case "question", "done", "stopped":
		if d.State == plannext.Question || d.State == plannext.Done || d.State == plannext.Stopped {
			r.Retired = r.Retired || r.Delivery != nil && d.State == plannext.Stopped
			r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
			return r.view(d)
		}
	}
	if d.State == plannext.Waiting {
		return res
	}
	sameAssignment := d.StepKey != nil && *d.StepKey == r.Stage && r.Delivery != nil
	if d.State != plannext.Ready || d.Progress == r.Progress || sameAssignment {
		r.Active = false
		if res.Outcome == "bound" || res.Outcome == "wait" && res.WaitID == "" {
			res.Outcome, res.ReasonCode = "wait", "no_progress"
			res.Reason = "Нового подтверждённого результата нет."
			res.Resume = "Сверить этап и продолжить в исходном чате."
		}
		return res
	}
	// A new durable result supersedes an outstanding continuation. Without
	// one we keep its delivery uncertain and never reissue a side effect.
	r.Active, r.Delivery, r.Dispatch, r.Turn = false, nil, nil, nil
	return r.issue(d)
}

// CodexReceipt identifies the saved turn and the run acknowledged by codex bind.
type CodexReceipt struct {
	Task    string  `json:"task"`
	Session string  `json:"session_id"`
	Turn    string  `json:"turn"`
	Binding Binding `json:"binding"`
	Outcome string  `json:"outcome"`
	Message string  `json:"message"`
}

func (receipt CodexReceipt) Confirmed() bool {
	return receipt.Turn != "" && (Response{Outcome: receipt.Outcome, Binding: &receipt.Binding}).CodexBound()
}

func (res Response) CodexBound() bool {
	if res.Binding == nil || res.Binding.ProjectID == "" || res.Binding.RunID == "" {
		return false
	}
	switch res.Outcome {
	case "bound", "wait", "question":
		return true
	}
	return false
}
