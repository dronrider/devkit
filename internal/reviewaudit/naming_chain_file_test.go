package reviewaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNameFileWriteChainResolvesReachableImport(t *testing.T) {
	const caller = `package caller
import records "example.org/storage/records"
func enter(root, key string) error {
 if root != "" {
  if err := records.Drop(root, key); err != nil { return err }
 }
 return nil
}
`
	const callee = `package records
func Drop(root, key string) error { return nil }
`
	const replacement = "replace example.org/storage => ../storage\n"

	for _, tc := range []struct {
		name, entry, module, key, want string
	}{
		{name: "if_init", entry: caller, module: replacement, key: "key"},
		{"different_import", strings.ReplaceAll(caller, "example.org", "other.org"), replacement, "key", "достижимый вызов"},
		{"missing_local_replace", caller, "", "key", "достижимый вызов"},
		{"replaced_with_other_source", caller, "replace example.org/storage => ../other\n", "key", "достижимый вызов"},
		{"shadowed_import", strings.Replace(caller, " if root != ", " records := other\n if root != ", 1), replacement, "key", "достижимый вызов"},
		{"constant_false_guard", strings.Replace(caller, `root != ""`, "false", 1), replacement, "key", "достижимый вызов"},
		{"hidden_closure", strings.Replace(caller, " if root != ", " _ = func() { if root != ", 1), replacement, "key", "достижимый вызов"},
		{"false_binding", caller, replacement, "root", "параметр key получает key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := tc.entry
			line := 5
			if tc.name == "shadowed_import" {
				line++
			}
			if tc.name == "hidden_closure" {
				entry = strings.Replace(entry, " }\n return nil", " } }\n return nil", 1)
			}
			root := t.TempDir()
			files, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { files.Close() })
			source := &evidenceSource{root: root, files: files, cache: map[string][]string{}, names: map[string]bool{}}
			for name, body := range map[string]string{
				"caller/go.mod":              "module example.org/caller\n" + tc.module,
				"caller/caller.go":           entry,
				"storage/go.mod":             "module example.org/storage\n",
				"storage/records/records.go": callee,
			} {
				write(t, filepath.Join(root, name), body)
				source.names[name] = true
			}
			g := newQueryGoSource(source)
			fn, err := g.declaration("caller/caller.go:3")
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = g.nameFileWriteChain(fn, []NameWriteCall{
				{At: nameRef(fn, line), Declaration: "storage/records/records.go:2",
					Bindings: []NameCallBinding{{Parameter: "root", Argument: "root"}, {Parameter: "key", Argument: tc.key}}},
			})
			assertTargetCheck(t, err, tc.want)
		})
	}
}
