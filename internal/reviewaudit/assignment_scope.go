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

// CheckDelegatedReview admits a delegated review only once its coordinator has
// assembled the checks on the same scope as the audit.
func CheckDelegatedReview(root, id string, current DelegationScope) error {
	if !safeID.MatchString(id) {
		return nil
	}
	path := filepath.Join(root, DelegationDir, id, "state.json")
	body, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var state struct {
		Version   int                        `json:"version"`
		Task      string                     `json:"task"`
		Scope     DelegationScope            `json:"scope"`
		Active    map[string]json.RawMessage `json:"active"`
		Accepted  map[string]json.RawMessage `json:"accepted"`
		Conflicts map[string]json.RawMessage `json:"conflicts"`
		Plan      struct {
			Goals []struct {
				ID     string            `json:"id"`
				Checks []DelegationCheck `json:"checks"`
			} `json:"goals"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(body, &state); err != nil {
		return fmt.Errorf("прочитать распределение ревью %s: %w", path, err)
	}
	if state.Version != 1 || state.Task != id || len(state.Plan.Goals) == 0 {
		return fmt.Errorf("%s: неверная версия, ID или пустой план распределения ревью", path)
	}
	recorded := state.Scope
	recorded.HeadSHA = current.HeadSHA
	if !reflect.DeepEqual(recorded, current) {
		return fmt.Errorf("распределение ревью относится к другим входам; используйте agentctl review-work refresh %s", id)
	}
	if state.Scope.HeadSHA != current.HeadSHA {
		auditPath, err := Path(root, id, true)
		if err != nil {
			return err
		}
		if _, err := git(root, "merge-base", "--is-ancestor", state.Scope.HeadSHA, current.HeadSHA); err != nil {
			return fmt.Errorf("ревизия распределения ревью сменилась; используйте agentctl review-work refresh %s", id)
		}
		if err := validateLevelCode(root, auditPath, state.Scope.HeadSHA, current.HeadSHA); err != nil {
			return err
		}
	}
	var open []string
	for _, goal := range state.Plan.Goals {
		if _, active := state.Active[goal.ID]; active {
			open = append(open, goal.ID)
			continue
		}
		if len(goal.Checks) == 0 {
			return fmt.Errorf("нет подпроверок для цели %s в %s", goal.ID, path)
		}
		for _, check := range goal.Checks {
			accepted := state.Accepted[check.Key()]
			if len(accepted) == 0 || string(accepted) == "null" || len(state.Conflicts[check.Key()]) != 0 {
				open = append(open, goal.ID)
				break
			}
		}
	}
	if len(open) != 0 {
		return fmt.Errorf("в распределении ревью ещё открыты цели %s; используйте agentctl review-work resume %s", strings.Join(open, ", "), id)
	}
	return nil
}
