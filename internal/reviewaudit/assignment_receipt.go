package reviewaudit

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

type DelegationGoal struct {
	ID     string            `json:"id"`
	Checks []DelegationCheck `json:"checks"`
}

type DelegationRecord struct {
	Round      string                `json:"round"`
	Goals      []DelegationGoal      `json:"goals"`
	Completion *DelegationCompletion `json:"completion,omitempty"`
}

type DelegationCompletion struct {
	Hash    string             `json:"hash"`
	Results []DelegationResult `json:"results"`
}

type DelegationEvidence struct {
	Source      string `json:"source"`
	Version     string `json:"version"`
	Observation string `json:"observation"`
}

type DelegationResult struct {
	DelegationCheck
	Outcome    string               `json:"outcome"`
	Evidence   []DelegationEvidence `json:"evidence"`
	Resolution string               `json:"resolution,omitempty"`
}

func (r Report) delegationHash(results []DelegationResult) (string, error) {
	marker := *r.Delegation
	marker.Completion = nil
	r.Delegation = &marker
	body, err := json.Marshal(struct {
		Audit   Report
		Results []DelegationResult
	}{r, results})
	if err != nil {
		return "", err
	}
	return digest(string(body)), nil
}

func SetDelegation(path, id string, scope DelegationScope, round string, goals []DelegationGoal) error {
	if _, err := delegationChecks(round, goals); err != nil {
		return err
	}
	return changeDelegation(path, id, scope, func(r *Report) error {
		if r.Delegation != nil && r.Delegation.Completion != nil {
			return fmt.Errorf("распределение уже запечатано; для другого круга сначала обновите аудит")
		}
		r.Delegation = &DelegationRecord{Round: round, Goals: goals}
		return nil
	})
}

func CheckDelegationOpen(path, id, round string) error {
	r, err := readReport(path)
	if err != nil {
		return err
	}
	if r.ID != id || r.Delegation == nil || r.Delegation.Round != round {
		return fmt.Errorf("в актуальном аудите нет отметки круга распределения %s; используйте review-work refresh", round)
	}
	if r.Delegation.Completion != nil {
		return fmt.Errorf("распределение уже запечатано; для другого круга используйте review-work refresh")
	}
	return nil
}

func SealDelegation(root, path, id string, scope DelegationScope, round string, results []DelegationResult) error {
	return changeDelegation(path, id, scope, func(r *Report) error {
		if r.Delegation == nil || r.Delegation.Round != round {
			return fmt.Errorf("в актуальном аудите нет отметки круга распределения %s; используйте review-work refresh", round)
		}
		_, _, now, err := currentSnapshot(root, path, id, r.RequestPath)
		if err != nil {
			return err
		}
		if err := validateReviewedWorktree(root, path, scope.HeadSHA); err != nil {
			return err
		}
		if !reflect.DeepEqual(scopeOf(now), scope) {
			return fmt.Errorf("входы изменились во время запечатывания распределения")
		}
		if err := validateSnapshot(root, path, path, *r, now, id); err != nil {
			return err
		}
		hash, err := r.delegationHash(results)
		if err != nil {
			return err
		}
		r.Delegation.Completion = &DelegationCompletion{Hash: hash, Results: results}
		return verifyDelegationCompletion(root, path, *r, now)
	})
}

func changeDelegation(path, id string, scope DelegationScope, change func(*Report) error) error {
	lock, err := lockAuditDirectory(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	r, err := readReport(path)
	if err != nil {
		return fmt.Errorf("сначала создайте актуальный аудит %s: %w", id, err)
	}
	if r.Version != 1 || r.ID != id || !reflect.DeepEqual(scopeOf(r), scope) {
		return fmt.Errorf("отчёт %s относится к другим входам распределения", path)
	}
	if err := change(&r); err != nil {
		return err
	}
	body, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return replaceAuditFile(path, append(body, '\n'), 0600)
}

func delegationChecks(round string, goals []DelegationGoal) (map[string]string, error) {
	if !safeID.MatchString(round) || len(goals) == 0 {
		return nil, fmt.Errorf("неверная отметка круга или пустой план распределения")
	}
	ids := map[string]bool{}
	checks := map[string]string{}
	for _, g := range goals {
		if !safeID.MatchString(g.ID) || ids[g.ID] || len(g.Checks) == 0 {
			return nil, fmt.Errorf("недопустимая цель распределения %q", g.ID)
		}
		ids[g.ID] = true
		for _, check := range g.Checks {
			key := check.Key()
			if check.Rule == "" || strings.ContainsRune(check.Rule+check.Object+check.Check, 0) || checks[key] != "" {
				return nil, fmt.Errorf("недопустимая подпроверка %v в цели %s", check, g.ID)
			}
			checks[key] = g.ID
		}
	}
	return checks, nil
}

func verifyDelegationCompletion(root, path string, r, now Report) error {
	d := r.Delegation
	if d == nil {
		return nil
	}
	if d.Completion == nil {
		return fmt.Errorf("распределение ревью %s не запечатано; завершите цели и вызовите agentctl review-work seal %s", d.Round, r.ID)
	}
	checks, err := delegationChecks(d.Round, d.Goals)
	if err != nil {
		return err
	}
	hash, err := r.delegationHash(d.Completion.Results)
	if err != nil {
		return err
	}
	if hash != d.Completion.Hash {
		return fmt.Errorf("аудит или результаты изменились после запечатывания распределения")
	}
	sources := delegationEvidenceSources{root: root, auditPath: path, recorded: scopeOf(r), current: scopeOf(now)}
	for _, result := range d.Completion.Results {
		key := result.Key()
		if checks[key] == "" {
			return fmt.Errorf("лишняя или повторная завершённая подпроверка %v", result.DelegationCheck)
		}
		if result.Outcome != "pass" && result.Outcome != "not-applicable" {
			return fmt.Errorf("подпроверка %v не допускает чистый итог: %s", result.DelegationCheck, result.Outcome)
		}
		if len(result.Evidence) == 0 {
			return fmt.Errorf("у подпроверки %v нет доказательства", result.DelegationCheck)
		}
		for _, evidence := range result.Evidence {
			if err := sources.validate(evidence, &r, result.DelegationCheck); err != nil {
				return err
			}
		}
		delete(checks, key)
	}
	for _, goal := range d.Goals {
		for _, check := range goal.Checks {
			if checks[check.Key()] != "" {
				return fmt.Errorf("в запечатанном аудите не завершена подпроверка %v", check)
			}
		}
	}
	return nil
}

func pendingDelegation(r Report) *DelegationRecord {
	if r.Delegation == nil {
		return nil
	}
	pending := *r.Delegation
	pending.Completion = nil
	return &pending
}
