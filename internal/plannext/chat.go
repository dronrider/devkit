package plannext

import (
	"fmt"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/taskform"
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
		if err := s.archivedChatContext(); err != nil {
			return nil, err
		}
	} else {
		results = s.stageResults()
		if s.hold != nil {
			d = s.evaluate()
		} else {
			d = s.chooseStep(results)
		}
	}
	var steps []ChatStep
	for _, stage := range s.snapshot.Current().Template.Stages {
		result := results[stage.Key]
		if closed {
			result = s.applicable(stage)
			if result.reason.Code == "diff_unknown" || s.exempt(stage) {
				continue
			}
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
	if !closed && d.StepKey == nil && d.State != Done {
		steps = append(steps, ChatStep{d.Reason.Message, "in_progress"})
	}
	if len(steps) == 0 {
		return []ChatStep{{s.id, "completed"}}, nil
	}
	return steps, nil
}

// После закрытия рабочей ветки уже нет. Сверяем исключения и пути по
// последней сдаче. Без истории Git условный этап нельзя считать выполненным.
func (s *task) archivedChatContext() error {
	doc, err := plans.ArchivedCard(s.root, s.id)
	if err != nil {
		return err
	}
	s.boardDoc = doc
	shas := taskform.LatestMergedShas(doc)
	if len(shas) == 0 {
		return nil
	}
	args := []string{"log", "--no-walk", "--no-ext-diff", "--format=", "--name-only", "-z"}
	args = append(args, shas...)
	raw, err := git(s.root, append(args, "--")...)
	if err == nil {
		s.paths = strings.FieldsFunc(raw, func(r rune) bool { return r == 0 })
		s.diffKnown = true
	}
	return nil
}
