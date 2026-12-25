package reviewaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditDoesNotAdmitUnfinishedDelegatedReview(t *testing.T) {
	root, path := fixture(t)
	report := completed(t, root, path)
	if err := Validate(root, path, report.ID); err != nil {
		t.Fatalf("обычный проход: %v", err)
	}
	ignore := filepath.Join(root, ".git", "info", "exclude")
	if err := os.WriteFile(ignore, []byte(DelegationDir+"/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const round = "round-fixture"
	check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
	goals := []DelegationGoal{{ID: "architecture", Checks: []DelegationCheck{check}}}
	if err := SetDelegation(path, report.ID, scopeOf(report), round, goals); err != nil {
		t.Fatal(err)
	}
	state := map[string]any{
		"version": 1, "task": report.ID, "round": round, "scope": scopeOf(report),
		"plan": map[string]any{"goals": goals},
	}
	ledger := filepath.Join(root, DelegationDir, report.ID, "state.json")
	saveState := func() {
		t.Helper()
		body, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		write(t, ledger, string(body))
	}
	saveState()
	if err := Validate(root, path, report.ID); err == nil || !strings.Contains(err.Error(), "ещё открыты цели architecture") {
		t.Fatalf("полный аудит приняли при открытой цели: %v", err)
	}
	result := DelegationResult{DelegationCheck: check, Outcome: "defect",
		Evidence: []DelegationEvidence{{Source: "code.go:1", Version: report.HeadSHA, Observation: "проверено объявление пакета"}}}
	state["accepted"] = map[string]DelegationResult{check.Key(): result}
	saveState()
	if err := Validate(root, path, report.ID); err == nil || !strings.Contains(err.Error(), "дефект") {
		t.Fatalf("полный аудит приняли при подтверждённом дефекте: %v", err)
	}
	result.Outcome = "pass"
	state["accepted"] = map[string]DelegationResult{check.Key(): result}
	saveState()
	if err := Validate(root, path, report.ID); err == nil || !strings.Contains(err.Error(), "не запечатано") {
		t.Fatalf("приняли незапечатанный аудит: %v", err)
	}
	if err := SealDelegation(root, path, report.ID, scopeOf(report), round, []DelegationResult{result}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(root, path, report.ID); err != nil {
		t.Fatalf("полный аудит и принятая цель: %v", err)
	}
	if err := CheckDelegationOpen(path, report.ID, round); err == nil {
		t.Fatal("запечатанное распределение осталось открытым")
	}
}

func TestAuditCommitRequiresPortableDelegationProof(t *testing.T) {
	root, path := fixture(t)
	report := completed(t, root, path)
	const round = "round-fixture"
	check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
	goals := []DelegationGoal{{ID: "architecture", Checks: []DelegationCheck{check}}}
	if err := SetDelegation(path, report.ID, scopeOf(report), round, goals); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAt(root, path, report.ID, "HEAD"); err == nil || !strings.Contains(err.Error(), "в выпускаемом коммите") {
		t.Fatalf("приняли незакоммиченный аудит распределения: %v", err)
	}
	result := DelegationResult{DelegationCheck: check, Outcome: "pass",
		Evidence: []DelegationEvidence{{Source: "code.go:1", Version: report.HeadSHA, Observation: "объявление пакета"}}}
	if err := SealDelegation(root, path, report.ID, scopeOf(report), round, []DelegationResult{result}); err != nil {
		t.Fatal(err)
	}
	sealed, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	pending := sealed
	pending.Delegation = pendingDelegation(pending)
	save(t, path, pending)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "pending delegation")
	checkout, cleanup, err := auditCheckout(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	clonedPath, _ := Path(checkout, report.ID, true)
	if err := ValidateAt(checkout, clonedPath, report.ID, "HEAD"); err == nil || !strings.Contains(err.Error(), "не запечатано") {
		t.Fatalf("коммит с открытой целью прошёл из отдельного чекаута: %v", err)
	}
	save(t, path, sealed)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "sealed delegation")
	checkout, cleanSealed, err := auditCheckout(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanSealed()
	clonedPath, _ = Path(checkout, report.ID, true)
	if err := ValidateAt(checkout, clonedPath, report.ID, "HEAD"); err != nil {
		t.Fatalf("коммит с полным аудитом не прошёл из отдельного чекаута: %v", err)
	}
	alternate := filepath.Join(t.TempDir(), "alternate-audit.json")
	save(t, alternate, report)
	if err := ValidateAt(checkout, alternate, report.ID, "HEAD"); err == nil || !strings.Contains(err.Error(), "штатный файл") {
		t.Fatalf("вместо коммитимого аудита приняли подставленный файл: %v", err)
	}
	sealed.Rules[0].Reason += " Поздняя правка."
	save(t, path, sealed)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "changed audit after seal")
	if err := ValidateAt(root, path, report.ID, "HEAD"); err == nil || !strings.Contains(err.Error(), "изменились после запечатывания") {
		t.Fatalf("запечатанное свидетельство переиспользовано для другого аудита: %v", err)
	}
}

func TestDelegationRegistrationSurvivesAuditRefresh(t *testing.T) {
	for _, incremental := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "incremental"}[incremental], func(t *testing.T) {
			root, path := fixture(t)
			report := completed(t, root, path)
			check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
			goals := []DelegationGoal{{ID: "architecture", Checks: []DelegationCheck{check}}}
			const round = "round-fixture"
			if err := SetDelegation(path, report.ID, scopeOf(report), round, goals); err != nil {
				t.Fatal(err)
			}
			result := DelegationResult{DelegationCheck: check, Outcome: "pass",
				Evidence: []DelegationEvidence{{Source: "code.go:1", Version: report.HeadSHA, Observation: "объявление пакета"}}}
			if err := SealDelegation(root, path, report.ID, scopeOf(report), round, []DelegationResult{result}); err != nil {
				t.Fatal(err)
			}
			if incremental {
				if _, err := RefreshIncrementally(root, path, report.ID, report.BaseSHA, ""); err != nil {
					t.Fatal(err)
				}
			} else if _, err := Create(root, path, report.ID, report.BaseSHA, true); err != nil {
				t.Fatal(err)
			}
			updated, err := readReport(path)
			if err != nil {
				t.Fatal(err)
			}
			if updated.Delegation == nil || updated.Delegation.Round != round || updated.Delegation.Completion != nil {
				t.Fatalf("неверная отметка распределения после обновления: %+v", updated.Delegation)
			}
		})
	}
}

func TestUnassignedAuditChecksKeepsAmbiguousShortRulesOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	report := Report{Version: 1, Rules: []Rule{
		{ID: "common-architecture:ARCH-101", Source: "common-architecture", Result: "pending"},
		{ID: "project-extra:docs/contracts.md:ARCH-101", Source: "project-extra:docs/contracts.md", Result: "pending"},
		{ID: "common-tests:TEST-010", Source: "common-tests", Result: "pending"},
		{ID: "project-extra:docs/checks.md:TEST-020", Source: "project-extra:docs/checks.md", Result: "pending"},
	}}
	save(t, path, report)
	remainder, err := UnassignedAuditChecks(path, []DelegationCheck{
		{Rule: "ARCH-101"}, {Rule: "TEST-010"}, {Rule: "TEST-020"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(remainder.Checks) != 2 ||
		remainder.Checks[0].Rule != "common-architecture:ARCH-101" ||
		remainder.Checks[1].Rule != "project-extra:docs/contracts.md:ARCH-101" {
		t.Fatalf("короткий ключ ARCH-101 неоднозначен, TEST-010 и TEST-020 однозначны: %+v", remainder)
	}
}

func TestAuditIncludesResolutionOfEachFollowUpInCommit(t *testing.T) {
	root, path := fixture(t)
	report := completed(t, root, path)
	const round = "round-fixture"
	check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
	goals := []DelegationGoal{{ID: "limits", Checks: []DelegationCheck{check}}}
	scope := scopeOf(report)
	if err := SetDelegation(path, report.ID, scope, round, goals); err != nil {
		t.Fatal(err)
	}
	evidence := []DelegationEvidence{{Source: "code.go:1", Version: scope.HeadSHA, Observation: "объявление пакета"}}
	results := []DelegationResult{{DelegationCheck: check, Outcome: "pass", Evidence: evidence}}
	followUp := DelegationFollowUp{Attempt: "attempt-fixture", Goal: "limits", HeadSHA: scope.HeadSHA,
		Items: []DelegationFollowUpItem{
			{Kind: "finding", Text: "Пакет объявлен в первой строке", Evidence: evidence, Resolution: evidence},
			{Kind: "gap", Text: "Установить имя пакета в потребителе"},
		}}
	followUp.Items[1].Resolution = evidence
	if err := SealDelegation(root, path, report.ID, scope, round, results, followUp); err == nil ||
		!strings.Contains(err.Error(), "evidence общего аудита") {
		t.Fatalf("посторонней строки хватило для запечатывания: %v", err)
	}
	withLinks, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &withLinks, check.Rule)
	for i, item := range followUp.Items {
		rule.Evidence = append(rule.Evidence, Evidence{
			Object: item.Text, Location: evidence[0].Source, Observation: evidence[0].Observation, Result: "checked",
			FollowUps: []FollowUpReference{{Attempt: followUp.Attempt, Item: i + 1, Question: item.Text}},
		})
	}
	save(t, path, withLinks)
	if err := SealDelegation(root, path, report.ID, scope, round, results, followUp); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "seal follow up")
	checkout, cleanup, err := auditCheckout(root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	clonedPath, _ := Path(checkout, report.ID, true)
	if err := ValidateAt(checkout, clonedPath, report.ID, "HEAD"); err != nil {
		t.Fatalf("решения не прошли проверку в отдельном чекауте: %v", err)
	}
	sealed, err := readReport(clonedPath)
	if err != nil {
		t.Fatal(err)
	}
	records := sealed.Delegation.Completion.FollowUps
	if len(records) != 1 || len(records[0].Items) != 2 || records[0].Items[1].Text != followUp.Items[1].Text ||
		len(records[0].Items[1].Resolution) != 1 {
		t.Fatalf("решения не зафиксированы в коммите: %+v", records)
	}
	records[0].Items[1].Resolution = nil
	if err := verifyDelegationCompletion(checkout, clonedPath, root, sealed, report); err == nil ||
		!strings.Contains(err.Error(), "изменились после запечатывания") {
		t.Fatalf("смысл квитанции изменился без пересчёта хеша: %v", err)
	}
}

func TestUnassignedAuditChecksKeepsPendingObjectInViolatedRule(t *testing.T) {
	root, path := fixture(t)
	report := completed(t, root, path)
	rule := findTargetRule(t, &report, "common-architecture:ARCH-001")
	rule.Result = "violated"
	rule.Evidence = []Evidence{
		{Object: "запись", Result: "violated", Location: "code.go:1", Observation: "Нарушено условие записи."},
		{Object: "чтение", Result: "pending", Observation: "Не разобран отказ чтения."},
	}
	save(t, path, report)
	remainder, err := UnassignedAuditChecks(path, []DelegationCheck{{Rule: "ARCH-001", Object: "запись"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(remainder.Checks) != 1 || remainder.Checks[0] != (DelegationCheck{Rule: rule.ID, Object: "чтение"}) {
		t.Fatalf("открытая проверка чтения потерялась из-за дефекта записи: %+v", remainder.Checks)
	}
}

func TestDelegationRuleLineProofAndCommit(t *testing.T) {
	root, path := fixture(t)
	report := completed(t, root, path)
	scope := scopeOf(report)
	const ref = "common:RULES.md:3"
	for _, source := range []string{
		"common:RULES.architecture.md:3", "project:docs/ARCHITECTURE.md:3", ref,
	} {
		evidence, err := CaptureAssignmentEvidence(root, path, scope, DelegationEvidence{
			Source: source, Version: AssignmentEvidenceVersion(scope, source), Observation: "Проверено правило.",
		})
		if err != nil || evidence.RuleLineHash == "" {
			t.Fatalf("строка подтверждённого источника %s отклонена: %+v %v", source, evidence, err)
		}
	}
	for _, tc := range []struct{ source, version string }{
		{"common:RULES.architecture.md:99", AssignmentEvidenceVersion(scope, "common:RULES.architecture.md")},
		{"common:RULES.architecture.md:3", scope.HeadSHA},
		{"common:RULES.md:5", AssignmentEvidenceVersion(scope, ref)},
		{"project:docs/STYLEGUIDE.md:1", scope.HeadSHA},
		{"project:docs/ARCHITECTURE.md:", AssignmentEvidenceVersion(scope, "project:docs/ARCHITECTURE.md")},
		{"project:docs/ARCHITECTURE.md:0", AssignmentEvidenceVersion(scope, "project:docs/ARCHITECTURE.md")},
	} {
		e := DelegationEvidence{Source: tc.source, Version: tc.version, Observation: "Проверено правило."}
		if err := ValidateAssignmentEvidence(root, path, scope, e); err == nil {
			t.Fatalf("принята недействительная ссылка %s с версией %s", e.Source, e.Version)
		}
	}

	e, err := CaptureAssignmentEvidence(root, path, scope, DelegationEvidence{
		Source: ref, Version: AssignmentEvidenceVersion(scope, ref), Observation: "Проверена строка правила тестов.",
	})
	if err != nil {
		t.Fatal(err)
	}
	const round = "rule-line"
	check := DelegationCheck{Rule: "common-tests:TEST-001", Object: "операция"}
	goals := []DelegationGoal{{ID: "tests", Checks: []DelegationCheck{check}}}
	if err := SetDelegation(path, report.ID, scope, round, goals); err != nil {
		t.Fatal(err)
	}
	results := []DelegationResult{{DelegationCheck: check, Outcome: "pass", Evidence: []DelegationEvidence{e}}}
	if err := SealDelegation(root, path, report.ID, scope, round, results); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "commit review with source line")
	if err := ValidateAt(root, path, report.ID, "HEAD"); err != nil {
		t.Fatalf("коммитная проверка потеряла строку правила: %v", err)
	}
	current, err := AssignmentScope(root, path, report.ID, scope.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := TransferAssignmentEvidence(root, path, scope, current, e); err != nil || got != e {
		t.Fatalf("перенос поменял хеш или строку неизменного источника: %+v %v", got, err)
	}

	file := filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.md")
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, "# Введение\n"+string(body))
	shifted, err := AssignmentScope(root, path, report.ID, scope.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	if AssignmentEvidenceVersion(shifted, ref) != e.Version {
		t.Fatal("подготовка изменила хеш раздела правил")
	}
	if _, err := TransferAssignmentEvidence(root, path, scope, shifted, e); err == nil ||
		!strings.Contains(err.Error(), "не подтверждён текст строки") {
		t.Fatalf("перенос принял сместившуюся строку при прежнем хеше раздела: %v", err)
	}
	if err := ValidateAt(root, path, report.ID, "HEAD"); err == nil ||
		!strings.Contains(err.Error(), "не подтверждён текст строки") {
		t.Fatalf("коммитная проверка приняла сместившуюся строку: %v", err)
	}
}

func TestDelegationRuleLineKeepsRelativePositionInTestsSection(t *testing.T) {
	root, path := fixture(t)
	file := filepath.Join(os.Getenv("DEVKIT_HOME"), "RULES.md")
	body := "## Тесты обязательны\n\n- **TEST-001.** Чтение.\n  Проверка обязательна.\n\n- **TEST-002.** Запись.\n  Проверка обязательна.\n"
	write(t, file, body)
	old, err := AssignmentScope(root, path, "XR-1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	const ref = "common:RULES.md:7"
	e, err := CaptureAssignmentEvidence(root, path, old, DelegationEvidence{
		Source: ref, Version: AssignmentEvidenceVersion(old, ref), Observation: "Проверка записи обязательна.",
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, "# Введение\nЕщё один раздел.\n\n"+body)
	current, err := AssignmentScope(root, path, "XR-1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if AssignmentEvidenceVersion(current, ref) != e.Version {
		t.Fatal("подготовка изменила хеш тестового раздела")
	}
	if _, err := TransferAssignmentEvidence(root, path, old, current, e); err == nil ||
		!strings.Contains(err.Error(), "её положение") {
		t.Fatalf("перенос связал строку с первым правилом вместо второго: %v", err)
	}
}

func TestDelegationRejectsAmbiguousShortRuleAtRegistrationAndCommit(t *testing.T) {
	root, path := fixture(t)
	write(t, filepath.Join(root, "docs/STYLEGUIDE.md"), "# Стиль\n\n- **TEST-001.** Правило проекта.\n")
	gitT(t, root, "add", "docs/STYLEGUIDE.md")
	gitT(t, root, "commit", "-qm", "add another rule with the same tag")
	report := completed(t, root, path)
	scope := scopeOf(report)
	const round = "ambiguous"
	short := DelegationCheck{Rule: "TEST-001"}
	full := DelegationCheck{Rule: "common-tests:TEST-001"}
	goals := []DelegationGoal{{ID: "short", Checks: []DelegationCheck{short}}, {ID: "full", Checks: []DelegationCheck{full}}}
	assertRefused := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "неоднозначное правило TEST-001") {
			t.Fatalf("неоднозначный короткий ID прошёл: %v", err)
		}
	}
	assertRefused(SetDelegation(path, report.ID, scope, round, goals))
	report.Delegation = &DelegationRecord{Round: round, Goals: goals}
	save(t, path, report)
	assertRefused(CheckDelegationOpen(path, report.ID, round))
	proof := []DelegationEvidence{{Source: "code.go:1", Version: scope.HeadSHA, Observation: "Проверено объявление пакета."}}
	results := []DelegationResult{
		{DelegationCheck: short, Outcome: "pass", Evidence: proof},
		{DelegationCheck: full, Outcome: "pass", Evidence: proof},
	}
	assertRefused(SealDelegation(root, path, report.ID, scope, round, results))

	hash, err := report.delegationHash(results)
	if err != nil {
		t.Fatal(err)
	}
	report.Delegation.Completion = &DelegationCompletion{Hash: hash, Results: results}
	save(t, path, report)
	gitT(t, root, "add", path)
	gitT(t, root, "commit", "-qm", "old audit with ambiguous short key")
	assertRefused(ValidateAt(root, path, report.ID, "HEAD"))
}
