package reviewaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNameHardLinkKeepsAuditOpenAndContinuesToNextFile(t *testing.T) {
	root, path := fixture(t)
	write(t, filepath.Join(root, "a.go"), `package sample
import "os"
func writePath(temp, path string) {
	if err := os.Link(temp, path); err != nil {
		panic(err)
	}
}
`)
	write(t, filepath.Join(root, "z.go"), "package sample\nfunc fresh() {}\n")
	gitT(t, root, "add", "a.go", "z.go")
	gitT(t, root, "commit", "-qm", "file publication")
	if _, err := Create(root, path, "XR-1", "HEAD^", false); err != nil {
		t.Fatal(err)
	}
	report, err := readReport(path)
	if err != nil {
		t.Fatal(err)
	}
	rule := findTargetRule(t, &report, namingRule)
	target := rule.Targets[0]
	if target.Symbol != "writePath" {
		t.Fatalf("первая цель: %+v", target)
	}
	word := "Path"
	proof := Evidence{
		Object: target.Object, Check: "writes", Result: "checked",
		Location: "a.go:4", Observation: "Публикуется файл по конечному пути.",
		ObjectComparison: &NameObjectComparison{Expected: []string{"Path"}, Actual: "path", ActualAt: "a.go:4"},
		WriteEvidence: &WriteEvidence{
			Word: &word, Target: "path", Value: "os.Link(temp, path)", WriteAt: "a.go:4",
			File: &NameFileWrite{Path: "path", Role: "destination"},
		},
	}
	rule.Evidence = []Evidence{
		{Object: target.Object, Check: "meaning", Result: "checked", Location: target.Location,
			Symbol: target.Symbol, Observation: "Имя описывает запись по пути.",
			WordChecks: []WordCheck{
				{Word: "write", Meaning: "пишет", Fact: "вызывает os.Link", Location: "a.go:4", Result: "checked"},
				{Word: "Path", Meaning: "путь", Fact: "передаёт path в os.Link", Location: "a.go:4", Result: "checked"},
			}},
		{Object: target.Object, Check: "result", Result: "not_applicable", Location: target.Location, Observation: "Функция без результата."},
	}
	save(t, path, report)

	inputPath := filepath.Join(t.TempDir(), "write.json")
	batchPath := filepath.Join(t.TempDir(), "batch.json")
	other := rule.Targets[1]
	data, err := json.Marshal([]Evidence{proof, {
		Object: other.Object, Check: "meaning", Result: "checked", Symbol: other.Symbol, Location: other.Location,
		Observation: "Имя описывает отсутствие побочного эффекта.",
		WordChecks:  []WordCheck{{Word: "fresh", Meaning: "начинает", Fact: "объявлена функция", Location: other.Location, Result: "checked"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, batchPath, string(data))
	saved, err := RecordNameEvidenceBatch(root, path, "XR-1", batchPath, "", "")
	if err != nil || !saved.Saved || len(saved.Issues) != 0 {
		t.Fatalf("ограничение остановило сохранение независимой записи: %+v, %v", saved, err)
	}
	if saved.Progress == nil || saved.Progress.NextFile == nil || len(saved.Progress.NextFile.Goals) != 1 {
		t.Fatalf("пакет не показал оставшуюся работу: %+v", saved.Progress)
	}
	if got := saved.Progress.NextFile.Goals[0].MissingChecks; len(got) != 2 || got[0] != "result" || got[1] != "writes" {
		t.Fatalf("независимая meaning не принята: %v", got)
	}
	record := func() (NameProgressState, string) {
		t.Helper()
		data, err := json.Marshal([]Evidence{proof})
		if err != nil {
			t.Fatal(err)
		}
		write(t, inputPath, string(data))
		feedback, err := RecordNameEvidence(root, path, "XR-1", "STYLE-001", target.Object, inputPath, "", "")
		if err != nil {
			t.Fatal(err)
		}
		progress, err := NameProgress(root, path, "XR-1", "", "")
		if err != nil {
			t.Fatal(err)
		}
		return progress, feedback
	}

	got, feedback := record()
	if len(got.OpenFiles) != 2 || len(got.OpenFiles[0].Goals) != 1 || got.FilesReady != 0 {
		t.Fatalf("состояние файлов: %+v", got.OpenFiles)
	}
	goal := got.OpenFiles[0].Goals[0]
	if len(goal.Blockers) != 1 || goal.Blockers[0].Stage != "analyzer" || goal.Blockers[0].Code != "hard_link_publication" {
		t.Fatalf("ожидалось ограничение анализа os.Link: %+v", goal.Blockers)
	}
	if got.NextFile == nil || got.NextFile.Path != "z.go" || got.ReadyForSummary || got.Closed != 0 ||
		got.Rejected != 1 || got.AnalyzerLimitedChecks != 1 {
		t.Fatalf("ограничение должно оставить проверку открытой и пропустить следующий файл: %+v", got)
	}
	if !strings.Contains(got.String(), target.Object) || !strings.Contains(feedback, goal.Blockers[0].Next) || strings.Contains(feedback, "writes: checked") {
		t.Fatalf("потеряна причина ограничения или выдана ложная отметка\n%s\n%s", got.String(), feedback)
	}
	assertTargetCheck(t, Validate(root, path, "XR-1"), "os.Link")

	fileProof := proof.WriteEvidence.File
	proof.WriteEvidence.File = nil
	got, _ = record()
	blockers := got.OpenFiles[0].Goals[0].Blockers
	if len(blockers) != 1 || blockers[0].Stage != "evidence" || !strings.Contains(blockers[0].Message, "write_evidence.file") {
		t.Fatalf("общая форма доказательства скрыла ограничение: %+v", blockers)
	}
	proof.WriteEvidence.File = fileProof

	proof.ObjectComparison.Proof = &NameObjectProof{Words: []NameProofWord{{
		Word: "Path", Role: "object",
		Fact: ReviewFact{Location: "a.go:3", Quote: "func writePath(temp, path string)", Value: "path", Text: "Путь передан параметром."},
	}}}
	got, _ = record()
	blockers = got.OpenFiles[0].Goals[0].Blockers
	if len(blockers) != 1 || blockers[0].Stage != "evidence" || !strings.Contains(blockers[0].Message, "proof.words") {
		t.Fatalf("факт вне операции ошибочно отложен: %+v", blockers)
	}
	proof.ObjectComparison.Proof = nil

	proof.WriteEvidence.Target = "temp"
	proof.WriteEvidence.File.Path = "temp"
	proof.ObjectComparison.Actual = "temp"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal([]Evidence{proof})
	if err != nil {
		t.Fatal(err)
	}
	write(t, batchPath, string(data))
	rejected, err := RecordNameEvidenceBatch(root, path, "XR-1", batchPath, "", "")
	if err != nil || rejected.Saved || len(rejected.Issues) != 1 {
		t.Fatalf("пакет с неверным путём должен быть отклонён: %+v, %v", rejected, err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("отклонённый пакет изменил отчёт: %v", err)
	}
	got, _ = record()
	blockers = got.OpenFiles[0].Goals[0].Blockers
	if len(blockers) != 1 || blockers[0].Stage != "evidence" || got.NextFile == nil || got.NextFile.Path != "a.go" {
		t.Fatalf("неверное назначение ошибочно отложено: %+v", got)
	}
}

func TestNameHardLinkCannotBeMarkedNotApplicable(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		want string
	}{
		{"standard_alias", `package sample
import fs "os"
func publish(temp, final string) error {
	return fs.Link(temp, final)
}
`, "Link"},
		{"local_method", `package sample
type adapter struct{}
func (adapter) Link(a, b string) error { return nil }
func publish(fs adapter, temp, final string) error {
	return fs.Link(temp, final)
}
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, tc.code)
			entry := Evidence{Object: at("func publish") + "#publish", Check: "writes", Result: "not_applicable",
				Location: at("func publish")}
			assertTargetCheck(t, checkNameEntry(entry, entry.Location, []string{"publish"}, source), tc.want)
		})
	}
}

func TestNameHardLinkBatchCannotReplaceRuntimeObservation(t *testing.T) {
	target := evidenceKey{object: "sample.go:3#writePath", check: "writes"}
	rows := []nameEvidenceRow{{entry: Evidence{Object: target.object, Check: target.check}, number: 1}}
	issue := newObjectIssue(namingRule, target, "%w", &nameAnalyzerIssue{
		code: "hard_link_publication", message: "нужно наблюдение",
	})
	for _, tc := range []struct {
		name     string
		previous map[evidenceKey]bool
		want     string
	}{
		{"static", map[evidenceKey]bool{}, ""},
		{"signed_candidate", nil, "нужно наблюдение"},
		{"existing_runtime", map[evidenceKey]bool{target: true}, "заменить подписанное наблюдение"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issues := rejectedNameEvidenceIssues(rows, issue, tc.previous)
			if tc.want == "" && len(issues) == 0 {
				return
			}
			if tc.want == "" || len(issues) != 1 || !strings.Contains(issues[0].Message, tc.want) {
				t.Fatalf("ожидается %q, получено %+v", tc.want, issues)
			}
		})
	}
}
