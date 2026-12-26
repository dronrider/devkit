package reviewaudit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type ResumeAuditState struct {
	Scope               string
	Progress            int
	ObservationScope    string
	Observations        []ObservationNeed
	ObservationFailures []ObservationNeed
	OnlyObserver        bool
	WaitProgress        *NameProgressState
	WaitReportDigest    string
}

type ObservationNeed struct {
	Rule    string          `json:"rule"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Next    string          `json:"next"`
	Targets []RuntimeTarget `json:"targets"`
}

// ResumeCheck checks the report with the clean gate. Before checking, it may
// restore the derived target list using the same operation as audit-repair.
// Progress only counts results from a current inventory.
func ResumeCheck(root, path, id, levelSHA string) (ResumeAuditState, error) {
	root, report, snapshot, err := currentSnapshot(root, path, id, "")
	if err != nil {
		return ResumeAuditState{}, err
	}
	if levelSHA != "" {
		if err := validateLevelCode(root, path, levelSHA, snapshot.HeadSHA); err != nil {
			return ResumeAuditState{}, err
		}
	}
	canonical, repairs := canonicalTargetInventory(report, snapshot)
	if _, invalid := validateInventory(canonical, snapshot, id); invalid != nil {
		return ResumeAuditState{}, invalid
	}
	state := ResumeAuditState{Scope: resumeScope(snapshot)}
	if len(repairs) != 0 {
		if _, err := RepairTargets(root, path, id, "", ""); err != nil {
			return state, errors.Join(err, validateRecordedSnapshot(root, path, id, report, snapshot))
		}
		report = canonical
	}
	diagnostic := validateRecordedSnapshot(root, path, id, report, snapshot)
	state.Progress = resumeProgress(report, diagnostic)
	needs := observationNeeds(diagnostic)
	if len(needs) == 0 {
		state.ObservationScope = state.Scope
		return state, diagnostic
	}
	if err := validateReviewedWorktree(root, path, snapshot.HeadSHA); err != nil {
		return state, errors.Join(diagnostic, err)
	}
	home, _ := os.UserHomeDir()
	state.ObservationScope = observationScope(home, root, state.Scope, snapshot.HeadSHA)
	state.ObservationFailures = loadObservationFailures(home, root, id, observationFailureScope(snapshot), needs)
	state.Observations = needs
	state.OnlyObserver = onlyObservationsRemain(report, diagnostic)
	if state.OnlyObserver || len(state.ObservationFailures) != 0 {
		checked, err := nameProgressForSnapshot(root, path, id, "", report, snapshot)
		if err == nil && len(checked.state.ObservationNeeds) != 0 {
			applyObservationFailures(&checked.state, state.ObservationFailures)
			state.WaitProgress = &checked.state
			state.WaitReportDigest = auditReportDigest(report)
		}
	}
	return state, diagnostic
}

func auditReportDigest(report Report) string {
	body, err := json.Marshal(report)
	if err != nil {
		return ""
	}
	return digest(string(body))
}

// ObservationWaitCurrent checks the small stamp saved when review handed
// off the remaining work. A receipt or a new snapshot changes the report.
func ObservationWaitCurrent(root, id, reportDigest string) bool {
	path, err := Path(canonicalPath(root), id, true)
	if err != nil || reportDigest == "" || checkRuntimeReportPath(path) != nil {
		return false
	}
	report, err := readReport(path)
	if err != nil || report.ID != id || reportDigest != auditReportDigest(report) {
		return false
	}
	var current Report
	if err := current.loadTask(path, ""); err != nil || current.TaskHash != report.TaskHash {
		return false
	}
	code, err := codeSnapshot(root, path, "")
	return err == nil && code == report.CodeHash
}

func observationScope(home, root, scope, head string) string {
	var settings strings.Builder
	fmt.Fprintf(&settings, "%s\n%s\n%s\n", scope, head, observerPolicyStamp(home))
	allowed, _ := nameRuntimeAllowedSigners(root)
	fingerprint := observationPolicyFile(allowed)
	settings.WriteString(digest(string(fingerprint)))
	if info, err := os.Stat(allowed); err == nil && info.Mode().IsRegular() {
		fmt.Fprintf(&settings, " %d %d", info.Size(), info.ModTime().UnixNano())
	}
	socket := os.Getenv("SSH_AUTH_SOCK")
	fmt.Fprintln(&settings, socket)
	if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
		fmt.Fprintln(&settings, info.ModTime().UnixNano())
	}
	return digest(settings.String())
}

func observerPolicyStamp(home string) string {
	path := filepath.Join(home, ".devkit", "style-runtime.json")
	contents := observationPolicyFile(path)
	var fingerprint strings.Builder
	fingerprint.WriteString(digest(string(contents)))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		fmt.Fprintf(&fingerprint, " %d %d", info.Size(), info.ModTime().UnixNano())
	}
	var files struct {
		Observer  string `json:"observer"`
		PublicKey string `json:"public_key"`
	}
	if json.Unmarshal(contents, &files) == nil {
		for _, candidate := range []string{files.Observer, files.PublicKey} {
			if filepath.IsAbs(candidate) {
				if info, err := os.Stat(candidate); err == nil {
					fmt.Fprintf(&fingerprint, " %d %d %d", info.Size(), info.Mode(), info.ModTime().UnixNano())
				}
			}
			fingerprint.WriteByte('\n')
		}
	}
	return digest(fingerprint.String())
}

func observationPolicyFile(name string) []byte {
	info, err := os.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil
	}
	return contents
}

func observationNeed(err error) (ObservationNeed, bool) {
	issue, ok := err.(*objectIssue)
	if !ok || issue.rule != namingRule {
		return ObservationNeed{}, false
	}
	var limit *nameAnalyzerIssue
	if !errors.As(issue.err, &limit) || limit.at == "" || !onlyNameAnalyzerBlockers(issue.key.check, issue.err) {
		return ObservationNeed{}, false
	}
	return ObservationNeed{
		Rule: issue.rule, Code: limit.code, Message: limit.message, Next: limit.next,
		Targets: []RuntimeTarget{{Object: issue.key.object, Check: issue.key.check, Location: limit.at, Observation: limit.code}},
	}, true
}

func observationNeeds(diagnostic error) []ObservationNeed {
	grouped := map[string]ObservationNeed{}
	eachAuditIssue(diagnostic, func(err error) {
		need, ok := observationNeed(err)
		if !ok {
			return
		}
		group := grouped[need.Code]
		if group.Code == "" {
			grouped[need.Code] = need
		} else {
			group.Targets = append(group.Targets, need.Targets...)
			grouped[need.Code] = group
		}
	})
	var needs []ObservationNeed
	for _, group := range grouped {
		slices.SortFunc(group.Targets, func(a, b RuntimeTarget) int {
			return strings.Compare(a.Object, b.Object)
		})
		group.Targets = slices.Compact(group.Targets)
		needs = append(needs, group)
	}
	slices.SortFunc(needs, func(a, b ObservationNeed) int { return strings.Compare(a.Code, b.Code) })
	return needs
}

func onlyObservationsRemain(report Report, diagnostic error) bool {
	other := false
	deferred := map[evidenceKey]bool{}
	eachAuditIssue(diagnostic, func(err error) {
		if verdict, ok := err.(*ruleVerdictIssue); ok && verdict.rule == namingRule && verdict.result == "pending" {
			return
		}
		if need, ok := observationNeed(err); ok {
			target := need.Targets[0]
			deferred[evidenceKey{object: target.Object, check: target.Check}] = true
		} else {
			other = true
		}
	})
	if other || len(deferred) == 0 {
		return false
	}
	for _, rule := range report.Rules {
		if rule.ID != namingRule {
			continue
		}
		checks := requiredChecks(namingRule)
		// A pending rule verdict bypasses the normal per-object coverage check.
		// Only the aggregate verdict may wait for observations.
		if rule.Checks != nil && !slices.Equal(rule.Checks, checks) || rule.Applicability != "applicable" && rule.Applicability != "pending" {
			return false
		}
		for _, err := range checkObjects(rule, checks) {
			if _, ok := err.(*objectResultsIssue); !ok {
				return false
			}
		}
		for _, entry := range rule.Evidence {
			if entry.Result == "violated" || entry.Result == "pending" && !deferred[evidenceKey{entry.Object, entry.Check}] {
				return false
			}
		}
	}
	return true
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
