package reviewaudit

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestRefreshReusesPublishedReceiptAfterDelegationRegistration(t *testing.T) {
	root, path, _, old := incrementalFixture(t)
	write(t, filepath.Join(root, "new.go"), "package sample\nfunc newGoal() bool { return true }\n")
	gitT(t, root, "add", "new.go")
	gitT(t, root, "commit", "-qm", "change code")
	first, err := RefreshAudit(root, path, old.ID, "", "")
	if err != nil || len(first.Retained) == 0 || first.PreviousTaskHash != old.TaskHash ||
		!slices.Equal(first.PreviousSources, old.Sources) {
		t.Fatalf("квитанция опубликованного обновления: %+v, %v", first, err)
	}
	scope, err := AssignmentScope(root, path, old.ID, first.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	plans := []DelegationGoal{{ID: "inspection", Checks: []DelegationCheck{
		{Rule: namingRule, Object: "code.go:3#inspect", Check: "meaning"},
	}}}
	if err := SetDelegation(path, old.ID, scope, "registered", plans); err != nil {
		t.Fatal(err)
	}
	registered, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	from := AuditRevision{HeadSHA: old.HeadSHA, BaseSHA: old.BaseSHA}
	retried, err := RefreshAuditFrom(root, path, old.ID, "", "", from)
	if err != nil || retried.AuditSHA != digest(string(registered)) || retried.AuditSHA == first.AuditSHA {
		t.Fatalf("квитанция с актуальной отметкой поручения: %+v, %v", retried, err)
	}
	first.AuditSHA = retried.AuditSHA
	if !reflect.DeepEqual(first, retried) {
		t.Fatalf("повтор сменил решения или архив: %+v / %+v", first, retried)
	}
	if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, registered) {
		t.Fatalf("повтор перезаписал отчёт: %v", err)
	}
	t.Run("different transition", func(t *testing.T) {
		current := AuditRevision{HeadSHA: first.HeadSHA, BaseSHA: first.BaseSHA}
		assertRetryWithNoReceipt(t, root, path, old.ID, current, registered)
	})
	t.Run("missing archive", func(t *testing.T) {
		if err := os.Remove(first.PreviousPath); err != nil {
			t.Fatal(err)
		}
		assertRetryWithNoReceipt(t, root, path, old.ID, from, registered)
	})
}

func assertRetryWithNoReceipt(t *testing.T, root, path, id string, from AuditRevision, before []byte) {
	t.Helper()
	result, err := RefreshAuditFrom(root, path, id, "", "", from)
	if err != nil || len(result.Retained) != 0 || len(result.Checks) != 0 || result.PreviousPath != "" ||
		result.AuditSHA != digest(string(before)) || result.PreviousHeadSHA != result.HeadSHA {
		t.Fatalf("несовпавшая квитанция: %+v, %v", result, err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("отчёт сменился без квитанции: %v", err)
	}
}
