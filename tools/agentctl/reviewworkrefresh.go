package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func transferCheck(item reviewaudit.AuditRefreshGoal) reviewCheck {
	return reviewCheck{Rule: item.Rule, Object: item.Object, Check: item.Check}
}

func (s reviewStore) transfer(state reviewWorkState, next reviewWorkState) (reviewaudit.AuditRefreshResult, error) {
	var receipt reviewaudit.AuditRefreshResult
	if _, err := os.Stat(s.audit); os.IsNotExist(err) {
		return receipt, nil
	} else if err != nil {
		return receipt, err
	}
	cmd := exec.Command("taskctl", "review", "audit", s.id, "--refresh", "--json", "--base", next.Scope.BaseSHA,
		"--previous-head", state.Scope.HeadSHA, "--previous-base", state.Scope.BaseSHA)
	cmd.Dir, cmd.Stderr = s.tree, os.Stderr
	body, err := cmd.Output()
	if err != nil {
		return receipt, fmt.Errorf("перенос аудита задачи %s: %w", s.id, err)
	}
	if err := json.Unmarshal(body, &receipt); err != nil {
		return receipt, fmt.Errorf("квитанция переноса аудита: %w", err)
	}
	audit, err := os.ReadFile(s.audit)
	if err != nil {
		return receipt, err
	}
	if filepath.Clean(receipt.AuditPath) != s.audit || receipt.AuditSHA != fmt.Sprintf("%x", sha256.Sum256(audit)) ||
		receipt.HeadSHA != next.Scope.HeadSHA || receipt.BaseSHA != next.Scope.BaseSHA ||
		receipt.CodeHash != next.Scope.CodeHash || receipt.TaskHash != next.Scope.TaskHash ||
		!slices.Equal(receipt.Sources, next.Scope.Sources) {
		return receipt, fmt.Errorf("квитанция переноса не соответствует актуальному отчёту %s", s.audit)
	}
	if receipt.PreviousHeadSHA != state.Scope.HeadSHA || receipt.PreviousBaseSHA != state.Scope.BaseSHA ||
		receipt.PreviousCodeHash != state.Scope.CodeHash || receipt.PreviousTaskHash != state.Scope.TaskHash ||
		!slices.Equal(receipt.PreviousSources, state.Scope.Sources) {
		receipt.Retained = nil
		for i := range receipt.Open {
			receipt.Open[i].Reason = "квитанция не связывает отчёт с прежним снимком поручений"
		}
	}
	return receipt, nil
}

func (s reviewStore) refresh(owner, base string, plan *reviewWorkPlan) (string, error) {
	var message string
	err := s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if base == "" {
			base = state.BaseRef
		}
		scope, err := s.scope(base)
		if err != nil {
			return err
		}
		aliases, err := reviewaudit.ReviewRuleAliases(s.tree)
		if err != nil {
			return err
		}
		if state.Round != "" && reflect.DeepEqual(state.Scope, scope) &&
			(plan == nil || aliases.ValidateGoals(state.Round, state.Plan.delegationGoals()) == nil) {
			return fmt.Errorf("ревизия и входы прежние; используйте review-work resume")
		}
		next := reviewWorkState{
			Version: 1, Task: s.id, Scope: scope, BaseRef: base, Plan: state.Plan, Active: map[string]activeReview{},
			Accepted: map[string]acceptedCheck{}, Open: map[string]string{}, Conflicts: map[string][]acceptedCheck{},
			FollowUps: state.FollowUps,
		}
		if plan != nil {
			if err := plan.validate(); err != nil {
				return err
			}
			if plan.Owner != state.Plan.Owner || plan.Author != state.Plan.Author {
				return fmt.Errorf("при обновлении распределения владелец и автор сохраняются")
			}
			next.Plan = *plan
		}
		taskChanged := scope.TaskHash != state.Scope.TaskHash
		if taskChanged && plan == nil {
			return fmt.Errorf("постановка изменилась; для полного ревью укажите обновлённый --plan")
		}
		if err := aliases.ValidateGoals("plan", next.Plan.delegationGoals()); err != nil {
			return err
		}
		receipt, err := s.transfer(state, next)
		if err != nil {
			return err
		}
		if err := s.checkScope(next.Scope, next.BaseRef); err != nil {
			return err
		}
		s.applyReviewTransfer(state, &next, receipt, aliases)
		s.refreshFollowUps(&next, state)
		for _, goal := range next.Plan.Goals {
			if !next.done(goal) {
				next.invalidateDependants(goal.ID, "заново проверяется зависимость: "+goal.ID)
			}
		}
		if err := s.register(&next); err != nil {
			return err
		}
		message = fmt.Sprintf("Распределение %s обновлено. Перенесено %d, открыто %d.",
			s.id, len(next.Accepted), len(next.Open))
		return writeReviewJSON(s.statePath(), next)
	})
	return message, err
}

func (s reviewStore) refreshFollowUps(state *reviewWorkState, previous reviewWorkState) {
	for _, followUp := range state.FollowUps {
		planInputs, equivalent := followUpPlanInputs(previous.Plan, state.Plan, followUp.Goal)
		for i, item := range followUp.Items {
			if len(item.Resolution) == 0 {
				continue
			}
			followUp.Items[i].Resolution = nil
			inputs := append(slices.Clone(planInputs), item.Evidence...)
			if !equivalent || !reviewaudit.FollowUpInputsUnchanged(s.tree, s.audit, previous.Scope, state.Scope, inputs, item.Dependencies) {
				continue
			}
			var proof []reviewaudit.DelegationEvidence
			for _, e := range item.Resolution {
				next, err := reviewaudit.TransferAssignmentEvidence(s.tree, s.audit, previous.Scope, state.Scope, e)
				if err != nil {
					proof = nil
					break
				}
				proof = append(proof, next)
			}
			followUp.Items[i].Resolution = proof
			if reviewaudit.CheckFollowUpResolution(s.audit, followUp.DelegationFollowUp, i+1) != nil {
				followUp.Items[i].Resolution = nil
			}
		}
	}
}

func followUpPlanInputs(previous, current reviewWorkPlan, leadGoal string) ([]reviewaudit.DelegationEvidence, bool) {
	if !slices.Equal(previous.Facts, current.Facts) {
		return nil, false
	}
	refs := slices.Clone(previous.Facts)
	seen := make(map[string]bool)
	pending := []string{leadGoal}
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		old, ok := previous.goal(id)
		next, exists := current.goal(id)
		if !ok || !exists || !reflect.DeepEqual(old, next) {
			return nil, false
		}
		refs = append(refs, old.Contracts...)
		pending = append(pending, old.Depends...)
	}
	evidence := make([]reviewaudit.DelegationEvidence, 0, len(refs))
	for _, ref := range refs {
		evidence = append(evidence, reviewaudit.DelegationEvidence(ref))
	}
	return evidence, true
}

func (s reviewStore) applyReviewTransfer(old reviewWorkState, next *reviewWorkState, receipt reviewaudit.AuditRefreshResult, aliases reviewaudit.DelegationRuleAliases) {
	identity := func(check reviewCheck) string { return aliases.Normalize(check).Key() }
	retained := make(map[string]reviewaudit.AuditRefreshGoal, len(receipt.Retained))
	for _, item := range receipt.Retained {
		retained[identity(transferCheck(item))] = item
	}
	open := make(map[string]string, len(receipt.Open))
	for _, item := range receipt.Open {
		open[identity(transferCheck(item))] = item.Reason
	}
	oldKeys := make(map[string]string)
	for _, goal := range old.Plan.Goals {
		for _, check := range goal.Checks {
			key := identity(check)
			if _, duplicate := oldKeys[key]; duplicate {
				oldKeys[key] = ""
			} else {
				oldKeys[key] = check.Key()
			}
		}
	}
	for _, goal := range next.Plan.Goals {
		for _, check := range goal.Checks {
			key := check.Key()
			why := reviewTransferReason(old, *next, goal, check)
			if why == "" {
				item, ok := retained[identity(check)]
				from := check
				if item.PreviousObject != "" {
					from.Object = item.PreviousObject
				}
				oldKey := oldKeys[identity(from)]
				e, accepted := old.Accepted[oldKey]
				if ok && accepted && e.Outcome != "defect" && len(old.Conflicts[oldKey]) == 0 {
					proof := []assignmentInput{{
						Source: "audit", Version: next.Scope.HeadSHA,
						Observation: "Действительность доказательства сверена при переносе аудита. " + item.Reason,
					}}
					for _, prior := range e.Evidence {
						if prior.RuleLineHash == "" {
							continue
						}
						verified, err := reviewaudit.TransferAssignmentEvidence(s.tree, s.audit, old.Scope, next.Scope, reviewaudit.DelegationEvidence(prior))
						if err != nil {
							why = err.Error()
							break
						}
						proof = append(proof, assignmentInput(verified))
					}
					if why == "" {
						e.reviewCheck, e.Source, e.Evidence = check, receipt.AuditPath, proof
						next.Accepted[key] = e
						continue
					}
				}
				if why == "" {
					why = open[identity(check)]
				}
				if why == "" {
					why = "нет принятого доказательства с подтверждённым переносом"
				}
			}
			next.Open[key] = why
		}
	}
}

func reviewTransferReason(old, next reviewWorkState, goal reviewGoal, check reviewCheck) string {
	if old.Scope.TaskHash != next.Scope.TaskHash {
		return "постановка изменилась, выполняется полное ревью"
	}
	if !reflect.DeepEqual(old.Plan.Facts, next.Plan.Facts) {
		return "изменились общие входы из плана"
	}
	previous, ok := old.Plan.goal(goal.ID)
	if !ok {
		return "новая цель плана"
	}
	if previous.RequireClaims != goal.RequireClaims || previous.Question != goal.Question || !slices.Equal(previous.Depends, goal.Depends) ||
		!slices.Equal(previous.Read, goal.Read) || !slices.Equal(previous.Verification, goal.Verification) ||
		!reflect.DeepEqual(previous.Contracts, goal.Contracts) {
		return "изменились вопрос, проверка или границы и зависимости цели"
	}
	if len(old.Conflicts[check.Key()]) != 0 || old.Active[goal.ID].Job.Review.Recheck != "" {
		return "прежняя перепроверка или противоречие остались открытыми"
	}
	return ""
}

func validReviewWorkJSON(input string, dst any) error {
	if strings.TrimSpace(input) == "" {
		return fmt.Errorf("укажите --plan <файл JSON>")
	}
	return readReviewJSON(input, dst)
}
