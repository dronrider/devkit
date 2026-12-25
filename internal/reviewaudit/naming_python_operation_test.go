package reviewaudit

import (
	"strings"
	"testing"
)

func TestPythonPathOperation(t *testing.T) {
	const source = `import os
import stat
import tempfile
import unittest
from pathlib import Path

class Case(unittest.TestCase):
    def test_fifo(self):
        with tempfile.TemporaryDirectory() as work:
            bundle = Path(work) / "bundle.json"
            os.mkfifo(bundle)
            self.assertTrue(stat.S_ISFIFO(bundle.lstat().st_mode))
`
	for _, tc := range []struct {
		name, before, after, diagnostic string
	}{
		{name: "fifo"},
		{"other path", "bundle.lstat()", "unrelated.lstat()", "тот же объект"},
		{"wrong kind", "stat.S_ISFIFO", "stat.S_ISREG", "тот же объект"},
		{"no assertion", "self.assertTrue(stat.S_ISFIFO(bundle.lstat().st_mode))", "bool(stat.S_ISFIFO(bundle.lstat().st_mode))", "тот же объект"},
		{"unreachable write", "            os.mkfifo(bundle)", "            if False: os.mkfifo(bundle)", "соседние запись и чтение"},
		{"mutation before reading", "os.mkfifo(bundle)", "os.mkfifo(bundle); bundle.unlink()", "соседние запись и чтение"},
		{"other creation function", "os.mkfifo(bundle)", "bundle.touch()", "выражение не совпало"},
		{"another constructor", "Path(work)", "OtherPath(work)", "внутри временного каталога"},
		{"unsafe path", `"bundle.json"`, `"../bundle.json"`, "внутри временного каталога"},
		{"replaced stdlib module", "import os", "import not_os as os", "не подтверждён импорт os"},
		{"stdlib alias changed in another scope", "bundle.lstat().st_mode))",
			"bundle.lstat().st_mode))\n\ndef change_fifo():\n    import os as filesystem\n    filesystem.mkfifo = None",
			"изменяется объект импортированного модуля os"},
		{"environment through an alias", "bundle.lstat().st_mode))",
			"bundle.lstat().st_mode))\n\ndef change_environment():\n    import os as filesystem\n    filesystem.environ['DEVKIT_TEST'] = '1'", ""},
		{"replaced test lifecycle", "\n\nclass Case(unittest.TestCase):", "\nclass Case(unittest.TestCase):\n    def setUp(self): pass", "заменён механизм запуска теста"},
		{"generator", "bundle.lstat().st_mode))", "bundle.lstat().st_mode))\n            yield bundle", "обычный вход unittest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := source
			if tc.before != "" {
				body = strings.Replace(body, tc.before, tc.after, 1)
			}
			req := pythonStateWriteRequest{Kind: "path_operation", Symbol: "test_fifo", Source: body,
				Declaration: 8, WriteLine: 11, ReadLine: 12, Actual: "bundle",
				Expression: "os.mkfifo(bundle)", Target: "os.mkfifo(bundle)", Value: "os.mkfifo(bundle)",
				Read: "stat.S_ISFIFO(bundle.lstat().st_mode)"}
			verified, err := runNamePythonVerifier[pythonStateWriteReply](pythonStateWriteAST, req)
			if err != nil {
				t.Fatal(err)
			}
			if tc.diagnostic == "" {
				if verified.Error != "" || verified.ObjectWord != "bundle" {
					t.Fatalf("операция не проверена: %+v", verified)
				}
			} else if !strings.Contains(verified.Error, tc.diagnostic) {
				t.Fatalf("получено %q, ожидалось %q", verified.Error, tc.diagnostic)
			}
		})
	}
}
