package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameBareGitInit(t *testing.T) {
	const command = `exec.Command("/usr/bin/git", "init", "-q", "--bare", "--template=", "--", path)`
	const read = `os.ReadFile(filepath.Join(path, "HEAD"))`
	const fixture = `package sample
import ("os"; "os/exec"; "path/filepath"; "runtime"; "strings"; "testing")
func initMirror(t *testing.T, other string) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil { t.Fatal(err) }
	cmd := ` + command + `
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	head, err := ` + read + `
	if err != nil || !strings.HasPrefix(string(head), "ref: refs/heads/") {
		t.Fatalf("HEAD: %v", err)
	}
	return path
}
`
	for _, tc := range []struct {
		name, before, after, want string
	}{
		{name: "bare mirror"},
		{"without Helper", "t.Helper()", "", ""},
		{"disabled fixture", "t.Helper()", `t.Skip("disabled")`, "временный каталог"},
		{"wrong binary", "/usr/bin/git", "/usr/bin/true", "системный Git"},
		{"existing directory", "filepath.EvalSymlinks(t.TempDir())", "filepath.EvalSymlinks(other)", "временный каталог"},
		{"worktree init", `"--bare"`, `"--quiet"`, "системный Git"},
		{"path can be an option", `"--", path`, "path", "системный Git"},
		{"different execution environment", "GIT_CONFIG_NOSYSTEM=1", "GIT_DIR=/wrong", "окружение"},
		{"different command", "cmd.CombinedOutput()", "foreign.CombinedOutput()", "того же Git"},
		{"ignores init failure", "cmd.CombinedOutput(); err != nil", "cmd.CombinedOutput(); err == nil", "того же Git"},
		{"different repository", `filepath.Join(path, "HEAD")`, `filepath.Join(other, "HEAD")`, "того же зеркала"},
		{"different file", `filepath.Join(path, "HEAD")`, `filepath.Join(path, "config")`, "того же зеркала"},
		{"ignores HEAD content", "!strings.HasPrefix", "strings.HasPrefix", "ссылку HEAD"},
		{"intervening write", "head, err :=", "path = other; head, err :=", "окружение, запуск"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, invoke, readHead := fixture, command, read
			if tc.before != "" {
				code = strings.Replace(code, tc.before, tc.after, 1)
				invoke = strings.Replace(invoke, tc.before, tc.after, 1)
				readHead = strings.Replace(readHead, tc.before, tc.after, 1)
			}
			source, at := nameCurrentProofFixture(t, code)
			g := newQueryGoSource(source)
			declaration := at("func initMirror")
			fn, err := g.declaration(declaration)
			if err != nil {
				t.Fatal(err)
			}
			writeAt := at(invoke)
			proof := &NameObjectProof{Expression: invoke, Effect: &NameSystemWrite{
				Kind: "git_bare_init", OpenAt: at("CombinedOutput()"), Path: "path",
				Use: &NameCodeUse{Declaration: declaration, At: at(readHead), Expression: readHead},
			}}
			e := Evidence{
				ObjectComparison: &NameObjectComparison{Actual: "path", ActualAt: writeAt, Proof: proof},
				WriteEvidence:    &WriteEvidence{WriteAt: writeAt, Target: "path", Value: `"--bare"`},
			}
			assertTargetCheck(t, g.checkNameSystemWrite(e, fn), tc.want)
			if tc.name != "bare mirror" {
				return
			}
			for _, caller := range []struct{ name, before, parameter, argument, left, want string }{
				{name: "uses_fixture"},
				{name: "unreachable_fixture", before: "return", want: "нужен достижимый вызов"},
				{name: "skips_fixture", before: `t.Skip("disabled")`, want: "нужен достижимый вызов"},
				{name: "parenthesized_skip", before: `(t.Skip)("disabled")`, want: "нужен достижимый вызов"},
				{name: "skip_through_alias", before: `test := t; test.Skip("disabled")`, want: "нужен достижимый вызов"},
				{name: "shadowed_fixture", before: `initMirror := func(*testing.T, string) string { return "" }`, want: "нужен достижимый вызов"},
				{name: "shadowed_by_parameter", parameter: ", initMirror func(*testing.T, string) string", want: "нужен достижимый вызов"},
				{name: "skip_in_argument", argument: `(func() *testing.T { t.Skip("disabled"); return t })()`, want: "нужен достижимый вызов"},
				{name: "skip_in_destination", parameter: ", slots []string", left: `slots[(func() int { t.Skip("disabled"); return 0 })()] = `, want: "нужен достижимый вызов"},
				{name: "exits_test_goroutine", before: "runtime.Goexit()", want: "нужен достижимый вызов"},
				{name: "exits_process", before: "os.Exit(0)", want: "нужен достижимый вызов"},
			} {
				t.Run(caller.name, func(t *testing.T) {
					argument := caller.argument
					if argument == "" {
						argument = "t"
					}
					call := "initMirror(" + argument + `, "")`
					wrapped := code + "\nfunc exercise(t *testing.T" + caller.parameter + ") {\n" + caller.before + "\n" + caller.left + call + "\n}\n"
					source, at := nameCurrentProofFixture(t, wrapped)
					g := newQueryGoSource(source)
					wrapper, err := g.declaration(at("func exercise"))
					if err != nil {
						t.Fatal(err)
					}
					e.WriteEvidence.Calls = []NameWriteCall{{
						At: at(call), Declaration: at("func initMirror"),
						Bindings: []NameCallBinding{{Parameter: "t", Argument: argument}, {Parameter: "other", Argument: `""`}},
					}}
					assertTargetCheck(t, g.checkNameWriteProof(e, wrapper), caller.want)
				})
			}
		})
	}
}
