package reviewaudit

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

type DelegationRemainder struct {
	Architecture string            `json:"architecture"`
	Checks       []DelegationCheck `json:"checks"`
}

func UnassignedAuditChecks(path string, assigned []DelegationCheck) (DelegationRemainder, error) {
	result := DelegationRemainder{Checks: []DelegationCheck{}}
	report, err := readReport(path)
	if err != nil {
		return result, err
	}
	result.Architecture = report.Architecture.Result
	ids := delegationRuleIDs(report.Rules)
	seen := make(map[string]bool, len(assigned))
	for _, check := range assigned {
		seen[ids.Normalize(check).Key()] = true
	}
	add := func(check DelegationCheck) {
		if !seen[check.Key()] {
			seen[check.Key()] = true
			result.Checks = append(result.Checks, check)
		}
	}
	for _, rule := range report.Rules {
		if rule.Result == "" || rule.Result == "pending" {
			add(DelegationCheck{Rule: rule.ID})
		}
		for _, e := range rule.Evidence {
			if e.Result == "pending" {
				add(DelegationCheck{Rule: rule.ID, Object: e.Object, Check: e.Check})
			}
		}
		if rule.Applicability == "not_applicable" {
			continue
		}
		checks := objectChecks(rule.ID)
		if len(checks) == 0 && tracksObjects(rule.ID) {
			checks = []string{""}
		}
		known := make(map[evidenceKey]bool, len(rule.Evidence))
		for _, e := range rule.Evidence {
			known[evidenceKey{e.Object, e.Check}] = e.Result == "checked" || e.Result == "not_applicable" || e.Result == "violated"
		}
		for _, object := range rule.Objects {
			for _, name := range checks {
				check := DelegationCheck{Rule: rule.ID, Object: object, Check: name}
				if !known[evidenceKey{object, name}] {
					add(check)
				}
			}
		}
	}
	return result, nil
}

type DelegationRuleAliases map[string]string

func ReviewRuleAliases(root string) (DelegationRuleAliases, error) {
	_, rules, err := inventory(root, "")
	if err != nil {
		return nil, err
	}
	return delegationRuleIDs(rules), nil
}

func delegationRuleIDs(rules []Rule) DelegationRuleAliases {
	ids := make(DelegationRuleAliases, len(rules))
	for _, rule := range rules {
		source := rule.Source
		if source == "" {
			source, _, _ = strings.Cut(rule.ID, ":")
		}
		short, ok := strings.CutPrefix(rule.ID, source+":")
		if !ok {
			continue
		}
		if _, exists := ids[short]; exists {
			ids[short] = ""
		} else {
			ids[short] = rule.ID
		}
	}
	return ids
}

func (ids DelegationRuleAliases) Normalize(check DelegationCheck) DelegationCheck {
	if canonical := ids[check.Rule]; canonical != "" {
		check.Rule = canonical
	}
	return check
}

func (ids DelegationRuleAliases) ValidateGoals(round string, goals []DelegationGoal) error {
	_, err := delegationChecks(round, goals, ids)
	return err
}

type delegationLedger struct {
	Version   int                           `json:"version"`
	Task      string                        `json:"task"`
	Round     string                        `json:"round"`
	Scope     DelegationScope               `json:"scope"`
	Active    map[string]json.RawMessage    `json:"active"`
	Accepted  map[string]*DelegationResult  `json:"accepted"`
	Conflicts map[string]json.RawMessage    `json:"conflicts"`
	FollowUps map[string]DelegationFollowUp `json:"follow_ups"`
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
	r, err := readReport(path)
	if err != nil {
		return err
	}
	return state.ready(root, path, current, r)
}

func (s *delegationLedger) ready(root, path string, current DelegationScope, r Report) error {
	if err := checkDelegationScope(root, path, s.Task, s.Scope, current); err != nil {
		return err
	}
	if _, err := delegationChecks(s.Round, s.Plan.Goals, delegationRuleIDs(r.Rules)); err != nil {
		return err
	}
	for _, attempt := range slices.Sorted(maps.Keys(s.FollowUps)) {
		followUp := s.FollowUps[attempt]
		for i := range followUp.Items {
			if err := checkFollowUpResolution(r, followUp, i+1); err != nil {
				return fmt.Errorf("по цели %s остались находки или вопросы ведущего, пункт %d: %w", followUp.Goal, i+1, err)
			}
		}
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
		if err := state.ready(code, path, scopeOf(now), r); err != nil {
			return err
		}
		if r.Delegation == nil || r.Delegation.Round != state.Round || !reflect.DeepEqual(r.Delegation.Goals, state.Plan.Goals) {
			return fmt.Errorf("аудит не содержит отметку текущего круга распределения ревью")
		}
		if completion := r.Delegation.Completion; completion != nil {
			var followUps []DelegationFollowUp
			for _, attempt := range slices.Sorted(maps.Keys(state.FollowUps)) {
				followUps = append(followUps, state.FollowUps[attempt])
			}
			if !reflect.DeepEqual(followUps, completion.FollowUps) {
				return fmt.Errorf("запечатанный аудит не содержит всех решений ведущего")
			}
		}
	}
	if r.Delegation == nil {
		return nil
	}
	if err := checkDelegationScope(code, path, r.ID, scopeOf(r), scopeOf(now)); err != nil {
		return err
	}
	return verifyDelegationCompletion(code, path, ledgerRoot, r, now)
}
