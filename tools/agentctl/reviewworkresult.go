package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func (s reviewStore) finish(job reviewAssignment, reason string) error {
	return s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if _, ok := state.Active[job.Review.Goal]; !ok {
			return nil
		}
		a, err := state.active(job)
		if err != nil {
			return err
		}
		if !a.Started {
			return fmt.Errorf("поручение ещё не запущено")
		}
		if _, err := os.Stat(s.replyPath(job.Review.Attempt)); err == nil {
			a.Exited = reason
			state.Active[job.Review.Goal] = a
		} else if os.IsNotExist(err) {
			state.reopen(job, reason+": файл ответа не получен")
		} else {
			return err
		}
		return writeReviewJSON(s.statePath(), state)
	})
}

func (s *reviewWorkState) reopen(job reviewAssignment, reason string) {
	delete(s.Active, job.Review.Goal)
	for _, check := range job.Review.Checks {
		key := check.Key()
		if job.Review.Recheck != "" {
			delete(s.Accepted, key)
			s.invalidateDependants(job.Review.Goal, "открыта перепроверка зависимости: "+job.Review.Goal)
		}
		s.Open[key] = reason
	}
}

func (s reviewStore) cancel(job reviewAssignment, owner, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("укажите причину отмены --reason")
	}
	return s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if _, err := state.active(job); err != nil {
			return err
		}
		state.reopen(job, reason)
		return writeReviewJSON(s.statePath(), state)
	})
}

func (r *reviewReply) validate(s reviewStore, job reviewAssignment) error {
	if r.Attempt != job.Review.Attempt {
		return fmt.Errorf("ответ относится к другому поручению")
	}
	for _, g := range r.claimGroups() {
		if err := g.validate(job.Review.RequireClaims); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, result := range r.Results {
		if !slices.Contains(job.Review.Checks, result.reviewCheck) || seen[result.Key()] {
			return fmt.Errorf("подпроверка %v не входит в поручение или повторяется", result.reviewCheck)
		}
		seen[result.Key()] = true
		switch result.Outcome {
		case "pass", "defect", "not-applicable":
		default:
			return fmt.Errorf("неизвестный исход %q для %v", result.Outcome, result.reviewCheck)
		}
		if len(result.Evidence) == 0 {
			return fmt.Errorf("нет доказательства по подпроверке %v", result.reviewCheck)
		}
		for i, evidence := range result.Evidence {
			e, err := reviewaudit.CaptureAssignmentEvidence(s.tree, s.audit, job.Review.Scope, reviewaudit.DelegationEvidence(evidence))
			if err != nil {
				return fmt.Errorf("подпроверка %v: %w", result.reviewCheck, err)
			}
			result.Evidence[i] = assignmentInput(e)
		}
	}
	for _, f := range r.Findings {
		if strings.TrimSpace(f.Finding) == "" || len(f.Evidence) == 0 {
			return fmt.Errorf("для попутной находки нужны описание и доказательство")
		}
		for i, evidence := range f.Evidence {
			e, err := reviewaudit.CaptureAssignmentEvidence(s.tree, s.audit, job.Review.Scope, reviewaudit.DelegationEvidence(evidence))
			if err != nil {
				return fmt.Errorf("находка %q: %w", f.Finding, err)
			}
			f.Evidence[i] = assignmentInput(e)
		}
	}
	for _, dependency := range r.UnknownDependencies {
		if strings.TrimSpace(dependency) == "" {
			return fmt.Errorf("неизвестная зависимость требует описания")
		}
	}
	for _, gap := range r.Gaps {
		if strings.TrimSpace(gap) == "" {
			return fmt.Errorf("открытый вопрос требует описания")
		}
	}
	if len(r.Results) < len(job.Review.Checks) && strings.TrimSpace(r.Remaining) == "" && len(r.UnknownDependencies) == 0 {
		return fmt.Errorf("укажите остаток для незавершённых подпроверок")
	}
	return nil
}

func (s reviewStore) accept(job reviewAssignment, owner, reason string) (string, error) {
	var message string
	err := s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		a, err := state.active(job)
		if err != nil {
			return err
		}
		if !a.Started {
			return fmt.Errorf("поручение ещё не запущено")
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		if err := reviewaudit.CheckDelegationOpen(s.audit, s.id, state.Round); err != nil {
			return err
		}
		var r reviewReply
		path := s.replyPath(job.Review.Attempt)
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := decodeReviewJSON(bytes.NewReader(raw), path, &r); err != nil {
			return s.saveRejectedReply(&state, a, raw, err)
		}
		if err := r.validate(s, job); err != nil {
			return s.saveRejectedReply(&state, a, raw, err)
		}
		path = filepath.Join(s.dir, job.Review.Attempt+".collected.json")
		gaps := r.Gaps
		if len(r.Results) == len(job.Review.Checks) && strings.TrimSpace(r.Remaining) != "" {
			gaps = append(slices.Clone(gaps), r.Remaining)
		}
		premises := r.claimDependencies()
		followUp := len(premises) > 0 || len(r.Findings) > 0 || len(gaps) > 0 || len(r.UnknownDependencies) > 0
		if followUp {
			if state.FollowUps == nil {
				state.FollowUps = make(map[string]reviewFollowUp)
			}
			item := reviewFollowUp{
				DelegationFollowUp: reviewaudit.DelegationFollowUp{
					Attempt: job.Review.Attempt, Goal: job.Review.Goal, HeadSHA: job.Review.Scope.HeadSHA,
				},
				Assignment: s.jobPath(job.Review.Attempt), Reply: path,
			}
			for _, finding := range r.Findings {
				entry := reviewaudit.DelegationFollowUpItem{Kind: "finding", Text: finding.Finding}
				for _, e := range finding.Evidence {
					entry.Evidence = append(entry.Evidence, reviewaudit.DelegationEvidence(e))
				}
				item.Items = append(item.Items, entry)
			}
			for _, gap := range gaps {
				item.Items = append(item.Items, reviewaudit.DelegationFollowUpItem{Kind: "gap", Text: gap})
			}
			for _, dependency := range r.UnknownDependencies {
				item.Items = append(item.Items, reviewaudit.DelegationFollowUpItem{Kind: "dependency", Text: dependency})
			}
			item.Items = append(item.Items, premises...)
			state.FollowUps[job.Review.Attempt] = item
		}
		if len(r.UnknownDependencies) != 0 {
			if err := writeReviewJSON(path, r); err != nil {
				return err
			}
			why := unknownDependencyReason + strings.Join(r.UnknownDependencies, ", ") + collectedReplyMention + path
			state.reopen(job, why)
			goal, _ := state.Plan.goal(job.Review.Goal)
			for _, check := range goal.Checks {
				delete(state.Accepted, check.Key())
				state.Open[check.Key()] = why
			}
			state.invalidateDependants(goal.ID, why)
			message = why + "; цель открыта, частичный ответ сохранён: " + path
			return writeReviewJSON(s.statePath(), state)
		}
		results := make(map[string]acceptedCheck, len(r.Results))
		for _, result := range r.Results {
			results[result.Key()] = acceptedCheck{reviewFinding: result, Source: path, Worker: job.Assignment.Assignee}
		}
		accepted, conflicts := 0, 0
		for _, check := range job.Review.Checks {
			key := check.Key()
			e, ok := results[key]
			if !ok {
				delete(state.Accepted, key)
				state.Open[key] = r.Remaining
				continue
			}
			if prev, exists := state.Accepted[key]; exists {
				if prev.Outcome == e.Outcome && slices.Equal(prev.Evidence, e.Evidence) && reflect.DeepEqual(prev.Claims, e.Claims) {
					accepted++
					continue
				}
				state.Conflicts[key] = []acceptedCheck{prev, e}
				delete(state.Accepted, key)
				state.Open[key] = "выводы или доказательства независимых проверок расходятся"
				conflicts++
				continue
			}
			if len(state.Conflicts[key]) > 0 && strings.TrimSpace(reason) == "" {
				return fmt.Errorf("укажите через --reason, как разрешено противоречие по %v", check)
			}
			e.Resolution = reason
			state.Accepted[key] = e
			delete(state.Open, key)
			delete(state.Conflicts, key)
			accepted++
		}
		goal, _ := state.Plan.goal(job.Review.Goal)
		if !state.done(goal) {
			state.invalidateDependants(goal.ID, "открыта зависимость: "+goal.ID)
		}
		delete(state.Active, goal.ID)
		if err := writeReviewJSON(path, r); err != nil {
			return err
		}
		message = fmt.Sprintf("Цель %s: принято %d, осталось %d, новых противоречий %d. Ответ: %s",
			goal.ID, accepted, len(job.Review.Checks)-accepted, conflicts, path)
		if followUp {
			message += ". Находки и открытые вопросы ведущего перечислены в review-work resume"
		}
		return writeReviewJSON(s.statePath(), state)
	})
	return message, err
}

func (s reviewStore) saveRejectedReply(state *reviewWorkState, active activeReview, raw []byte, replyErr error) error {
	name := fmt.Sprintf("%s.rejected-%x.json", active.Job.Review.Attempt, sha256.Sum256(raw))
	path := filepath.Join(s.dir, name)
	if err := writeReviewFile(path, func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	}); err != nil {
		return errors.Join(replyErr, fmt.Errorf("сохранить отклонённый ответ: %w", err))
	}
	active.RejectedReply, active.ReplyError = path, replyErr.Error()
	state.Active[active.Job.Review.Goal] = active
	return errors.Join(replyErr, writeReviewJSON(s.statePath(), state))
}

func (s reviewStore) resolve(job reviewAssignment, owner string, number int, sources []string, reason string) error {
	if number < 1 || len(sources) == 0 || strings.TrimSpace(reason) == "" {
		return fmt.Errorf("укажите номер пункта (--item), проверенный источник (--source) и вывод (--reason)")
	}
	return s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		if err := reviewaudit.CheckDelegationOpen(s.audit, s.id, state.Round); err != nil {
			return err
		}
		followUp := state.FollowUps[job.Review.Attempt]
		if number > len(followUp.Items) ||
			(len(followUp.Items[number-1].Resolution) > 0 && reviewaudit.CheckFollowUpResolution(s.audit, followUp.DelegationFollowUp, number) == nil) {
			return fmt.Errorf("у поручения %s нет открытого пункта %d", job.Review.Attempt, number)
		}
		var proof []reviewaudit.DelegationEvidence
		for _, source := range sources {
			e := reviewaudit.DelegationEvidence{Source: source, Version: reviewaudit.AssignmentEvidenceVersion(state.Scope, source), Observation: reason}
			verified, err := reviewaudit.CaptureAssignmentEvidence(s.tree, s.audit, state.Scope, e)
			if err != nil {
				return fmt.Errorf("решение по пункту %d: %w", number, err)
			}
			proof = append(proof, verified)
		}
		if err := reviewaudit.RecordFollowUpResolution(s.audit, &followUp.DelegationFollowUp, number, proof); err != nil {
			return err
		}
		state.FollowUps[job.Review.Attempt] = followUp
		return writeReviewJSON(s.statePath(), state)
	})
}

type reviewProgress struct {
	Scope     reviewaudit.DelegationScope     `json:"scope"`
	Owner     string                          `json:"owner"`
	Audit     string                          `json:"audit"`
	Lead      reviewaudit.DelegationRemainder `json:"lead"`
	Goals     []reviewGoalProgress            `json:"goals"`
	FollowUps []reviewFollowUp                `json:"follow_ups,omitempty"`
}

type reviewGoalProgress struct {
	ID            string                `json:"id"`
	Question      string                `json:"question"`
	Dependencies  []string              `json:"dependencies,omitempty"`
	Contracts     []assignmentInput     `json:"contracts,omitempty"`
	Open          []reviewCheckProgress `json:"open"`
	Accepted      []acceptedCheck       `json:"accepted"`
	Assignment    string                `json:"assignment,omitempty"`
	Event         string                `json:"event,omitempty"`
	Reply         string                `json:"reply,omitempty"`
	RejectedReply string                `json:"rejected_reply,omitempty"`
	ReplyError    string                `json:"reply_error,omitempty"`
}

type reviewCheckProgress struct {
	reviewCheck
	Reason   string          `json:"reason"`
	Conflict []acceptedCheck `json:"conflict,omitempty"`
}

func (s reviewStore) resume(owner string) (reviewProgress, error) {
	var out reviewProgress
	err := s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		out.Scope, out.Owner, out.Audit = state.Scope, state.Plan.Owner, s.audit
		for _, attempt := range slices.Sorted(maps.Keys(state.FollowUps)) {
			out.FollowUps = append(out.FollowUps, state.FollowUps[attempt])
		}
		var assigned []reviewCheck
		for _, goal := range state.Plan.Goals {
			assigned = append(assigned, goal.Checks...)
			current := reviewGoalProgress{ID: goal.ID, Question: goal.Question, Dependencies: goal.Depends, Contracts: goal.Contracts}
			if a, ok := state.Active[goal.ID]; ok {
				current.Assignment = s.jobPath(a.Job.Review.Attempt)
				current.Event = a.Exited
				current.Reply = s.replyPath(a.Job.Review.Attempt)
				current.RejectedReply, current.ReplyError = a.RejectedReply, a.ReplyError
			}
			for _, c := range goal.Checks {
				if e, ok := state.Accepted[c.Key()]; ok {
					current.Accepted = append(current.Accepted, e)
					continue
				}
				reason := state.Open[c.Key()]
				if reason == "" {
					reason = "свидетельство ещё не принято"
				}
				current.Open = append(current.Open, reviewCheckProgress{c, reason, state.Conflicts[c.Key()]})
			}
			out.Goals = append(out.Goals, current)
		}
		out.Lead, err = reviewaudit.UnassignedAuditChecks(s.audit, assigned)
		return err
	})
	return out, err
}

func (s reviewStore) seal(owner string) error {
	return s.locked(func() error {
		state, err := s.load()
		if err != nil {
			return err
		}
		if err := state.requireOwner(owner); err != nil {
			return err
		}
		if err := s.checkScope(state.Scope, state.BaseRef); err != nil {
			return err
		}
		if err := reviewaudit.CheckDelegatedReview(s.tree, s.id, state.Scope); err != nil {
			return err
		}
		var results []reviewaudit.DelegationResult
		for _, goal := range state.Plan.Goals {
			for _, check := range goal.Checks {
				e := state.Accepted[check.Key()]
				result := reviewaudit.DelegationResult{DelegationCheck: check, Outcome: e.Outcome, Resolution: e.Resolution}
				for _, evidence := range e.Evidence {
					result.Evidence = append(result.Evidence, reviewaudit.DelegationEvidence(evidence))
				}
				results = append(results, result)
			}
		}
		var followUps []reviewaudit.DelegationFollowUp
		for _, attempt := range slices.Sorted(maps.Keys(state.FollowUps)) {
			followUps = append(followUps, state.FollowUps[attempt].DelegationFollowUp)
		}
		return reviewaudit.SealDelegation(s.tree, s.audit, s.id, state.Scope, state.Round, results, followUps...)
	})
}
