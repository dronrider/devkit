// Package plannext вычисляет доступный переход по сохранённому плану задачи.
package plannext

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/trace"
)

const (
	Ready    = "ready"
	Waiting  = "waiting"
	Question = "question"
	Stopped  = "stopped"
	Done     = "done"
)

type Reason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Request struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Text string `json:"text,omitempty"`
}

type Subject struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}

type Instruction struct {
	Title   string   `json:"title"`
	By      string   `json:"by"`
	Agent   string   `json:"agent,omitempty"`
	Skill   string   `json:"skill,omitempty"`
	Trace   string   `json:"trace"`
	Subject *Subject `json:"subject,omitempty"`
}

type Skipped struct {
	StepKey string `json:"step_key"`
	Reason  Reason `json:"reason"`
}

type Decision struct {
	WorkRoot     string       `json:"work_root,omitempty"`
	Version      int          `json:"version"`
	ProjectID    string       `json:"project_id"`
	Task         string       `json:"task"`
	StepKey      *string      `json:"step_key"`
	State        string       `json:"state"`
	Reason       Reason       `json:"reason"`
	Resume       *string      `json:"resume"`
	PlanRevision *string      `json:"plan_revision"`
	Progress     string       `json:"progress"`
	Instruction  *Instruction `json:"instruction,omitempty"`
	Request      *Request     `json:"request,omitempty"`
	Skipped      []Skipped    `json:"skipped,omitempty"`
}

func (d Decision) Text() string {
	label := d.Task
	if d.StepKey != nil {
		label += " [" + *d.StepKey + "]"
	}
	out := fmt.Sprintf("%s: %s (%s)", label, d.Reason.Message, d.State)
	if d.Resume != nil && *d.Resume != d.Reason.Message {
		out += "\n" + *d.Resume
	}
	if d.WorkRoot != "" {
		out += fmt.Sprintf("\nРабочее дерево задачи: %q", d.WorkRoot)
	}
	return out
}

type outcome struct {
	state   string
	reason  Reason
	resume  string
	request *Request
	subject *Subject
	passed  bool
}

func transition(state, code, message, resume string) outcome {
	return outcome{state: state, reason: Reason{code, message}, resume: resume}
}

func pass(code, message string) outcome {
	return outcome{passed: true, reason: Reason{code, message}}
}

func (s *task) evaluate() Decision {
	switch {
	case s.section == "archive":
		return s.decision(plans.Stage{}, transition(Done, "closed", "Задача закрыта и перенесена в архив.", ""), nil)
	case s.hold != nil:
		r := transition(s.hold.State, s.hold.Code, s.hold.Message, s.hold.Resume)
		r.request = s.hold.Request
		return s.decision(plans.Stage{}, r, nil)
	case s.fatal.state != "":
		return s.decision(plans.Stage{}, s.fatal, nil)
	case s.section == "backlog":
		return s.decision(plans.Stage{}, transition(Stopped, "backlog", "Задача в очереди.", "Взять задачу через shipctl start."), nil)
	}
	return s.chooseStep(s.stageResults())
}

func (s *task) stageResults() map[string]outcome {
	stages := s.snapshot.Current().Template.Stages
	byKey := make(map[string]plans.Stage, len(stages))
	for _, step := range stages {
		byKey[step.Key] = step
	}
	results := make(map[string]outcome, len(stages))
	inPath := make(map[string]bool)
	var visit func(string) outcome
	visit = func(key string) outcome {
		if result, ok := results[key]; ok {
			return result
		}
		step, ok := byKey[key]
		if !ok {
			return transition(Stopped, "unknown_dependency", "Неизвестный этап "+key+".", "Исправить зависимости плана задачи.")
		}
		if inPath[key] {
			return transition(Stopped, "dependency_cycle", "Цикл зависимостей у этапа "+key+".", "Исправить зависимости плана задачи.")
		}
		inPath[key] = true
		result := s.applicable(step)
		if result.state == "" && !result.passed {
			for _, dep := range step.After {
				prerequisite := visit(dep)
				if prerequisite.passed {
					continue
				}
				if prerequisite.reason.Code == "dependency_cycle" || prerequisite.reason.Code == "unknown_dependency" {
					result = prerequisite
				} else {
					result = transition(Waiting, "dependency", "Этап ждёт «"+dep+"».", "Пройти зависимость и повторить запрос.")
				}
				break
			}
			if result.state == "" {
				result = s.step(step)
			}
		}
		delete(inPath, key)
		results[key] = result
		return result
	}
	for _, step := range stages {
		visit(step.Key)
	}
	return results
}

func (s *task) chooseStep(results map[string]outcome) Decision {
	stages := s.snapshot.Current().Template.Stages
	var first, ready, running plans.Stage
	summary := make([]Skipped, 0, len(stages))
	for _, step := range stages {
		r := results[step.Key]
		if r.passed {
			summary = append(summary, Skipped{StepKey: step.Key, Reason: r.reason})
			continue
		}
		if first.Key == "" {
			first = step
		}
		if ready.Key == "" && r.state == Ready {
			ready = step
		}
		if running.Key == "" && (r.reason.Code == "worker_running" || r.reason.Code == "worker_unverified") {
			running = step
		}
	}
	if s.ask != nil {
		if first.Key == "" {
			first = ready
		}
		r := transition(Question, "open_question", "Открыт вопрос человеку.", "Ответить в разговоре задачи.")
		r.request = s.ask
		return s.decision(first, r, summary)
	}
	if s.section == "blocked" {
		return s.decision(first, transition(Stopped, "blocked", "Задача заблокирована.", "Снять причину блокировки и вернуть задачу в работу."), summary)
	}
	if running.Key != "" {
		return s.decision(running, results[running.Key], summary)
	}
	if ready.Key != "" {
		return s.decision(ready, results[ready.Key], summary)
	}
	if first.Key != "" {
		return s.decision(first, results[first.Key], summary)
	}
	if s.accept == "mixed" || s.accept == "user" {
		return s.decision(plans.Stage{}, transition(Question, "human_acceptance", "Задача ждёт приёмки человеком.", "Получить приёмку и закрыть задачу штатным путём."), summary)
	}
	message := "Применимые этапы подтверждены."
	var skipped []string
	for _, r := range summary {
		if strings.HasPrefix(r.Reason.Code, "skip_") {
			skipped = append(skipped, r.StepKey)
		}
	}
	if len(skipped) > 0 {
		message += " Пропущены: " + strings.Join(skipped, ", ") + "."
	}
	return s.decision(plans.Stage{}, transition(Done, "plan_complete", message, ""), summary)
}

func (s *task) applicable(step plans.Stage) outcome {
	if len(step.Types) > 0 && !slices.Contains(step.Types, s.snapshot.TaskType) {
		return pass("skip_type", "Тип задачи не требует этапа.")
	}
	if len(step.Accept) > 0 && !slices.Contains(step.Accept, s.accept) {
		return pass("skip_acceptance", "Вид приёмки не требует этапа.")
	}
	if len(step.Paths) == 0 {
		return outcome{}
	}
	if !s.diffKnown {
		return transition(Waiting, "diff_unknown", "Пока нет данных о путях диффа.", "Повторить запрос после появления изменений.")
	}
	if !trace.MatchPaths(step.Paths, s.paths) {
		return pass("skip_paths", "В диффе нет путей для этапа.")
	}
	return outcome{}
}

func (s *task) decision(step plans.Stage, result outcome, summary []Skipped) Decision {
	d := Decision{Version: 1, ProjectID: s.project, Task: s.id, State: result.state,
		Reason: result.reason, Request: result.request}
	if s.snapshot != nil {
		rev := s.snapshot.Current().Digest
		d.PlanRevision = &rev
	}
	if step.Key != "" {
		d.StepKey = &step.Key
	}
	if result.resume != "" {
		d.Resume = &result.resume
	}
	if result.state == Ready {
		d.Instruction = &Instruction{step.Title, step.By, step.Agent, step.Skill, step.Trace, result.subject}
	}
	for _, proof := range summary {
		if strings.HasPrefix(proof.Reason.Code, "skip_") {
			d.Skipped = append(d.Skipped, proof)
		}
	}
	d.Progress = digest(d, s.subject, summary, result.subject)
	if s.scope != "" {
		d.WorkRoot = s.root
		if s.hasTaskTree {
			d.WorkRoot = s.ctx.LogRoot
		}
	}
	return d
}

func digest(parts ...any) string {
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
