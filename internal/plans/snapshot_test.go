package plans

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const confirmTOML = `title = "План"
[start]
title = "Начало"
by = "сам"
trace = "слово"
[ship]
title = "Слияние"
by = "сам"
trace = "merged"
[migration]
title = "Проверка миграции"
by = "субагент"
trace = "tests"
paths = ["migrations/**"]
confirm = "auto"
after = []
[verify]
title = "Приёмка"
by = "человек"
trace = "слово"
accept = ["user"]
confirm = "manual"
after = ["start", "migration"]
`

func TestPlanConfirmAndDependencies(t *testing.T) {
	tpl, err := Parse("task.toml", confirmTOML)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		key, confirm string
		after        []string
	}{
		{"start", ConfirmAuto, []string{}},
		{"ship", ConfirmManual, []string{"start"}},
		{"migration", ConfirmAuto, []string{}},
		{"verify", ConfirmManual, []string{"start", "migration"}},
	} {
		got := tpl.Stages[i]
		if got.Key != want.key || got.Confirm != want.confirm || !reflect.DeepEqual(got.After, want.after) {
			t.Errorf("stage %d: %+v, want %+v", i, got, want)
		}
	}
	if len(tpl.Warns) != 0 {
		t.Fatal(tpl.Warns)
	}
	for _, value := range []string{`"automatic"`, `""`, "true", `["auto"]`} {
		if _, err := Parse("task.toml", strings.Replace(confirmTOML, `confirm = "auto"`, "confirm = "+value, 1)); err == nil ||
			!strings.Contains(err.Error(), "[migration] confirm") {
			t.Errorf("confirm = %s: %v", value, err)
		}
	}
	if _, err := Parse("task.toml", strings.Replace(confirmTOML, "after = []", `after = ""`, 1)); err == nil {
		t.Error("after string passed")
	}
}

func TestPlanSnapshotRevisions(t *testing.T) {
	root := t.TempDir()
	path, err := TaskPath("XR-005")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot, err := ReadTask(root, "XR-005"); snapshot != nil || err != nil {
		t.Fatalf("read a missing plan: %v, %v", snapshot, err)
	}
	tpl, err := Parse("task.toml", confirmTOML)
	if err != nil {
		t.Fatal(err)
	}
	tpl.Project = true
	now := time.Now()
	snapshot := NewSnapshot("XR-005", "task", "user", tpl, now)
	old := snapshot.Current()
	next, err := Parse("task.toml", strings.Replace(confirmTOML, `confirm = "auto"`, `confirm = "manual"`, 1))
	if err != nil {
		t.Fatal(err)
	}
	next.Project = true
	if _, err := snapshot.Revise(next, now, " "); err == nil {
		t.Fatal("revision without a reason passed")
	}
	if changed, err := snapshot.Revise(next, now, "Требуется ручная проверка"); err != nil || !changed {
		t.Fatalf("revise: %v, %v", changed, err)
	}
	if changed, err := snapshot.Revise(next, now, "Повтор"); err != nil || changed {
		t.Fatalf("duplicate revision: %v, %v", changed, err)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(root, path)
	archive := filepath.Join(filepath.Dir(active), "archive", "2026", filepath.Base(active))
	if err := os.MkdirAll(filepath.Dir(archive), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, data, 0644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTask(root, "XR-005")
	if err != nil {
		t.Fatal(err)
	}
	migration, _ := got.Current().Template.Stage("migration")
	if len(got.Revisions) != 2 || got.Revisions[0].Digest != old.Digest || got.Revisions[0].TOML != confirmTOML ||
		got.Current().Source != ".devkit/plans/task.toml" || got.Current().Reason == "" || migration.Confirm != ConfirmManual {
		t.Fatalf("snapshot: %+v", got)
	}
	if err := os.WriteFile(archive, []byte(`{"version":2}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadTask(root, "XR-005"); err == nil {
		t.Fatal("corrupt snapshot passed")
	}
}

func TestBuiltinConfirmIsExplicit(t *testing.T) {
	for _, name := range []string{"task", "bug", "lld", "poc"} {
		tpl := loadBuiltin(t, name)
		explicit := strings.Count(tpl.Raw, "confirm = ")
		if explicit != len(tpl.Stages) {
			t.Errorf("%s: explicit confirm rules %d, want %d", name, explicit, len(tpl.Stages))
		}
		for _, stage := range tpl.Stages {
			if stage.By == "человек" && stage.Confirm != ConfirmManual {
				t.Errorf("%s [%s]: human acceptance must remain manual", name, stage.Key)
			}
		}
	}
}

func TestPlanTaskPathUsesBoardIDs(t *testing.T) {
	for _, id := range []string{"XR-005", "A-42", "ИРК-001", "RUИ-09"} {
		path, err := TaskPath(id)
		if err != nil || path != filepath.Join("docs", "tasks", id+"-plan.json") {
			t.Errorf("%s: %q, %v", id, path, err)
		}
	}
	for _, id := range []string{"XR2-005", "123-005", "XR-A", "../XR-005"} {
		if _, err := TaskPath(id); err == nil {
			t.Errorf("invalid board ID %q passed", id)
		}
	}
}

func TestPlanDependencyErrors(t *testing.T) {
	for _, tc := range []struct{ field, message string }{
		{`after = ["misspelled"]`, "неизвестный этап [misspelled]"},
		{`after = ["verify"]`, "замыкает цикл"},
	} {
		_, err := Parse("task.toml", strings.Replace(confirmTOML, "after = []", tc.field, 1))
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: %v", tc.field, err)
		}
	}
}

func TestPlanRejectsInvalidUTF8(t *testing.T) {
	_, err := Parse("task.toml", confirmTOML+"# \xff\n")
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("invalid UTF-8 in a template comment: %v", err)
	}
}
