package continuation

import "github.com/dronrider/devkit/internal/plannext"

// codexStop evaluates the durable plan under the run lock. Codex can deliver
// multiple Stop calls per turn, including two with the same assistant text.
func (r *run) codexStop(d plannext.Decision) Response {
	res := r.view(d)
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
	sameOperation := d.StepKey != nil && *d.StepKey == r.Stage && r.Delivery != nil && operation(d)
	if d.State != plannext.Ready || d.Progress == r.Progress || sameOperation {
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
