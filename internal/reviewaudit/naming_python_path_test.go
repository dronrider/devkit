package reviewaudit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPythonFixtureWriteReadback(t *testing.T) {
	const caller = `import unittest
from pathlib import Path
import parser

class Case(unittest.TestCase):
    def setUp(self):
        self.root = Path("example")

    def test_reader(self):
        filename = self.root / "sub" / "one.log"
        for text, expected in (("first", b"first"), ("second", b"second")):
            filename.write_text(text)
            self.assertEqual(parser.read(self.root, "one"), expected)
`
	const reader = `def read(root, key):
    with (root / "sub" / (key + ".log")).open("rb") as stream:
        return stream.read()
`
	for _, tc := range []struct {
		name, from, to, diagnostic string
	}{
		{name: "same path"},
		{"guard inside open", "        return stream.read()", "        if 1 == 1:\n            return b'first'\n        return stream.read()", "ветка до чтения"},
		{"skip to end", "        return stream.read()", "        stream.seek(0, 2)\n        return stream.read()", "положение"},

		{"setup exits", "        self.root = ", "        return\n        self.root = ", "завершение setUp"},
		{"module lifecycle skips", "    def setUp(self):", "    @classmethod\n    def setUpClass(cls):\n        raise unittest.SkipTest('skip')\n    def setUp(self):", "механизм запуска"},
		{"invalid path keyword", `Path("example")`, `Path("example", **other)`, "аргументы pathlib"},
		{"early conditional result", "    with (root", "    if 1 == 1:\n        return b'first'\n    with (root", "до открытия"},
		{"ignores read", "        return stream.read()", "        stream.read()\n        return b'first'", "не передано"},

		{"other argument", `parser.read(self.root, "one")`, `parser.read(self.root, "two")`, "пути записи и чтения"},
		{"other suffix", `key + ".log"`, `key + ".bak"`, "пути записи и чтения"},
		{"other content", `write_text(text)`, `write_text(expected)`, "значение"},
		{"other stream", `return stream.read()`, `return fallback.read()`, "чтени"},
		{"empty cases", `(("first", b"first"), ("second", b"second"))`, `()`, "вход в цикл"},
		{"rewritten reader", "        filename = ", "        parser.read = lambda *args: None\n        filename = ", "атрибут импортированного"},
		{"generator", "        return stream.read()", "        yield 1\n        return stream.read()", "генератор"},
		{"wrong path type", `Path("example")`, `Unknown("example")`, "импорт"},
		{"rebound root", `with (root / `, "root = alternative\n    with (root / ", "пути записи и чтения"},
		{"conditional write", "            filename.write_text", "            if False:\n                filename.write_text", "теле теста"},
		{"return before write", "        for text,", "        return\n        for text,", "до write_text"},
		{"replace after writing", "            self.assertEqual", "            filename.unlink()\n            self.assertEqual", "после записи"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry, store := caller, reader
			if tc.from != "" {
				if strings.Contains(entry, tc.from) {
					entry = strings.Replace(entry, tc.from, tc.to, 1)
				} else if strings.Contains(store, tc.from) {
					store = strings.Replace(store, tc.from, tc.to, 1)
				} else {
					t.Fatal("нет фрагмента для проверки")
				}
			}
			root := t.TempDir()
			write(t, filepath.Join(root, "sample_test.py"), entry)
			write(t, filepath.Join(root, "parser.py"), store)
			files, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			src := &evidenceSource{root: root, files: files, cache: map[string][]string{},
				names: map[string]bool{"sample_test.py": true, "parser.py": true}}
			decl := pythonStateLine(t, "sample_test.py", entry, "def test_reader(")
			writeAt := pythonStateLine(t, "sample_test.py", entry, "filename.write_text(")
			readAt := pythonStateLine(t, "parser.py", store, ".read()")
			const target = "filename.write_text(text)"
			words := []string{"test", "reader"}
			proof := &NameObjectProof{Expression: target}
			for _, word := range words {
				proof.Words = append(proof.Words, NameProofWord{Word: word, Role: "context", Fact: ReviewFact{
					Location: writeAt, Quote: "filename.write_text(", Value: "filename", Text: "Журнал для читающего теста."}})
			}
			word := "reader"
			e := Evidence{Object: decl + "#test_reader", Check: "writes", Result: "checked", Location: writeAt,
				ObjectComparison: &NameObjectComparison{Expected: words, Actual: "filename", ActualAt: writeAt, Proof: proof},
				WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: "text", WriteAt: writeAt,
					Python: &NamePythonWrite{Kind: "path_fixture", ReadAt: readAt, Read: "stream.read()"}}}
			assertTargetCheck(t, checkNameEntry(e, decl, words, src), tc.diagnostic)
		})
	}
}
