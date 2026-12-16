package reviewaudit

import "testing"

func TestResumeProgressCountsSeparateChecksWhileRuleIsPending(t *testing.T) {
	const object = "code.go:7"
	report := Report{Rules: []Rule{{ID: contractRule, Applicability: "applicable", Result: "pending", Objects: []string{object}}}}
	rule := &report.Rules[0]
	for index, check := range []string{"schema", "output", "consumer"} {
		entry := Evidence{Object: object, Check: check, Location: object, Result: "checked", Observation: "проверенный факт"}
		rejected := newObjectIssue(contractRule, evidenceKey{object, check}, "доказательство отклонено")
		rule.Evidence = append(rule.Evidence, entry)
		if got := resumeProgress(report, rejected); got != index {
			t.Fatalf("отклонённая подпроверка %s засчитана: %d", check, got)
		}
		if got := resumeProgress(report, nil); got != index+1 {
			t.Fatalf("принятая подпроверка %s потерялась при общем pending: %d", check, got)
		}
	}
}
