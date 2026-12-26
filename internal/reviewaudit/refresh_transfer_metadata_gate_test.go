package reviewaudit

import (
	"path/filepath"
	"testing"
)

func TestDeclaredMetadataDependencyBlocksStaleVerdict(t *testing.T) {
	root, path := fixture(t)
	const dependency = "docs/tasks/XR-2.md"
	write(t, filepath.Join(root, dependency), "# Смежная задача\n\nПубликация при любом исходе.\n")
	gitT(t, root, "add", dependency)
	gitT(t, root, "commit", "-qm", "record related task")
	report := completed(t, root, path)
	rule := indexAuditRules(report.Rules)["common-architecture:ARCH-001"]
	rule.Evidence[0].Dependencies = []string{"code.go", dependency}
	save(t, path, report)
	if err := Validate(root, path, report.ID); err != nil {
		t.Fatalf("прежний снимок должен проходить проверку: %v", err)
	}

	write(t, filepath.Join(root, dependency), "# Смежная задача\n\nПубликация только при успехе.\n")
	gitT(t, root, "commit", "-qam", "change publication contract in related task")
	assertStaleMetadataDependency(t, Validate(root, path, report.ID), dependency)
	assertStaleMetadataDependency(t, ValidateAt(root, path, report.ID, "HEAD"), dependency)
}
