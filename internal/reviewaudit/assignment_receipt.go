package reviewaudit

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
	Hash      string               `json:"hash"`
	Results   []DelegationResult   `json:"results"`
	FollowUps []DelegationFollowUp `json:"follow_ups,omitempty"`
}

type FollowUpReference struct {
	Attempt  string `json:"attempt"`
	Item     int    `json:"item"`
	Question string `json:"question"`
}

type DelegationFollowUp struct {
	Attempt string                   `json:"attempt"`
	Goal    string                   `json:"goal"`
	HeadSHA string                   `json:"head_sha"`
	Items   []DelegationFollowUpItem `json:"items"`
}

type DelegationFollowUpItem struct {
	Kind         string               `json:"kind"`
	Text         string               `json:"text"`
	Evidence     []DelegationEvidence `json:"evidence,omitempty"`
	Resolution   []DelegationEvidence `json:"resolution,omitempty"`
	Dependencies []string             `json:"dependencies,omitempty"`
}

type DelegationEvidence struct {
	Source       string `json:"source"`
	Version      string `json:"version"`
	Observation  string `json:"observation"`
	RuleLineHash string `json:"rule_line_hash,omitempty"`
}

type DelegationResult struct {
	DelegationCheck
	Outcome    string               `json:"outcome"`
	Evidence   []DelegationEvidence `json:"evidence"`
	Resolution string               `json:"resolution,omitempty"`
}

func (r Report) delegationHash(results []DelegationResult, followUps ...DelegationFollowUp) (string, error) {
	marker := *r.Delegation
	marker.Completion = nil
	r.Delegation = &marker
	body, err := json.Marshal(struct {
		Audit     Report
		Results   []DelegationResult
		FollowUps []DelegationFollowUp `json:",omitempty"`
	}{r, results, followUps})
	if err != nil {
		return "", err
	}
	return digest(string(body)), nil
}

func SetDelegation(path, id string, scope DelegationScope, round string, goals []DelegationGoal) error {
	return changeDelegation(path, id, scope, func(r *Report) error {
		if _, err := delegationChecks(round, goals, delegationRuleIDs(r.Rules)); err != nil {
			return err
		}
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
	_, err = delegationChecks(round, r.Delegation.Goals, delegationRuleIDs(r.Rules))
	return err
}

func SealDelegation(root, path, id string, scope DelegationScope, round string, results []DelegationResult, followUps ...DelegationFollowUp) error {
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
		hash, err := r.delegationHash(results, followUps...)
		if err != nil {
			return err
		}
		r.Delegation.Completion = &DelegationCompletion{Hash: hash, Results: results, FollowUps: followUps}
		return verifyDelegationCompletion(root, path, root, *r, now)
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

func delegationChecks(round string, goals []DelegationGoal, aliases DelegationRuleAliases) (map[string]string, error) {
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
			if canonical, found := aliases[check.Rule]; found && canonical == "" {
				return nil, fmt.Errorf("неоднозначное правило %s в цели %s; укажите полный ID и обновите план через review-work refresh с --plan", check.Rule, g.ID)
			}
			key := aliases.Normalize(check).Key()
			if check.Rule == "" || strings.ContainsRune(check.Rule+check.Object+check.Check, 0) {
				return nil, fmt.Errorf("недопустимая подпроверка %v в цели %s", check, g.ID)
			}
			if prev := checks[key]; prev != "" {
				return nil, fmt.Errorf("подпроверка %v повторяется в %s и %s; исправьте план и запустите review-work refresh с --plan", check, prev, g.ID)
			}
			checks[key] = g.ID
		}
	}
	return checks, nil
}

func verifyDelegationCompletion(root, path, standardsStart string, r, now Report) error {
	d := r.Delegation
	if d == nil {
		return nil
	}
	if d.Completion == nil {
		return fmt.Errorf("распределение ревью %s не запечатано; завершите цели и вызовите agentctl review-work seal %s", d.Round, r.ID)
	}
	aliases := delegationRuleIDs(r.Rules)
	checks, err := delegationChecks(d.Round, d.Goals, aliases)
	if err != nil {
		return err
	}
	hash, err := r.delegationHash(d.Completion.Results, d.Completion.FollowUps...)
	if err != nil {
		return err
	}
	if hash != d.Completion.Hash {
		return fmt.Errorf("аудит или результаты изменились после запечатывания распределения")
	}
	sources := delegationEvidenceSources{root: root, auditPath: path, standardsStart: standardsStart, recorded: scopeOf(r), current: scopeOf(now)}
	for _, result := range d.Completion.Results {
		check := aliases.Normalize(result.DelegationCheck)
		key := check.Key()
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
			if err := sources.validate(evidence, &r, check); err != nil {
				return err
			}
		}
		delete(checks, key)
	}
	for _, goal := range d.Goals {
		for _, check := range goal.Checks {
			if checks[aliases.Normalize(check).Key()] != "" {
				return fmt.Errorf("в запечатанном аудите не завершена подпроверка %v", check)
			}
		}
	}
	seen := make(map[string]bool)
	for _, followUp := range d.Completion.FollowUps {
		if !safeID.MatchString(followUp.Attempt) || seen[followUp.Attempt] || !safeID.MatchString(followUp.Goal) ||
			followUp.HeadSHA == "" || len(followUp.Items) == 0 {
			return fmt.Errorf("некорректная запись о дополнительной проверке %s", followUp.Attempt)
		}
		seen[followUp.Attempt] = true
		for i, item := range followUp.Items {
			if strings.TrimSpace(item.Text) == "" || (item.Kind != "finding" && item.Kind != "gap" && item.Kind != "dependency") ||
				(item.Kind == "finding" && len(item.Evidence) == 0) || len(item.Resolution) == 0 {
				return fmt.Errorf("дополнительная проверка %s, пункт %d, не завершена", followUp.Attempt, i+1)
			}
			if err := checkFollowUpResolution(r, followUp, i+1); err != nil {
				return err
			}
			if followUp.HeadSHA == r.HeadSHA {
				for _, e := range item.Evidence {
					if err := sources.validate(e, &r, DelegationCheck{}); err != nil {
						return fmt.Errorf("доказательство находки в пункте %d поручения %s: %w", i+1, followUp.Attempt, err)
					}
				}
			}
			for _, e := range item.Resolution {
				if err := sources.validate(e, &r, DelegationCheck{}); err != nil {
					return fmt.Errorf("решение по пункту %d поручения %s: %w", i+1, followUp.Attempt, err)
				}
			}
		}
	}
	return nil
}

func CheckFollowUpResolution(path string, followUp DelegationFollowUp, number int) error {
	r, err := readReport(path)
	if err != nil {
		return err
	}
	return checkFollowUpResolution(r, followUp, number)
}

func RecordFollowUpResolution(path string, followUp *DelegationFollowUp, number int, proof []DelegationEvidence) error {
	r, err := readReport(path)
	if err != nil {
		return err
	}
	item := followUp.Items[number-1]
	item.Resolution = proof
	evidence, err := followUpResolutionEvidence(r, followUp.Attempt, number, item)
	if err != nil {
		return err
	}
	item.Dependencies = evidence.Dependencies
	followUp.Items[number-1] = item
	return nil
}

func checkFollowUpResolution(r Report, followUp DelegationFollowUp, number int) error {
	item := followUp.Items[number-1]
	evidence, err := followUpResolutionEvidence(r, followUp.Attempt, number, item)
	if err != nil {
		return err
	}
	if !slices.Equal(item.Dependencies, evidence.Dependencies) {
		return fmt.Errorf("изменились зависимости свидетельства по пункту %d поручения %s", number, followUp.Attempt)
	}
	return nil
}

func followUpResolutionEvidence(r Report, attempt string, number int, item DelegationFollowUpItem) (Evidence, error) {
	ref := FollowUpReference{Attempt: attempt, Item: number, Question: item.Text}
	if len(item.Resolution) == 0 {
		return Evidence{}, fmt.Errorf("по пункту %d поручения %s нет решения", number, attempt)
	}
	evidence := Evidence{}
	matches := 0
	for _, rule := range r.Rules {
		for _, e := range rule.Evidence {
			if !slices.Contains(e.FollowUps, ref) {
				continue
			}
			if rule.Applicability != "applicable" || strings.TrimSpace(e.Object) == "" ||
				(e.Result != "checked" && e.Result != "not_applicable" && e.Result != "violated") ||
				e.Observation != item.Resolution[0].Observation ||
				!slices.ContainsFunc(item.Resolution, func(proof DelegationEvidence) bool { return e.Location == proof.Source }) {
				return Evidence{}, fmt.Errorf("по пункту %d поручения %s свидетельство аудита не совпадает с решением и его источниками", number, attempt)
			}
			evidence = e
			matches++
		}
	}
	if matches != 1 {
		return Evidence{}, fmt.Errorf("по пункту %d поручения %s нужна одна запись evidence общего аудита со ссылкой follow_ups, исходным вопросом и решением",
			number, attempt)
	}
	return evidence, nil
}

func pendingDelegation(r Report) *DelegationRecord {
	if r.Delegation == nil {
		return nil
	}
	pending := *r.Delegation
	pending.Completion = nil
	return &pending
}
