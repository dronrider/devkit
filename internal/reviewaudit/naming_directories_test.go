package reviewaudit

import (
	"strings"
	"testing"
)

func TestDirectorySet(t *testing.T) {
	const body = `package sample
import "os"
import "errors"
import "path/filepath"
type Store struct { Root string }
func (s Store) prepare() error {
 for _, leaf := range []string{"owners", "pending"} {
  if err := os.MkdirAll(filepath.Join(s.Root, leaf), 0o700); err != nil {
   return err
  }
 }
 return nil
}
func (store Store) open() error {
 if err := store.prepare(); err != nil { return err }
 result := inspect(store.Root)
 return result
}
func inspect(root string) error {
 for _, dir := range []string{root,filepath.Join(root, "owners"), filepath.Join(root, "pending")} {
  fi, err := os.Lstat(dir)
  if err != nil { return err }
  if !fi.IsDir() || fi.Mode().Perm() != 0o700 { return errors.New("wrong directory") }
 }
 return nil
}
`
	const path = "filepath.Join(s.Root, leaf)"
	const call = "os.MkdirAll(" + path + ", 0o700)"
	for _, tc := range []struct{ name, before, after, want string }{
		{"both_directories", "", "", ""},
		{"skipped_observation", "for _, dir :=", "if true { return nil }\n for _, dir :=", "проход потребителя"},
		{"observer_reassigned_root", "for _, dir :=", `root = filepath.Join(root,"other")
 for _, dir :=`, "проход потребителя"},
		{"ignored_observer_error", "return result", "return nil", "ошибку наблюдения"},
		{"observer_uses_different_root", "inspect(store.Root)", "inspect(other.Root)", "тот же корень"},
		{"observer_misses_a_directory", `filepath.Join(root, "pending")`, `filepath.Join(root, "lost")`, "наблюдаемый каталог"},
		{"observation_fails", "fi.Mode().Perm() != 0o700", "fi.Mode().Perm() != 0o777", "тип и права"},
		{"reject_without_error", `return errors.New("wrong directory")`, "return nil", "тип и права"},
		{"incomplete_list", `"owners", "pending"`, `"pending"`, "список каталогов"},
		{"wrong_leaf", `"owners"`, `"other"`, "имя каталога"},
		{"ignored_error", "return err", "return nil", "ту же ошибку"},
		{"wrong_mode", "0o700", "0o777", "полным вызовом"},
		{"early_return", "for _, leaf", "return nil\n for _, leaf", "цикл создания"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := body
			if tc.before != "" {
				code = strings.Replace(code, tc.before, tc.after, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			word := "prepare"
			writeAt := at("if err := os.MkdirAll")
			e := Evidence{Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: path, ActualAt: writeAt,
					Proof: &NameObjectProof{Expression: call, Words: []NameProofWord{{Word: word, Role: "context", Fact: ReviewFact{
						Location: writeAt, Quote: "os.MkdirAll", Value: "os.MkdirAll", Text: "Создаёт каталоги из списка до открытия состояния."}}}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: path, Value: call, WriteAt: writeAt,
					File: &NameFileWrite{Path: path, Role: "directory_set", Directories: []string{"owners", "pending"}, Observer: &NameDirectoryObserver{Caller: at("func (store Store) open"), PrepareAt: at("if err := store.prepare"), CallAt: at("result :="), Declaration: at("func inspect"), ReadAt: at("os.Lstat")}}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func (s Store) prepare"), []string{word}, source), tc.want)
		})
	}
}
