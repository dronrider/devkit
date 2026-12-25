package reviewaudit

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

func ValidateAssignmentEvidence(root, auditPath string, scope DelegationScope, evidence DelegationEvidence) error {
	sources := delegationEvidenceSources{root: root, auditPath: auditPath, recorded: scope, current: scope}
	return sources.validate(evidence, nil, DelegationCheck{})
}

func TransferAssignmentEvidence(root, auditPath string, old, current DelegationScope, evidence DelegationEvidence) (DelegationEvidence, error) {
	sources := delegationEvidenceSources{root: root, auditPath: auditPath, recorded: old, current: current}
	if err := sources.validate(evidence, nil, DelegationCheck{}); err != nil {
		return evidence, err
	}
	if strings.HasPrefix(evidence.Source, "base:") {
		if old.BaseSHA != current.BaseSHA {
			return evidence, fmt.Errorf("сменилась база доказательства %s", evidence.Source)
		}
	} else if evidence.Version == old.HeadSHA {
		evidence.Version = current.HeadSHA
	}
	return evidence, ValidateAssignmentEvidence(root, auditPath, current, evidence)
}

func FollowUpInputsUnchanged(root string, old, current DelegationScope, evidence []DelegationEvidence) bool {
	if old.BaseSHA != current.BaseSHA || old.TaskHash != current.TaskHash || !slices.Equal(old.Sources, current.Sources) {
		return false
	}
	for _, e := range evidence {
		if strings.HasPrefix(e.Source, "base:") || slices.ContainsFunc(old.Sources, func(source Source) bool {
			return source.Status == "present" && source.Path == e.Source
		}) {
			continue
		}
		sep := strings.LastIndexByte(e.Source, ':')
		if sep < 1 {
			return false
		}
		paths, err := gitRaw(root, "diff", "--name-only", "--no-renames", "-z", old.HeadSHA, current.HeadSHA, "--", ":(literal)"+e.Source[:sep])
		if err != nil || paths != "" {
			return false
		}
	}
	return true
}

type delegationEvidenceSources struct {
	root, auditPath   string
	recorded, current DelegationScope
	dirty             map[string]bool
}

func (s *delegationEvidenceSources) validate(e DelegationEvidence, r *Report, check DelegationCheck) error {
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
	for _, source := range s.recorded.Sources {
		if e.Source == source.Path && source.Status == "present" && e.Version == source.Hash {
			return nil
		}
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
