package reviewaudit

import (
	"errors"
	"fmt"
)

// ResumeCheck checks the report with the clean gate. Before checking, it may
// restore the derived target list using the same operation as audit-repair.
// Progress only counts results from a current inventory.
func ResumeCheck(root, path, id, levelSHA string) (current bool, progress int, diagnostic error) {
	root, report, snapshot, err := currentSnapshot(root, path, id, "")
	if err != nil {
		return false, 0, err
	}
	if levelSHA != "" {
		levelHead, err := git(root, "rev-parse", "--verify", levelSHA+"^{commit}")
		if err != nil || levelHead != report.HeadSHA && levelHead != snapshot.HeadSHA {
			return false, 0, fmt.Errorf("уровень ревью не привязан к снимку аудита или текущему HEAD")
		}
	}
	canonical, repairs := canonicalTargetInventory(report, snapshot)
	if _, invalid := validateInventory(canonical, snapshot, id); invalid != nil {
		return false, 0, invalid
	}
	if len(repairs) != 0 {
		if _, err := RepairTargets(root, path, id, "", ""); err != nil {
			return true, 0, errors.Join(err, Validate(root, path, id))
		}
		report = canonical
	}
	if report.Architecture.Result == "checked" && checkArchitecture(report.Architecture) == nil {
		progress++
	}
	for _, rule := range report.Rules {
		if checkRuleVerdict(rule) == nil {
			progress++
		}
	}
	diagnostic = Validate(root, path, id)
	if diagnostic != nil {
		if names, err := nameProgressForSnapshot(root, path, id, "", report, snapshot); err == nil {
			progress += names.state.Closed
		}
	}
	return true, progress, diagnostic
}
