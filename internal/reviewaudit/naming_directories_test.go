package reviewaudit

import (
	"strings"
	"testing"
)

func TestDirectorySet(t *testing.T) {
	const body = `package sample
import "os"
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
`
	const path = "filepath.Join(s.Root, leaf)"
	const call = "os.MkdirAll(" + path + ", 0o700)"
	for _, tc := range []struct{ name, before, after, want string }{
		{"both_directories", "", "", ""},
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
					File: &NameFileWrite{Path: path, Role: "directory_set", Directories: []string{"owners", "pending"}}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func (s Store) prepare"), []string{word}, source), tc.want)
		})
	}
}
