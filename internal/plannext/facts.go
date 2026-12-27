package plannext

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/trace"
)

// Hold is a pause established by the current owner of a task run.
type Hold struct {
	State, Code, Message, Resume string
	Request                      *Request
}

// Result is an explicit outcome of work done by an executor.
type Result struct {
	StepKey, Progress, Outcome, Note string
}

// Operation is a fact supplied by the owner of the release operation or
// the authenticated reply channel. It carries the reference to that record.
type Operation struct {
	StepKey, PlanRevision, State, Code, Message, Resume string
	Subject                                             *Subject
	Request                                             *Request
}

type receipt struct {
	Outcome string `json:"outcome"`
	Note    string `json:"note"`
	Track   string `json:"track"`
	Tree    string `json:"tree,omitempty"`
}

type operationFact struct {
	Operation
	Track string
	Tree  string
}

type facts struct {
	Assignments map[string]*assignment   `json:"assignments,omitempty"`
	Version     int                      `json:"version"`
	Hold        *Hold                    `json:"hold,omitempty"`
	Results     map[string]receipt       `json:"results,omitempty"`
	Operations  map[string]operationFact `json:"operations,omitempty"`
}

func (s *task) track() string {
	rev := s.snapshot.Current()
	return digest(rev.Digest, rev.At)
}

func factPath(root, id string) (string, error) {
	link, err := tasklink.Lookup(root, id)
	if err != nil {
		return "", err
	}
	if link != nil {
		return filepath.Join(link.Dir(), "facts.json"), nil
	}
	common, err := drafttx.ServiceDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "plan-progress", id+".json"), nil
}

func (s *task) readFacts() error {
	path, err := factPath(s.root, s.id)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.facts); err != nil {
		return err
	}
	if s.facts.Version != 1 {
		return fmt.Errorf("неизвестная версия записей плана")
	}
	return nil
}

func update(root, id string, apply func(*task) error) error {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := plans.TaskPath(id); err != nil {
		return err
	}
	root = plans.BoardRoot(root)
	release, err := tasklink.LockWriter(root, id)
	if err != nil {
		return err
	}
	defer release()
	path, err := factPath(root, id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	s, err := loadWithBoardLock(root, id, drafttx.TryAcquireSnapshot)
	if err != nil {
		return err
	}
	if s.snapshot == nil || s.fatal.state != "" || s.section == "archive" || s.section == "backlog" {
		return fmt.Errorf("нельзя записать результат: %s", s.evaluate().Reason.Message)
	}
	if err := apply(s); err != nil {
		return err
	}
	s.facts.Version = 1
	data, err := json.Marshal(s.facts)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, data)
}

// SetHold records an already authenticated control event. The run owner
// validates its binding and owns clearing this hold on resume.
func SetHold(root, id string, h *Hold) error {
	if h != nil && ((h.State != Waiting && h.State != Stopped) || h.Code == "" || h.Message == "" || h.Resume == "") {
		return fmt.Errorf("нужны состояние ожидания или остановки, код, причина и условие продолжения")
	}
	return update(root, id, func(s *task) error {
		s.facts.Hold = h
		return nil
	})
}

// SetOperation records a decision proved by its authoritative operation
// owner. A ready operation still requires the owner's guards at execution.
func SetOperation(root, id string, op Operation) error {
	return update(root, id, func(s *task) error {
		step, ok := s.snapshot.Current().Template.Stage(op.StepKey)
		if !ok || op.PlanRevision != s.snapshot.Current().Digest {
			return fmt.Errorf("этап или редакция плана изменились")
		}
		native := operationTrace(step.Trace)
		if !native && (step.Confirm != plans.ConfirmManual || step.By == "человек" || op.State != Ready) {
			return fmt.Errorf("у этапа нет такого подтверждения")
		}
		switch op.State {
		case Ready, Waiting, Question, Stopped, Done, "skipped":
		default:
			return fmt.Errorf("неизвестное состояние операции")
		}
		if op.Code == "" || strings.TrimSpace(op.Message) == "" || op.Subject == nil || op.Subject.Kind == "" || op.Subject.Ref == "" {
			return fmt.Errorf("нужны код, причина и предмет подтверждённой операции")
		}
		if op.State == Question && (op.Request == nil || op.Request.Ref == "") {
			return fmt.Errorf("нужна ссылка на сохранённый вопрос")
		}
		if op.State != Done && op.State != "skipped" && op.Resume == "" {
			return fmt.Errorf("нужно условие продолжения операции")
		}
		if s.facts.Operations == nil {
			s.facts.Operations = make(map[string]operationFact)
		}
		s.facts.Operations[step.Key] = operationFact{op, s.track(), s.subject}
		return nil
	})
}

// Record accepts a deliberate report for a stage that allows this kind of
// evidence. It does not record tests, review, merge or human acceptance.
func Record(root, id string, r Result) error {
	if r.Outcome != "started" && r.Outcome != "passed" && r.Outcome != "failed" {
		return fmt.Errorf("результат должен быть started, passed или failed")
	}
	if strings.TrimSpace(r.Note) == "" {
		return fmt.Errorf("назовите конкретное действие и его результат")
	}
	return update(root, id, func(s *task) error {
		d := s.evaluate()
		prior := s.facts.Results[r.StepKey]
		current := d.StepKey != nil && *d.StepKey == r.StepKey && d.State == Ready
		running := prior.Track == s.track() && prior.Outcome == "started" &&
			(d.State == Ready || d.State == Waiting)
		if r.Progress == "" || d.Progress != r.Progress || (!current && !running) {
			return fmt.Errorf("решение изменилось: прочитайте agentctl plan next ещё раз")
		}
		step, _ := s.snapshot.Current().Template.Stage(r.StepKey)
		if s.facts.Assignments[step.Key] != nil && codexRole(step) != "" {
			return fmt.Errorf("поручение Codex подтверждается через agentctl plan collect")
		}
		if !reportable(step) {
			return fmt.Errorf("этап «%s» подтверждается своим проверяющим", step.Title)
		}
		tree := ""
		if r.Outcome == "passed" && step.By == "субагент" {
			if !completedStage(s, trace.StageKind(step.Trace)) {
				return fmt.Errorf("нет завершённой работы назначенного субагента")
			}
			tree = s.subject
		}
		if s.facts.Results == nil {
			s.facts.Results = make(map[string]receipt)
		}
		s.facts.Results[step.Key] = receipt{r.Outcome, r.Note, s.track(), tree}
		return nil
	})
}

func reportable(step plans.Stage) bool {
	return step.By == "сам" && (step.Trace == trace.WordWord || strings.HasPrefix(step.Trace, trace.StagePrefix)) ||
		step.By == "субагент" && strings.HasPrefix(step.Trace, trace.StagePrefix)
}

func operationTrace(word string) bool {
	return word == trace.WordMerged || word == trace.WordPush || word == trace.WordDeploy
}
