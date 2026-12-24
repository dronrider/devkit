package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameFileDestinationExpression(t *testing.T) {
	const fixture = `package sample
import "os"
import "path/filepath"
func TestFresh(dir string) {
 os.WriteFile(filepath.Join(dir, "agentctl"), []byte("script"), 0755)
}
`
	source, at := nameProofFixture(t, fixture)
	raw := `{"check":"writes","result":"checked","object_comparison":{"expected":["Test","Fresh"],"actual":"filepath.Join(dir, \"agentctl\")","actual_at":"@os.WriteFile","proof":{"expression":"os.WriteFile(filepath.Join(dir, \"agentctl\"), []byte(\"script\"), 0755)","words":[{"word":"Test","role":"context","fact":{"location":"@os.WriteFile","quote":"os.WriteFile(filepath.Join(dir, \"agentctl\"), []byte(\"script\"), 0755)","value":"filepath.Join(dir, \"agentctl\")","text":"Путь записи."}},{"word":"Fresh","role":"context","fact":{"location":"@os.WriteFile","quote":"os.WriteFile(filepath.Join(dir, \"agentctl\"), []byte(\"script\"), 0755)","value":"filepath.Join(dir, \"agentctl\")","text":"Путь записи."}}]}},"write_evidence":{"word":"Fresh","target":"filepath.Join(dir, \"agentctl\")","value":"[]byte(\"script\")","write_at":"@os.WriteFile","file":{"path":"filepath.Join(dir, \"agentctl\")","role":"destination"}}}`
	e := namingWire(t, raw, at)
	assertTargetCheck(t, checkNameEntry(e, at("func TestFresh"), identifierWords("TestFresh"), source), "")
	e.ObjectComparison.Actual = `filepath.Join(dir, "other")`
	e.WriteEvidence.Target = e.ObjectComparison.Actual
	e.WriteEvidence.File.Path = e.ObjectComparison.Actual
	assertTargetCheck(t, checkNameEntry(e, at("func TestFresh"), identifierWords("TestFresh"), source), "фактический путь")
	source, at = nameProofFixture(t, strings.Replace(fixture, " os.WriteFile", " os := localWriter{}\n os.WriteFile", 1))
	e = namingWire(t, raw, at)
	assertTargetCheck(t, checkNameEntry(e, at("func TestFresh"), identifierWords("TestFresh"), source), "фактический путь")
}

func TestNameStringFileDestination(t *testing.T) {
	const output = "out.WriteString(text)"
	const closeInArgument = "func() string { out.Close(); return text }()"
	const deferInArgument = "func() string { defer out.Close(); return text }()"
	for _, tc := range []struct {
		name, beforeOpen, before, write, target, value, want string
	}{
		{name: "open_file", write: output, target: "path", value: "text"},
		{name: "other_file", write: "other.WriteString(text)", target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "shadowed_file", write: "{ out := other; " + output + " }", target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "reassigned_file", before: "out = other", write: output, target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "preexisting_alias", beforeOpen: "out := other; alias := &out", before: "*alias = other", write: output, target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "closed_file", before: "out.Close()", write: output, target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "deferred_close", before: "defer out.Close()", write: output, target: "path", value: "text"},
		{name: "hidden_write", write: "_ = func() { " + output + " }", target: "path", value: "text", want: "достижимый вызов"},
		{name: "unreachable_write", write: "if false { " + output + " }", target: "path", value: "text", want: "достижимый вызов"},
		{name: "other_path", write: output, target: "another", value: "text", want: "фактический путь"},
		{name: "file_closed_by_argument", write: "out.WriteString(" + closeInArgument + ")", target: "path", value: closeInArgument, want: "на том же файловом дескрипторе"},
		{name: "file_closed_by_defer_in_argument", write: "out.WriteString(" + deferInArgument + ")", target: "path", value: deferInArgument, want: "на том же файловом дескрипторе"},
		{name: "file_closed_by_prior_iife", before: "func() { defer out.Close() }()", write: output, target: "path", value: "text", want: "на том же файловом дескрипторе"},
		{name: "read_only_file", write: output, target: "path", value: "text", want: "нужен режим os.O_WRONLY или os.O_RDWR"},
		{name: "read_write_file", write: output, target: "path", value: "text"},
		{name: "other_payload", write: output, target: "path", value: "different", want: "фактический аргумент WriteString"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode := "os.O_WRONLY"
			switch tc.name {
			case "read_only_file":
				mode = "os.O_RDONLY"
			case "read_write_file":
				mode = "os.O_RDWR"
			}
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
func appendText(path, text string, other *os.File) {
 `+tc.beforeOpen+`
 out, err := os.OpenFile(path, os.O_CREATE|`+mode+`|os.O_APPEND, 0600)
 if err != nil { return }
 `+tc.before+`
 `+tc.write+`
}
`)
			word := "Text"
			payload := "text"
			switch tc.name {
			case "file_closed_by_argument":
				payload = closeInArgument
			case "file_closed_by_defer_in_argument":
				payload = deferInArgument
			}
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"append", word}, Actual: tc.target, ActualAt: at("out, err :="),
					Proof: &NameObjectProof{Expression: output, Words: []NameProofWord{
						{Word: "append", Role: "context", Fact: ReviewFact{Location: at("os.OpenFile"), Quote: "os.O_APPEND", Value: "os.O_APPEND", Text: "Файл открыт для добавления записи."}},
						{Word: word, Role: "context", Fact: ReviewFact{Location: at(tc.write), Quote: tc.write, Value: payload, Text: "Строка передаётся как содержимое файла."}},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: tc.target, Value: tc.value, WriteAt: at(tc.write),
					File: &NameFileWrite{Path: tc.target, Role: "destination"}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func appendText"), []string{"append", word}, source), tc.want)
		})
	}
}

func TestNameFormattedFileDestination(t *testing.T) {
	for _, tc := range []struct {
		name, extra, output, want string
	}{
		{"format", "", `fmt.Fprintf(out, "%s", text)`, ""},
		{"unrelated_file", "", `fmt.Fprintf(other, "%s", text)`, "дескрипторе"},
		{"shadowed_formatter", "fmt := localFormatter{}", `fmt.Fprintf(out, "%s", text)`, "дескрипторе"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "fmt"
import "os"
func WriteFile(path, text string, other *os.File) {
 out, err := os.OpenFile(path, os.O_APPEND, 0600)
 if err != nil { return }
 `+tc.extra+`
 `+tc.output+`
}
`)
			openAt, writeAt := at("out, err :="), at(tc.output)
			word := "File"
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"File"}, Actual: "path", ActualAt: openAt},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "path", Value: tc.output, WriteAt: writeAt,
					File: &NameFileWrite{Path: "path", Role: "destination"}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func WriteFile"), []string{"Write", "File"}, source), tc.want)
		})
	}
	for _, name := range []string{"log", "other"} {
		t.Run("literal_"+name, func(t *testing.T) {
			source, at := nameProofFixture(t, `package sample
import "fmt"
import "os"
import "path/filepath"
func appendLog(dir, text string) {
 path := filepath.Join(dir, "`+name+`")
 out, err := os.OpenFile(path, os.O_APPEND, 0600)
 if err != nil { return }
 fmt.Fprintf(out, "%s", text)
}
`)
			const call = `fmt.Fprintf(out, "%s", text)`
			word := "Log"
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"append", word}, Actual: "path", ActualAt: at("path :="),
					Proof: &NameObjectProof{Expression: call, Words: []NameProofWord{
						{Word: "append", Role: "context", Fact: ReviewFact{Location: at("out, err :="), Quote: "os.OpenFile(path, os.O_APPEND, 0600)", Value: "os.O_APPEND", Text: "Файл открыт для добавления записи."}},
						{Word: word, Role: "object", Fact: ReviewFact{Location: at("path :="), Quote: `filepath.Join(dir, "` + name + `")`, Value: `"` + name + `"`, Text: "Последняя часть пути называет файл."}},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "path", Value: call, WriteAt: at(call),
					File: &NameFileWrite{Path: "path", Role: "destination"}},
			}
			want := ""
			if name != "log" {
				want = "не подтверждает"
			}
			assertTargetCheck(t, checkNameEntry(e, at("func appendLog"), []string{"append", "Log"}, source), want)
		})
	}

}

func TestNameFileMutationDestination(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, binding, call, body, path, value, role, want string
	}{
		{name: "remove", pkg: "os", call: "files.Remove(path)", path: "path", role: "destination"},
		{name: "remove_all", pkg: "os", call: "files.RemoveAll(path)", path: "path", role: "destination"},
		{name: "uncalled_closure", pkg: "os", call: "files.Remove(path)", body: "_ = func() { files.Remove(path) }", path: "path", role: "destination", want: "неподтверждённого замыкания"},
		{name: "literal", pkg: "os", call: `files.RemoveAll("lock")`, path: `"lock"`, role: "destination"},
		{name: "rename", pkg: "os", call: "files.Rename(old, path)", path: "path", role: "destination"},
		{name: "rename_source", pkg: "os", call: "files.Rename(old, path)", path: "old", role: "destination", want: "фактический путь"},
		{name: "hard_link", pkg: "os", call: "files.Link(old, path)", path: "path", role: "destination"},
		{name: "hard_link_source", pkg: "os", call: "files.Link(old, path)", path: "old", role: "destination", want: "фактический путь"},
		{name: "hard_link_content", pkg: "os", call: "files.Link(old, path)", path: "path", role: "content", want: "роль destination"},
		{name: "hard_link_unreachable", pkg: "os", call: "files.Link(old, path)", body: "return; files.Link(old, path)", path: "path", role: "destination", want: "достижимый вызов Link"},
		{name: "hard_link_shadowed", pkg: "os", binding: "files := localFiles{}", call: "files.Link(old, path)", path: "path", role: "destination", want: "найдено 0"},
		{name: "other_literal", pkg: "os", call: `files.RemoveAll("lock")`, path: `"other"`, role: "destination", want: "фактический путь"},
		{name: "content", pkg: "os", call: "files.Rename(old, path)", path: "path", role: "content", want: "роль destination"},
		{name: "partial_value", pkg: "os", call: "files.Remove(path)", path: "path", value: "path", role: "destination", want: "полный вызов"},
		{name: "different_value", pkg: "os", call: "files.Rename(old, path)", path: "path", value: "files.Rename(other, path)", role: "destination", want: "полный вызов"},
		{name: "vendor", pkg: "example.org/os", call: "files.Remove(path)", path: "path", role: "destination", want: "найдено 0"},
		{name: "shadowed", pkg: "os", binding: "files := localFiles{}", call: "files.RemoveAll(path)", path: "path", role: "destination", want: "найдено 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.call
			if tc.body != "" {
				body = tc.body
			}
			source, at := nameCurrentProofFixture(t, `package sample
import files "`+tc.pkg+`"
var _ = files.Remove
type localFiles struct{}
func (localFiles) RemoveAll(path string) error { return nil }
func (localFiles) Link(old, path string) error { return nil }
func File(old, path string) {
 `+tc.binding+`
 `+body+`
}
`)
			writeAt := at(tc.call)
			value := tc.value
			if value == "" {
				value = tc.call
			}
			word := "File"
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"File"}, Actual: tc.path, ActualAt: writeAt},
				WriteEvidence: &WriteEvidence{Word: &word, Target: tc.path, Value: value, WriteAt: writeAt,
					File: &NameFileWrite{Path: tc.path, Role: tc.role}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func File"), []string{"File"}, source), tc.want)
			if tc.name == "hard_link" {
				decl := at("func File")
				absent := Evidence{Object: decl + "#File", Check: "writes", Result: "not_applicable", Location: decl}
				assertTargetCheck(t, checkNameEntry(absent, decl, []string{"File"}, source), "not_applicable запрещён")
			}
			if tc.name == "hard_link_shadowed" {
				decl := at("func File")
				absent := Evidence{Object: decl + "#File", Check: "writes", Result: "not_applicable", Location: decl}
				assertTargetCheck(t, checkNameEntry(absent, decl, []string{"File"}, source), "")
			}
		})
	}
}

func TestNameHardLinkThroughReachableHelper(t *testing.T) {
	for _, tc := range []struct{ name, call, enabled, want string }{
		{"reachable", "if err := publish(true, old, path); err != nil { return err }", "true", ""},
		{"never_called", "if false { return publish(true, old, path) }", "true", "достижимый"},
		{"disabled_in_helper", "return publish(false, old, path)", "false", "достижимый вызов Link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
func File(old, path string) error {
 `+tc.call+`
 return nil
}
func publish(enabled bool, old, path string) error {
 if enabled { return os.Link(old, path) }
 return nil
}
`)
			write := at("os.Link")
			word := "File"
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: "path", ActualAt: write},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "path", Value: "os.Link(old, path)", WriteAt: write,
					File: &NameFileWrite{Role: "destination", Path: "path"}, Calls: []NameWriteCall{{
						At: at(tc.call), Declaration: at("func publish"),
						Bindings: []NameCallBinding{{Parameter: "enabled", Argument: tc.enabled}, {Parameter: "old", Argument: "old"}, {Parameter: "path", Argument: "path"}},
					}},
				},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func File"), []string{word}, source), tc.want)
		})
	}
}

func TestNameWriteStringUnknownModeIsNotNoWrite(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
import "os"
func scenario(path, text string) {
 mode := os.O_WRONLY
 out, err := os.OpenFile(path, mode, 0600)
 if err != nil { return }
 defer out.Close()
 out.WriteString(text)
}
`)
	decl := at("func scenario")
	e := Evidence{Object: decl + "#scenario", Check: "writes", Result: "not_applicable", Location: decl}
	assertTargetCheck(t, checkNameEntry(e, decl, identifierWords("scenario"), source), "not_applicable запрещён")
}

func TestNamePossibleStringFileWriteRejectsNoWrites(t *testing.T) {
	const open = `out, err := os.OpenFile(path, os.O_WRONLY, 0600)
 if err != nil { return }
 defer out.Close()
 `
	const possible = "возможная запись WriteString"
	for _, tc := range []struct {
		name, body, want string
	}{
		{"literal_range", open + "for _, item := range []string{text} { out.WriteString(item) }", possible},
		{"nested_opening", "if enabled { " + open + "out.WriteString(text) }", possible},
		{"descriptor_alias", open + "alias := out; alias.WriteString(text)", possible},
		{"file_parameter", "file.WriteString(text)", possible},
		{"local_buffer", "var out strings.Builder; out.WriteString(text)", ""},
		{"shadowing_buffer", open + "{ out := strings.Builder{}; out.WriteString(text) }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
import "strings"
var _ strings.Builder
func scenario(path, text string, enabled bool, file *os.File) {
 `+tc.body+`
}
`)
			decl := at("func scenario")
			e := Evidence{Object: decl + "#scenario", Check: "writes", Result: "not_applicable", Location: decl}
			assertTargetCheck(t, checkNameEntry(e, decl, identifierWords("scenario"), source), tc.want)
		})
	}
}

func TestNameFilesystemCreationDestination(t *testing.T) {
	const mkdir = "os.Mkdir(path, 0700)"
	const temporary = `os.MkdirTemp(path, "round-")`
	const chown = "os.Chown(path, uid, gid)"
	const marker = "os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)"
	for _, tc := range []struct {
		name, action, call, path, want string
	}{
		{name: "directory", action: "if err := " + mkdir + "; err != nil { return }", call: mkdir, path: "path"},
		{name: "owner", action: "_ = " + chown, call: chown, path: "path"},
		{name: "new_marker", action: "f, _ := " + marker + "; _ = f", call: marker, path: "path"},
		{name: "existing_marker", action: "_, _ = os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0600)", call: "os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0600)", path: "path", want: "O_CREATE, O_EXCL"},
		{name: "read_handle", action: "_, _ = os.OpenFile(path, os.O_RDONLY, 0600)", call: "os.OpenFile(path, os.O_RDONLY, 0600)", path: "path", want: "O_CREATE, O_EXCL"},
		{name: "wrong_destination", action: "_ = " + mkdir, call: mkdir, path: "another", want: "фактический путь"},
		{name: "unreachable", action: "if false { _ = " + mkdir + " }", call: mkdir, path: "path", want: "достижимый вызов"},
		{name: "after_return", action: "return; _ = " + chown, call: chown, path: "path", want: "достижимый вызов"},
		{name: "not_called", action: "_ = func() { _ = " + mkdir + " }", call: mkdir, path: "path", want: "достижимый вызов"},
		{name: "shadowed_package", action: "os := localFiles{}; _ = " + mkdir, call: mkdir, path: "path", want: "найдено 0"},
		{name: "temporary_directory", action: "dir, _ := " + temporary + "; _ = dir", call: temporary, path: "dir"},
		{name: "temporary_parent", action: "dir, _ := " + temporary + "; _ = dir", call: temporary, path: "path", want: "фактический путь"},
		{name: "unused_temporary_path", action: "_, _ = " + temporary, call: temporary, path: "path", want: "переменную пути"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
var _ = os.Mkdir
type localFiles struct{}
func (localFiles) Mkdir(path string, mode int) error { return nil }
func provision(path, another string, uid, gid int) {
 `+tc.action+`
}
`)
			word, writeAt := "provision", at(tc.call)
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: tc.path, ActualAt: writeAt,
					Proof: &NameObjectProof{Words: []NameProofWord{
						{Word: word, Role: "context", Fact: ReviewFact{Location: writeAt, Quote: tc.call, Value: tc.call, Text: "Вызов с указанным назначением."}},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: tc.path, Value: tc.call, WriteAt: writeAt,
					File: &NameFileWrite{Path: tc.path, Role: "destination"}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func provision"), []string{word}, source), tc.want)
		})
	}
}

func TestNameDirectoryCreationThroughReachableHelper(t *testing.T) {
	for _, tc := range []struct {
		name, caller, want string
	}{
		{name: "reachable", caller: "return mkdir(path)"},
		{name: "never_called", caller: "if false { return mkdir(path) }; return nil", want: "достижимый вызов"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "os"
func mkdir(path string) error { return os.Mkdir(path, 0700) }
func provision(path string) error {
 `+tc.caller+`
}
`)
			const call = "os.Mkdir(path, 0700)"
			word, writeAt := "provision", at(call)
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: "path", ActualAt: writeAt,
					Proof: &NameObjectProof{Words: []NameProofWord{
						{Word: word, Role: "context", Fact: ReviewFact{Location: writeAt, Quote: call, Value: "path", Text: "Путь передан созданию каталога."}},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "path", Value: call, WriteAt: writeAt,
					File: &NameFileWrite{Path: "path", Role: "destination"}, Calls: []NameWriteCall{
						{At: at(tc.caller), Declaration: at("func mkdir"), Bindings: []NameCallBinding{{Parameter: "path", Argument: "path"}}},
					}},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func provision"), []string{word}, source), tc.want)
		})
	}
}
