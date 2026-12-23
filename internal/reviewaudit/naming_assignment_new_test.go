package reviewaudit

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const nameNewFixture = `package sample
type Store struct { value int }
func New(value int) *Store {
 store := &Store{}
 store.value = value
 return store
}
func consume(value int) int {
 chosen := New(value)
 return chosen.value
}
`

func nameNewEntry(at func(string) string, read string) Evidence {
	word := ""
	writeAt := at("store.value = value")
	return Evidence{
		Check: "writes", Result: "checked", Object: at("func New") + "#New", Location: writeAt,
		Observation: "Конструктор записывает значение, потребитель читает его из результата.",
		ObjectComparison: &NameObjectComparison{
			Expected: []string{}, NoExpectationReason: "Имя New не называет поле записи.",
			Actual: "value", ActualAt: writeAt,
			Proof: &NameObjectProof{Expression: "store.value", Words: []NameProofWord{},
				Assignment: &NameAssignmentWrite{
					Writes: []NameAssignmentSite{{At: writeAt, Target: "store.value", Value: "value"}},
					Use:    NameCodeUse{Declaration: at("func consume"), At: at("return " + read), Expression: read},
				}},
		},
		WriteEvidence: &WriteEvidence{Word: &word, Target: "store.value", Value: "value", WriteAt: writeAt},
	}
}

func TestNameNewAcceptsAssignmentWithEmptyExpected(t *testing.T) {
	source, at := nameCurrentProofFixture(t, nameNewFixture)
	entry := nameNewEntry(at, "chosen.value")
	assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), "")
	gitT(t, source.root, "init", "-q")
	rows, err := EvidenceTemplates(source.root, "STYLE-001", "writes", entry.Object, "checked", "assignment")
	if err != nil || len(rows) != 1 || rows[0].Observation == "" {
		t.Fatalf("доказательство чтения результата не заполнено: %+v, %v", rows, err)
	}
	assertTargetCheck(t, checkNameEntry(rows[0], at("func New"), identifierWords("New"), source), "")
}

func TestNameNewAssignmentRequiresEvidenceAndKeepsExpectedWords(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Evidence)
		want string
	}{
		{"missing reason", func(e *Evidence) { e.ObjectComparison.NoExpectationReason = "" }, "no_expectation_reason"},
		{"unexpected word", func(e *Evidence) {
			e.ObjectComparison.Proof.Words = []NameProofWord{{Word: "Value", Role: "object"}}
		}, "proof.words"},
		{"missing assignment", func(e *Evidence) { e.ObjectComparison.Proof.Assignment.Writes = nil }, "proof.assignment.writes"},
		{"wrong assignment target", func(e *Evidence) { e.ObjectComparison.Proof.Assignment.Writes[0].Target = "other.value" }, "найдите присваивание"},
		{"wrong write target", func(e *Evidence) { e.WriteEvidence.Target = "other.value" }, "левую и правую части"},
		{"wrong value", func(e *Evidence) { e.WriteEvidence.Value = "0" }, "левую и правую части"},
		{"wrong read", func(e *Evidence) { e.ObjectComparison.Proof.Assignment.Use.Expression = "chosen.other" }, "того же экземпляра"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, nameNewFixture)
			entry := nameNewEntry(at, "chosen.value")
			tc.edit(&entry)
			assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), tc.want)
		})
	}

	source, at := nameCurrentProofFixture(t, strings.ReplaceAll(nameNewFixture, "New(", "NewStore("))
	entry := nameNewEntry(at, "chosen.value")
	assertTargetCheck(t, checkNameEntry(entry, at("func NewStore"), identifierWords("NewStore"), source), "expected:")
	word := "Store"
	entry.WriteEvidence.Word = &word
	entry.ObjectComparison.Expected = []string{word}
	assertTargetCheck(t, checkNameEntry(entry, at("func NewStore"), identifierWords("NewStore"), source), "proof.words")
}

func TestNameNewAssignmentBindsReadToTheSelectedCall(t *testing.T) {
	for _, tc := range []struct {
		name, reader, read, call, want string
	}{
		{"different object", "chosen := New(value)\n other := &Store{}\n _ = chosen", "other.value", "", "того же экземпляра"},
		{"two calls without a selection", "chosen := New(value)\n _ = New(0)", "chosen.value", "", "result_call_at"},
		{"first of two", "chosen := New(value)\n _ = New(0)", "chosen.value", "chosen := New(value)", ""},
		{"read from the other call", "chosen := New(value)\n other := New(0)\n _ = chosen", "other.value", "chosen := New(value)", "result_call_at"},
		{"select the other call explicitly", "chosen := New(value)\n other := New(0)\n _ = chosen", "other.value", "other := New(0)", ""},
		{"ambiguous source line", "chosen := New(value); _ = New(0)", "chosen.value", "chosen := New(value)", "result_call_at"},
		{"aliased field overwritten", "chosen := New(value)\n alias := chosen\n alias.value = 0", "chosen.value", "", "того же экземпляра"},
		{"receiver reassigned", "chosen := New(value)\n chosen = &Store{}", "chosen.value", "", "того же экземпляра"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(nameNewFixture, "chosen := New(value)\n return chosen.value", tc.reader+"\n return "+tc.read, 1)
			source, at := nameCurrentProofFixture(t, code)
			entry := nameNewEntry(at, tc.read)
			if tc.call != "" {
				entry.ObjectComparison.Proof.Assignment.ResultCallAt = at(tc.call)
			}
			assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), tc.want)
		})
	}
}

func TestNameNewAssignmentRejectsAnUnreachableRead(t *testing.T) {
	code := strings.Replace(nameNewFixture, "func consume(value int) int", "func consume(value int) bool", 1)
	code = strings.Replace(code, "return chosen.value", "return false && chosen.value != 0", 1)
	source, at := nameCurrentProofFixture(t, code)
	entry := nameNewEntry(at, "false && chosen.value != 0")
	entry.ObjectComparison.Proof.Assignment.Use.Expression = "chosen.value"
	assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), "того же экземпляра")
}

func TestNameNewAssignmentRejectsUnprovenReturnedInstances(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{"shared object", "store := &Store{}", "var store = &shared", "того же экземпляра"},
		{"escape and deferred rewrite", "store.value = value", "defer func() { store.value = 0 }()\n store.value = value", "того же экземпляра"},
		{"unreachable write", "store.value = value", "return store\n store.value = value", "подтвердить достижимость"},
		{"promoted field", "type Store struct { value int }", "type inner struct { value int }\n type Store struct { *inner }", "того же экземпляра"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(nameNewFixture, tc.old, tc.replacement, 1)
			code += "\nvar shared Store\n"
			if tc.name == "promoted field" {
				code = strings.Replace(code, "&Store{}", "&Store{inner: &sharedInner}", 1) + "var sharedInner inner\n"
			}
			source, at := nameCurrentProofFixture(t, code)
			entry := nameNewEntry(at, "chosen.value")
			assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), tc.want)
		})
	}

	code := strings.Replace(nameNewFixture, "return store", "_ = value\n _ = store.value\n return &Store{}", 1)
	source, at := nameCurrentProofFixture(t, code)
	entry := nameNewEntry(at, "chosen.value")
	for _, read := range []string{"value", "store.value"} {
		entry.ObjectComparison.Proof.Assignment.Use = NameCodeUse{
			Declaration: at("func New"), At: at("_ = " + read), Expression: read,
		}
		assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), "возвращённого экземпляра")
	}
	entry.ObjectComparison.Proof = nil
	assertTargetCheck(t, checkNameEntry(entry, at("func New"), identifierWords("New"), source), "proof.assignment")
}

func TestNameNewAssignmentTemplateContainsNoInventedWords(t *testing.T) {
	entries, err := EvidenceTemplates("", "STYLE-001", "writes", "sample.go:3#New", "checked", "assignment")
	if err != nil || len(entries) != 1 {
		t.Fatalf("шаблон: %v, %v", entries, err)
	}
	entry := entries[0]
	pair := entry.ObjectComparison
	if pair.Proof.Assignment == nil || pair.Expected == nil || len(pair.Expected) != 0 ||
		pair.Proof.Words == nil || len(pair.Proof.Words) != 0 || pair.NoExpectationReason == "" ||
		entry.WriteEvidence.Word == nil || *entry.WriteEvidence.Word != "" {
		t.Fatalf("шаблон New содержит выдуманные слова или пропущенные поля: %+v", pair)
	}
}

func TestNameNewAssignmentCanBeRecordedAndRechecked(t *testing.T) {
	root, path := fixture(t)
	_, at := nameProofSource(t, root, path, nameNewFixture)
	if _, err := Create(root, path, "XR-1", "HEAD", false); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "evidence.json")
	entry := nameNewEntry(at, "chosen.value")
	submit := func() NameEvidenceBatchResult {
		t.Helper()
		body, err := json.Marshal([]Evidence{entry})
		if err != nil {
			t.Fatal(err)
		}
		write(t, input, string(body))
		result, err := RecordNameEvidenceBatch(root, path, "XR-1", input, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := submit()
	if !result.Saved || len(result.Issues) != 0 {
		t.Fatalf("корректное доказательство не сохранено: %+v", result)
	}
	state, err := NameProgress(root, path, "XR-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range state.OpenFiles {
		for _, goal := range file.Goals {
			if goal.Object == entry.Object {
				found = true
				if slices.Contains(goal.MissingChecks, "writes") || slices.Contains(goal.RejectedChecks, "writes") {
					t.Fatalf("запись осталась открыта: %+v", goal)
				}
			}
		}
	}
	if !found {
		t.Fatal("цель с открытыми meaning и result пропала из отчёта")
	}
	before := readRuntimeAudit(t, path)
	entry.ObjectComparison.Proof.Assignment.Use.Expression = "other.value"
	result = submit()
	if result.Saved || len(result.Issues) != 1 || !bytes.Equal(before, readRuntimeAudit(t, path)) {
		t.Fatalf("неверное чтение заменило принятое доказательство: %+v", result)
	}
}
