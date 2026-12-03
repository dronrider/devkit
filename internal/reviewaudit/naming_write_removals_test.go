package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameJoinedFileRemovals(t *testing.T) {
	const fixture = `package sample
import (
 "errors"
 "os"
 "path/filepath"
)
func drop(root, id, otherRoot, otherID string) error {
 if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) { return nil }
 return errors.Join(erase(ownerPath(root, id)), erase(pendingPath(root, id)))
}
func ownerPath(root, id string) string { return filepath.Join(root, "owners", id+".json") }
func pendingPath(root, id string) string { return filepath.Join(root, "pending", id+".json") }
func erase(path string) error {
 err := os.Remove(path)
 if errors.Is(err, os.ErrNotExist) { return nil }
 return err
}
`
	const wire = `{
 "check":"writes","result":"checked",
 "object_comparison":{"expected":["drop"],"actual":"id","actual_at":"@return errors.Join",
  "proof":{"expression":"errors.Join(erase(ownerPath(root, id)),erase(pendingPath(root, id)))","words":[
   {"word":"drop","role":"context","fact":{"location":"@return errors.Join",
    "quote":"erase(ownerPath(root, id))","value":"erase(ownerPath(root, id))","text":"Удаление записи."}}]}},
 "write_evidence":{"word":"drop","target":"id",
  "value":"errors.Join(erase(ownerPath(root, id)),erase(pendingPath(root, id)))","write_at":"@return errors.Join",
  "file":{"role":"destination","removals":[
   {"call":"erase(ownerPath(root, id))","declaration":"@func erase","write_at":"@os.Remove","path_declaration":"@func ownerPath"},
   {"call":"erase(pendingPath(root, id))","declaration":"@func erase","write_at":"@os.Remove","path_declaration":"@func pendingPath"}]}}
}`
	for _, tc := range []struct {
		name, code, proof, want string
	}{
		{name: "joined"},
		{"tautological_exit", strings.Replace(fixture, " return errors.Join", " if id == id { return nil }\n return errors.Join", 1), wire, "до удаления"},
		{"restricted_to_collapsing_key", strings.Replace(fixture, " return errors.Join", " if id != \"../same\" { return nil }\n return errors.Join", 1), wire, "до удаления"},

		{"different_key", strings.Replace(fixture, "pendingPath(root, id))", "pendingPath(root, otherID))", 1), strings.ReplaceAll(wire, "pendingPath(root, id))", "pendingPath(root, otherID))"), "логический ключ"},
		{"wrong_prefix", strings.Replace(fixture, "pendingPath(root, id))", "pendingPath(otherRoot, id))", 1), strings.ReplaceAll(wire, "pendingPath(root, id))", "pendingPath(otherRoot, id))"), "общий корень"},
		{"same_path", strings.Replace(fixture, `"pending"`, `"owners"`, 1), wire, "разные каталоги"},
		{"same_path_case", strings.Replace(fixture, `"pending"`, `"Owners"`, 1), wire, "разные каталоги"},
		{"second_call_omitted", strings.Replace(fixture, ", erase(pendingPath(root, id))", "", 1), strings.ReplaceAll(wire, ",erase(pendingPath(root, id))", ""), "число удалений"},
		{"second_call_faked", fixture, strings.Replace(wire, `"path_declaration":"@func pendingPath"`, `"path_declaration":"@func ownerPath"`, 1), "построитель пути"},
		{"different_removal_path", strings.Replace(fixture, "os.Remove(path)", "os.Remove(other)", 1), wire, "фактическое удаление"},
		{"shadowed_remove", strings.Replace(fixture, "err := os.Remove", "os := localOS{}\n err := os.Remove", 1), wire, "фактическое удаление"},
		{"shadowed_wrapper", strings.Replace(fixture, " return errors.Join", " erase := fakeRemove\n return errors.Join", 1), wire, "функцию удаления"},
		{"shadowed_join", strings.Replace(fixture, " return errors.Join", " errors := localErrors{}\n return errors.Join", 1), wire, "возврат errors.Join"},
		{"inert_path", strings.Replace(fixture, `filepath.Join(root, "pending", id+".json")`, `filepath.Join(root, "pending", "id.json")`, 1), wire, "построитель пути"},
		{"unreachable_join", strings.Replace(fixture, " return errors.Join", " return nil\n return errors.Join", 1), wire, "возврат errors.Join"},
		{"config_substituted", strings.Replace(fixture, " return errors.Join", " id = \"other\"\n return errors.Join", 1), wire, "логический ключ"},
		{"config_alias", strings.Replace(fixture, " return errors.Join", " alias := &id\n *alias = \"other\"\n return errors.Join", 1), wire, "логический ключ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, proof := tc.code, tc.proof
			if tc.name == "joined" {
				code, proof = fixture, wire
			}
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, proof, at)
			assertTargetCheck(t, checkNameEntry(e, at("func drop"), []string{"drop"}, source), tc.want)
		})
	}
}
