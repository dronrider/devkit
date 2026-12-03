package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameAtomicJSONFileContent(t *testing.T) {
	const fixture = `package sample
import (
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
)
func WriteJSON(path, otherPath string, data, otherData any, other *os.File) error {
 f, err := os.CreateTemp(filepath.Dir(path), ".write-")
 if err != nil { return err }
 defer os.Remove(f.Name())
 err = json.NewEncoder(f).Encode(data)
 if err = errors.Join(err, f.Close()); err != nil { return err }
 return os.Rename(f.Name(), path)
}
`
	const wire = `{
 "check":"writes","result":"checked",
 "object_comparison":{"expected":["JSON"],"actual":"data","actual_at":"@err = json.NewEncoder",
  "proof":{"expression":"json.NewEncoder(f).Encode(data)","words":[
   {"word":"JSON","role":"format","fact":{"location":"@err = json.NewEncoder",
    "quote":"json.NewEncoder(f).Encode(data)","value":"json.NewEncoder(f)","text":"Кодирование JSON."}}]}},
 "write_evidence":{"word":"JSON","target":"path","value":"data","write_at":"@return os.Rename",
  "file":{"path":"path","role":"content","temporary_at":"@os.CreateTemp","encode_at":"@err = json.NewEncoder"}}
}`
	for _, tc := range []struct {
		name, old, replacement, want string
	}{
		{name: "atomic_json"},
		{"invalid_directory_pattern", `".write-"`, `"invalid/prefix"`, "шаблон имени"},
		{"missing_cleanup", "defer os.Remove(f.Name())", "", "удаление"},

		{"different_directory", "filepath.Dir(path)", "filepath.Dir(otherPath)", "временный файл"},
		{"different_format", "\"encoding/json\"", "json \"example.org/json\"", "кодирование JSON"},
		{"different_descriptor", "json.NewEncoder(f)", "json.NewEncoder(other)", "кодирование JSON"},
		{"different_payload", "Encode(data)", "Encode(otherData)", "выражение кодирования"},
		{"ignored_encoding_error", "errors.Join(err, f.Close())", "errors.Join(nil, f.Close())", "ошибки кодирования"},
		{"inverted_error_guard", "; err != nil", "; err == nil", "ошибки кодирования"},
		{"ignored_close_error", "errors.Join(err, f.Close())", "errors.Join(err, other.Close())", "ошибки кодирования"},
		{"unguarded_rename", "; err != nil { return err }", "; err != nil { _ = err }", "ошибки кодирования"},
		{"wrong_destination", "Rename(f.Name(), path)", "Rename(f.Name(), otherPath)", "замену назначения"},
		{"wrong_source", "Rename(f.Name(), path)", "Rename(other.Name(), path)", "замену назначения"},
		{"unreachable_rename", "return os.Rename", "return nil\n return os.Rename", "замену назначения"},
		{"substituted_descriptor", "defer os.Remove(f.Name())", "f = other\n defer os.Remove(f.Name())", "до кодирования JSON"},
		{"premature_remove", "defer os.Remove", "os.Remove", "до кодирования JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixture
			proof := wire
			if tc.old != "" {
				code = strings.Replace(code, tc.old, tc.replacement, 1)
			}
			if tc.name == "different_payload" {
				code = strings.Replace(code, tc.replacement, tc.replacement+" // data", 1)
			}
			if tc.name == "different_payload" || tc.name == "different_descriptor" {
				proof = strings.ReplaceAll(proof, tc.old, tc.replacement)
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, proof, at)
			assertTargetCheck(t, checkNameEntry(e, at("func WriteJSON"), []string{"Write", "JSON"}, source), tc.want)
		})
	}
}
