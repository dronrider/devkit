package reviewaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/taskhead"
)

type IncrementalGoal struct {
	Rule           string `json:"rule"`
	Object         string `json:"object,omitempty"`
	Check          string `json:"check,omitempty"`
	PreviousObject string `json:"previous_object,omitempty"`
	Reason         string `json:"reason"`
}

type IncrementalResult struct {
	AuditPath       string            `json:"audit_path"`
	PreviousPath    string            `json:"previous_path"`
	HeadSHA         string            `json:"head_sha"`
	BaseSHA         string            `json:"base_sha"`
	PreviousHeadSHA string            `json:"previous_head_sha"`
	PreviousBaseSHA string            `json:"previous_base_sha"`
	CodeHash        string            `json:"code_hash"`
	TaskHash        string            `json:"task_hash"`
	AuditSHA        string            `json:"audit_sha"`
	Retained        []IncrementalGoal `json:"retained"`
	Open            []IncrementalGoal `json:"open"`
}

func RefreshIncrementally(root, path, id, base, request string) (IncrementalResult, error) {
	var result IncrementalResult
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return result, err
	}
	root = strings.TrimSpace(top)
	lock, err := lockAuditDirectory(path)
	if err != nil {
		return result, err
	}
	defer lock.Close()

	previous, err := os.ReadFile(path)
	if err != nil {
		return result, fmt.Errorf("прочитать прежний аудит: %w", err)
	}
	old, err := decodeReport(bytes.NewReader(previous))
	if err != nil {
		return result, err
	}
	if old.Version != 1 || old.ID != id {
		return result, fmt.Errorf("версия или ID прежнего аудита не совпадают")
	}
	if base == "" {
		base = old.BaseSHA
	}
	if request == "" {
		request = old.RequestPath
	}
	fresh, err := snapshot(root, path, id, base, "", request)
	if err != nil {
		return result, err
	}
	if err := validateReviewedWorktree(root, path, fresh.HeadSHA); err != nil {
		return result, err
	}
	result = IncrementalResult{
		AuditPath: path, HeadSHA: fresh.HeadSHA, BaseSHA: fresh.BaseSHA,
		PreviousHeadSHA: old.HeadSHA, PreviousBaseSHA: old.BaseSHA,
		CodeHash: fresh.CodeHash, TaskHash: fresh.TaskHash,
		Retained: []IncrementalGoal{}, Open: []IncrementalGoal{},
	}
	updated := fresh
	resetConclusions(&updated)
	updated.Delegation = pendingDelegation(old)
	if err := verifyIncrementalHead(root, path, fresh); err != nil {
		return result, err
	}
	retainAudit(root, path, old, fresh, &updated, &result)
	data, err := json.MarshalIndent(updated, "", "  ")
	if err != nil {
		return result, err
	}
	data = append(data, '\n')
	if err := checkIncrementalInputs(root, path, previous, fresh); err != nil {
		return result, err
	}
	if err := checkRecordedDependencies(root, path, updated, fresh); err != nil {
		return result, err
	}
	result.PreviousPath, err = archiveAudit(path, previous)
	if err != nil {
		return result, err
	}
	if err := replaceAuditFile(path, data, 0600); err != nil {
		return result, err
	}
	result.AuditSHA = digest(string(data))
	return result, nil
}

func checkIncrementalInputs(root, path string, previous []byte, fresh Report) error {
	if err := validateReviewedWorktree(root, path, fresh.HeadSHA); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	codeHash, err := codeSnapshot(root, path, "")
	if err != nil {
		return err
	}
	currentTask := Report{}
	if err := currentTask.loadTask(path, fresh.RequestPath); err != nil {
		return err
	}
	sources, _, err := inventory(root, "")
	if err != nil {
		return err
	}
	if !bytes.Equal(previous, current) || codeHash != fresh.CodeHash || currentTask.TaskHash != fresh.TaskHash || !slices.Equal(sources, fresh.Sources) {
		return fmt.Errorf("аудит, постановка или правила изменились во время переноса; повторите команду")
	}
	return nil
}

func verifyIncrementalHead(root, path string, fresh Report) error {
	tree, cleanup, err := auditCheckout(root, fresh.HeadSHA)
	if err != nil {
		return err
	}
	defer cleanup()
	codeHash, err := codeSnapshot(tree, auditPathAtCheckout(root, tree, path), "")
	if err != nil {
		return err
	}
	if codeHash != fresh.CodeHash {
		return fmt.Errorf("код в рабочем дереве отличается от HEAD; сначала закоммитьте проверяемую правку")
	}
	return nil
}

func retainAudit(root, path string, old, fresh Report, updated *Report, result *IncrementalResult) {
	if old.TaskHash != fresh.TaskHash || old.RequestPath != fresh.RequestPath {
		listOpenAudit(old, *updated, result, "изменилась постановка; требуется полное ревью")
		return
	}
	if !slices.Equal(old.Sources, fresh.Sources) {
		listOpenAudit(old, *updated, result, "изменились источники правил; требуется полное ревью")
		return
	}
	delta, err := compareReviewTrees(root, path, old, fresh)
	if err != nil {
		listOpenAudit(old, *updated, result, "не удалось сверить прежние деревья: "+err.Error())
		return
	}
	oldTree, cleanup, err := auditCheckout(root, old.HeadSHA)
	if err != nil {
		listOpenAudit(old, *updated, result, "прежняя ревизия недоступна: "+err.Error())
		return
	}
	defer cleanup()
	oldPath := auditPathAtCheckout(root, oldTree, path)
	oldSnapshot, err := historicalSnapshot(root, oldTree, oldPath, old, fresh.taskText)
	if err != nil {
		listOpenAudit(old, *updated, result, "прежний снимок не подтверждён: "+err.Error())
		return
	}
	if _, invalid := validateInventory(old, oldSnapshot, old.ID); invalid != nil {
		listOpenAudit(old, *updated, result, "прежний снимок не подтверждён: "+invalid.Error())
		return
	}

	sameScope := old.CodeHash == fresh.CodeHash && len(delta.head)+len(delta.base) == 0
	if sameScope && old.Architecture.Result == "checked" && checkArchitecture(old.Architecture) == nil {
		updated.Architecture = old.Architecture
		result.Retained = append(result.Retained, IncrementalGoal{Rule: "architecture", Reason: "деревья кода и базы совпадают"})
	} else {
		result.Open = append(result.Open, IncrementalGoal{Rule: "architecture", Reason: "нужна актуальная архитектурная оценка"})
	}
	previousRules := indexAuditRules(old.Rules)
	oldChecks := auditEvidenceChecks(oldTree, oldPath, path, old, oldSnapshot)
	for i := range updated.Rules {
		rule := &updated.Rules[i]
		prior := previousRules[rule.ID]
		if prior == nil {
			continue
		}
		if sameScope {
			rule.Objects, rule.Files = prior.Objects, prior.Files
		} else if rule.ID == namingRule {
			preserveManualNameGoals(prior, rule, delta)
			delta.addLocalGoals(rule, result)
		}
		retainRuleEntries(prior, rule, oldChecks[rule.ID], delta, sameScope, old.HeadSHA == fresh.HeadSHA, result)
	}

	for {
		freshChecks := auditEvidenceChecks(root, path, path, *updated, fresh)
		before := len(result.Retained)
		for i := range updated.Rules {
			rule := &updated.Rules[i]
			pruneRejectedEntries(rule, freshChecks[rule.ID], result)
		}
		if before == len(result.Retained) {
			break
		}
	}
	for i := range updated.Rules {
		rule := &updated.Rules[i]
		prior := previousRules[rule.ID]
		// Only an unchanged scope can preserve the conclusion that there are no additional targets.
		if sameScope && prior != nil && len(prior.Evidence) == len(rule.Evidence) &&
			checkRuleVerdict(*prior) == nil && validateTargetCoverage(*prior, rule.Targets) == nil &&
			validateFileReviews(*prior, fresh.Rules[i].Files) == nil {
			rule.Applicability, rule.Result, rule.Reason = prior.Applicability, prior.Result, prior.Reason
			result.Retained = append(result.Retained, IncrementalGoal{Rule: rule.ID, Reason: "деревья кода и базы совпадают"})
		} else {
			result.Open = append(result.Open, IncrementalGoal{Rule: rule.ID, Reason: "нужно сверить полноту объектов и вывод по правилу"})
		}
		listOpenChecks(*rule, result)
	}
}

func historicalSnapshot(root, tree, path string, old Report, taskText string) (Report, error) {
	home, _ := os.UserHomeDir()
	standards := taskhead.Devkit(root, home)
	if standards == "" {
		return Report{}, fmt.Errorf("не найден чекаут правил devkit")
	}
	out := Report{Version: 1, ID: old.ID, BaseSHA: old.BaseSHA, HeadSHA: old.HeadSHA, TaskHash: old.TaskHash, taskText: taskText}
	var err error
	out.Sources, out.Rules, err = inventory(tree, standards)
	if err != nil {
		return Report{}, err
	}
	out.CodeHash, err = codeSnapshot(tree, path, "")
	if err != nil {
		return Report{}, err
	}
	if out.CodeHash != old.CodeHash {
		return Report{}, fmt.Errorf("код прежнего аудита не совпадает с его HEAD")
	}
	ancestor, err := git(tree, "merge-base", out.BaseSHA, out.HeadSHA)
	if err != nil || ancestor != out.BaseSHA {
		return Report{}, fmt.Errorf("прежняя база не подтверждена как предок HEAD")
	}
	return out, collectTargets(tree, path, old.BaseSHA, "", out.Rules)
}

func indexAuditRules(rules []Rule) map[string]*Rule {
	out := make(map[string]*Rule, len(rules))
	for i := range rules {
		out[rules[i].ID] = &rules[i]
	}
	return out
}

type incrementalIssues struct {
	general error
	objects map[evidenceKey]error
}

func (issues incrementalIssues) entry(entry Evidence) error {
	return errors.Join(issues.general, issues.objects[evidenceKey{entry.Object, entry.Check}], issues.objects[evidenceKey{object: entry.Object}])
}

func auditEvidenceChecks(root, sourcePath, auditPath string, report, snapshot Report) map[string]incrementalIssues {
	result := make(map[string]incrementalIssues)
	rules := indexAuditRules(report.Rules)
	for _, rule := range report.Rules {
		if len(rule.Evidence) == 0 {
			continue
		}
		single := report
		single.Rules = []Rule{rule}
		issues := incrementalIssues{objects: make(map[evidenceKey]error)}
		remember := func(err error) {
			var issue *objectIssue
			if errors.As(err, &issue) {
				if issue.rule == rule.ID && !issue.missing {
					issues.objects[issue.key] = errors.Join(issues.objects[issue.key], err)
				}
			} else {
				issues.general = errors.Join(issues.general, err)
			}
		}
		withFailure := single
		if failure := rules[failureRule]; rule.ID == flowRule && failure != nil {
			withFailure.Rules = append(withFailure.Rules, *failure)
		}
		eachAuditIssue(errors.Join(
			checkNames(root, sourcePath, "", single),
			checkQueryEvidence(root, sourcePath, "", auditPath, single),
			checkComments(root, sourcePath, "", single),
			checkMissingFiles(root, single, snapshot),
			checkReviewFacts(root, sourcePath, "", auditPath, withFailure, snapshot.taskText),
		), remember)
		checks := objectChecks(rule.ID)
		if len(checks) == 0 && tracksObjects(rule.ID) {
			checks = []string{""}
		}
		if len(checks) != 0 {
			for _, err := range checkObjects(rule, checks) {
				var issue *objectIssue
				if errors.As(err, &issue) {
					remember(err)
				}
			}
		}
		result[rule.ID] = issues
	}
	return result
}

func retainRuleEntries(prior, rule *Rule, issues incrementalIssues, delta *reviewTreeDelta, sameScope, sameHead bool, result *IncrementalResult) {
	checks := objectChecks(prior.ID)
	count := make(map[evidenceKey]int)
	for _, ev := range prior.Evidence {
		count[evidenceKey{ev.Object, ev.Check}]++
	}
	for _, ev := range prior.Evidence {
		key := evidenceKey{ev.Object, ev.Check}
		goal := IncrementalGoal{Rule: rule.ID, Object: ev.Object, Check: ev.Check}
		var reason string
		switch {
		case count[key] > 1:
			reason = "в прежнем аудите несколько выводов по цели"
		case prior.Applicability == "not_applicable" && ev.Result != "not_applicable" && ev.Result != "":
			reason = "вывод противоречит неприменимости правила"
		case strings.TrimSpace(ev.Object) == "" || strings.TrimSpace(ev.Location) == "" || strings.TrimSpace(ev.Observation) == "":
			reason = "прежнее свидетельство неполно"
		case ev.Result != "checked" && ev.Result != "not_applicable" && !(ev.Result == "" && prior.Result == "checked" && len(checks) == 0 && !tracksObjects(prior.ID)):
			reason = "прежний вывод ещё требует проверки"
		case (len(checks) > 0 || tracksObjects(prior.ID)) && !slices.Contains(prior.Objects, ev.Object):
			reason = "в прежнем аудите цель отсутствует в перечне объектов"
		case len(checks) > 0 && !slices.Contains(checks, ev.Check):
			reason = "неизвестная подпроверка"
		case issues.entry(ev) != nil:
			reason = "проверка прежнего свидетельства: " + oneLine(issues.entry(ev).Error())
		case !sameHead && ev.ObjectComparison != nil && ev.ObjectComparison.Proof != nil && ev.ObjectComparison.Proof.Runtime != nil:
			reason = "подтверждение исполнения привязано к прежнему HEAD"
		case sameScope:
			reason = delta.checkDependencies(ev.Dependencies, false)
		default:
			ev, reason = delta.transfer(prior, rule, ev)
		}
		if reason != "" {
			goal.Reason = reason
			result.Open = append(result.Open, goal)
			continue
		}
		if ev.Object != goal.Object {
			goal.PreviousObject, goal.Object = goal.Object, ev.Object
		}
		if !sameScope {
			ev.Heading = ""
			addTransferredObject(prior, rule, goal)
		}
		rule.Evidence = append(rule.Evidence, ev)
		goal.Reason = "свидетельство прошло сверку с деревьями кода и базы"
		result.Retained = append(result.Retained, goal)
	}
}

func preserveManualNameGoals(prior, rule *Rule, delta *reviewTreeDelta) {
	for _, object := range prior.Objects {
		if slices.ContainsFunc(prior.Targets, func(t Target) bool { return t.Object == object }) {
			continue
		}
		path, _, _, err := evidenceLocation(strings.SplitN(object, "#", 2)[0])
		if err != nil {
			continue
		}
		current, err := delta.transferReference(object, []string{path}, true)
		if err != nil || !slices.ContainsFunc(rule.Files, func(file FileReview) bool { return file.Path == path }) {
			continue
		}
		goal := IncrementalGoal{Object: current, PreviousObject: object}
		addTransferredObject(prior, rule, goal)
	}
}

func addTransferredObject(prior, rule *Rule, goal IncrementalGoal) {
	if !slices.Contains(rule.Objects, goal.Object) {
		rule.Objects = append(rule.Objects, goal.Object)
	}
	oldObject := goal.PreviousObject
	if oldObject == "" {
		oldObject = goal.Object
	}
	for i, file := range rule.Files {
		index := slices.IndexFunc(prior.Files, func(old FileReview) bool { return old.Path == file.Path })
		if index >= 0 && slices.Contains(prior.Files[index].Objects, oldObject) && !slices.Contains(file.Objects, goal.Object) {
			rule.Files[i].Objects = append(file.Objects, goal.Object)
		}
	}
}

func pruneRejectedEntries(rule *Rule, issues incrementalIssues, result *IncrementalResult) {
	rule.Evidence = slices.DeleteFunc(rule.Evidence, func(ev Evidence) bool {
		err := issues.entry(ev)
		if err == nil {
			return false
		}
		for i, goal := range result.Retained {
			if goal.Rule == rule.ID && goal.Object == ev.Object && goal.Check == ev.Check {
				goal.Reason = "проверка на новой ревизии: " + oneLine(err.Error())
				result.Open = append(result.Open, goal)
				result.Retained = slices.Delete(result.Retained, i, i+1)
				break
			}
		}
		return true
	})
}

func listOpenAudit(old, fresh Report, result *IncrementalResult, reason string) {
	result.Open = append(result.Open, IncrementalGoal{Rule: "architecture", Reason: reason})
	previous := indexAuditRules(old.Rules)
	for _, rule := range fresh.Rules {
		result.Open = append(result.Open, IncrementalGoal{Rule: rule.ID, Reason: reason})
		if prior := previous[rule.ID]; prior != nil {
			for _, ev := range prior.Evidence {
				result.Open = append(result.Open, IncrementalGoal{Rule: rule.ID, Object: ev.Object, Check: ev.Check, Reason: reason})
			}
		}
		listOpenChecks(rule, result)
	}
}

func listOpenChecks(rule Rule, result *IncrementalResult) {
	checks := objectChecks(rule.ID)
	if len(checks) == 0 && tracksObjects(rule.ID) {
		checks = []string{""}
	}
	open := make(map[evidenceKey]bool)
	for _, goal := range result.Open {
		if goal.Rule == rule.ID {
			open[evidenceKey{goal.Object, goal.Check}] = true
		}
	}
	closed := make(map[evidenceKey]bool)
	for _, ev := range rule.Evidence {
		closed[evidenceKey{ev.Object, ev.Check}] = true
	}
	for _, object := range rule.Objects {
		for _, check := range checks {
			key := evidenceKey{object, check}
			if !open[key] && !closed[key] {
				result.Open = append(result.Open, IncrementalGoal{
					Rule: rule.ID, Object: object, Check: check, Reason: "новая цель или ранее не сохранённое свидетельство",
				})
			}
		}
	}
}

func auditPathAtCheckout(root, tree, path string) string {
	rel, err := filepath.Rel(canonicalPath(root), canonicalPath(path))
	if err == nil && filepath.IsLocal(rel) {
		return filepath.Join(tree, rel)
	}
	return path
}
