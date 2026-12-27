package reviewaudit

import (
	"strings"
	"testing"
)

func TestCommandEnvironmentUse(t *testing.T) {
	const code = `package sample
import "os/exec"
func run(env []string) error {
 cmd := exec.Command("git","status")
 cmd.Env = env
 cmd.Dir = "."
 if err:=cmd.Start(); err!=nil {return err}
 return cmd.Wait()
}
`
	for _, tc := range []struct {
		name, old, new, use string
		ok                  bool
	}{
		{"explicit field", "", "", "cmd.Env.Start()", true},
		{"same", "", "", "cmd.Start()", true},
		{"return", "if err:=cmd.Start(); err!=nil {return err}\n return cmd.Wait()", "return cmd.Start()", "cmd.Start()", true},
		{"literal guard", "cmd :=", "if true{return nil}; cmd :=", "cmd.Start()", false},
		{"constant guard", "cmd :=", "if 1==1{return nil}; cmd :=", "cmd.Start()", false},
		{"panic", "cmd :=", "(panic)(\"stop\"); cmd :=", "cmd.Start()", false},
		{"blocked", "cmd.Dir = \".\"", "var ch chan int; <-ch", "cmd.Start()", false},
		{"field namesake", "cmd.Dir = \".\"", "Env:=exec.Command(\"git\")", "Env.Start()", false},
		{"before creation", "cmd :=", "return nil\n cmd :=", "cmd.Start()", false},
		{"metadata", "", "", "cmd.Start()", false},
		{"another method", "cmd.Dir = \".\"", "cmd.ProcessState=nil", "cmd.Run()", false},
		{"escape", "cmd.Dir = \".\"", "use(cmd)", "cmd.Start()", false},
		{"closure", "cmd.Dir = \".\"", "f:=func(){cmd.Env=nil};f()", "cmd.Start()", false},
		{"conditional", "if err:=", "if false {cmd.Start()}; if err:=", "cmd.Start()", false},
		{"other package", "os/exec", "other/exec", "cmd.Start()", false},
		{"different", "cmd.Dir = \".\"", "other:=exec.Command(\"git\")", "other.Start()", false},
		{"changed", "cmd.Dir = \".\"", "cmd.Env=nil", "cmd.Start()", false},
		{"new command", "cmd.Dir = \".\"", "cmd=exec.Command(\"git\")", "cmd.Start()", false},
		{"alias", "cmd.Env = env", "p:=cmd; cmd.Env = env; p.Env=nil", "cmd.Start()", false},
		{"address", "cmd.Dir = \".\"", "_=&cmd.Env", "cmd.Start()", false},
		{"slice", "cmd.Dir = \".\"", "env[0]=\"other\"", "cmd.Start()", false},
		{"before", "cmd.Env = env", "cmd.Start(); cmd.Env = env", "cmd.Start()", false},
		{"dead", "cmd.Dir = \".\"", "return nil", "cmd.Start()", false},
		{"unreachable", "cmd.Env = env", "if false {cmd.Env = env}", "cmd.Start()", false},
		{"not started", "", "", "cmd.Wait()", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := strings.Replace(code, tc.old, tc.new, 1)
			if tc.use != "cmd.Start()" {
				s = strings.Replace(s, "cmd.Start()", tc.use, 1)
			}
			if tc.name == "explicit field" {
				s = `package sample
import "os/exec"
func run(env *exec.Cmd) error {
 var cmd struct{Env *exec.Cmd}
 cmd.Env = env
 return cmd.Env.Start()
}
`
			}
			src, at := nameCurrentProofFixture(t, s)
			loc := at("cmd.Env = env")
			bind := at("func run(")
			word := "run"
			assignment := &NameAssignmentWrite{Writes: []NameAssignmentSite{{At: loc, Target: "cmd.Env", Value: "env"}}, Use: NameCodeUse{Declaration: bind, At: at(tc.use), Expression: tc.use}}
			proof := &NameObjectProof{Expression: "cmd.Env", Assignment: assignment, Words: []NameProofWord{{Word: word, Role: "context", Fact: ReviewFact{Location: loc, Quote: "cmd.Env = env", Value: "cmd.Env", Text: "Передаёт окружение команде."}}}}
			e := Evidence{Check: "writes", Result: "checked", WriteEvidence: &WriteEvidence{Word: &word, WriteAt: loc, Target: "cmd.Env", Value: "env"}, ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: "Env", ActualAt: loc, Proof: proof}}
			if tc.name == "metadata" {
				e.WriteEvidence.Value = "other"
			}
			if err := checkNameEntry(e, bind, []string{word}, src); (err == nil) != tc.ok {
				t.Fatalf("accepted=%t, want %t: %v", err == nil, tc.ok, err)
			}
		})
	}
}
