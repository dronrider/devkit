package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameRootRemoval(t *testing.T) {
	const deletion = "state.RemoveAll(entry.Name())"
	const fixture = `package sample
import (
 "errors"
 "io/fs"
 files "os"
 "path/filepath"
 "strconv"
 "strings"
 "syscall"
)
const (
 runPrefix = "run-"
 runMarker = ".runtime-run"
)
type service struct { State string }
type rootMock struct{}
func (rootMock) OpenRoot(string) (*files.Root, error) { return nil, nil }
var mock rootMock
func (s service) removeInterruptedRuns(other *files.Root, otherEntries []fs.DirEntry, otherEntry fs.DirEntry) error {
 state, err := files.OpenRoot(s.State)
 if err != nil { return err }
 defer state.Close()
 entries, err := fs.ReadDir(state.FS(), ".")
 if err != nil { return err }
 for _, entry := range entries {
  number, found := strings.CutPrefix(entry.Name(), runPrefix)
  if !entry.IsDir() || !found { continue }
  if _, err := strconv.ParseUint(number, 10, 32); err != nil { continue }
  marker, err := state.Lstat(filepath.Join(entry.Name(), runMarker))
  if errors.Is(err, files.ErrNotExist) { continue }
  if err != nil { return err }
  if !marker.Mode().IsRegular() || marker.Mode().Perm() != 0600 || marker.Size() != 0 ||
   marker.Sys().(*syscall.Stat_t).Uid != uint32(files.Geteuid()) { continue }
  if err := state.RemoveAll(entry.Name()); err != nil { return err }
 }
 return nil
}
`
	for _, tc := range []struct{ name, old, replacement, want string }{
		{name: "same_entry"},
		{name: "other_open", old: "files.OpenRoot(s.State)", replacement: "mock.OpenRoot(s.State)", want: "os.OpenRoot"},
		{name: "other_listing", old: "fs.ReadDir(state.FS()", replacement: "fs.ReadDir(other.FS()", want: "fs.ReadDir"},
		{name: "nested_listing", old: `state.FS(), "."`, replacement: `state.FS(), "nested"`, want: "fs.ReadDir"},
		{name: "other_entries", old: "range entries", replacement: "range otherEntries", want: "fs.ReadDir"},
		{name: "wrong_run_filter", old: "!entry.IsDir() || !found", replacement: "!entry.IsDir() && !found", want: "числовым суффиксом"},
		{name: "ignored_suffix_error", old: "err != nil { continue }", replacement: "err == nil { continue }", want: "числовым суффиксом"},
		{name: "other_marker_root", old: "state.Lstat", replacement: "other.Lstat", want: "Lstat"},
		{name: "other_marker_entry", old: "filepath.Join(entry.Name(), runMarker)", replacement: "filepath.Join(otherEntry.Name(), runMarker)", want: "путь маркера"},
		{name: "marker_outside_entry", old: `runMarker = ".runtime-run"`, replacement: `runMarker = "../marker"`, want: "путь маркера"},
		{name: "ignored_marker_error", old: "if errors.Is(err, files.ErrNotExist) { continue }", replacement: "if errors.Is(err, files.ErrNotExist) { return nil }", want: "Lstat"},
		{name: "permissive_mode", old: "Perm() != 0600", replacement: "Perm() != 0666", want: "режим"},
		{name: "nonempty_marker", old: "marker.Size() != 0", replacement: "marker.Size() != 1", want: "размер"},
		{name: "owner_bypass", old: "uint32(files.Geteuid())", replacement: "marker.Sys().(*syscall.Stat_t).Uid", want: "владельца"},
		{name: "other_deletion_root", old: deletion, replacement: "other.RemoveAll(entry.Name())", want: "из того же корня"},
		{name: "other_deletion_entry", old: deletion, replacement: "state.RemoveAll(otherEntry.Name())", want: "ту же запись"},
		{name: "rebound_entry", old: "if err := " + deletion, replacement: "entry = otherEntry\n  if err := " + deletion, want: "fs.ReadDir"},
		{name: "remove_error_swallowed", old: deletion + "; err != nil { return err }", replacement: deletion + "; err != nil { return nil }", want: "верните ошибку"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(fixture, tc.old, tc.replacement, 1)
			source, at := nameCurrentProofFixture(t, code)
			write := deletion
			if tc.old == deletion {
				write = tc.replacement
			}
			target := strings.TrimSuffix(strings.SplitN(write, "(", 2)[1], ")")
			writeAt := at(write)
			word := "Runs"
			cut := "strings.CutPrefix(entry.Name(), runPrefix)"
			words := []NameProofWord{
				{Word: "Interrupted", Role: "context", Fact: ReviewFact{Location: at("marker.Mode()"), Quote: "marker.Mode().IsRegular()", Value: "marker.Mode().IsRegular()", Text: "Требуется обычный файл-маркер."}},
				{Word: word, Role: "object", Fact: ReviewFact{Location: at(cut), Quote: cut, Value: cut, Text: "Имя записи начинается с префикса прогона."}},
			}
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"Interrupted", word}, Actual: target, ActualAt: writeAt,
					Proof: &NameObjectProof{Expression: write, Words: words}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: write, WriteAt: writeAt,
					File: &NameFileWrite{Path: target, Role: "destination"}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func (s service)"), []string{"remove", "Interrupted", word}, source), tc.want)
		})
	}
}
