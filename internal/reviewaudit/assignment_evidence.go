package reviewaudit

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

func ValidateAssignmentEvidence(root, auditPath string, scope DelegationScope, evidence DelegationEvidence) error {
	return validateDelegationEvidence(root, auditPath, scope, evidence, nil, DelegationCheck{})
}

func validateDelegationEvidence(root, auditPath string, scope DelegationScope, e DelegationEvidence, r *Report, check DelegationCheck) error {
	if strings.TrimSpace(e.Observation) == "" {
		return fmt.Errorf("нет наблюдения для источника %s", e.Source)
	}
	if e.Source == "audit" && r != nil {
		for _, rule := range r.Rules {
			if rule.ID != check.Rule || rule.Result != "checked" {
				continue
			}
			if e.Version == scope.HeadSHA {
				for _, ev := range rule.Evidence {
					if ev.Object == check.Object && ev.Check == check.Check {
						return nil
					}
				}
			}
		}
		return fmt.Errorf("в актуальном отчёте %s нет перенесённого доказательства %v", auditPath, check)
	}
	for _, s := range scope.Sources {
		if e.Source == s.Path && s.Status == "present" && e.Version == s.Hash {
			return nil
		}
	}

	reference := e.Source
	revision := scope.HeadSHA
	if strings.HasPrefix(reference, "base:") {
		reference = strings.TrimPrefix(reference, "base:")
		revision = scope.BaseSHA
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
	blob, err := gitRaw(root, "--no-replace-objects", "cat-file", "blob", revision+":"+name)
	if err != nil {
		return fmt.Errorf("файл доказательства %s недоступен на %s: %w", e.Source, revision, err)
	}
	lines := strings.Count(strings.TrimSuffix(blob, "\n"), "\n") + 1
	if blob == "" || line > lines {
		return fmt.Errorf("строка из доказательства %s отсутствует на %s", e.Source, revision)
	}
	return nil
}
