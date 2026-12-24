package reviewaudit

import (
	"fmt"
	"testing"
)

func TestNamePathPointerRead(t *testing.T) {
	const call = "manager, socket := setupServicePaths(&s, project)"
	const write = `s.State = filepath.Join("/var/lib/service", project)`
	const read = "filepath.Dir(s.State)"
	for _, tc := range []struct {
		name, beforeWrite, afterWrite, beforeCall, invocation, beforeRead, use string
		want                                                                   bool
	}{
		{name: "same local service", invocation: call, use: read, want: true},
		{name: "different address", invocation: "manager, socket := setupServicePaths(&other, project)", use: read},
		{name: "different read", invocation: call, use: "filepath.Dir(other.State)"},
		{name: "address has escaped", beforeCall: "adjust(&s)", invocation: call, use: read},
		{name: "overwritten after call", invocation: call, beforeRead: `s.State = "/tmp"`, use: read},
		{name: "overwritten in setup", invocation: call, afterWrite: `s.State = "/tmp"`, use: read},
		{name: "skipped write", beforeWrite: `if project == "" { return "", "" }`, invocation: call, use: read},
		{name: "unreachable read", invocation: call, beforeRead: "return", use: read},
		{name: "unreachable invocation", beforeCall: "return", invocation: call, use: read},
		{name: "wrong path operation", invocation: call, use: "filepath.Base(s.State)"},
		{name: "asynchronous invocation", invocation: "go setupServicePaths(&s, project)", use: read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, fmt.Sprintf(
				"package sample\nimport \"path/filepath\"\ntype Service struct { State, Socket string }\nfunc adjust(*Service) {}\nfunc setupServicePaths(s *Service, project string) (string, string) {\n%s\n%s\ns.Socket = filepath.Join(project, \"review.sock\")\n%s\nreturn \"/etc/service\", \"\"\n}\nfunc install(project string) {\ns := Service{}\nother := Service{}\n_ = other\n%s\n%s\n%s\nfor _, dir := range []string{%s} { _ = dir }\n}\n",
				tc.beforeWrite, write, tc.afterWrite, tc.beforeCall, tc.invocation, tc.beforeRead, tc.use))
			decl, written, consumed := at("func setupServicePaths"), at(write), at(tc.use)
			word, value := "Paths", `filepath.Join("/var/lib/service", project)`
			e := Evidence{Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"setup", "Service", word}, Actual: "State", ActualAt: at("State, Socket string"),
					Proof: &NameObjectProof{Expression: "s.State", Assignment: &NameAssignmentWrite{
						PointerCallAt: at(tc.invocation),
						Writes:        []NameAssignmentSite{{At: written, Target: "s.State", Value: value}},
						Use:           NameCodeUse{Declaration: at("func install"), At: consumed, Expression: tc.use},
					}, Words: []NameProofWord{
						{Word: "setup", Role: "context", Fact: ReviewFact{Location: written, Quote: write, Value: "s.State", Text: "Настраивает путь."}},
						{Word: "Service", Role: "context", Fact: ReviewFact{Location: written, Quote: write, Value: "s.State", Text: "Поле службы."}},
						{Word: word, Role: "object", Fact: ReviewFact{Location: written, Quote: write, Value: value, Text: "Путь состояния."}},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "s.State", Value: value, WriteAt: written},
			}
			want := "proof.assignment.use"
			if tc.want {
				want = ""
			}
			assertTargetCheck(t, checkNameEntry(e, decl, identifierWords("setupServicePaths"), source), want)
		})
	}
}
