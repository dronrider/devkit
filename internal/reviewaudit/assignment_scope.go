package reviewaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// DelegationScope identifies the inputs that must stay fixed while a review assignment is open.
type DelegationScope struct {
	HeadSHA  string   `json:"head_sha"`
	BaseSHA  string   `json:"base_sha"`
	CodeHash string   `json:"code_hash"`
	TaskHash string   `json:"task_hash"`
	Sources  []Source `json:"sources"`
}

func AssignmentScope(root, path, id, base string) (DelegationScope, error) {
	tree, r, err := newAuditScope(root, path, id, base, "", "")
	if err != nil {
		return DelegationScope{}, err
	}
	return scopeOf(r), validateReviewedWorktree(tree, path, r.HeadSHA)
}

func scopeOf(r Report) DelegationScope {
	return DelegationScope{r.HeadSHA, r.BaseSHA, r.CodeHash, r.TaskHash, r.Sources}
}

func newAuditScope(root, path, id, base, standards, request string) (string, Report, error) {
	r := Report{Version: 1, ID: id}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return root, r, fmt.Errorf("отчёт требует git-дерево кода: %w", err)
	}
	root = strings.TrimSpace(top)
	b, err := git(root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return root, r, fmt.Errorf("база ревью не найдена: %w", err)
	}
	r.BaseSHA = strings.TrimSpace(b)
	h, err := git(root, "rev-parse", "HEAD")
	if err != nil {
		return root, r, err
	}
	r.HeadSHA = strings.TrimSpace(h)
	if _, err = git(root, "merge-base", "--is-ancestor", r.BaseSHA, r.HeadSHA); err != nil {
		return root, r, fmt.Errorf("база ревью не предок HEAD; укажите актуальную базу всей правки")
	}
	r.Sources, r.Rules, err = inventory(root, standards)
	if err != nil {
		return root, r, err
	}
	if err := r.loadTask(path, request); err != nil {
		return root, r, err
	}
	r.CodeHash, err = codeSnapshot(root, path, "")
	return root, r, err
}

const DelegationDir = ".devkit/tmp-review-work"

type DelegationCheck struct {
	Rule   string `json:"rule"`
	Object string `json:"object,omitempty"`
	Check  string `json:"check,omitempty"`
}

func (c DelegationCheck) Key() string { return c.Rule + "\x00" + c.Object + "\x00" + c.Check }

type delegationLedger struct {
	Version   int                          `json:"version"`
	Task      string                       `json:"task"`
	Round     string                       `json:"round"`
	Scope     DelegationScope              `json:"scope"`
	Active    map[string]json.RawMessage   `json:"active"`
	Accepted  map[string]*DelegationResult `json:"accepted"`
	Conflicts map[string]json.RawMessage   `json:"conflicts"`
	Plan      struct {
		Goals []DelegationGoal `json:"goals"`
	} `json:"plan"`
}

func loadDelegationLedger(root, id string) (*delegationLedger, error) {
	if !safeID.MatchString(id) {
		return nil, nil
	}
	path := filepath.Join(root, DelegationDir, id, "state.json")
	body, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var state delegationLedger
	if err := json.Unmarshal(body, &state); err != nil {
		return nil, fmt.Errorf("прочитать распределение ревью %s: %w", path, err)
	}
	if state.Version != 1 || state.Task != id || len(state.Plan.Goals) == 0 {
		return nil, fmt.Errorf("%s: неверная версия, ID или пустой план распределения ревью", path)
	}
	return &state, nil
}

// CheckDelegatedReview checks the local ledger before the coordinator seals it.
func CheckDelegatedReview(root, id string, current DelegationScope) error {
	state, err := loadDelegationLedger(root, id)
	if err != nil || state == nil {
		return err
	}
	path, err := Path(root, id, true)
	if err != nil {
		return err
	}
	return state.ready(root, path, current)
}

func (s *delegationLedger) ready(root, path string, current DelegationScope) error {
	if err := checkDelegationScope(root, path, s.Task, s.Scope, current); err != nil {
		return err
	}
	var open []string
	for _, goal := range s.Plan.Goals {
		if _, active := s.Active[goal.ID]; active {
			open = append(open, goal.ID)
			continue
		}
		if len(goal.Checks) == 0 {
			return fmt.Errorf("нет подпроверок для цели %s", goal.ID)
		}
		for _, check := range goal.Checks {
			result := s.Accepted[check.Key()]
			if result != nil && result.Outcome == "defect" {
				return fmt.Errorf("дефект по подпроверке %v остаётся открытым", check)
			}
			if result == nil || (result.Outcome != "pass" && result.Outcome != "not-applicable") || len(s.Conflicts[check.Key()]) != 0 {
				open = append(open, goal.ID)
				break
			}
		}
	}
	if len(open) != 0 {
		return fmt.Errorf("в распределении ревью ещё открыты цели %s; используйте agentctl review-work resume %s", strings.Join(open, ", "), s.Task)
	}
	return nil
}

func checkDelegationScope(root, path, id string, recorded, current DelegationScope) error {
	recordedHead := recorded.HeadSHA
	recorded.HeadSHA = current.HeadSHA
	if !reflect.DeepEqual(recorded, current) {
		return fmt.Errorf("распределение ревью относится к другим входам; используйте agentctl review-work refresh %s", id)
	}
	if recordedHead != current.HeadSHA {
		if _, err := git(root, "merge-base", "--is-ancestor", recordedHead, current.HeadSHA); err != nil {
			return fmt.Errorf("ревизия распределения ревью сменилась; используйте agentctl review-work refresh %s", id)
		}
		return validateLevelCode(root, path, recordedHead, current.HeadSHA)
	}
	return nil
}

func checkDelegationGate(ledgerRoot, code, path string, r, now Report) error {
	state, err := loadDelegationLedger(ledgerRoot, r.ID)
	if err != nil {
		return err
	}
	if state != nil {
		if err := state.ready(code, path, scopeOf(now)); err != nil {
			return err
		}
		if r.Delegation == nil || r.Delegation.Round != state.Round || !reflect.DeepEqual(r.Delegation.Goals, state.Plan.Goals) {
			return fmt.Errorf("аудит не содержит отметку текущего круга распределения ревью")
		}
	}
	if r.Delegation == nil {
		return nil
	}
	if err := checkDelegationScope(code, path, r.ID, scopeOf(r), scopeOf(now)); err != nil {
		return err
	}
	return verifyDelegationCompletion(code, path, r, now)
}
