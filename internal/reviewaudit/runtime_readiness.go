package reviewaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const RuntimeProbeTask = "DKPROBE-1"

const runtimeReadinessGo = `package sample

var draft = "initial"

func SetDraft(input string, enabled bool) {
	if enabled {
		draft = "write:" + input
	}
}

func ReadDraft() string {
	return draft
}

func CreateSummary(input string) string {
	return "result:" + input
}

func useSummary(input string) string {
	return input
}

func dispatch(input string) string {
	return useSummary(CreateSummary(input))
}
`

// PrepareRuntimeProbe creates a disposable branch and audit without accessing
// a product repository, its working copy or the release pipeline.
func PrepareRuntimeProbe(root, standards string) (string, []RuntimeTarget, error) {
	run := func(args ...string) (string, error) {
		return git(root, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false",
			"-c", "user.name=Devkit probe", "-c", "user.email=probe@devkit.invalid"}, args...)...)
	}
	if _, err := run("init", "--quiet", "--template="); err != nil {
		return "", nil, err
	}
	if _, err := run("commit", "--allow-empty", "-qm", "base"); err != nil {
		return "", nil, err
	}
	audit, err := Path(root, RuntimeProbeTask, true)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Dir(audit), 0700); err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(taskPath(audit), []byte("# Проверка готовности\n\n## DoD\n\nНаблюдается запись и потребление результата.\n"), 0600); err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "probe.go"), []byte(runtimeReadinessGo), 0600); err != nil {
		return "", nil, err
	}
	if _, err := run("add", "--", "probe.go", "docs/tasks"); err != nil {
		return "", nil, err
	}
	if _, err := run("commit", "-qm", "probe workload"); err != nil {
		return "", nil, err
	}
	report, err := snapshot(root, audit, RuntimeProbeTask, "HEAD^", standards, "")
	if err != nil {
		return "", nil, err
	}
	for i := range report.Rules {
		rule := &report.Rules[i]
		if rule.ID != namingRule {
			continue
		}
		for _, target := range rule.Targets {
			rule.Objects = append(rule.Objects, target.Object)
			var check string
			switch target.Symbol {
			case "SetDraft":
				check = "writes"
			case "CreateSummary":
				check = "result"
			default:
				continue
			}
			rule.Evidence = append(rule.Evidence, Evidence{Object: target.Object, Check: check, Result: "pending"})
		}
	}
	body, err := json.Marshal(report)
	if err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(audit, body, 0600); err != nil {
		return "", nil, err
	}
	if _, err := run("add", "--", "docs/tasks"); err != nil {
		return "", nil, err
	}
	if _, err := run("commit", "-qm", "probe assignment"); err != nil {
		return "", nil, err
	}
	scope, err := readRuntimeScopeWithStandards(root, RuntimeProbeTask, standards)
	if err != nil {
		return "", nil, err
	}
	if len(scope.targets) != 2 {
		return "", nil, fmt.Errorf("проба не получила цели записи и результата")
	}
	return scope.head, scope.targets, nil
}
