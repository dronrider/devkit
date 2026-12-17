package reviewaudit

import (
	"path/filepath"
	"strings"
	"testing"
)

const journalSyncFile = `	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
`
const journalCloseFile = `	if err = f.Close(); err != nil {
		return err
	}
`
const journalRenameFile = `	if err = os.Rename(f.Name(), p); err != nil {
		return err
	}
`

const journalFixture = `package sample

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type deployAttempt struct {
	ID string
}

func attemptPath(root string) (string, error) {
	return filepath.Join(root, "ship-attempt.json"), nil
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
` + journalSyncFile + journalCloseFile + journalRenameFile + `	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
`

const journalProof = `{
 "check":"writes","result":"checked",
 "object_comparison":{"expected":["Attempt"],"actual":"a","actual_at":"@data, err := json.Marshal",
  "proof":{"expression":"json.Marshal(a)","words":[
   {"word":"Attempt","role":"object","fact":{"location":"@data, err := json.Marshal",
    "quote":"json.Marshal(a)","value":"a","text":"Serializes the supplied deploy attempt."}}]}},
 "write_evidence":{"word":"Attempt","target":"p","value":"data","write_at":"@if err = os.Rename",
  "file":{"path":"p","role":"content","payload_at":"@func saveAttempt","temporary_at":"@f, err := os.CreateTemp",
          "encode_at":"@data, err := json.Marshal"}}
}`

func journalInput(code, parameterType string) (string, string) {
	wire := journalProof
	if parameterType != "" {
		code = strings.Replace(code, "data, err := json.Marshal(a)", `return writeDeployJournal(p, a)
}

func writeDeployJournal(p string, value `+parameterType+`) error {
	data, err := json.Marshal(value)`, 1)
		wire = strings.NewReplacer(
			`"actual":"a"`, `"actual":"value"`,
			`json.Marshal(a)`, `json.Marshal(value)`,
			`"value":"a"`, `"value":"value"`,
			`"payload_at":"@func saveAttempt"`, `"payload_at":"@func writeDeployJournal"`,
			`"file":`, `"calls":[{"at":"@return writeDeployJournal","declaration":"@func writeDeployJournal",
                          "bindings":[{"parameter":"p","argument":"p"},{"parameter":"value","argument":"a"}]}],
   "file":`,
		).Replace(wire)
	}
	return code, wire
}

func checkJournalProof(t *testing.T, code, wire string) error {
	t.Helper()
	source, at := nameCurrentProofFixture(t, code)
	evidence := namingWire(t, wire, at)
	return checkNameEntry(evidence, at("func saveAttempt"), []string{"Save", "Attempt"}, source)
}

func checkJournalFixture(t *testing.T, code, parameterType string) error {
	t.Helper()
	code, wire := journalInput(code, parameterType)
	return checkJournalProof(t, code, wire)
}

func TestJournalReproControls(t *testing.T) {
	t.Run("direct_positive", func(t *testing.T) {
		assertTargetCheck(t, checkJournalFixture(t, journalFixture, ""), "")
	})
	controls := []struct {
		name        string
		old         string
		changed     string
		directError string
	}{
		{"wrong_bytes", "f.Write(data)", "f.Write([]byte(p))", "те же байты"},
		{"wrong_destination", "os.Rename(f.Name(), p)", `os.Rename(f.Name(), filepath.Join(dir, "foreign.json"))`, "исходный путь"},
		{"missing_file_sync", "f.Sync()", "f.Chmod(0600)", "того же временного файла"},
		{"rename_before_file_sync", journalSyncFile + journalCloseFile + journalRenameFile, journalRenameFile + journalSyncFile + journalCloseFile, "того же временного файла"},
		{"ignored_rename_error", "os.Rename(f.Name(), p); err != nil", "os.Rename(f.Name(), p); err == nil", "исходный путь"},
		{"missing_directory_sync", "return d.Sync()", "return nil", "тот же каталог"},
	}
	for _, control := range controls {
		t.Run(control.name, func(t *testing.T) {
			changed := strings.Replace(journalFixture, control.old, control.changed, 1)
			if changed == journalFixture {
				t.Fatal("negative fixture change was not applied")
			}
			t.Run("direct", func(t *testing.T) {
				assertTargetCheck(t, checkJournalFixture(t, changed, ""), control.directError)
			})
			t.Run("shared", func(t *testing.T) {
				if err := checkJournalFixture(t, changed, "any"); err == nil {
					t.Fatal("invalid shared journal write was accepted")
				} else {
					t.Logf("shared control rejected: %v", err)
				}
			})
		})
	}

	t.Run("wrong_wrapper_binding", func(t *testing.T) {
		for _, call := range []string{
			`return writeDeployJournal(p, deployAttempt{ID: "other"})`,
			`return writeDeployJournal(filepath.Join(root, "other.json"), a)`,
		} {
			code, wire := journalInput(journalFixture, "any")
			code = strings.Replace(code, "return writeDeployJournal(p, a)", call, 1)
			if err := checkJournalProof(t, code, wire); err == nil {
				t.Fatalf("the original binding proof was accepted for %s", call)
			} else {
				t.Logf("incorrect binding rejected: %v", err)
			}
		}
	})
}

func TestJournalReproShared(t *testing.T) {
	t.Run("typed_helper", func(t *testing.T) {
		assertTargetCheck(t, checkJournalFixture(t, journalFixture, "deployAttempt"), "")
	})
	t.Run("generic_helper", func(t *testing.T) {
		assertTargetCheck(t, checkJournalFixture(t, journalFixture, "any"), "")
	})
}

func TestJournalSharedRejectsLostProvenance(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"ignored_error", "return writeDeployJournal(p, a)", "if writeDeployJournal(p, a) != nil { return nil }\n return writeDeployJournal(p, a)"},
		{"untyped_argument", "a deployAttempt", "a any"},
		{"wrapper_changes_payload", "return writeDeployJournal(p, a)", "a = deployAttempt{}\n return writeDeployJournal(p, a)"},
		{"wrapper_changes_path", "return writeDeployJournal(p, a)", "p = root\n return writeDeployJournal(p, a)"},
		{"helper_changes_payload", "data, err := json.Marshal(value)", "value = deployAttempt{}\n data, err := json.Marshal(value)"},
		{"helper_changes_path", "dir := filepath.Dir(p)", "p = \"other\"\n dir := filepath.Dir(p)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, wire := journalInput(journalFixture, "any")
			changed := strings.Replace(code, tc.old, tc.replacement, 1)
			if changed == code {
				t.Fatal("fixture change was not applied")
			}
			if err := checkJournalProof(t, changed, wire); err == nil {
				t.Fatal("invalid shared journal write was accepted")
			}
		})
	}
}

func TestJournalSharedGitPath(t *testing.T) {
	code, wire := journalInput(journalFixture, "any")
	code = strings.Replace(code, `return filepath.Join(root, "ship-attempt.json"), nil`, `return deployJournalPath(root, "ship-attempt.json")
}

func deployJournalPath(root, name string) (string, error) {
	p, err := git(root, "rev-parse", "--git-path", "devkit/"+name)
	if err != nil { return "", err }
	if !filepath.IsAbs(p) { p = filepath.Join(root, p) }
	return p, nil
}

func git(root string, args ...string) (string, error) {
	limit, err := gitrun.Timeout()
	if err != nil { return "", err }
	return gitrun.Run(root, args, limit)`, 1)
	code = strings.Replace(code, `"path/filepath"`, `"path/filepath"
 "github.com/dronrider/devkit/internal/gitrun"`, 1)
	assertTargetCheck(t, checkJournalProof(t, code, wire), "")
	bad := strings.Replace(code, `"ship-attempt.json"`, `"../other.json"`, 1)
	if err := checkJournalProof(t, bad, wire); err == nil {
		t.Fatal("unsafe journal path was accepted")
	}
}

func TestJournalReproNestedPayloadLimit(t *testing.T) {
	nested := strings.Replace(journalFixture, "ID string", "ID string\n Commit *struct{SHA string}", 1)
	assertTargetCheck(t, checkJournalFixture(t, nested, ""), "")
}

func TestJournalNestedPayloadSafety(t *testing.T) {
	for _, tc := range []struct {
		name, fields, declarations string
		valid                      bool
	}{
		{"named_pointer_slice", "Commit *commit", "type commit struct { Items []change }\ntype change struct { Path string; Data []byte }", true},
		{"cycle", "Next *deployAttempt", "", false},
		{"indirect_cycle", "Next *next", "type next struct { Back *deployAttempt }", false},
		{"unknown", "Value missingType", "", false},
		{"interface", "Value any", "", false},
		{"channel", "Value chan int", "", false},
		{"float", "Value []float64", "", false},
		{"custom_json", "Value nested", "type nested struct { Text string }\nfunc (nested) MarshalJSON() ([]byte, error) { return nil, nil }", false},
		{"custom_text", "Value *nested", "type nested struct { Text string }\nfunc (*nested) MarshalText() ([]byte, error) { return nil, nil }", false},
		{"nested_custom_json", "Value nested", "type nested struct { Part other }\ntype other struct { Text string }\nfunc (other) MarshalJSON() ([]byte, error) { return nil, nil }", false},
		{"duplicate_key", "Value nested", "type nested struct { A string `json:\"x\"`; B string `json:\"x\"` }", false},
		{"local_time", "Value Time", "type Time struct { Text string }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(journalFixture, "ID string", "ID string\n"+tc.fields, 1) + "\n" + tc.declarations
			for _, helper := range []string{"", "any"} {
				err := checkJournalFixture(t, code, helper)
				if (err == nil) != tc.valid {
					t.Fatalf("helper %q: valid=%v, error=%v", helper, tc.valid, err)
				}
			}
		})
	}
}

func TestJournalImportedPayloadSafety(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"struct", `package record; type Change struct { Name string; Data []byte }`, true},
		{"custom_json", `package record; type Change struct { Name string }; func (Change) MarshalJSON() ([]byte, error) { return nil, nil }`, false},
		{"cycle", `package record; type Change struct { Next *Change }`, false},
		{"unknown", `package record; type Change struct { Value Missing }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(journalFixture, `"path/filepath"`, `"path/filepath"; "example.test/project/record"`, 1)
			code = strings.Replace(code, "ID string", "ID string\n Changes []record.Change", 1)
			code, wire := journalInput(code, "any")
			source, at := nameCurrentProofFixture(t, code)
			write(t, filepath.Join(source.root, "go.mod"), "module example.test/project\n\ngo 1.26\n")
			write(t, filepath.Join(source.root, "record", "record.go"), tc.source)
			source.names["go.mod"] = true
			source.names["record/record.go"] = true
			e := namingWire(t, wire, at)
			err := checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}

func TestJournalHelperAllCallers(t *testing.T) {
	code, wire := journalInput(journalFixture, "any")
	wire = strings.Replace(wire, `"declaration":"@func writeDeployJournal"`, `"declaration":"@func saveAttempt"`, 1)
	check := func(t *testing.T, input, evidence string) error {
		t.Helper()
		source, at := nameCurrentProofFixture(t, input)
		e := namingWire(t, evidence, at)
		g := newQueryGoSource(source)
		fn, err := g.declaration(at("func writeDeployJournal"))
		if err != nil {
			t.Fatal(err)
		}
		return g.checkNameDurableJSON(e, fn)
	}
	if err := check(t, code, wire); err != nil {
		t.Fatalf("valid helper: %v", err)
	}
	second := `
type journalAttempt struct { ID string }
func journalAttemptPath(root string) (string, error) { return filepath.Join(root, "journal-attempt.json"), nil }
func saveJournalAttempt(root string, b journalAttempt) error {
 p, err := journalAttemptPath(root)
 if err != nil { return err }
 return writeDeployJournal(p, b)
}
`
	withSecond := code + second
	twoCalls := strings.Replace(wire, `]}],
   "file":`, `]},{"at":"@return writeDeployJournal(p, b)","declaration":"@func saveJournalAttempt","bindings":[{"parameter":"p","argument":"p"},{"parameter":"value","argument":"b"}]}],
   "file":`, 1)
	if twoCalls == wire {
		t.Fatal("second call was not added to proof")
	}
	if err := check(t, withSecond, twoCalls); err != nil {
		t.Fatalf("two valid callers: %v", err)
	}
	if err := check(t, withSecond, wire); err == nil {
		t.Fatal("proof missing a valid caller was accepted")
	}
	for _, tc := range []struct{ name, code, wire string }{
		{"missing_caller", code + "\nfunc indirect(root string, a deployAttempt) error { return writeDeployJournal(root, a) }\n", wire},
		{"function_value", code + "\nvar alias = writeDeployJournal\n", wire},
		{"closure", code + "\nvar alias = func(p string, a deployAttempt) error { return writeDeployJournal(p, a) }\n", wire},
		{"binding", code, strings.Replace(wire, `"argument":"a"`, `"argument":"root"`, 1)},
		{"wrong_path", strings.Replace(code, "return writeDeployJournal(p, a)", "return writeDeployJournal(root, a)", 1), strings.Replace(wire, `"argument":"p"`, `"argument":"root"`, 1)},
		{"wrong_data", strings.Replace(code, "return writeDeployJournal(p, a)", "return writeDeployJournal(p, deployAttempt{})", 1), strings.Replace(wire, `"argument":"a"`, `"argument":"deployAttempt{}"`, 1)},
		{"lost_error", strings.Replace(code, "return writeDeployJournal(p, a)", "if writeDeployJournal(p, a) != nil { return nil }; return writeDeployJournal(p, a)", 1), wire},
		{"unknown_type", strings.Replace(code, "a deployAttempt", "a any", 1), wire},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := check(t, tc.code, tc.wire); err == nil {
				t.Fatal("неподтверждённый вызов принят")
			}
		})
	}
}

func TestJournalStandardTimeIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, field, definition string
		fake, valid             bool
	}{
		{"standard", "When time.Time", "", false, true},
		{"defined_type", "When OtherTime", "type OtherTime time.Time", false, false},
		{"fake_package", "When time.Time", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(journalFixture, `"path/filepath"`, `"path/filepath"; "time"`, 1)
			code = strings.Replace(code, "ID string", "ID string\n"+tc.field, 1) + "\n" + tc.definition
			code, wire := journalInput(code, "any")
			source, at := nameCurrentProofFixture(t, code)
			mod := "module example.test/project\n\ngo 1.26\n"
			if tc.fake {
				mod += "replace time => ./fake\n"
				write(t, filepath.Join(source.root, "fake", "go.mod"), "module time\n\ngo 1.26\n")
				write(t, filepath.Join(source.root, "fake", "time.go"), "package time\ntype Time struct { Name string }\n")
				source.names["fake/go.mod"], source.names["fake/time.go"] = true, true
			}
			write(t, filepath.Join(source.root, "go.mod"), mod)
			source.names["go.mod"] = true
			e := namingWire(t, wire, at)
			err := checkNameEntry(e, at("func saveAttempt"), []string{"Save", "Attempt"}, source)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}

func TestJournalHelperFindsOtherFiles(t *testing.T) {
	for _, extra := range []string{
		"package sample\nvar savedWriter = writeDeployJournal\n",
		"package sample\nfunc extra(p string, a deployAttempt) error { return writeDeployJournal(p, a) }\n",
	} {
		code, wire := journalInput(journalFixture, "any")
		wire = strings.Replace(wire, `"declaration":"@func writeDeployJournal"`, `"declaration":"@func saveAttempt"`, 1)
		source, at := nameCurrentProofFixture(t, code)
		write(t, filepath.Join(source.root, "extra.go"), extra)
		source.names["extra.go"] = true
		e := namingWire(t, wire, at)
		g := newQueryGoSource(source)
		fn, err := g.declaration(at("func writeDeployJournal"))
		if err != nil {
			t.Fatal(err)
		}
		if err := g.checkNameDurableJSON(e, fn); err == nil {
			t.Fatalf("неподтверждённая ссылка из другого файла принята: %s", extra)
		}
	}
}
