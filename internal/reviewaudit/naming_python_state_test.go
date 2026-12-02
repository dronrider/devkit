package reviewaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pythonStateFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "python_state_write", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func pythonStateLine(t *testing.T, name, code, quote string) string {
	t.Helper()
	for i, line := range strings.Split(code, "\n") {
		if strings.Contains(line, quote) {
			return fmt.Sprintf("%s:%d", name, i+1)
		}
	}
	t.Fatalf("quote missing in %s: %s", name, quote)
	return ""
}

func pythonStateEntry(t *testing.T, kind, caller, store string) (Evidence, map[string]string, string, string, string) {
	t.Helper()
	entryFile, storeFile := "agent-watch.py", "stagerun.py"
	symbol, actual, objectWord := "stage_close", "stages", "stage"
	target := `f.write(dump(task, root, rec["stages"]))`
	value := `dump(task, root, rec["stages"])`
	read, readQuote := "parts[4]", `"end": parts[`
	if kind == "attached_stage" {
		symbol = "finish_attached_stage"
	}
	if kind == "context_exit" {
		entryFile, storeFile = "taskstate.py", "taskstate.py"
		symbol, actual, objectWord = "handoff_launch", "handoffPending", "handoff"
		target, value = `run.pop("handoffPending", False)`, `"handoffPending"`
		read, readQuote = "_read_file(path(home, root, task))", "data = _read_file("
	}
	decl := pythonStateLine(t, entryFile, caller, "def "+symbol+"(")
	writeAt := pythonStateLine(t, storeFile, store, target)
	readAt := pythonStateLine(t, storeFile, store, readQuote)
	words := identifierWords(symbol)
	proof := &NameObjectProof{Expression: target}
	for _, word := range words {
		role := "context"
		if word == objectWord {
			role = "object"
		}
		proof.Words = append(proof.Words, NameProofWord{
			Word: word, Role: role,
			Fact: ReviewFact{Location: writeAt, Quote: target, Value: target, Text: "Операция с тем же состоянием."},
		})
	}
	e := Evidence{
		Object: decl + "#" + symbol, Check: "writes", Result: "checked", Location: writeAt,
		ObjectComparison: &NameObjectComparison{Expected: words, Actual: actual, ActualAt: writeAt, Proof: proof},
		WriteEvidence: &WriteEvidence{
			Word: &objectWord, Target: target, Value: value, WriteAt: writeAt,
		},
	}
	return e, map[string]string{"kind": kind, "read_at": readAt, "read": read}, decl, entryFile, storeFile
}

func pythonStateWire(t *testing.T, e Evidence, python map[string]string) Evidence {
	t.Helper()
	proof := struct {
		*WriteEvidence
		Python map[string]string `json:"python"`
	}{e.WriteEvidence, python}
	wire, err := json.Marshal(struct {
		Evidence
		Write any `json:"write_evidence"`
	}{e, proof})
	if err != nil {
		t.Fatal(err)
	}
	var parsed Evidence
	if err := json.Unmarshal(wire, &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestNamePythonStateWrite(t *testing.T) {
	hook := pythonStateFixture(t, "agent-watch.py")
	stages := pythonStateFixture(t, "stagerun.py")
	state := pythonStateFixture(t, "taskstate.py")
	type mutation struct {
		name, kind, from, to, diagnostic string
		change                           func(*Evidence, map[string]string)
		alias                            string
	}
	for _, tc := range []mutation{
		{name: "imported close", kind: "imported_stage_close"},
		{name: "attached close", kind: "attached_stage"},
		{name: "context exit", kind: "context_exit"},
		{name: "ordinary import alias", kind: "imported_stage_close", alias: "stage_storage"},
		{name: "benign stage logging", kind: "imported_stage_close", from: `"%s %s закрыт, %s"`, to: `"%s %s завершён, %s"`},
		{name: "benign escaped log percent", kind: "attached_stage", from: `"%s %s закрыт, %s"`, to: `"%s %s завершён на 100%%, %s"`},
		{name: "log format numeric task", kind: "attached_stage", from: `"%s %s закрыт, %s" % (kind, task, extra)`, to: `"%d" % task`, diagnostic: "формат журнала"},
		{name: "log format wrong arity", kind: "imported_stage_close", from: `"%s %s закрыт, %s"`, to: `"%s закрыт"`, diagnostic: "формат журнала"},
		{name: "log format incomplete", kind: "imported_stage_close", from: `"%s %s закрыт, %s"`, to: `"%s %s закрыт, %s %"`, diagnostic: "формат журнала"},
		{name: "benign stage timing", kind: "imported_stage_close", from: "max(0.0, done", to: "max(0, done"},
		{name: "benign context message", kind: "context_exit", from: "владелец передачи изменился до запуска клиента", to: "Передачу уже получил другой запуск"},
		{name: "benign stage lock retries", kind: "attached_stage", from: `mark["root"], mark["task"], 1, sleep`, to: `mark["root"], mark["task"], 2, sleep`},
		{name: "wrong module", kind: "imported_stage_close", from: "import stagerun", to: "import unrelated as stagerun", diagnostic: "не подтверждён импорт"},
		{name: "ambiguous import", kind: "imported_stage_close", from: "import stagerun", to: "sys.path.insert(0, other)\nimport stagerun", diagnostic: "путь поиска"},
		{name: "rebound module", kind: "imported_stage_close", from: "import stagerun", to: "import stagerun\nstagerun = other", diagnostic: "не подтверждён импорт"},
		{name: "rebound module in pattern", kind: "imported_stage_close", from: "import stagerun", to: "import stagerun\nmatch other:\n    case stagerun:\n        pass", diagnostic: "write_evidence.python"},
		{name: "indirect code replacement", kind: "imported_stage_close", from: "import stagerun", to: "import stagerun\nalias = stagerun.close\nalias.__code__ = other.__code__", diagnostic: "динамическое изменение"},
		{name: "store implementation replaced", kind: "imported_stage_close", from: `def close(home,`, to: `save.__code__ = (lambda home, root, task, rec: None).__code__` + "\n" + `def close(home,`, diagnostic: "динамическое изменение"},
		{name: "import caches through direct import", kind: "imported_stage_close", from: "import stagerun", to: "from sys import modules\n" + `modules["stagerun"] = None` + "\nimport stagerun", diagnostic: "кеша импортов"},
		{name: "builtin writer replaced", kind: "imported_stage_close", from: "import os", to: "import os\nimport builtins as py\npy.open = other", diagnostic: "встроенные операции"},
		{name: "missing sibling path", kind: "imported_stage_close", from: "sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))", to: "", diagnostic: "путь соседнего модуля"},
		{name: "logger deletes recorded stage", kind: "imported_stage_close", from: `    line = "%s сессия`, to: `    os.unlink(env["stage_file"])` + "\n" + `    line = "%s сессия`, diagnostic: "журналирование"},
		{name: "formatter changes data type", kind: "imported_stage_close", from: "    m = NAMELESS_RE.match", to: "    return 42\n    m = NAMELESS_RE.match", diagnostic: "текста записываемого этапа"},
		{name: "formatter builtin shadow", kind: "imported_stage_close", from: "def work_note(", to: "round = other\ndef work_note(", diagnostic: "встроенное имя round"},
		{name: "premature logging", kind: "imported_stage_close", from: `    mark = entry["stage"]`, to: `    log(session, work, "этап", extra, env)` + "\n" + `    mark = entry["stage"]`, diagnostic: "вызов закрытия"},
		{name: "invalid logging arguments", kind: "imported_stage_close", from: `log(session, work, "этап", "%s %s закрыт, %s" % (kind, task, extra), env)`, to: `log("этап")`, diagnostic: "его результат"},
		{name: "imported path alias mutated", kind: "imported_stage_close", from: `def path(home,`, to: "file_paths = os.path\nfile_paths.join = other\n" + `def path(home,`, diagnostic: "динамическое изменение"},
		{name: "import source path rebound", kind: "imported_stage_close", from: "sys.path.insert", to: `__file__ = "other.py"` + "\nsys.path.insert", diagnostic: "основа пути"},
		{name: "wrong call receiver", kind: "imported_stage_close", from: "if stagerun.close", to: "if other.close", diagnostic: "вызов закрытия этапа"},
		{name: "wrong record argument", kind: "imported_stage_close", from: "task, kind, done, extra, work", to: "task, kind, done, extra, session", diagnostic: "вызов закрытия этапа"},
		{name: "false success", kind: "imported_stage_close", from: "except (OSError, ValueError) as e:", to: "except (OSError, ValueError) as e:\n        return True", diagnostic: "его результат"},
		{name: "close result substituted", kind: "imported_stage_close", from: "save(home, root, task, rec)\n    return True", to: "save(home, root, task, rec)\n    return False", diagnostic: "вернуть результат"},
		{name: "write before assigning end", kind: "imported_stage_close", from: `    own["end"] = stamp(end)`, to: "    save(home, root, task, rec)\n" + `    own["end"] = stamp(end)`, diagnostic: "после записи его конца"},
		{name: "different stage value", kind: "imported_stage_close", from: `own["end"] = stamp(end)`, to: `own["end"] = stamp(0)`, diagnostic: "после записи его конца"},
		{name: "different stage path", kind: "imported_stage_close", from: `with open(path(home, root, task), "w"`, to: `with open(path(home, root, "other"), "w"`, diagnostic: "получатель"},
		{name: "different serialized record", kind: "imported_stage_close", from: `        f.write(dump(task`, to: `        rec = {"stages": []}` + "\n" + `        f.write(dump(task`, diagnostic: "содержимое записи"},
		{name: "different read field", kind: "imported_stage_close", from: `"end": parts[4]`, to: `"end": parts[3]`, diagnostic: "чтение"},
		{name: "invert result guard", kind: "attached_stage", from: "if not stage_close(current", to: "if stage_close(current", diagnostic: "за подтверждённым закрытием"},
		{name: "wrong registry status", kind: "attached_stage", from: `"running", "done", "lost"`, to: `"running", "running", "lost"`, diagnostic: "значение DONE"},
		{name: "registry lifetime expires records", kind: "attached_stage", from: "LIFETIME = 24 * 60 * 60", to: "LIFETIME = 0", diagnostic: "значение LIFETIME"},
		{name: "nested callback shadows updater", kind: "attached_stage", alias: "-", diagnostic: "за подтверждённым закрытием"},
		{name: "wrong registry recipient", kind: "attached_stage", from: "update(path, session, forget", to: "update(other, session, forget", diagnostic: "за подтверждённым закрытием"},
		{name: "erase before guard", kind: "attached_stage", from: "        if not stage_close", to: `        current.pop("stage_done_transcript", None)` + "\n        if not stage_close", diagnostic: "за подтверждённым закрытием"},
		{name: "registry writes different agents", kind: "attached_stage", from: "save_registry(path, session, agents, now)\n        return out", to: "save_registry(path, session, previous, now)\n        return out", diagnostic: "реестра того же получателя"},
		{name: "save before yield", kind: "context_exit", from: "        yield\n        if run.pop", to: "        save(home, root, task, data)\n        yield\n        if run.pop", diagnostic: "нормальной ветви после yield"},
		{name: "exception exit writes", kind: "context_exit", from: "        yield\n        if run.pop(\"handoffPending\", False):\n            save(home, root, task, data)", to: "        try:\n            yield\n        finally:\n            if run.pop(\"handoffPending\", False):\n                save(home, root, task, data)", diagnostic: "нормальной ветви после yield"},
		{name: "pop wrong receiver", kind: "context_exit", from: `        if run.pop("handoffPending", False)`, to: "        run = handoff\n" + `        if run.pop("handoffPending", False)`, diagnostic: "нормальной ветви после yield"},
		{name: "save different value", kind: "context_exit", from: `json.dump(data, stream`, to: `json.dump(previous, stream`, diagnostic: "данные или порядок"},
		{name: "replace different path", kind: "context_exit", from: "os.replace(tmp, name)", to: "os.replace(tmp, other)", diagnostic: "получатель"},
		{name: "different reader", kind: "context_exit", from: "data = _read_file(path(home, root, task))", to: "data = _read_file(path(home, root, other))", diagnostic: "чтение из пути"},
		{name: "wrong proof value", kind: "context_exit", change: func(e *Evidence, _ map[string]string) { e.WriteEvidence.Value = `"handoff"` }, diagnostic: "фактический объект"},
		{name: "wrong proof reader", kind: "context_exit", change: func(_ *Evidence, python map[string]string) { python["read"] = "data" }, diagnostic: "read_at"},
		{name: "mixed revisions", kind: "context_exit", change: func(_ *Evidence, python map[string]string) { python["read_at"] = "base@" + python["read_at"] }, diagnostic: "той же ревизии"},
		{name: "mixed with runtime", kind: "context_exit", change: func(e *Evidence, _ map[string]string) { e.ObjectComparison.Proof.Runtime = &NameRuntimeProof{} }, diagnostic: "proof.runtime: используйте одну форму"},
		{name: "mixed with file evidence", kind: "context_exit", change: func(e *Evidence, _ map[string]string) { e.WriteEvidence.File = &NameFileWrite{} }, diagnostic: "write_evidence.python: используйте одну форму"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller, store := hook, stages
			if tc.kind == "context_exit" {
				caller, store = state, state
			}
			if tc.alias == "-" {
				caller = strings.Replace(caller, "def forget(agents)", "def update(agents)", 1)
				caller = strings.Replace(caller, "update(path, session, forget", "update(path, session, update", 1)
			} else if tc.alias != "" {
				caller = strings.Replace(caller, "import stagerun", "import stagerun as "+tc.alias, 1)
				caller = strings.ReplaceAll(caller, "stagerun.", tc.alias+".")
			}
			if tc.from != "" {
				switch {
				case strings.Contains(caller, tc.from):
					caller = strings.Replace(caller, tc.from, tc.to, 1)
					if tc.kind == "context_exit" {
						store = caller
					}
				case strings.Contains(store, tc.from):
					store = strings.Replace(store, tc.from, tc.to, 1)
				default:
					t.Fatalf("mutation has no match: %q", tc.from)
				}
			}
			e, python, decl, callerFile, storeFile := pythonStateEntry(t, tc.kind, caller, store)
			if tc.change != nil {
				tc.change(&e, python)
			}
			root := t.TempDir()
			write(t, filepath.Join(root, callerFile), caller)
			write(t, filepath.Join(root, storeFile), store)
			files, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer files.Close()
			source := &evidenceSource{root: root, files: files, cache: map[string][]string{},
				names: map[string]bool{callerFile: true, storeFile: true}}
			e = pythonStateWire(t, e, python)
			assertTargetCheck(t, checkNameEntry(e, decl, e.ObjectComparison.Expected, source), tc.diagnostic)
		})
	}
}

func TestNamePythonStateWriteTemplate(t *testing.T) {
	for _, kind := range []string{"imported_stage_close", "attached_stage", "context_exit"} {
		entries, err := EvidenceTemplates(".", "STYLE-001", "writes", "sample.py:1#stage_close", "checked", kind)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || !strings.Contains(string(wire), `"python":{"kind":"`+kind+`"`) ||
			entries[0].ObjectComparison.Proof == nil || entries[0].ObjectComparison.Proof.Runtime != nil {
			t.Fatalf("missing static write template for %s: %s", kind, wire)
		}
	}
}
