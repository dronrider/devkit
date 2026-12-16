package reviewaudit

import (
	"errors"
	"fmt"
	"strings"
)

// ResumeCheck checks the report with the clean gate. Before checking, it may
// restore the derived target list using the same operation as audit-repair.
// Progress only counts results from a current inventory.
func ResumeCheck(root, path, id, levelSHA string) (scope string, progress int, diagnostic error) {
	root, report, snapshot, err := currentSnapshot(root, path, id, "")
	if err != nil {
		return "", 0, err
	}
	if levelSHA != "" {
		if err := validateLevelCode(root, path, levelSHA, snapshot.HeadSHA); err != nil {
			return "", 0, err
		}
	}
	canonical, repairs := canonicalTargetInventory(report, snapshot)
	if _, invalid := validateInventory(canonical, snapshot, id); invalid != nil {
		return "", 0, invalid
	}
	scope = resumeScope(snapshot)
	if len(repairs) != 0 {
		if _, err := RepairTargets(root, path, id, "", ""); err != nil {
			return scope, 0, errors.Join(err, validateRecordedSnapshot(root, path, id, report, snapshot))
		}
		report = canonical
	}
	diagnostic = validateRecordedSnapshot(root, path, id, report, snapshot)
	return scope, resumeProgress(report, diagnostic), diagnostic
}

func validateLevelCode(root, path, levelSHA, head string) error {
	levelHead, err := git(root, "rev-parse", "--verify", levelSHA+"^{commit}")
	if err != nil {
		return fmt.Errorf("коммит уровня ревью недоступен: %w", err)
	}
	if levelHead != head {
		changed, err := gitRaw(root, "diff", "--name-only", "--no-renames", "-z", levelHead, head, "--")
		if err != nil {
			return fmt.Errorf("код на уровне ревью не сверен: %w", err)
		}
		for _, name := range strings.Split(changed, "\x00") {
			if name != "" && !excluded(root, path, name) {
				return fmt.Errorf("код %s изменился после записи уровня ревью", name)
			}
		}
	}
	return validateReviewedWorktree(root, path, head)
}

func resumeScope(snapshot Report) string {
	var scope strings.Builder
	fmt.Fprintf(&scope, "%s\n%s\n", snapshot.CodeHash, snapshot.TaskHash)
	for _, source := range snapshot.Sources {
		fmt.Fprintf(&scope, "%s %s %s\n", source.Name, source.Status, source.Hash)
	}
	return digest(scope.String())
}

func resumeProgress(report Report, diagnostic error) int {
	rejected := make(map[string]map[evidenceKey]bool)
	markRejected := func(err error) {
		var issue *objectIssue
		if !errors.As(err, &issue) {
			return
		}
		if rejected[issue.rule] == nil {
			rejected[issue.rule] = make(map[evidenceKey]bool)
		}
		rejected[issue.rule][issue.key] = true
	}
	eachAuditIssue(diagnostic, markRejected)
	progress := 0
	if report.Architecture.Result == "checked" && checkArchitecture(report.Architecture) == nil {
		progress++
	}
	for _, rule := range report.Rules {
		if checkRuleVerdict(rule) == nil {
			progress++
		}
		checks := objectChecks(rule.ID)
		if len(checks) == 0 && tracksObjects(rule.ID) {
			checks = []string{""}
		}
		if len(checks) != 0 {
			for _, err := range checkObjects(rule, checks) {
				markRejected(err)
			}
		}
		seen := make(map[evidenceKey]bool)
		for _, entry := range rule.Evidence {
			key := evidenceKey{entry.Object, entry.Check}
			if seen[key] || rejected[rule.ID][key] || rejected[rule.ID][evidenceKey{object: entry.Object}] {
				continue
			}
			if (entry.Result == "checked" || entry.Result == "not_applicable" || entry.Result == "violated") && strings.TrimSpace(entry.Object) != "" &&
				strings.TrimSpace(entry.Location) != "" && strings.TrimSpace(entry.Observation) != "" {
				seen[key] = true
				progress++
			}
		}
	}
	return progress
}
