package reviewaudit

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dronrider/devkit/internal/taskhead"
)

func ValidateAssignmentEvidence(root, auditPath string, scope DelegationScope, evidence DelegationEvidence) error {
	_, err := CaptureAssignmentEvidence(root, auditPath, scope, evidence)
	return err
}

func CaptureAssignmentEvidence(root, auditPath string, scope DelegationScope, evidence DelegationEvidence) (DelegationEvidence, error) {
	sources := delegationEvidenceSources{root: root, auditPath: auditPath, standardsStart: root, recorded: scope, current: scope}
	err := sources.validateEvidence(&evidence, nil, DelegationCheck{}, true)
	return evidence, err
}

func TransferAssignmentEvidence(root, auditPath string, old, current DelegationScope, evidence DelegationEvidence) (DelegationEvidence, error) {
	sources := delegationEvidenceSources{root: root, auditPath: auditPath, standardsStart: root, recorded: old, current: current}
	if err := sources.validate(evidence, nil, DelegationCheck{}); err != nil {
		return evidence, err
	}
	if strings.HasPrefix(evidence.Source, "base:") {
		if old.BaseSHA != current.BaseSHA {
			return evidence, fmt.Errorf("сменилась база доказательства %s", evidence.Source)
		}
	} else if !isRuleReference(evidence.Source) && evidence.Version == old.HeadSHA {
		evidence.Version = current.HeadSHA
	}
	sources.recorded = current
	return evidence, sources.validate(evidence, nil, DelegationCheck{})
}

func FollowUpInputsUnchanged(root, auditPath string, old, current DelegationScope, evidence []DelegationEvidence, dependencies []string) bool {
	if old.BaseSHA != current.BaseSHA || old.TaskHash != current.TaskHash || !slices.Equal(old.Sources, current.Sources) ||
		(old.CodeHash != current.CodeHash && len(dependencies) == 0) {
		return false
	}
	paths := slices.Clone(dependencies)
	sources := delegationEvidenceSources{root: root, standardsStart: root, recorded: old, current: current}
	for _, e := range evidence {
		if isRuleReference(e.Source) {
			if sources.validateRuleReference(&e, false) != nil {
				return false
			}
			continue
		}
		ref, _ := strings.CutPrefix(e.Source, "base:")
		if sep := strings.LastIndexByte(ref, ':'); sep >= 0 {
			if line, err := strconv.Atoi(ref[sep+1:]); err != nil || line < 1 {
				return false
			}
			ref = ref[:sep]
		}
		paths = append(paths, ref)
	}
	if len(paths) == 0 || old.HeadSHA == current.HeadSHA {
		return true
	}
	delta, err := readReviewTrees(root, auditPath, Report{HeadSHA: old.HeadSHA, BaseSHA: old.BaseSHA},
		Report{HeadSHA: current.HeadSHA, BaseSHA: current.BaseSHA})
	return err == nil && delta.checkDependencies(paths, false) == ""
}

type delegationEvidenceSources struct {
	root, auditPath, standardsStart string
	recorded, current               DelegationScope
	dirty                           map[string]bool
}

func (s *delegationEvidenceSources) validate(e DelegationEvidence, r *Report, check DelegationCheck) error {
	return s.validateEvidence(&e, r, check, false)
}

func (s *delegationEvidenceSources) validateEvidence(e *DelegationEvidence, r *Report, check DelegationCheck, capture bool) error {
	if strings.TrimSpace(e.Observation) == "" {
		return fmt.Errorf("нет наблюдения для источника %s", e.Source)
	}
	if e.Source == "audit" && r != nil {
		for _, rule := range r.Rules {
			if rule.ID != check.Rule || rule.Result != "checked" {
				continue
			}
			if e.Version == s.recorded.HeadSHA {
				for _, ev := range rule.Evidence {
					if ev.Object == check.Object && ev.Check == check.Check {
						return nil
					}
				}
			}
		}
		return fmt.Errorf("в актуальном отчёте %s нет перенесённого доказательства %v", s.auditPath, check)
	}
	if isRuleReference(e.Source) {
		return s.validateRuleReference(e, capture)
	}
	if e.RuleLineHash != "" {
		return fmt.Errorf("хеш строки допустим у ссылки на источник правил: %s", e.Source)
	}

	reference, fromBase := strings.CutPrefix(e.Source, "base:")
	revision := s.recorded.HeadSHA
	if fromBase {
		revision = s.recorded.BaseSHA
	}
	if e.Version != revision {
		return fmt.Errorf("версия доказательства %s не совпадает с %s", e.Source, revision)
	}
	sep := strings.LastIndexByte(reference, ':')
	if sep < 1 {
		return fmt.Errorf("для доказательства %s укажите путь и строку файла в ревизии", e.Source)
	}
	name := reference[:sep]
	if path.IsAbs(name) || path.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("недопустимый путь доказательства %s", e.Source)
	}
	line, err := strconv.Atoi(reference[sep+1:])
	if err != nil || line < 1 {
		return fmt.Errorf("недопустимый номер строки в доказательстве %s", e.Source)
	}
	mode, blob, err := nameRuntimeBlob(s.root, revision, name)
	if err != nil {
		return fmt.Errorf("файл доказательства %s недоступен на %s: %w", e.Source, revision, err)
	}
	lines := strings.Count(strings.TrimSuffix(blob, "\n"), "\n") + 1
	if blob == "" || line > lines {
		return fmt.Errorf("строка из доказательства %s отсутствует на %s", e.Source, revision)
	}
	if fromBase {
		return nil
	}
	return s.checkCurrentFile(e.Source, name, line, mode, blob)
}

func isRuleReference(ref string) bool {
	return strings.HasPrefix(ref, "common:") || strings.HasPrefix(ref, "project:")
}

func assignmentRuleSource(sources []Source, ref string) (Source, string) {
	for _, source := range sources {
		if source.Path == ref {
			return source, ""
		}
	}
	if split := strings.LastIndexByte(ref, ':'); split >= 0 {
		for _, source := range sources {
			if source.Path == ref[:split] {
				return source, ref[split+1:]
			}
		}
	}
	return Source{}, ""
}

func AssignmentEvidenceVersion(scope DelegationScope, ref string) string {
	if strings.HasPrefix(ref, "base:") {
		return scope.BaseSHA
	}
	if source, _ := assignmentRuleSource(scope.Sources, ref); source.Path != "" {
		return source.Hash
	}
	return scope.HeadSHA
}

func (s *delegationEvidenceSources) validateRuleReference(e *DelegationEvidence, capture bool) error {
	source, lineText := assignmentRuleSource(s.recorded.Sources, e.Source)
	if source.Status != "present" || source.Hash != e.Version || !slices.Contains(s.current.Sources, source) {
		return fmt.Errorf("источник правил %s и его версия отсутствуют среди входов поручения", e.Source)
	}
	if source.Path == e.Source {
		if e.RuleLineHash != "" {
			return fmt.Errorf("укажите номер строки для хеша строки в %s", e.Source)
		}
		return nil
	}
	line, err := strconv.Atoi(lineText)
	if err != nil || line < 1 {
		return fmt.Errorf("недопустимый номер строки в источнике правил %s", e.Source)
	}
	text, err := s.ruleSourceText(source)
	if err != nil {
		return err
	}
	lines := strings.Split(text, "\n")
	start, end := 0, len(lines)
	if source.Name == "common-tests" {
		start, end, err = sectionBounds(lines, testsRuleSection)
		if err != nil {
			return err
		}
	}
	if start < 0 || digest(strings.Join(lines[start:end], "\n")) != source.Hash {
		return fmt.Errorf("текст источника правил %s изменился после поручения", source.Path)
	}
	if line <= start || line > end || (line == len(lines) && lines[line-1] == "") {
		return fmt.Errorf("строка %d вне подтверждённого текста источника %s", line, source.Path)
	}
	lineText = lines[line-1]
	if source.Name == "common-tests" {
		lineText = strconv.Itoa(line-start) + "\x00" + lineText
	}
	hash := digest(lineText)
	if capture && e.RuleLineHash == "" {
		e.RuleLineHash = hash
	}
	if e.RuleLineHash != hash {
		return fmt.Errorf("не подтверждён текст строки или её положение: %s", e.Source)
	}
	return nil
}

func (s *delegationEvidenceSources) ruleSourceText(source Source) (string, error) {
	kind, name, _ := strings.Cut(source.Path, ":")
	if kind == "project" {
		_, text, err := nameRuntimeBlob(s.root, s.current.HeadSHA, name)
		if err != nil {
			return "", fmt.Errorf("источник правил %s отсутствует в ревизии %s: %w", source.Path, s.current.HeadSHA, err)
		}
		return text, nil
	}
	home, _ := os.UserHomeDir()
	standards := taskhead.Devkit(s.standardsStart, home)
	if standards == "" {
		return "", fmt.Errorf("не найден чекаут источника правил %s", source.Path)
	}
	body, err := os.ReadFile(filepath.Join(standards, filepath.FromSlash(name)))
	if err != nil {
		return "", fmt.Errorf("прочитать источник правил %s: %w", source.Path, err)
	}
	return string(body), nil
}

func (s *delegationEvidenceSources) checkCurrentFile(ref, name string, line int, mode, original string) error {
	ownTask := name == attachedTaskInTree(s.root, s.auditPath)
	if s.recorded.HeadSHA != s.current.HeadSHA {
		currentMode, current, err := nameRuntimeBlob(s.root, s.current.HeadSHA, name)
		if err != nil || currentMode != mode || !sameDelegationFile(original, current, line, ownTask) {
			return fmt.Errorf("источник доказательства %s изменился после поручения", ref)
		}
	}
	if s.dirty == nil {
		var err error
		s.dirty, err = reviewWorkingChanges(s.root, s.current.HeadSHA)
		if err != nil {
			return fmt.Errorf("сверка источника доказательства %s: %w", ref, err)
		}
	}
	if s.dirty[name] {
		workingMode, working, err := readReviewWorkingFile(s.root, name)
		if err != nil || workingMode != mode || !sameDelegationFile(original, working, line, ownTask) {
			return fmt.Errorf("источник доказательства %s содержит незакоммиченное изменение", ref)
		}
	}
	return nil
}

func sameDelegationFile(old, current string, line int, ownTask bool) bool {
	if old == current {
		return true
	}
	if !ownTask || taskContent(old) != taskContent(current) {
		return false
	}
	// Appending service history preserves a citation only if its line still points to the same place.
	oldLines, currentLines := strings.SplitN(old, "\n", line+1), strings.SplitN(current, "\n", line+1)
	return len(currentLines) >= line && slices.Equal(oldLines[:line], currentLines[:line])
}
