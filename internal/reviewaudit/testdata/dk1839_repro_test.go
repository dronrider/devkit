package reviewaudit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runDK1839Fixture(t *testing.T, source, scenario string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sample.go"), []byte(source), 0644); err != nil {
		t.Fatalf("записать sample.go: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "sample_test.go"), []byte(scenario), 0644); err != nil {
		t.Fatalf("записать sample_test.go: %v", err)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goTool, "test", "-count=1", "sample.go", "sample_test.go")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("поведение фикстуры: %v\n%s", err, out)
	}
}

func expectDK1839Diagnostic(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("получено %v, ожидается %q", err, want)
	}
	t.Log(err)
}

func TestDK1839Link(t *testing.T) {
	const code = `package sample
import (
 "errors"
 "os"
 "path/filepath"
)
func writePath(path string, data []byte) error {
 f, err := os.CreateTemp(filepath.Dir(path), ".profile-")
 if err != nil { return err }
 defer os.Remove(f.Name())
 _, writeErr := f.Write(data)
 if err := errors.Join(writeErr, f.Close()); err != nil { return err }
 return os.Link(f.Name(), path)
}
`
	const scenario = `package sample
import (
 "errors"
 "os"
 "path/filepath"
 "testing"
)
func TestProfile(t *testing.T) {
 dir := t.TempDir()
 path := filepath.Join(dir, "profile")
 if err := writePath(path, []byte("first")); err != nil { t.Fatal(err) }
 files, err := os.ReadDir(dir)
 if err != nil || len(files) != 1 || files[0].Name() != "profile" {
  t.Fatalf("содержимое каталога после публикации: %v, %v", files, err)
 }
 if err := writePath(path, []byte("second")); !errors.Is(err, os.ErrExist) {
  t.Fatalf("ожидалась ошибка занятого пути, получено %v", err)
 }
 data, err := os.ReadFile(path)
 if err != nil || string(data) != "first" {
  t.Fatalf("первый профиль: %q, %v", data, err)
 }
}
`
	for _, tc := range []struct{ name, call, want string }{
		{"link", "os.Link", "найдено 0"},
		{"rename_control", "os.Rename", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replacement := strings.ReplaceAll(code, "os.Link", tc.call)
			behavior := scenario
			if tc.call == "os.Rename" {
				behavior = strings.Replace(behavior, `!errors.Is(err, os.ErrExist)`, `errors.Is(err, os.ErrExist) || err != nil`, 1)
				behavior = strings.Replace(behavior, `string(data) != "first"`, `string(data) != "second"`, 1)
			}
			runDK1839Fixture(t, replacement, behavior)
			source, at := nameCurrentProofFixture(t, replacement)
			word := "Path"
			publication := at("return " + tc.call)
			entry := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{word}, Actual: "path", ActualAt: publication,
				},
				WriteEvidence: &WriteEvidence{
					Word: &word, Target: "path", Value: tc.call + "(f.Name(), path)", WriteAt: publication,
					File: &NameFileWrite{Path: "path", Role: "destination"},
				},
			}
			expectDK1839Diagnostic(t, checkNameEntry(entry, at("func writePath"), identifierWords("writePath"), source), tc.want)
		})
	}
}

func TestDK1839Journal(t *testing.T) {
	const code = `package sample
import (
 "encoding/json"
 "os"
 "path/filepath"
)

type deployAttempt struct { ID string }

func attemptPath(root string) (string, error) {
 return filepath.Join(root, "ship-attempt.json"), nil
}

func saveAttempt(root string, a deployAttempt) error {
	p, err := attemptPath(root)
	if err != nil { return err }
	data, err := json.Marshal(a)
	if err != nil { return err }
	dir := filepath.Dir(p)
	if err = os.MkdirAll(dir, 0755); err != nil { return err }
	f, err := os.CreateTemp(dir, "ship-attempt-")
	if err != nil { return err }
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil { return err }
	if err = os.Rename(f.Name(), p); err != nil { return err }
	d, err := os.Open(dir)
	if err != nil { return err }
	defer d.Close()
	return d.Sync()
}
`
	const wire = `{
 "check":"writes","result":"checked",
 "object_comparison":{"expected":["Attempt"],"actual":"a","actual_at":"@data, err := json.Marshal",
  "proof":{"expression":"json.Marshal(a)","words":[
   {"word":"Attempt","role":"object","fact":{"location":"@data, err := json.Marshal",
    "quote":"json.Marshal(a)","value":"a","text":"Сериализуется запись deployAttempt."}}]}},
 "write_evidence":{"word":"Attempt","target":"p","value":"data","write_at":"@if err = os.Rename",
  "file":{"path":"p","role":"content","payload_at":"@func saveAttempt","temporary_at":"@f, err := os.CreateTemp",
          "encode_at":"@data, err := json.Marshal"}}
}`
	const marshal = "\tdata, err := json.Marshal(a)"
	delegated := strings.Replace(code, marshal, `	return writeDeployJournal(p, a)
}

func writeDeployJournal(p string, a deployAttempt) error {
`+marshal, 1)
	if delegated == code {
		t.Fatal("в фикстуре отсутствует Marshal")
	}
	for _, tc := range []struct{ name, code, want string }{
		{"inline", code, ""},
		{"helper", delegated, "требуется прямая запись"},
		{"helper_any", strings.Replace(delegated, "p string, a deployAttempt", "p string, a any", 1), "требуется прямая запись"},
		{"wrong_path", strings.Replace(code, "os.Rename(f.Name(), p)", "os.Rename(f.Name(), root)", 1), "исходный путь"},
		{"wrong_bytes", strings.Replace(code, "f.Write(data)", "f.Write(append(data[:0], p...))", 1), "те же байты"},
		{"no_directory_sync", strings.Replace(code, "return d.Sync()", "return nil", 1), "тот же каталог"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, tc.code)
			entry := namingWire(t, wire, at)
			expectDK1839Diagnostic(t, checkNameEntry(entry, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}
	t.Run("behavior_and_lost_error", func(t *testing.T) {
		source := delegated
		const scenario = `package sample
import (
 "encoding/json"
 "os"
 "path/filepath"
 "testing"
)
func TestJournal(t *testing.T) {
 root := t.TempDir()
 want := deployAttempt{ID:"trial"}
 if err := saveAttempt(root, want); err != nil { t.Fatal(err) }
 data, err := os.ReadFile(filepath.Join(root, "ship-attempt.json"))
 if err != nil { t.Fatal(err) }
 var saved deployAttempt
 if err = json.Unmarshal(data, &saved); err != nil || saved != want {
  t.Fatalf("сохранено %+v, %v", saved, err)
 }
 blocked := filepath.Join(root,"blocked")
 if err := os.MkdirAll(filepath.Join(blocked,"ship-attempt.json"), 0700); err != nil { t.Fatal(err) }
 if err := saveAttempt(blocked, want); err == nil { t.Fatal("потеряна ошибка записи") }
}
`
		runDK1839Fixture(t, source, scenario)
		source = strings.Replace(source, "return writeDeployJournal(p, a)", "_ = writeDeployJournal(p, a)\n return nil", 1)
		runDK1839Fixture(t, source, strings.Replace(scenario, "err == nil { t.Fatal", "err != nil { t.Fatal", 1))
	})
}

func TestDK1839New(t *testing.T) {
	const code = `package sample
type Store struct { value int }
func New(value int) *Store {
 s := &Store{}
 s.value = value
 return s
}
func consume(value int) int {
 s := New(value)
 return s.value
}
`
	for _, tc := range []struct {
		name, replacement, want string
		observed                int
	}{
		{"same_instance", "return s.value", "", 17},
		{"foreign_instance", "other := &Store{}\n _ = s\n return other.value", "proof.assignment.use:", 0},
		{"another_call", "other := New(0)\n _ = s\n return other.value", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(code, "return s.value", tc.replacement, 1)
			source, at := nameCurrentProofFixture(t, code)
			writeAt := at("s.value =")
			lastLine := tc.replacement[strings.LastIndex(tc.replacement, "return "):]
			readAt := at(lastLine)
			read := strings.TrimPrefix(lastLine, "return ")
			word := ""
			proof := &NameObjectProof{Expression: "s.value", Assignment: &NameAssignmentWrite{
				Writes: []NameAssignmentSite{{At: writeAt, Target: "s.value", Value: "value"}},
				Use:    NameCodeUse{Declaration: at("func consume"), At: readAt, Expression: read},
			}}
			entry := Evidence{Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Actual: "value", ActualAt: writeAt,
					NoExpectationReason: "Имя New не указывает объект присваивания.", Proof: proof},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "s.value", Value: "value", WriteAt: writeAt},
			}
			decl := at("func New")
			expectDK1839Diagnostic(t, checkNameEntry(entry, decl, identifierWords("New"), source), "proof.words:")
			g := newQueryGoSource(source)
			fn, err := g.declaration(decl)
			if err != nil {
				t.Fatal(err)
			}
			expectDK1839Diagnostic(t, g.checkNameAssignment(entry, fn, fn), tc.want)
			const scenario = `package sample
import "testing"
func TestRead(t *testing.T) {
 if got := consume(17); got != %d { t.Fatalf("прочитано %%d", got) }
}
`
			runDK1839Fixture(t, code, fmt.Sprintf(scenario, tc.observed))
		})
	}
}
