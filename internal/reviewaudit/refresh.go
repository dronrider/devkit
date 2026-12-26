package reviewaudit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/taskhead"
)

type AuditRefreshGoal struct {
	Rule           string `json:"rule"`
	Object         string `json:"object,omitempty"`
	Check          string `json:"check,omitempty"`
	PreviousObject string `json:"previous_object,omitempty"`
	Reason         string `json:"reason"`
}

type AuditRefreshResult struct {
	AuditPath        string              `json:"audit_path"`
	PreviousPath     string              `json:"previous_path"`
	HeadSHA          string              `json:"head_sha"`
	BaseSHA          string              `json:"base_sha"`
	PreviousHeadSHA  string              `json:"previous_head_sha"`
	PreviousBaseSHA  string              `json:"previous_base_sha"`
	CodeHash         string              `json:"code_hash"`
	TaskHash         string              `json:"task_hash"`
	Sources          []Source            `json:"sources"`
	PreviousCodeHash string              `json:"previous_code_hash"`
	PreviousTaskHash string              `json:"previous_task_hash"`
	PreviousSources  []Source            `json:"previous_sources"`
	AuditSHA         string              `json:"audit_sha"`
	Checks           []AuditRefreshCheck `json:"checks"`
	Retained         []AuditRefreshGoal  `json:"retained"`
	Open             []AuditRefreshGoal  `json:"open"`
}

// RefreshAudit archives the previous report and revalidates evidence for a new snapshot.
func RefreshAudit(root, path, id, base, request string) (AuditRefreshResult, error) {
	return writeAuditSnapshot(root, path, id, base, request, true, nil)
}

type AuditRevision struct {
	HeadSHA string
	BaseSHA string
}

// RefreshAuditFrom reuses an existing receipt when it connects these revisions
// to the requested snapshot. A current report is left intact when the receipt
// is missing or belongs to a different transition.
func RefreshAuditFrom(root, path, id, base, request string, previous AuditRevision) (AuditRefreshResult, error) {
	if !fullNameRuntimeCommit.MatchString(previous.HeadSHA) || !fullNameRuntimeCommit.MatchString(previous.BaseSHA) {
		return AuditRefreshResult{}, fmt.Errorf("для поиска готовой квитанции нужны полные SHA прежних HEAD и базы")
	}
	return writeAuditSnapshot(root, path, id, base, request, true, &previous)
}

func (r AuditRefreshResult) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s; прежний отчёт: %s", r.AuditPath, r.PreviousPath)
	fmt.Fprintf(&out, "\nПеренесено %d, открыто %d", len(r.Retained), len(r.Open))
	for _, goals := range [][]AuditRefreshGoal{r.Retained, r.Open} {
		for _, goal := range goals {
			fmt.Fprintf(&out, "\n%s", goal.Rule)
			for _, name := range []string{goal.Object, goal.Check} {
				if name != "" {
					fmt.Fprintf(&out, " / %s", name)
				}
			}
			fmt.Fprintf(&out, " -> %s", goal.Reason)
		}
	}
	return out.String()
}

func checkRefreshInputs(root, path string, previous []byte, fresh Report) error {
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, now, err := newAuditScope(root, path, fresh.ID, fresh.BaseSHA, "", fresh.RequestPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(previous, current) || fresh.HeadSHA != now.HeadSHA || fresh.CodeHash != now.CodeHash ||
		fresh.TaskHash != now.TaskHash || !slices.Equal(fresh.Sources, now.Sources) {
		return fmt.Errorf("аудит, постановка, код или правила изменились во время обновления; повторите команду")
	}
	return nil
}

type refreshReview struct {
	delta       *reviewTreeDelta
	sameScope   bool
	keepVerdict bool
	reason      string
}

func prepareRefreshReview(root, path string, old, fresh, current Report) refreshReview {
	result := refreshReview{}
	if err := validateReviewedWorktree(root, path, fresh.HeadSHA); err != nil {
		result.reason = "текущий код не подтверждён в HEAD: " + oneLine(err.Error())
		return result
	}
	delta, err := compareReviewTrees(root, path, old, fresh)
	if err != nil {
		result.reason = "не удалось сверить прежние деревья: " + oneLine(err.Error())
		return result
	}
	result.delta = delta
	if old.TaskHash != fresh.TaskHash || old.RequestPath != fresh.RequestPath {
		result.reason = "изменилась постановка; требуется полное ревью"
	} else if !slices.Equal(old.Sources, fresh.Sources) {
		result.reason = "изменились источники правил; требуется полное ревью"
	} else if old.StaticReview != nil && (current.StaticReview == nil ||
		old.StaticReview.Config != current.StaticReview.Config || old.StaticReview.Checker != current.StaticReview.Checker) {
		result.reason = "изменился валидатор или его конфигурация"
	}
	result.sameScope = old.CodeHash == fresh.CodeHash && len(delta.head)+len(delta.base) == 0
	result.keepVerdict = result.sameScope && old.BaseSHA == fresh.BaseSHA && old.HeadSHA != fresh.HeadSHA
	return result
}

func verifyRefreshHead(root, path string, fresh Report) error {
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
		return fmt.Errorf("код в рабочем дереве отличается от HEAD")
	}
	return nil
}

func refreshAuditEvidence(root, path string, old, fresh Report, updated *Report, result *AuditRefreshResult) {
	review := prepareRefreshReview(root, path, old, fresh, *updated)
	decisions := &AuditRefresh{PreviousSHA: old.HeadSHA, Reason: review.reason, Checks: []AuditRefreshCheck{}}
	updated.Refresh = decisions
	if review.reason == "" {
		refreshVerifiedEvidence(root, path, old, fresh, updated, review, decisions)
	}
	if review.reason != "" {
		rules := indexAuditRules(updated.Rules)
		for _, prior := range old.Rules {
			rule := rules[prior.ID]
			for _, ev := range prior.Evidence {
				decisions.Checks = append(decisions.Checks, rejectedRefreshCheck(rule, prior, ev, review.delta, review.reason))
			}
		}
	}
	if review.delta != nil && review.reason != "" {
		if naming := staticNamingRule(updated); naming != nil {
			review.delta.addLocalGoals(naming, decisions)
		}
	}
	reopenPublicationChecks(root, path, old, updated)
	result.Checks = decisions.Checks
	applyRefreshDecisions(*updated, result)
}

func refreshVerifiedEvidence(root, path string, old, fresh Report, updated *Report, review refreshReview, decisions *AuditRefresh) {
	if old.HeadSHA != fresh.HeadSHA || old.CodeHash != fresh.CodeHash {
		if err := verifyRefreshHead(root, path, fresh); err != nil {
			review.reason = "текущий код не подтверждён в HEAD: " + oneLine(err.Error())
		}
	}
	oldTree, cleanup, err := auditCheckout(root, old.HeadSHA)
	if err != nil {
		review.reason = "прежняя ревизия недоступна: " + oneLine(err.Error())
	} else {
		defer cleanup()
	}
	oldPath := auditPathAtCheckout(root, oldTree, path)
	var oldSnapshot Report
	if review.reason == "" {
		oldSnapshot, err = historicalSnapshot(root, oldTree, oldPath, old, fresh.taskText)
		if err == nil {
			_, err = validateInventory(old, oldSnapshot, old.ID)
		}
		if err != nil {
			review.reason = "прежний снимок не подтверждён: " + oneLine(err.Error())
		}
	}
	previousRules := indexAuditRules(old.Rules)
	var oldChecks map[string]refreshIssues
	if review.reason == "" {
		oldChecks = auditEvidenceChecks(oldTree, oldPath, path, old, oldSnapshot)
	}
	if review.keepVerdict && review.reason == "" && old.Architecture.Result == "checked" && checkArchitecture(old.Architecture) == nil {
		updated.Architecture = old.Architecture
	}
	for i := range updated.Rules {
		rule := &updated.Rules[i]
		prior := previousRules[rule.ID]
		if prior == nil {
			continue
		}
		if review.sameScope && review.reason == "" {
			rule.Objects, rule.Files = prior.Objects, prior.Files
		} else if rule.ID == namingRule {
			if review.reason == "" {
				preserveManualNameGoals(prior, rule, review.delta)
			}
			review.delta.addLocalGoals(rule, decisions)
		}
		staticReason := ""
		if rule.ID == namingRule && !review.sameScope && review.reason == "" {
			staticReason = staticReviewResetReason(old, *updated, prior, rule, review.delta)
		}
		retainRuleEntries(prior, rule, oldChecks[rule.ID], review, *updated, old, staticReason, decisions)
	}
	for {
		freshChecks := auditEvidenceChecks(root, path, path, *updated, fresh)
		removed := false
		for i := range updated.Rules {
			rule := &updated.Rules[i]
			removed = pruneRejectedEntries(rule, freshChecks[rule.ID], decisions) || removed
		}
		if !removed {
			break
		}
	}
	for i := range updated.Rules {
		rule := &updated.Rules[i]
		prior := previousRules[rule.ID]
		// Only an unchanged scope can preserve the conclusion that there are no additional targets.
		if review.keepVerdict && review.reason == "" && prior != nil && len(prior.Evidence) == len(rule.Evidence) &&
			checkRuleVerdict(*prior) == nil && validateTargetCoverage(*prior, rule.Targets) == nil &&
			validateFileReviews(*prior, fresh.Rules[i].Files) == nil {
			rule.Applicability, rule.Result, rule.Reason = prior.Applicability, prior.Result, prior.Reason
		}
	}
}

func applyRefreshDecisions(report Report, result *AuditRefreshResult) {
	result.Retained, result.Open = []AuditRefreshGoal{}, []AuditRefreshGoal{}
	reasons := make(map[auditGoalKey]AuditRefreshCheck)
	for _, decision := range report.Refresh.Checks {
		key := auditGoalKey{Rule: decision.Rule, Object: decision.Object, Check: decision.Check}
		switch decision.Result {
		case "reused":
			result.Retained = append(result.Retained, AuditRefreshGoal{
				Rule: key.Rule, Object: key.Object, Check: key.Check,
				PreviousObject: decision.PreviousObject, Reason: decision.Reason,
			})
		case "recheck", "observe":
			reasons[key] = decision
		}
	}
	if report.Architecture.Result == "checked" {
		result.Retained = append(result.Retained, AuditRefreshGoal{Rule: "architecture", Reason: "деревья кода и базы совпадают"})
	}
	for _, rule := range report.Rules {
		if rule.Result == "checked" {
			result.Retained = append(result.Retained, AuditRefreshGoal{Rule: rule.ID, Reason: "деревья кода и базы совпадают"})
		}
	}
	for _, key := range openAuditGoals(report) {
		decision := reasons[key]
		why := decision.Reason
		if why == "" {
			why = report.Refresh.Reason
		}
		if why == "" {
			switch {
			case key.Rule == "architecture":
				why = "нужна актуальная архитектурная оценка"
			case key.Object == "":
				why = "нужно сверить полноту объектов и вывод по правилу"
			default:
				why = "новая цель или ранее не сохранённое свидетельство"
			}
		}
		result.Open = append(result.Open, AuditRefreshGoal{
			Rule: key.Rule, Object: key.Object, Check: key.Check, PreviousObject: decision.PreviousObject, Reason: why,
		})
	}
}

type auditGoalKey struct {
	Rule, Object, Check string
}

func openAuditGoals(report Report) []auditGoalKey {
	var goals []auditGoalKey
	if report.Architecture.Result != "checked" {
		goals = append(goals, auditGoalKey{Rule: "architecture"})
	}
	decisions := make(map[string][]AuditRefreshCheck)
	if report.Refresh != nil {
		for _, check := range report.Refresh.Checks {
			if check.Result == "recheck" || check.Result == "observe" {
				rule := check.Rule
				if rule == "" {
					rule = namingRule
				}
				decisions[rule] = append(decisions[rule], check)
			}
		}
	}
	for _, rule := range report.Rules {
		if rule.Result == "" || rule.Result == "pending" {
			goals = append(goals, auditGoalKey{Rule: rule.ID})
		}
		open := make(map[evidenceKey]bool)
		add := func(key evidenceKey) {
			if !open[key] {
				goals = append(goals, auditGoalKey{Rule: rule.ID, Object: key.object, Check: key.check})
				open[key] = true
			}
		}
		for _, ev := range rule.Evidence {
			if ev.Result == "pending" {
				add(evidenceKey{ev.Object, ev.Check})
			}
		}
		if rule.Applicability == "not_applicable" {
			continue
		}
		checks := objectChecks(rule.ID)
		if tracksObjects(rule.ID) {
			checks = []string{""}
		}
		if rule.Result == "pending" {
			for _, decision := range decisions[rule.ID] {
				if len(checks) == 0 || decision.Check == "" {
					add(evidenceKey{decision.Object, decision.Check})
				}
			}
		}
		if len(checks) != 0 {
			for _, err := range checkObjects(rule, checks) {
				if issue, ok := err.(*objectIssue); ok {
					add(issue.key)
				}
			}
		}
	}
	return goals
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

type refreshIssues struct {
	general error
	objects map[evidenceKey]error
}

func (issues refreshIssues) entry(entry Evidence) error {
	return errors.Join(issues.general, issues.objects[evidenceKey{entry.Object, entry.Check}], issues.objects[evidenceKey{object: entry.Object}])
}

func auditEvidenceChecks(root, sourcePath, auditPath string, report, snapshot Report) map[string]refreshIssues {
	result := make(map[string]refreshIssues)
	rules := indexAuditRules(report.Rules)
	for _, rule := range report.Rules {
		if len(rule.Evidence) == 0 {
			continue
		}
		single := report
		single.Rules = []Rule{rule}
		issues := refreshIssues{objects: make(map[evidenceKey]error)}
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
		eachAuditIssue(checkAuditEvidence(root, sourcePath, "", auditPath, withFailure, snapshot), remember)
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

func retainRuleEntries(prior, rule *Rule, issues refreshIssues, review refreshReview, current, old Report, staticReason string, decisions *AuditRefresh) {
	checks := objectChecks(prior.ID)
	count := make(map[evidenceKey]int)
	for _, ev := range prior.Evidence {
		count[evidenceKey{ev.Object, ev.Check}]++
	}
	for _, entry := range prior.Evidence {
		key := evidenceKey{entry.Object, entry.Check}
		evidence := entry
		reason := review.reason
		if reason == "" {
			switch {
			case count[key] > 1:
				reason = "в прежнем аудите несколько выводов по цели"
			case prior.Applicability == "not_applicable" && entry.Result != "not_applicable" && entry.Result != "":
				reason = "вывод противоречит неприменимости правила"
			case strings.TrimSpace(entry.Object) == "" || strings.TrimSpace(entry.Location) == "" || strings.TrimSpace(entry.Observation) == "":
				reason = "прежнее свидетельство неполно"
			case entry.Result != "checked" && entry.Result != "not_applicable" && !(entry.Result == "" && prior.Result == "checked" && len(checks) == 0 && !tracksObjects(prior.ID)):
				reason = "прежний вывод ещё требует проверки"
			case (len(checks) > 0 || tracksObjects(prior.ID)) && !slices.Contains(prior.Objects, entry.Object):
				reason = "в прежнем аудите цель отсутствует в перечне объектов"
			case len(checks) > 0 && !slices.Contains(checks, entry.Check):
				reason = "неизвестная подпроверка"
			case issues.entry(entry) != nil:
				reason = "проверка прежнего свидетельства: " + oneLine(issues.entry(entry).Error())
			case entry.ObjectComparison != nil && entry.ObjectComparison.Proof != nil && entry.ObjectComparison.Proof.Runtime != nil:
				reason = "нужно независимое наблюдение на новом снимке"
			case review.sameScope && len(entry.Dependencies) == 0 && old.BaseSHA != current.BaseSHA:
				reason = "изменилась база, граница зависимостей свидетельства неизвестна"
			case review.sameScope && rule.ID == namingRule && len(entry.Dependencies) == 0 &&
				(entry.Check != "meaning" || entry.ObjectComparison != nil) &&
				(old.StaticReview == nil || old.StaticReview.Head != old.HeadSHA || old.StaticReview.Code != old.CodeHash):
				reason = "в истории нет пригодного снимка исходников для переноса"
			case review.sameScope:
				reason = review.delta.checkDependencies(entry.Dependencies, false)
			case len(entry.Dependencies) != 0:
				evidence, reason = review.delta.transfer(prior, rule, entry)
			case rule.ID == namingRule && staticReason == "":
				reason = staticRefreshEvidenceReason(old.StaticReview, current.StaticReview, prior, rule, entry)
			default:
				reason = "изменился код или база, граница зависимостей свидетельства неизвестна"
				if rule.ID == namingRule && staticReason != "" {
					reason += ". " + staticReason
				}
			}
		}
		if reason != "" {
			decisions.Checks = append(decisions.Checks, rejectedRefreshCheck(rule, *prior, entry, review.delta, reason))
			continue
		}
		decision := AuditRefreshCheck{Rule: rule.ID, Object: evidence.Object, Check: evidence.Check,
			Result: "reused", Reason: "свидетельство прошло сверку с деревьями кода и базы"}
		if entry.Object != evidence.Object {
			decision.PreviousObject = entry.Object
		}
		if !review.keepVerdict {
			evidence.Heading = ""
		}
		if !review.sameScope {
			addTransferredObject(prior, rule, evidence.Object, entry.Object)
		}
		rule.Evidence = append(rule.Evidence, evidence)
		decisions.Checks = append(decisions.Checks, decision)
	}
}

func rejectedRefreshCheck(rule *Rule, prior Rule, ev Evidence, delta *reviewTreeDelta, reason string) AuditRefreshCheck {
	decision := AuditRefreshCheck{Rule: prior.ID, Object: ev.Object, Check: ev.Check, Result: "recheck", Reason: reason}
	if rule != nil {
		i := slices.IndexFunc(prior.Targets, func(t Target) bool { return t.Object == ev.Object })
		if i < 0 {
			return decision
		}
		if object := currentRefreshTarget(prior.Targets[i], *rule, delta); object != "" {
			if object != decision.Object {
				decision.PreviousObject, decision.Object = decision.Object, object
			}
			return decision
		}
	}
	decision.Result = "removed"
	decision.Reason = "Цель отсутствует в новом перечне. " + reason
	return decision
}

// Matching the declaration identifies the open goal. Evidence still needs
// the separate dependency and reference checks before it can be reused.
func currentRefreshTarget(previous Target, rule Rule, delta *reviewTreeDelta) string {
	if slices.ContainsFunc(rule.Targets, func(t Target) bool { return t.Object == previous.Object }) {
		return previous.Object
	}
	name, _, base, err := evidenceLocation(previous.Location)
	if err != nil {
		return ""
	}
	if delta != nil {
		location, locErr := delta.transferReference(previous.Location, []string{name}, true)
		object, objErr := delta.transferReference(previous.Object, []string{name}, true)
		if locErr == nil && objErr == nil && slices.ContainsFunc(rule.Targets, func(t Target) bool {
			return t.Object == object && t.Location == location && t.Symbol == previous.Symbol
		}) {
			return object
		}
	}
	_, declaration, hasDeclaration := strings.Cut(previous.Object, "#")
	if !hasDeclaration {
		return ""
	}
	var match string
	for _, target := range rule.Targets {
		path, _, targetBase, err := evidenceLocation(target.Location)
		_, key, _ := strings.Cut(target.Object, "#")
		if err != nil || path != name || base != targetBase || key != declaration || target.Symbol != previous.Symbol {
			continue
		}
		if match != "" {
			return ""
		}
		match = target.Object
	}
	return match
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
		addTransferredObject(prior, rule, current, object)
	}
}

func addTransferredObject(prior, rule *Rule, object, oldObject string) {
	if !slices.Contains(rule.Objects, object) {
		rule.Objects = append(rule.Objects, object)
	}
	for i, file := range rule.Files {
		index := slices.IndexFunc(prior.Files, func(old FileReview) bool { return old.Path == file.Path })
		if index >= 0 && slices.Contains(prior.Files[index].Objects, oldObject) && !slices.Contains(file.Objects, object) {
			rule.Files[i].Objects = append(rule.Files[i].Objects, object)
		}
	}
}

func pruneRejectedEntries(rule *Rule, issues refreshIssues, decisions *AuditRefresh) bool {
	before := len(rule.Evidence)
	rule.Evidence = slices.DeleteFunc(rule.Evidence, func(ev Evidence) bool {
		err := issues.entry(ev)
		if err == nil {
			return false
		}
		for i := range decisions.Checks {
			decision := &decisions.Checks[i]
			if decision.Rule == rule.ID && decision.Object == ev.Object && decision.Check == ev.Check && decision.Result == "reused" {
				decision.Result = "recheck"
				decision.Reason = "проверка на новой ревизии: " + oneLine(err.Error())
			}
		}
		return true
	})
	return len(rule.Evidence) < before
}

func auditPathAtCheckout(root, tree, path string) string {
	rel, err := filepath.Rel(canonicalPath(root), canonicalPath(path))
	if err == nil && filepath.IsLocal(rel) {
		return filepath.Join(tree, rel)
	}
	return path
}
