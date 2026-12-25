package reviewaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealedReviewSourceFreshness(t *testing.T) {
	root, file := fixture(t)
	const related = "docs/tasks/XR-2.md"
	write(t, filepath.Join(root, related), "# Смежная задача\n\nПубликация при любом исходе.\n")
	gitT(t, root, "add", related)
	gitT(t, root, "commit", "-qm", "record source")
	report := completed(t, root, file)
	evidence := DelegationEvidence{Source: related + ":3", Version: report.HeadSHA, Observation: "Публикация при любом исходе."}
	sealReviewSource(t, root, file, report, evidence)
	gitT(t, root, "add", file)
	gitT(t, root, "commit", "-qm", "seal audit")
	if err := ValidateAt(root, file, report.ID, "HEAD"); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(root, related), "# Смежная задача\n\nПубликация только при успехе.\n")
	assertReviewSourceError(t, Validate(root, file, report.ID), evidence.Source, "незакоммиченное изменение")
	if err := ValidateAt(root, file, report.ID, "HEAD"); err != nil {
		t.Fatalf("незакоммиченная карточка попала в проверку коммита: %v", err)
	}

	gitT(t, root, "commit", "-qam", "change cited source")
	assertReviewSourceError(t, Validate(root, file, report.ID), evidence.Source, "изменился после поручения")
	assertReviewSourceError(t, ValidateAt(root, file, report.ID, "HEAD"), evidence.Source, "изменился после поручения")
}

func TestReviewOwnTaskServiceHistoryPreservesDependencies(t *testing.T) {
	for _, dependency := range []string{"docs/tasks/XR-1.md", "docs/tasks/"} {
		t.Run(dependency, func(t *testing.T) {
			root, file := fixture(t)
			const task = "docs/tasks/XR-1.md"
			report := completed(t, root, file)
			indexAuditRules(report.Rules)["common-architecture:ARCH-001"].Evidence[0].Dependencies = []string{"code.go", dependency}
			save(t, file, report)
			if err := Validate(root, file, report.ID); err != nil {
				t.Fatal(err)
			}

			body, err := gitRaw(root, "show", "HEAD:"+task)
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(root, task), body+"\n## Ревью\n\n- Чисто.\n")
			if err := Validate(root, file, report.ID); err != nil {
				t.Fatalf("служебная запись изменила постановку: %v", err)
			}
			gitT(t, root, "add", task)
			gitT(t, root, "commit", "-qm", "record verdict")
			if err := ValidateAt(root, file, report.ID, "HEAD"); err != nil {
				t.Fatalf("служебная запись в коммите изменила постановку: %v", err)
			}
			out, err := RefreshIncrementally(root, file, report.ID, "", "")
			if err != nil || len(out.Open) != 0 {
				t.Fatalf("служебная запись открыла проверенные цели: %v, %v", out.Open, err)
			}
		})
	}
}

func TestSealedReviewOwnTaskCitationSurvivesServiceAppend(t *testing.T) {
	root, file := fixture(t)
	const task = "docs/tasks/XR-1.md"
	report := completed(t, root, file)
	evidence := DelegationEvidence{Source: task + ":5", Version: report.HeadSHA, Observation: "Правильный результат."}
	sealReviewSource(t, root, file, report, evidence)
	gitT(t, root, "add", file)
	gitT(t, root, "commit", "-qm", "seal audit")
	body, err := gitRaw(root, "show", "HEAD:"+task)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, task), body+"\n## Ревью\n\n- Чисто.\n")
	if err := Validate(root, file, report.ID); err != nil {
		t.Fatalf("служебная запись сменила место доказательства: %v", err)
	}
	gitT(t, root, "commit", "-qam", "append review history")
	if err := ValidateAt(root, file, report.ID, "HEAD"); err != nil {
		t.Fatalf("служебная запись в коммите сменила место доказательства: %v", err)
	}

	write(t, filepath.Join(root, task), strings.Replace(body, "\n## DoD\n", "\n## Ревью\n\n- Служебная запись.\n\n## DoD\n", 1))
	assertReviewSourceError(t, Validate(root, file, report.ID), evidence.Source, "незакоммиченное изменение")
}

func TestReviewDirtyDeclaredDependency(t *testing.T) {
	const related = "docs/tasks/related/XR-2.md"
	for _, tc := range []struct {
		name, dependency string
	}{
		{"modified file", related},
		{"staged file", related},
		{"deleted file", related},
		{"new directory entry", "docs/tasks/related/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, file := fixture(t)
			write(t, filepath.Join(root, related), "# Смежная задача\n\nПубликация при любом исходе.\n")
			gitT(t, root, "add", related)
			gitT(t, root, "commit", "-qm", "record dependency")
			report := completed(t, root, file)
			indexAuditRules(report.Rules)["common-architecture:ARCH-001"].Evidence[0].Dependencies = []string{"code.go", tc.dependency}
			save(t, file, report)
			if err := Validate(root, file, report.ID); err != nil {
				t.Fatal(err)
			}
			switch tc.name {
			case "new directory entry":
				write(t, filepath.Join(root, "docs/tasks/related/XR-3.md"), "# Новый договор\n")
			case "deleted file":
				if err := os.Remove(filepath.Join(root, related)); err != nil {
					t.Fatal(err)
				}
			default:
				write(t, filepath.Join(root, related), "# Смежная задача\n\nПубликация только при успехе.\n")
				if tc.name == "staged file" {
					gitT(t, root, "add", related)
				}
			}
			assertReviewSourceError(t, Validate(root, file, report.ID), tc.dependency, "незакоммиченное изменение")
			if err := ValidateAt(root, file, report.ID, "HEAD"); err != nil {
				t.Fatalf("рабочая зависимость повлияла на неизменный коммит: %v", err)
			}
		})
	}
}

func sealReviewSource(t *testing.T, root, file string, report Report, evidence DelegationEvidence) {
	t.Helper()
	const round = "round-source"
	check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
	goals := []DelegationGoal{{ID: "architecture", Checks: []DelegationCheck{check}}}
	if err := SetDelegation(file, report.ID, scopeOf(report), round, goals); err != nil {
		t.Fatal(err)
	}
	result := DelegationResult{DelegationCheck: check, Outcome: "pass", Evidence: []DelegationEvidence{evidence}}
	if err := SealDelegation(root, file, report.ID, scopeOf(report), round, []DelegationResult{result}); err != nil {
		t.Fatal(err)
	}
}

func assertReviewSourceError(t *testing.T, err error, source, reason string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), source) || !strings.Contains(err.Error(), reason) {
		t.Errorf("проверка должна показать %s и причину %q, получено %v", source, reason, err)
	}
}
