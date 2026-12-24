package reviewaudit

import "testing"

func TestNameProcessStdinBindsBytesToRun(t *testing.T) {
	const command = `cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "host")`
	const setInput = "cmd.Stdin = bytes.NewReader(body)"
	for _, tc := range []struct {
		name, before, after, recordedPath, want string
	}{
		{name: "same_reader_and_process"},
		{name: "option_fields", before: "cmd.Env = append(cmd.Env, \"LC_ALL=C\")", after: "cmd.Stdout = out"},
		{name: "payload_rebound", before: "body = []byte(\"another\")", want: "исходные байты"},
		{name: "payload_changed_after_binding", after: "body[0] = 0", want: "исходные байты"},
		{name: "stdin_rebound", after: "cmd.Stdin = bytes.NewReader(other)", want: "процесс и исходные байты"},
		{name: "replaced_command", before: "cmd = otherCmd", want: "процесс и исходные байты"},
		{name: "command_alias_escapes", after: "save(cmd)", want: "процесс и исходные байты"},
		{name: "already_started", before: "_ = cmd.Start()", want: "процесс и исходные байты"},
		{name: "never_started", after: "return nil", want: "достижимый вызов Run"},
		{name: "different_program", recordedPath: `"/usr/bin/other"`, want: "фактический исполняемый файл"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, `package sample
import "bytes"
import "context"
import "io"
import "os/exec"
func save(*exec.Cmd) {}
func send(ctx context.Context, body, other []byte, out io.Writer, otherCmd *exec.Cmd) error {
 `+command+`
 `+tc.before+`
 `+setInput+`
 `+tc.after+`
 return cmd.Run()
}
`)
			path := tc.recordedPath
			if path == "" {
				path = `"/usr/bin/ssh"`
			}
			word, runAt := "send", at("return cmd.Run()")
			evidence := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: "Stdin", ActualAt: at(setInput),
					Proof: &NameObjectProof{Expression: "cmd.Run()",
						Effect: &NameSystemWrite{Kind: "process_stdin", OpenAt: at(command), StdinAt: at(setInput), Path: path},
						Words: []NameProofWord{{Word: word, Role: "context", Fact: ReviewFact{
							Location: at(setInput), Quote: setInput, Value: "body", Text: "Байты передаются в Stdin запускаемого процесса.",
						}}},
					}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "cmd.Stdin", Value: "body", WriteAt: runAt},
			}
			assertTargetCheck(t, checkNameEntry(evidence, at("func send"), []string{word}, source), tc.want)
		})
	}
}
