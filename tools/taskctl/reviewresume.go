package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/reviewaudit"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskhead"
	"github.com/dronrider/devkit/internal/taskstate"
	"github.com/dronrider/devkit/internal/trace"
)

type reviewResume struct {
	Order               string                        `json:"order,omitempty"`
	Stop                bool                          `json:"stop,omitempty"`
	Wait                bool                          `json:"wait,omitempty"`
	ObservationNeeds    []reviewaudit.ObservationNeed `json:"observation_needs,omitempty"`
	ObservationFailures []reviewaudit.ObservationNeed `json:"observation_failures,omitempty"`
	failureStatus       *taskstate.AuditWait
}

func cmdReviewResume(root, start, id string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return reviewResumeForOwner(root, start, id, home, os.Getppid())
}

func reviewResumeForOwner(root, start, id, home string, owner int) (string, error) {
	main := stage.MainRoot(root)
	if owner <= 0 || taskhead.Owner(taskhead.LockPath(home, id)) != owner || !taskhead.Alive(owner) {
		return "", fmt.Errorf("продолжение ревью требует замка оболочки задачи")
	}
	state, err := taskstate.Acquire(home, main, id)
	if err != nil {
		return "", err
	}
	defer state.Close()
	encode := func(result reviewResume) (string, error) {
		out, err := json.Marshal(result)
		return string(out), err
	}
	if state.State.Stopped {
		return encode(reviewResume{Wait: true, Order: "задача остановлена пользователем"})
	}
	if err := guardHandoff(main, id); err != nil {
		return encode(reviewResume{Wait: true, Order: err.Error()})
	}
	rec, err := stage.Load(stage.Path(home, main, id))
	if err != nil {
		return "", err
	}
	if len(rec.Stages) == 0 {
		if saved := readProgressRecord(main, id); saved != nil {
			rec = *saved
		}
	}
	last, open := rec.Live()
	if !open {
		last, _ = rec.LastEndedWork()
	}
	registered := last.Kind == stage.Review || last.Kind == stage.Rework && rec.Round(stage.Review) > 0
	if !registered && (last.Kind != stage.Dev || open) {
		return encode(reviewResume{})
	}
	tree, err := reviewTaskTree(main, root, id)
	if err != nil {
		return "", err
	}
	if err := guardReviewQuestion(id, main, tree); err != nil {
		return encode(reviewResume{Wait: true, Order: err.Error()})
	}
	if open {
		return encode(reviewResume{Wait: true, Order: "этап работы ещё открыт"})
	}
	if h := state.State.Handoff; h != nil && h.Returned == nil && taskhead.Alive(h.WorkerPID) {
		return encode(reviewResume{Wait: true, Order: "исполнитель этапа ещё работает"})
	}
	var attempts taskstate.ReviewRecovery
	if state.State.Review != nil {
		attempts = *state.State.Review
	}
	code := tree
	if tree == root {
		code = reviewCodeDir(tree, start)
	}
	levelSHA := ""
	if !registered {
		levelSHA, err = reviewLevelHead(tree, id)
		if err != nil || levelSHA == "" {
			return "{}", err
		}
	}
	result, err := resumeAudit(tree, code, id, levelSHA, &attempts)
	if err != nil {
		return "", err
	}
	if saved, current := state.State.ObservationFailures, result.failureStatus; saved != nil && current != nil &&
		saved.Tree == current.Tree && saved.Head == current.Head {
		saved.Report, saved.Status = current.Report, current.Status
	}
	state.State.Review = nil
	if attempts.Attempts > 0 || attempts.Observations != nil {
		state.State.Review = &attempts
	}
	if err := state.Save(); err != nil {
		return "", err
	}
	return encode(result)
}

func guardReviewQuestion(id string, roots ...string) error {
	for _, root := range roots {
		_, err := os.Stat(chat.AskPath(root, chat.TaskName(id)))
		if err == nil {
			return fmt.Errorf("вопрос человеку ждёт ответа")
		}
		if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func reviewTaskTree(main, root, id string) (string, error) {
	if branchOfTask(headBranch(root), id) {
		return root, nil
	}
	branch, _ := trace.UnmergedTaskBranch(main, id)
	if branch != "" {
		if tree := branchWorktree(main, branch); tree != "" {
			return tree, nil
		}
		return "", fmt.Errorf("дерево ветки %s для продолжения ревью не найдено", branch)
	}
	return root, nil
}

func reviewLevelHead(tree, id string) (string, error) {
	card, err := loadReview(taskFileAbs(tree, id))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || card.levelIdx < 0 {
		return "", err
	}
	match := reviewLevelLineRe.FindStringSubmatch(strings.TrimSpace(card.lines[card.levelIdx]))
	if match == nil || match[1] == "0" {
		return "", nil
	}
	return match[2], nil
}

func resumeAudit(tree, code, id, levelSHA string, attempts *taskstate.ReviewRecovery) (reviewResume, error) {
	findings, err := trace.OpenReviewNotes(tree, id)
	if err != nil {
		return reviewResume{}, err
	}
	path, err := reviewAuditPath(tree, id)
	if err != nil {
		return reviewResume{}, err
	}
	audit, auditErr := reviewaudit.ResumeCheck(code, path, id, levelSHA)
	attempts.AuditWait = nil
	if levelSHA != "" && audit.Scope == "" {
		return reviewResume{}, nil
	}
	if auditErr == nil && len(findings) == 0 {
		*attempts = taskstate.ReviewRecovery{}
		return reviewResume{}, nil
	}

	var requests []reviewaudit.ObservationNeed
	if tree == code {
		previous := attempts.Observations
		requests = reserveReviewObservations(audit.ObservationScope, audit.Observations, attempts)
		if (previous == nil || previous.Scope == audit.ObservationScope) && len(audit.ObservationFailures) != 0 {
			attempted := make(map[reviewaudit.RuntimeTarget]bool, len(audit.ObservationFailures))
			for _, failure := range audit.ObservationFailures {
				for _, target := range failure.Targets {
					attempted[target] = true
				}
			}
			for i := range requests {
				requests[i].Targets = slices.DeleteFunc(requests[i].Targets, func(target reviewaudit.RuntimeTarget) bool {
					return attempted[target]
				})
			}
			requests = slices.DeleteFunc(requests, func(need reviewaudit.ObservationNeed) bool { return len(need.Targets) == 0 })
		}
	}
	result := reviewResume{ObservationNeeds: audit.Observations, ObservationFailures: audit.ObservationFailures}
	if p := audit.WaitProgress; p != nil && len(p.ObservationFailures) != 0 {
		result.failureStatus = &taskstate.AuditWait{
			Tree: tree, Head: p.HeadSHA, Report: audit.WaitReport, Status: reviewaudit.ObservationFailureStatus(*p),
		}
	}
	var order strings.Builder
	fmt.Fprintf(&order, "Продолжение ревью %s в дереве %s.", id, tree)
	if audit.OnlyObserver && tree == code && len(findings) == 0 {
		if len(requests) != 0 {
			writeObservationOrder(&order, id, requests)
		} else {
			fmt.Fprint(&order, " Аудит ждёт независимого наблюдения.")
			if len(audit.ObservationFailures) != 0 {
				writeObservationNeeds(&order, audit.ObservationFailures)
			} else {
				fmt.Fprintf(&order, " После восстановления службы запусти agentctl attest %s --required.", id)
				writeObservationNeeds(&order, audit.Observations)
			}
			result.Wait = true
			attempts.AuditWait = observationWait(tree, id, audit)
		}
		result.Order = order.String()
		return result, nil
	}

	scope, progress := audit.Scope, audit.Progress
	newScope := scope != "" && scope != attempts.Scope
	if attempts.Attempts == 0 || (scope != "" && !newScope && progress > attempts.Best) || len(findings) < attempts.OpenFindings {
		attempts.Stalled = 0
	} else if !newScope {
		attempts.Stalled = min(attempts.Stalled+1, 3)
	}
	if newScope {
		attempts.Scope, attempts.Best = scope, progress
	} else if scope != "" {
		attempts.Best = max(attempts.Best, progress)
	}
	stop := attempts.Stalled >= 3 || attempts.Attempts >= 12
	if !stop {
		attempts.Attempts++
	}
	attempts.OpenFindings = len(findings)
	switch {
	case stop:
		fmt.Fprintf(&order, " Бюджет продолжения аудита исчерпан (попыток %d, без продвижения %d).", attempts.Attempts, attempts.Stalled)
	case attempts.Stalled > 0:
		fmt.Fprint(&order, " Аудит не продвинулся. Передай восстановление другому ревьюверу с этой диагностикой.")
	case scope != "" && len(findings) > 0:
		fmt.Fprint(&order, " Сначала передай автору подтверждённые дефекты в текущем коде. После исправления ревьювер сверяет замечания с кодом и продолжает аудит.")
	default:
		fmt.Fprint(&order, " Передай продолжение ревьюверу.")
	}
	if len(findings) > 0 {
		fmt.Fprintf(&order, "\nОткрытые замечания:\n%s\nСверь каждое замечание с текущим кодом. Автору передавай только дефекты, которые ещё воспроизводятся; исход подтверждай через review resolve.", strings.Join(findings, "\n"))
	}
	if auditErr != nil {
		fmt.Fprintf(&order, "\nДиагностика audit-check:\n%s\nСохрани актуальные доказательства. Если снимок устарел, обнови его через review audit --refresh и перенеси доказательства после сверки с новым кодом. Перед clean выполни полный audit-check.", auditErr)
	}
	for _, failure := range audit.ObservationFailures {
		for _, target := range failure.Targets {
			fmt.Fprintf(&order, "\n%s / %s / %s: %s", failure.Rule, target.Object, target.Check, failure.Message)
		}
	}
	if len(requests) != 0 {
		writeObservationOrder(&order, id, requests)
		stop = false
	}
	result.Order, result.Stop = order.String(), stop
	return result, nil
}

func observationWait(tree, id string, audit reviewaudit.ResumeAuditState) *taskstate.AuditWait {
	p := audit.WaitProgress
	if p == nil || len(p.ObservationNeeds) == 0 || audit.WaitReport == "" {
		return nil
	}
	need := p.ObservationNeeds[0]
	target := need.Targets[0]
	return &taskstate.AuditWait{
		Tree: tree, Head: p.HeadSHA, Report: audit.WaitReport,
		Status: taskstate.AuditWaitStatus{
			Rule:   strings.TrimPrefix(need.Rule, "common-style:"),
			Object: target.Object, Check: target.Check, Reason: need.Message,
			Next:   fmt.Sprintf("После восстановления наблюдателя выполните agentctl attest %s --required.", id),
			Closed: p.Closed, TargetsTotal: p.TargetsTotal, AnalyzerLimitedChecks: p.AnalyzerLimitedChecks,
		},
	}
}

func reserveReviewObservations(scope string, needs []reviewaudit.ObservationNeed, attempts *taskstate.ReviewRecovery) []reviewaudit.ObservationNeed {
	if scope == "" {
		return nil
	}
	if len(needs) == 0 {
		attempts.Observations = nil
		return nil
	}
	recovery := attempts.Observations
	if recovery == nil || recovery.Scope != scope || recovery.Causes == nil {
		recovery = &taskstate.ReviewObservationRecovery{Scope: scope, Causes: make(map[string][]taskstate.ReviewObservationTarget)}
		attempts.Observations = recovery
	}
	var requests []reviewaudit.ObservationNeed
	for _, need := range needs {
		key := need.Rule + "/" + need.Code
		request := need
		request.Targets = nil
		for _, target := range need.Targets {
			ref := taskstate.ReviewObservationTarget{Object: target.Object, Check: target.Check, Location: target.Location}
			if !slices.Contains(recovery.Causes[key], ref) {
				recovery.Causes[key] = append(recovery.Causes[key], ref)
				request.Targets = append(request.Targets, target)
			}
		}
		if len(request.Targets) != 0 {
			requests = append(requests, request)
		}
	}
	return requests
}

func writeObservationOrder(order *strings.Builder, id string, requests []reviewaudit.ObservationNeed) {
	order.WriteString("\nЗапусти штатного независимого наблюдателя в дереве аудита. Передай результат через его подписанный пакет.\n")
	fmt.Fprintf(order, "agentctl attest %s --required", id)
	var objects []string
	for _, request := range requests {
		for _, target := range request.Targets {
			if !slices.Contains(objects, target.Object) {
				objects = append(objects, target.Object)
				fmt.Fprintf(order, " --object '%s'", strings.ReplaceAll(target.Object, "'", "'\"'\"'"))
			}
		}
	}
	writeObservationNeeds(order, requests)
}

func writeObservationNeeds(order *strings.Builder, needs []reviewaudit.ObservationNeed) {
	for _, need := range needs {
		fmt.Fprintf(order, "\n%s / %s: %s %s", need.Rule, need.Code, need.Message, need.Next)
		for _, target := range need.Targets {
			fmt.Fprintf(order, "\n  %s / %s (%s)", target.Object, target.Check, target.Location)
		}
	}
}
