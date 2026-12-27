package reviewaudit

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNameDurableJSONFileContent(t *testing.T) {
	const syncFile = `	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
`
	const closeFile = `	if err = f.Close(); err != nil {
		return err
	}
`
	const renameFile = `	if err = os.Rename(f.Name(), p); err != nil {
		return err
	}
`
	const directPath = `	return filepath.Join(root, "ship-attempt.json"), nil
`
	const gitPath = `	p, err := git(root, "rev-parse", "--git-path", "devkit/ship-attempt.json")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return p, nil
`
	const fixture = `package sample

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/dronrider/devkit/internal/gitrun"
)

type deployAttempt struct {
	ID string
}

type unrelated struct{}

func attemptPath(root string) (string, error) {
` + directPath + `}

func git(root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil {
		return "", err
	}
	return gitrun.Run(root, args, limit)
}

func saveAttempt(root string, a deployAttempt) error {
	p, err := attemptPath(root)
	if err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "ship-attempt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
` + syncFile + closeFile + renameFile + `	d, err := os.Open(dir)
	if err != nil {
		return err
	}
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
	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "durable_save_attempt"},
		{"wrong_write_receiver", "= f.Write(data)", "= os.Stderr.Write(data)", "те же байты"},
		{"wrong_write_payload", "= f.Write(data)", "= f.Write([]byte(p))", "те же байты"},
		{"reassigned_payload", "defer os.Remove(f.Name())", "data = nil\n defer os.Remove(f.Name())", "прямая запись"},
		{"ignored_write_error", "f.Write(data); err != nil", "f.Write(data); err == nil", "те же байты"},
		{"ignored_marshal_error", "data, err := json.Marshal(a)\n\tif err != nil", "data, err := json.Marshal(a)\n\tif err == nil", "проверкой ошибки"},
		{"wrong_cleanup_receiver", "defer os.Remove(f.Name())", "defer os.Remove(os.Stderr.Name())", "отложенным удалением"},
		{"wrong_file_sync", "err = f.Sync()", "err = os.Stderr.Sync()", "того же временного файла"},
		{"wrong_file_close", "err = f.Close()", "err = os.Stderr.Close()", "того же временного файла"},
		{"ignored_file_sync_error", "f.Sync(); err != nil", "f.Sync(); err == nil", "того же временного файла"},
		{"wrong_temp_directory", "f, err := os.CreateTemp(dir,", "f, err := os.CreateTemp(root,", "в том же каталоге"},
		{"wrong_rename_source", "os.Rename(f.Name(), p)", "os.Rename(os.Stderr.Name(), p)", "исходный путь"},
		{"wrong_rename_path", "os.Rename(f.Name(), p)", "os.Rename(f.Name(), root)", "исходный путь"},
		{"ignored_rename_error", "os.Rename(f.Name(), p); err != nil", "os.Rename(f.Name(), p); err == nil", "исходный путь"},
		{"wrong_directory_open", "os.Open(dir)", "os.Open(root)", "тот же каталог"},
		{"wrong_directory_sync", "return d.Sync()", "return f.Sync()", "тот же каталог"},
		{"ignored_open_error", "d, err := os.Open(dir)\n\tif err != nil", "d, err := os.Open(dir)\n\tif err == nil", "тот же каталог"},
		{"unrelated_content_type", "a deployAttempt", "a unrelated", "стандартной сериализацией"},
		{"ignored_payload_fields", "ID string", "ID string `json:\"-\"`", "стандартной сериализацией"},
		{"invalid_json_tag", "ID string", "ID string `json:\"\u2603\"`\n Shadow struct{} `json:\"ID\"`", "стандартной сериализацией"},
		{"included_channel", "ID string", "ID string\nNever chan int", "стандартной сериализацией"},
		{"nonfinite_float", "ID string", "ID string\nRatio float64", "стандартной сериализацией"},
		{"excluded_channel", "ID string", "ID string\nNever chan int `json:\"-\"`", ""},
		{"unexported_channel", "ID string", "ID string\nnever chan int", ""},
		{"included_string_slice", "ID string", "ID string\nTasks []string", ""},
		{"wrong_path_helper_root", "filepath.Join(root, \"ship-attempt.json\")", "filepath.Join(os.TempDir(), \"ship-attempt.json\")", "исходного корня"},
		{"shadowed_path_nil", directPath, "\tvar nil = os.ErrNotExist\n" + directPath, "исходного корня"},
		{"wrong_path_helper_file", "ship-attempt.json", "unrelated.json", "исходного корня"},
		{"path_helper_traversal", "ship-attempt.json", "../ship-attempt.json", "исходного корня"},
		{"renamed_before_sync", syncFile + closeFile + renameFile, renameFile + syncFile + closeFile, "того же временного файла"},
		{"omitted_directory_sync", "return d.Sync()", "return nil", "тот же каталог"},
		{"missing_file_sync", "f.Sync()", "f.Chmod(0600)", "того же временного файла"},
		{"unverified_path_helper", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := attemptPath(root)", "func saveAttempt(root string, a deployAttempt) error {\n\tp, err := filepath.Abs(root)", "исходного корня"},
		{"invalid_write_close_receiver", "f.Close()\n\t\treturn err", "os.Stderr.Close()\n\t\treturn err", "те же байты"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			if tc.old != "" {
				if !strings.Contains(code, tc.old) {
					t.Fatalf("cannot find %q in fixture", tc.old)
				}
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, wire, at)
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}

	t.Run("forwarding", func(t *testing.T) {
		testNameDurableJSONForwarding(t, fixture, wire)
	})

	t.Run("custom_marshaler_other_file", func(t *testing.T) {
		source, at := nameCurrentProofFixture(t, fixture)
		write(t, filepath.Join(source.root, "marshal.go"), `package sample

type attemptAlias = deployAttempt

func (a attemptAlias) MarshalJSON() ([]byte, error) {
	return []byte("null"), nil
}
`)
		source.names["marshal.go"] = true
		e := namingWire(t, wire, at)
		assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), "стандартной сериализацией")
	})

	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "git_path"},
		{"git_ignores_root", "git(root, \"rev-parse\"", "git(os.TempDir(), \"rev-parse\"", "исходного корня"},
		{"git_wrapper_ignores_root", "gitrun.Run(root, args, limit)", "gitrun.Run(os.TempDir(), args, limit)", "исходного корня"},
		{"git_bypasses_wrapper", "git(root, \"rev-parse\", \"--git-path\", \"devkit/ship-attempt.json\")", "filepath.Join(os.TempDir(), \"unrelated.json\"), (error)(nil)", "исходного корня"},
		{"git_returns_other_path", "return p, nil", "return root, nil", "исходного корня"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(fixture, directPath, gitPath, 1)
			if tc.old != "" {
				if !strings.Contains(code, tc.old) {
					t.Fatalf("cannot find %q in fixture", tc.old)
				}
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, wire, at)
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}
}

func testNameDurableJSONForwarding(t *testing.T, fixture, wire string) {
	t.Helper()
	const marshal = "data, err := json.Marshal(a)"
	const forward = "return writeDeployJournal(p, a)"
	entry, writer, ok := strings.Cut(fixture, marshal)
	if !ok {
		t.Fatal("fixture has no json.Marshal")
	}
	writer = strings.NewReplacer("filepath.Dir(p)", "filepath.Dir(destination)",
		"f.Name(), p)", "f.Name(), destination)").Replace("data, err := json.Marshal(payload)" + writer)
	fixture = entry + forward + `
}

func writeDeployJournal(destination string, payload deployAttempt) error {
	` + writer
	wire = strings.NewReplacer(`"actual":"a"`, `"actual":"payload"`, "json.Marshal(a)", "json.Marshal(payload)",
		`"value":"a"`, `"value":"payload"`, `"target":"p"`, `"target":"destination"`,
		`"file":{"path":"p"`, `"calls":[{
    "at":"@return writeDeployJournal","declaration":"@func writeDeployJournal",
    "bindings":[{"parameter":"destination","argument":"p"},{"parameter":"payload","argument":"a"}]}],
  "file":{"path":"destination"`).Replace(wire)
	anyPayload := strings.Replace(fixture, "payload deployAttempt", "payload any", 1)
	nestedPayload := strings.Replace(anyPayload, "ID string", "ID string\n Details *detail", 1) + `
type detail struct { Items []item }
type item struct { Key string; Data []byte }
`

	const directBuilder = "return filepath.Join(root, \"ship-attempt.json\"), nil"
	const sharedBuilder = `return deployJournalPath(root, "ship-attempt.json")
}

const journalName = "ship-attempt.json"

func deployJournalPath(root, name string) (string, error) {
	p, err := git(root, "rev-parse", "--git-path", "devkit/"+name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return p, nil`
	sharedPath := strings.Replace(anyPayload, directBuilder, sharedBuilder, 1)
	directSharedPath := strings.Replace(sharedPath, "p, err := attemptPath(root)", "p, err := deployJournalPath(root, journalName)", 1)

	t.Run("source_template", func(t *testing.T) {
		for _, code := range []string{fixture, anyPayload, nestedPayload, directSharedPath} {
			source, at := nameCurrentProofFixture(t, code)
			gitT(t, source.root, "init", "-q")
			rows, err := EvidenceTemplates(source.root, "STYLE-001", "writes", at("func saveAttempt")+"#saveAttempt", "checked", "durable_json")
			if err != nil || len(rows) != 1 || rows[0].Observation == "" ||
				len(rows[0].WriteEvidence.Calls) != 1 || rows[0].WriteEvidence.File.EncodeAt != at("json.Marshal(payload)") {
				t.Fatalf("шаблон не заполнил путь, сериализацию и вызов: %+v, %v", rows, err)
			}
			assertTargetCheck(t, checkNameEntry(rows[0], at("func saveAttempt"), []string{"Save", "Attempt"}, source), "")
		}
		renamed := strings.NewReplacer("saveAttempt", "saveReceipt", "deployAttempt", "receipt",
			"attemptPath", "receiptPath", "ship-attempt", "ship-receipt", "writeDeployJournal", "storeEntry").Replace(fixture)
		source, at := nameCurrentProofFixture(t, renamed)
		gitT(t, source.root, "init", "-q")
		rows, err := EvidenceTemplates(source.root, "STYLE-001", "writes", at("func saveReceipt")+"#saveReceipt", "checked", "durable_json")
		if err != nil || len(rows) != 1 || rows[0].Observation == "" {
			t.Fatalf("помощник и данные с другими именами: %+v, %v", rows, err)
		}
		assertTargetCheck(t, checkNameEntry(rows[0], at("func saveReceipt"), []string{"Save", "Receipt"}, source), "")

		broken := strings.Replace(fixture, "return writeDeployJournal(p, a)", "_ = writeDeployJournal(p, a)\n return nil", 1)
		source, at = nameCurrentProofFixture(t, broken)
		gitT(t, source.root, "init", "-q")
		rows, err = EvidenceTemplates(source.root, "STYLE-001", "writes", at("func saveAttempt")+"#saveAttempt", "checked", "durable_json")
		if err != nil || len(rows) != 1 || rows[0].Observation != "" {
			t.Fatalf("потеря ошибки получила готовое доказательство: %+v, %v", rows, err)
		}
	})

	for _, tc := range []struct {
		name, code, proof, want string
	}{
		{"typed", fixture, wire, ""},
		{"any", anyPayload, wire, ""},
		{"nested_pointer_and_slice", nestedPayload, wire, ""},
		{"nested_custom_encoding", nestedPayload + "\nfunc (item) MarshalJSON() ([]byte, error) { return nil, nil }", wire, "стандартной сериализацией"},
		{"recursive_record", strings.Replace(nestedPayload, "Items []item", "Items []item; Next *detail", 1), wire, "стандартной сериализацией"},
		{"nested_ambiguous_value", strings.Replace(nestedPayload, "Data []byte", "Data any", 1), wire, "стандартной сериализацией"},
		{"shared_path_wrapper", sharedPath, wire, ""},
		{"shared_path_direct", directSharedPath, wire, ""},
		{"shared_path_other_function_name", strings.ReplaceAll(sharedPath, "deployJournalPath", "fileForName"), wire, ""},
		{"shared_path_wrong_wrapper_root", strings.Replace(sharedPath, "deployJournalPath(root, \"ship-attempt.json\")",
			"deployJournalPath(os.TempDir(), \"ship-attempt.json\")", 1), wire, "исходного корня"},
		{"shared_path_swapped_parameters", strings.Replace(sharedPath, "deployJournalPath(root, name string)",
			"deployJournalPath(name, root string)", 1), wire, "исходного корня"},
		{"shared_path_wrong_git_root", strings.Replace(sharedPath, "git(root, \"rev-parse\"",
			"git(os.TempDir(), \"rev-parse\"", 1), wire, "исходного корня"},
		{"shared_path_wrong_relative_root", strings.Replace(sharedPath, "filepath.Join(root, p)",
			"filepath.Join(os.TempDir(), p)", 1), wire, "исходного корня"},
		{"shared_path_wrong_constant_filename", strings.Replace(directSharedPath, "const journalName = \"ship-attempt.json\"",
			"const journalName = \"other.json\"", 1), wire, "исходного корня"},
		{"shared_path_variable_filename", strings.Replace(directSharedPath, "const journalName", "var journalName", 1),
			wire, "исходного корня"},
		{"shared_path_ignored_filename_parameter", strings.Replace(sharedPath, "\"devkit/\"+name",
			"\"devkit/ship-attempt.json\"", 1), wire, "исходного корня"},
		{"shared_path_filename_traversal", strings.Replace(sharedPath, "deployJournalPath(root, \"ship-attempt.json\")",
			"deployJournalPath(root, \"../ship-attempt.json\")", 1), wire, "исходного корня"},
		{"shared_path_prefix_traversal", strings.Replace(sharedPath, "\"devkit/\"+name", "\"../devkit/\"+name", 1),
			wire, "исходного корня"},
		{"shared_path_absolute_prefix", strings.Replace(sharedPath, "\"devkit/\"+name", "\"/devkit/\"+name", 1),
			wire, "исходного корня"},
		{"shared_path_changed_basename", strings.Replace(sharedPath, "\"devkit/\"+name", "\"devkit-\"+name", 1),
			wire, "исходного корня"},
		{"shared_path_ignored_git_error", strings.Replace(sharedPath, "return \"\", err", "return \"\", nil", 1),
			wire, "исходного корня"},
		{"shared_path_wrong_result", strings.Replace(sharedPath, "return p, nil", "return root, nil", 1),
			wire, "исходного корня"},
		{"wrong_forwarded_path", strings.Replace(fixture, forward, "return writeDeployJournal(filepath.Dir(p), a)", 1),
			strings.Replace(wire, `"argument":"p"`, `"argument":"filepath.Dir(p)"`, 1), "исходный путь назначения"},
		{"wrong_forwarded_record", strings.Replace(fixture, forward, "return writeDeployJournal(p, deployAttempt{})", 1),
			strings.Replace(wire, `"argument":"a"`, `"argument":"deployAttempt{}"`, 1), "исходный параметр"},
		{"wrong_written_bytes", strings.Replace(fixture, "f.Write(data)", "f.Write(append(data[:0], destination...))", 1),
			wire, "те же байты"},
		{"wrong_rename_path", strings.Replace(fixture, "Rename(f.Name(), destination)", "Rename(f.Name(), dir)", 1),
			wire, "исходный путь назначения"},
		{"ignored_helper_error", strings.Replace(fixture, forward, "_ = writeDeployJournal(p, a); return nil", 1),
			strings.Replace(wire, "@return writeDeployJournal", "@_ = writeDeployJournal", 1), "один возвращаемый вызов"},
		{"ignored_path_error", strings.Replace(fixture, "if err != nil {\n\t\treturn err", "if err != nil {\n\t\treturn nil", 1),
			wire, "путь назначения с проверкой ошибки"},
		{"foreign_callee", strings.Replace(fixture, forward, "return delegate.writeDeployJournal(p, a)", 1) + `
type foreignWriter struct{}
var delegate foreignWriter
func (foreignWriter) writeDeployJournal(destination string, payload deployAttempt) error { return nil }
`, strings.Replace(wire, "@return writeDeployJournal", "@return delegate.writeDeployJournal", 1), "вызов объявленной функции"},
		{"missing_file_sync", strings.Replace(fixture, "f.Sync()", "f.Chmod(0600)", 1), wire, "того же временного файла"},
		{"missing_directory_sync", strings.Replace(fixture, "return d.Sync()", "return nil", 1), wire, "тот же каталог"},
		{"unproven_concrete_type", strings.Replace(anyPayload, "a deployAttempt", "a any", 1),
			wire, "стандартной сериализацией"},
		{"variadic_payload", strings.Replace(anyPayload, "payload any", "payload ...any", 1),
			wire, "проверенного помощника"},
		{"wrong_payload_at", fixture, strings.Replace(wire, `"payload_at":"@func saveAttempt"`,
			`"payload_at":"@func writeDeployJournal"`, 1), "исходный параметр"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, tc.code)
			e := namingWire(t, tc.proof, at)
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), tc.want)
		})
	}

	t.Run("local_replacement", func(t *testing.T) {
		code := strings.Replace(nestedPayload, "Items []item", "Items []journal.Item", 1)
		code = strings.Replace(code, "\"encoding/json\"", "\"encoding/json\"\n\"example.org/types/journal\"", 1)
		source, at := nameCurrentProofFixture(t, code)
		add := func(path, body string) {
			t.Helper()
			write(t, filepath.Join(source.root, path), body)
			source.names[path] = true
		}
		add("go.mod", "module example.org/writer\n\nrequire example.org/types v0.0.0\nreplace example.org/types => ./types\n")
		add("types/go.mod", "module example.org/types\n")
		const definition = "package journal\nimport \"time\"\ntype Item struct { Key string; At time.Time }\n"
		add("types/journal/item.go", definition)
		e := namingWire(t, wire, at)
		verify := func(want string) {
			t.Helper()
			source.cache = map[string][]string{}
			assertTargetCheck(t, checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source), want)
		}
		verify("")
		add("types/journal/item.go", definition+"func (*Item) MarshalText() ([]byte, error) { return nil, nil }\n")
		verify("стандартной сериализацией")
		add("types/journal/item.go", definition)
		add("go.mod", "module example.org/writer\n\nrequire example.org/types v0.0.0\n")
		verify("стандартной сериализацией")
	})

	t.Run("other_file", func(t *testing.T) {
		caller := entry + forward + "\n}\n"
		caller = strings.Replace(caller, "\t\"encoding/json\"\n\t\"os\"\n", "", 1)
		helper := `package sample
import (
	"encoding/json"
	"os"
	"path/filepath"
)
func writeDeployJournal(destination string, payload any) error {
	` + writer
		source, callerAt := nameCurrentProofFixture(t, caller)
		write(t, filepath.Join(source.root, "journal.go"), helper)
		source.names["journal.go"] = true
		at := func(text string) string {
			if index := strings.Index(helper, text); index >= 0 {
				return "journal.go:" + strconv.Itoa(1+strings.Count(helper[:index], "\n"))
			}
			return callerAt(text)
		}
		e := namingWire(t, wire, at)
		assertTargetCheck(t, checkNameEntry(e, callerAt("func saveAttempt"), []string{"Save", "Attempt"}, source), "")
	})
}
