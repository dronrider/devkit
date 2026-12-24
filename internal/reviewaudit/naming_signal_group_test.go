package reviewaudit

import (
	"fmt"
	"testing"
)

func TestNameSignalGroupThroughLocalClosure(t *testing.T) {
	const signal = "syscall.Kill(-group, syscall.SIGKILL)"
	const invoke = "stop()"
	const closing = "stop := func() {"
	for _, tc := range []struct {
		name, setup, kill, before, invocation, want string
	}{
		{"timeout", "", signal, "", invoke, ""},
		{"current process", "if shared { group = os.Getpid() }", signal, "", invoke, ""},
		{"positive PID", "", "syscall.Kill(group, syscall.SIGKILL)", "", invoke, "отрицательным знаком"},
		{"overwritten group", "group = 0", signal, "", invoke, "вычисленный из PID"},
		{"changed group", "group++", signal, "", invoke, "вычисленный из PID"},
		{"group alias", "consume(&group)", signal, "", invoke, "вычисленный из PID"},
		{"different signal", "", "syscall.Kill(-group, syscall.SIGTERM)", "", invoke, "точными аргументами"},
		{"wrong closure", "", signal, "", "other()", "proof.effect.group.calls"},
		{"closure reassigned", "", signal, "stop = other", invoke, "без подмены"},
		{"closure escaped", "", signal, "consume(stop)", invoke, "без подмены"},
		{"unreachable branch", "", signal, "", "if false { stop() }", "достижимый прямой вызов"},
		{"unreachable signal", "return", signal, "", invoke, "достижимый syscall.Kill"},
		{"arbitrary Pid", "", signal, "", invoke, "вычисленный из PID"},
		{"fake command", "", signal, "", invoke, "вычисленный из PID"},
		{"cmd rebound", "", signal, `cmd = exec.Command("false")`, invoke, "вычисленный из PID"},
		{"process rebound", "", signal, "cmd.Process = other", invoke, "вычисленный из PID"},
		{"cmd not started", "", signal, "", invoke, "вычисленный из PID"},
		{"unguarded Start", "", signal, "", invoke, "вычисленный из PID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			create, start, pid := `cmd := exec.Command("git")`, "if err := cmd.Start(); err != nil { return }", "cmd.Process.Pid"
			switch tc.name {
			case "arbitrary Pid":
				pid = "other.Pid"
			case "fake command":
				create = "cmd := fakeCommand()"
			case "cmd not started":
				start = ""
			case "unguarded Start":
				start = "cmd.Start()"
			}
			source, at := nameCurrentProofFixture(t, fmt.Sprintf(
				"package sample\nimport \"syscall\"\nimport \"os\"\nimport \"os/exec\"\nfunc runContext(other *os.Process, fired chan struct{}, shared bool) {\n%s\n%s\n%s\ngroup := %s\n%s\n_ = %s\n}\n%s\nselect {\ncase <-fired:\n%s\n}\n}\n",
				create, start, closing, pid, tc.setup, tc.kill, tc.before, tc.invocation))
			word := "Context"
			writeAt, useAt := at(tc.kill), at(tc.invocation)
			target, signalValue := "-group", "syscall.SIGKILL"
			if tc.name == "positive PID" {
				target = "group"
			}
			if tc.name == "different signal" {
				signalValue = "syscall.SIGTERM"
			}
			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"run", word}, Actual: "group", ActualAt: writeAt,
					Proof: &NameObjectProof{Expression: tc.kill,
						Effect: &NameSystemWrite{Kind: "signal_group", Group: &NameSignalGroup{ClosureAt: at(closing), Calls: []string{useAt}}},
						Words: []NameProofWord{
							{Word: "run", Role: "context", Fact: ReviewFact{Location: writeAt, Quote: tc.kill, Value: "syscall.Kill", Text: "Остановка запущенных процессов."}},
							{Word: word, Role: "context", Fact: ReviewFact{Location: useAt, Quote: tc.invocation, Value: tc.invocation, Text: "Вызов в ветке отмены."}},
						}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: target, Value: signalValue, WriteAt: writeAt},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func runContext"), identifierWords("runContext"), source), tc.want)
		})
	}
}
