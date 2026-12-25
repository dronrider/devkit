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

func transferCheck(item reviewaudit.IncrementalGoal) reviewCheck {
	return reviewCheck{Rule: item.Rule, Object: item.Object, Check: item.Check}
}

func (s reviewStore) transfer(state reviewWorkState, next reviewWorkState) (reviewaudit.IncrementalResult, error) {
	var receipt reviewaudit.IncrementalResult
	if _, err := os.Stat(s.audit); os.IsNotExist(err) {
		return receipt, nil
	} else if err != nil {
		return receipt, err
	}
	cmd := exec.Command("taskctl", "review", "audit", s.id, "--refresh", "--incremental", "--json", "--base", next.Scope.BaseSHA)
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
		receipt.CodeHash != next.Scope.CodeHash || receipt.TaskHash != next.Scope.TaskHash {
		return receipt, fmt.Errorf("квитанция переноса не соответствует актуальному отчёту %s", s.audit)
	}
	if receipt.PreviousHeadSHA != state.Scope.HeadSHA || receipt.PreviousBaseSHA != state.Scope.BaseSHA {
		receipt.Retained = nil
		for i := range receipt.Open {
			receipt.Open[i].Reason = "отчёт предшествующей ревизии отсутствует в цепочке поручений"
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
		if state.Round != "" && reflect.DeepEqual(state.Scope, scope) {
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
		receipt, err := s.transfer(state, next)
		if err != nil {
			return err
		}
		if err := s.checkScope(next.Scope, next.BaseRef); err != nil {
			return err
		}
		applyReviewTransfer(state, &next, receipt)
		s.refreshFollowUps(&next, state.Scope)
		if err := s.register(&next); err != nil {
			return err
		}
		message = fmt.Sprintf("Распределение %s обновлено. Перенесено %d, открыто %d.",
			s.id, len(next.Accepted), len(next.Open))
		return writeReviewJSON(s.statePath(), next)
	})
	return message, err
}

func (s reviewStore) refreshFollowUps(state *reviewWorkState, previous reviewaudit.DelegationScope) {
	for _, followUp := range state.FollowUps {
		for i, item := range followUp.Items {
			var proof []reviewaudit.DelegationEvidence
			for _, e := range item.Resolution {
				next, err := reviewaudit.TransferAssignmentEvidence(s.tree, s.audit, previous, state.Scope, e)
				if err != nil || previous.TaskHash != state.Scope.TaskHash {
					proof = nil
					break
				}
				proof = append(proof, next)
			}
			followUp.Items[i].Resolution = proof
		}
	}
}

func applyReviewTransfer(old reviewWorkState, next *reviewWorkState, receipt reviewaudit.IncrementalResult) {
	retained := make(map[string]reviewaudit.IncrementalGoal, len(receipt.Retained))
	for _, item := range receipt.Retained {
		retained[transferCheck(item).Key()] = item
	}
	open := make(map[string]string, len(receipt.Open))
	for _, item := range receipt.Open {
		open[transferCheck(item).Key()] = item.Reason
	}
	for _, goal := range next.Plan.Goals {
		for _, check := range goal.Checks {
			key := check.Key()
			why := reviewTransferReason(old, *next, goal, check)
			if why == "" {
				item, ok := retained[key]
				from := check
				if item.PreviousObject != "" {
					from.Object = item.PreviousObject
				}
				e, accepted := old.Accepted[from.Key()]
				if ok && accepted && e.Outcome != "defect" {
					e.reviewCheck = check
					e.Source = receipt.AuditPath
					e.Evidence = []assignmentInput{{
						Source: "audit", Version: next.Scope.HeadSHA,
						Observation: "Действительность доказательства сверена при переносе аудита. " + item.Reason,
					}}
					next.Accepted[key] = e
					continue
				}
				why = open[key]
				if why == "" {
					why = "нет принятого доказательства с подтверждённым переносом"
				}
			}
			next.Open[key] = why
		}
	}
	for _, goal := range next.Plan.Goals {
		if !next.done(goal) {
			next.invalidateDependants(goal.ID, "заново проверяется зависимость: "+goal.ID)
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
	if previous.Question != goal.Question || !slices.Equal(previous.Depends, goal.Depends) ||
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
