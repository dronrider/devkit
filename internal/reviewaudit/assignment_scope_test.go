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
	f, err := os.OpenFile(ignore, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n" + DelegationDir + "/\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	check := DelegationCheck{Rule: "common-architecture:ARCH-001", Object: "операция"}
	state := map[string]any{
		"version": 1, "task": report.ID, "scope": scopeOf(report),
		"plan": map[string]any{"goals": []map[string]any{
			{"id": "architecture", "checks": []DelegationCheck{check}},
		}},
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
	state["accepted"] = map[string]any{check.Key(): map[string]any{"outcome": "pass"}}
	saveState()
	if err := Validate(root, path, report.ID); err != nil {
		t.Fatalf("полный аудит и принятая цель: %v", err)
	}
}
