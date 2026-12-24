package reviewaudit

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/dronrider/devkit/internal/taskstate"
)

func TestObservationFailureWaitKeepsCurrentFailureAfterReportUpdate(t *testing.T) {
	root, path, _, entry := publicationAuditFixture(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	const id = "XR-1"
	commit, stamp, targets, err := RuntimeObservationTargets(home, root, id)
	if err != nil || len(targets) != 1 {
		t.Fatalf("назначение наблюдения: %v, %v", targets, err)
	}
	target := targets[0]
	if err := RecordObservationFailure(home, root, id, stamp, target, ObserverUnavailable); err != nil {
		t.Fatal(err)
	}
	state, err := taskstate.ReadSnapshot(home, root, id)
	if err != nil || state.ObservationFailures == nil {
		t.Fatalf("сохранённый отказ: %+v, %v", state.ObservationFailures, err)
	}
	saved := state.ObservationFailures
	statePath, _, err := taskstate.Path(home, root, id)
	if err != nil {
		t.Fatal(err)
	}
	before := readRuntimeAudit(t, statePath)

	checkCurrent := func() {
		t.Helper()
		progress, err := NameProgress(root, path, id, "", "")
		if err != nil || len(progress.ObservationFailures) != 1 {
			t.Fatalf("audit-progress: %+v, %v", progress, err)
		}
		want := ObservationFailureStatus(progress)
		got, current := ObservationFailureWait(home, saved.Tree, id, commit, saved)
		if !current || got != want {
			t.Fatalf("статус карточки = %+v, актуален = %t, audit-progress = %+v", got, current, want)
		}
		if !bytes.Equal(before, readRuntimeAudit(t, statePath)) {
			t.Fatal("чтение статуса изменило состояние задачи")
		}
	}
	checkCurrent()

	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	report.Architecture.Goal = "Уточнена цель архитектурной проверки."
	save(t, path, report)
	checkCurrent()

	policy := filepath.Join(home, ".devkit", "style-runtime.json")
	write(t, policy, "{}")
	if status, current := ObservationFailureWait(home, saved.Tree, id, commit, saved); current {
		t.Fatalf("карточка показывает отказ с прежней политикой: %+v", status)
	}
	if err := os.Remove(policy); err != nil {
		t.Fatal(err)
	}

	entry, run := publicationFixturePacket(t, root, commit, entry, publicationGoCache(t))
	setPublicationPayload(t, entry, run)
	key := publicationFixtureKey(t)
	result, err := AttestRuntime(root, id, commit, "independent-reviewer", targets, encodeRuntimePacket(t, []Evidence{entry}), func(body []byte) (string, error) {
		return signRuntimePayload(t, key, body), nil
	})
	if err != nil || !result.Saved {
		t.Fatalf("квитанция не принята: %+v, %v", result, err)
	}
	if status, current := ObservationFailureWait(home, saved.Tree, id, commit, saved); current {
		t.Fatalf("карточка показывает отказ после принятой квитанции: %+v", status)
	}
}
