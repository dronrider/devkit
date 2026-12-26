package reviewaudit

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskstate"
)

const (
	ObserverUnavailable      = "observer_unavailable"
	ObserverTimeout          = "observer_timeout"
	ObserverResponseRejected = "observer_response_rejected"
	NegativeControlRejected  = "negative_control_rejected"
	ObservationRejected      = "observation_rejected"
	ObservationSigningFailed = "observation_signing_failed"
	ObservationSaveFailed    = "observation_save_failed"
)

// RuntimeObservationTargets captures both the assignment and the conditions
// that must still apply when its outcome is reported.
func RuntimeObservationTargets(home, root, id string) (commit, stamp string, targets []RuntimeTarget, err error) {
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return "", "", nil, err
	}
	return scope.head, observationAssignmentStamp(home, scope.snapshot), scope.targets, nil
}

func observationAssignmentStamp(home string, snapshot Report) string {
	return digest(observerPolicyStamp(home) + observationFailureScope(snapshot))
}

func observationFailureScope(snapshot Report) string {
	return digest(resumeScope(snapshot) + snapshot.BaseSHA + snapshot.HeadSHA)
}

// RecordObservationFailure updates local diagnostics for an open assignment.
// Passing an empty code removes the last failure after accepting a receipt.
func RecordObservationFailure(home, root, id, stamp string, target RuntimeTarget, code string) error {
	if target.Observation == "" || code != "" && ObservationFailure(id, target, code).Code == "" {
		return fmt.Errorf("неизвестный исход независимого наблюдения")
	}
	main := stage.MainRoot(root)
	if code == "" {
		state, err := taskstate.ReadSnapshot(home, main, id)
		if err != nil || state.ObservationFailures == nil {
			return nil
		}
	}
	state, err := taskstate.Acquire(home, main, id)
	if err != nil {
		return err
	}
	defer state.Close()
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return err
	}
	current := slices.Contains(scope.targets, target)
	if stamp != observationAssignmentStamp(home, scope.snapshot) || code != "" && !current || code == "" && current {
		return nil
	}
	policy := observerPolicyStamp(home)
	snapshot := observationFailureScope(scope.snapshot)
	failures := state.State.ObservationFailures
	if failures == nil || failures.Tree != scope.root || failures.Scope != snapshot || failures.PolicyStamp != policy {
		if code == "" {
			return nil
		}
		failures = &taskstate.ReviewObservationFailures{Tree: scope.root, Head: scope.head, Scope: snapshot, PolicyStamp: policy}
		state.State.ObservationFailures = failures
	}
	item := taskstate.ReviewObservationFailure{
		Target:      taskstate.ReviewObservationTarget{Object: target.Object, Check: target.Check, Location: target.Location},
		Observation: target.Observation, Code: code,
	}
	index := slices.IndexFunc(failures.Items, func(saved taskstate.ReviewObservationFailure) bool {
		return saved.Target == item.Target && saved.Observation == item.Observation
	})
	reportDigest := auditReportDigest(scope.report)
	switch {
	case code == "" && index >= 0:
		failures.Items = slices.Delete(failures.Items, index, index+1)
	case code != "" && index < 0:
		failures.Items = append(failures.Items, item)
	case code != "" && failures.Items[index] != item:
		failures.Items[index] = item
	case failures.ReportDigest == reportDigest:
		return nil
	}
	if len(failures.Items) == 0 {
		state.State.ObservationFailures = nil
		return state.Save()
	}
	checked, err := nameProgressForSnapshot(scope.root, scope.path, id, "", scope.report, scope.snapshot)
	if err != nil {
		return err
	}
	progress := checked.state
	applyObservationFailures(&progress, observationFailures(home, scope.root, id, snapshot, progress.ObservationNeeds, failures))
	if len(progress.ObservationFailures) == 0 {
		state.State.ObservationFailures = nil
		return state.Save()
	}
	failures.ReportDigest = reportDigest
	failures.Status = ObservationFailureStatus(progress)
	return state.Save()
}

// ObservationFailure exposes a fixed, operator-facing diagnosis. Neither the
// observer's output nor the contents of a receipt are used in it.
func ObservationFailure(id string, target RuntimeTarget, code string) ObservationNeed {
	var message, action string
	switch code {
	case ObserverUnavailable:
		message = "Наблюдатель недоступен."
		action = "Проверьте профиль ~/.devkit/style-runtime.json и доступность службы наблюдения"
	case ObserverTimeout:
		message = "Истёк срок независимого наблюдения."
		action = "Проверьте состояние службы наблюдения"
	case ObserverResponseRejected:
		message = "Ответ наблюдателя отклонён."
		action = "Проверьте настройки независимой сессии и формат ответа"
	case NegativeControlRejected:
		message = "Отрицательный контроль наблюдения отклонён."
		action = "Исправьте прогон с занятым конечным путём и чтением отличающихся прежних байтов"
	case ObservationRejected:
		message = "Квитанция независимого наблюдения отклонена."
		action = "Проверьте назначение, доказательство и настройки подписи"
	case ObservationSigningFailed:
		message = "Не удалось подписать квитанцию независимого наблюдения."
		action = "Проверьте SSH-агент доверенного диспетчера и загруженный в него ключ"
	case ObservationSaveFailed:
		message = "Не удалось сохранить квитанцию независимого наблюдения."
		action = "Проверьте доступ на запись к отчёту аудита и его каталогу"
	default:
		return ObservationNeed{}
	}
	return ObservationNeed{Rule: namingRule, Code: code, Message: message, Targets: []RuntimeTarget{target},
		Next: fmt.Sprintf("%s и повторите agentctl attest %s --required.", action, id)}
}

func observationFailures(home, root, id, stamp string, needs []ObservationNeed, saved *taskstate.ReviewObservationFailures) []ObservationNeed {
	if saved == nil || saved.Tree != canonicalPath(root) || saved.Scope != stamp || saved.PolicyStamp != observerPolicyStamp(home) {
		return nil
	}
	var failures []ObservationNeed
	for _, need := range needs {
		for _, target := range need.Targets {
			ref := taskstate.ReviewObservationTarget{Object: target.Object, Check: target.Check, Location: target.Location}
			for _, item := range saved.Items {
				if item.Target == ref && item.Observation == target.Observation {
					if failure := ObservationFailure(id, target, item.Code); failure.Code != "" {
						failures = append(failures, failure)
					}
					break
				}
			}
		}
	}
	return failures
}

func loadObservationFailures(home, root, id, stamp string, needs []ObservationNeed) []ObservationNeed {
	if len(needs) == 0 {
		return nil
	}
	state, err := taskstate.ReadSnapshot(home, stage.MainRoot(root), id)
	if err != nil {
		return nil
	}
	return observationFailures(home, root, id, stamp, needs, state.ObservationFailures)
}

// ObservationFailureWait reuses the cached status while the report is unchanged.
// After a report update, it validates the evidence again before selecting current failures.
// Checking signed evidence may create a temporary file and invoke ssh-keygen.
func ObservationFailureWait(home, tree, id, head string, saved *taskstate.ReviewObservationFailures) (taskstate.AuditWaitStatus, bool) {
	if saved == nil || saved.Tree != canonicalPath(tree) || saved.Head != head || saved.PolicyStamp != observerPolicyStamp(home) {
		return taskstate.AuditWaitStatus{}, false
	}
	path, err := Path(saved.Tree, id, true)
	if err != nil || checkRuntimeReportPath(path) != nil {
		return taskstate.AuditWaitStatus{}, false
	}
	report, err := readReport(path)
	if err != nil || report.ID != id {
		return taskstate.AuditWaitStatus{}, false
	}
	if auditReportDigest(report) == saved.ReportDigest {
		var current Report
		if err := current.loadTask(path, ""); err != nil || current.TaskHash != report.TaskHash {
			return taskstate.AuditWaitStatus{}, false
		}
		return saved.Status, true
	}
	root, report, snapshot, err := currentSnapshot(saved.Tree, path, id, "")
	if err != nil || snapshot.HeadSHA != head {
		return taskstate.AuditWaitStatus{}, false
	}
	checked, err := nameProgressForSnapshot(root, path, id, "", report, snapshot)
	if err != nil {
		return taskstate.AuditWaitStatus{}, false
	}
	progress := checked.state
	stamp := observationFailureScope(snapshot)
	applyObservationFailures(&progress, observationFailures(home, root, id, stamp, progress.ObservationNeeds, saved))
	if len(progress.ObservationFailures) == 0 {
		return taskstate.AuditWaitStatus{}, false
	}
	return ObservationFailureStatus(progress), true
}

// ObservationFailureStatus projects the first current failure and shared counters.
func ObservationFailureStatus(progress NameProgressState) taskstate.AuditWaitStatus {
	failure := progress.ObservationFailures[0]
	target := failure.Targets[0]
	return taskstate.AuditWaitStatus{
		Rule: strings.TrimPrefix(failure.Rule, "common-style:"), Object: target.Object, Check: target.Check,
		Code: failure.Code, Reason: failure.Message, Next: failure.Next, Closed: progress.Closed,
		TargetsTotal: progress.TargetsTotal, AnalyzerLimitedChecks: progress.AnalyzerLimitedChecks,
		ObservationFailedChecks: progress.ObservationFailedChecks,
	}
}
