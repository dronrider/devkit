package reviewaudit

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIncrementalDeclaredMetadataDependency(t *testing.T) {
	const related = "docs/tasks/related/XR-2.md"
	for _, tc := range []struct {
		name         string
		dependency   string
		add, remove  bool
		changedBase  bool
		expectReopen bool
	}{
		{name: "changed file", dependency: related, expectReopen: true},
		{name: "added file", dependency: related, add: true, expectReopen: true},
		{name: "removed file", dependency: related, remove: true, expectReopen: true},
		{name: "changed file in directory", dependency: "docs/tasks/related/", expectReopen: true},
		{name: "added file in directory", dependency: "docs/tasks/related/", add: true, expectReopen: true},
		{name: "removed file in directory", dependency: "docs/tasks/related/", remove: true, expectReopen: true},
		{name: "changed only in base", dependency: related, changedBase: true, expectReopen: true},
		{name: "unrelated metadata", dependency: related},
		{name: "neighboring directory", dependency: "docs/tasks/related/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, path := fixture(t)
			const beforeText = "# Смежная задача\n\nПубликация при любом исходе.\n"
			const afterText = "# Смежная задача\n\nПубликация только при успехе.\n"
			write(t, filepath.Join(root, "docs/tasks/related/XR-3.md"), "# Другая смежная задача\n")
			if !tc.add {
				write(t, filepath.Join(root, related), beforeText)
			}
			gitT(t, root, "add", "docs/tasks/related")
			gitT(t, root, "commit", "-qm", "record related task dependencies")
			report := completed(t, root, path)
			rule := indexAuditRules(report.Rules)["common-architecture:ARCH-001"]
			evidence := &rule.Evidence[0]
			evidence.Dependencies = []string{"code.go", tc.dependency}
			evidence.Observation = "Условия публикации заданы договором смежных задач."
			save(t, path, report)

			changed := related
			if !tc.expectReopen {
				changed = "docs/tasks/related/XR-3.md"
				if strings.HasSuffix(tc.dependency, "/") {
					changed = "docs/tasks/related-other/XR-3.md"
				}
			}
			if tc.remove {
				gitT(t, root, "rm", changed)
			} else {
				write(t, filepath.Join(root, changed), afterText)
				gitT(t, root, "add", changed)
			}
			gitT(t, root, "commit", "-qm", "change only related task metadata")

			base := report.BaseSHA
			boundary := "код"
			if tc.changedBase {
				boundary = "база"
				base = gitT(t, root, "rev-parse", "HEAD")
				write(t, filepath.Join(root, related), beforeText)
				gitT(t, root, "commit", "-qam", "restore identical HEAD tree")
				if diff := gitT(t, root, "diff", "--name-only", report.HeadSHA, "HEAD"); diff != "" {
					t.Fatalf("дерево HEAD должно совпадать с прежним: %s", diff)
				}
			}

			if tc.expectReopen && !tc.changedBase {
				summary := filepath.Join(t.TempDir(), "review.md")
				write(t, summary, "# Итог ревью\n")
				assertStaleMetadataDependency(t, CheckCoverage(root, path, report.ID, summary), tc.dependency)
			}
			out, err := RefreshIncrementally(root, path, report.ID, base, "")
			if err != nil {
				t.Fatal(err)
			}
			if out.CodeHash != report.CodeHash || out.TaskHash != report.TaskHash {
				t.Fatal("контроль требует совпадения кода и основной постановки")
			}
			isEvidence := func(goal IncrementalGoal) bool {
				return goal.Rule == rule.ID && goal.Object == evidence.Object
			}
			if !tc.expectReopen {
				if !slices.ContainsFunc(out.Retained, isEvidence) {
					t.Fatal("изменение посторонней карточки открыло свидетельство")
				}
				if err := Validate(root, path, report.ID); err != nil {
					t.Fatal(err)
				}
				return
			}
			if slices.ContainsFunc(out.Retained, isEvidence) {
				t.Error("устаревшее свидетельство сохранилось")
			}
			if !slices.ContainsFunc(out.Open, func(goal IncrementalGoal) bool {
				return isEvidence(goal) && strings.Contains(goal.Reason, tc.dependency) &&
					strings.Contains(goal.Reason, "("+boundary+")")
			}) {
				t.Errorf("цель должна открыться с указанием зависимости %s (%s)", tc.dependency, boundary)
			}
			if err := Validate(root, path, report.ID); err == nil {
				t.Error("отчёт с устаревшим свидетельством прошёл проверку")
			}
		})
	}
}

func assertStaleMetadataDependency(t *testing.T, err error, dependency string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), dependency) {
		t.Errorf("проверка должна показать устаревшую зависимость %s, получено %v", dependency, err)
	}
}
