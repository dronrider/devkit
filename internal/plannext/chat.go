package plannext

import (
	"fmt"
	"strings"
)

type ChatStep struct {
	Text, State string
}

func ChatProgress(root, id string) ([]ChatStep, error) {
	s, err := load(root, id)
	if err != nil {
		return nil, err
	}
	if s.fatal.state != "" {
		return nil, fmt.Errorf("%s: %s", s.id, s.fatal.reason.Message)
	}
	if s.section == "backlog" {
		return nil, fmt.Errorf("%s в очереди", s.id)
	}
	closed := s.section == "archive"
	var results map[string]outcome
	var d Decision
	if closed {
		if s.snapshot == nil {
			return []ChatStep{{s.id, "completed"}}, nil
		}
		s.accept = s.snapshot.Accept
	} else {
		results = s.stageResults()
		d = s.chooseStep(results)
	}
	var steps []ChatStep
	for _, stage := range s.snapshot.Current().Template.Stages {
		result := results[stage.Key]
		if closed {
			result = s.applicable(stage)
		}
		if strings.HasPrefix(result.reason.Code, "skip_") {
			continue
		}
		state := "pending"
		switch {
		case closed || result.passed:
			state = "completed"
		case d.StepKey != nil && stage.Key == *d.StepKey:
			state = "in_progress"
		}
		steps = append(steps, ChatStep{stage.Title, state})
	}
	if !closed && d.StepKey == nil && (s.hold != nil || d.State != Done) {
		text := d.Reason.Message
		if s.hold != nil {
			text = s.hold.Message
		}
		steps = append(steps, ChatStep{text, "in_progress"})
	}
	if len(steps) == 0 {
		return []ChatStep{{s.id, "completed"}}, nil
	}
	return steps, nil
}
