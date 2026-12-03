package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameProcessInput(t *testing.T) {
	const wire = `p.input.Write(append(body, '\n'))`
	const dispatch = `session.process.request("job/finish", map[string]any{"retain": true, "final": final})`
	const forward = `p.transmit(method, params)`
	const fixture = `package sample
import (
	"encoding/json"
	"io"
	"os/exec"
)
type Process struct {
	command *exec.Cmd
	input io.WriteCloser
	backup io.WriteCloser
}
type Session struct { process *Process; other *Process }
type Reply struct { Text string }
func open() (*Process, error) {
	command := exec.Command("sample")
	pipe, err := command.StdinPipe()
	if err != nil { return nil, err }
	if err := command.Start(); err != nil { return nil, err }
	process := &Process{command: command, input: pipe}
	return process, nil
}
func fixtureFinish(session *Session) error {
	final := Reply{Text: "complete"}
	return session.process.request("job/finish", map[string]any{"retain": true, "final": final})
}
func (p *Process) request(method string, params any) error {
	return p.transmit(method, params)
}
func (p *Process) transmit(method string, params any) error {
	body, err := json.Marshal(struct {
		Method string ` + "`json:\"method\"`" + `
		Params any ` + "`json:\"params\"`" + `
	}{method, params})
	if err != nil { return err }
	_, writeErr := p.input.Write(append(body, '\n'))
	return writeErr
}
`
	for _, tc := range []struct{ name, from, to, forward, dispatch, wire, want string }{
		{name: "same method and params on child input"},
		{name: "different receiver", from: `session.process.request`, to: `session.other.request`, dispatch: `session.other.request("job/finish", map[string]any{"retain": true, "final": final})`, want: "получатель"},
		{name: "different payload argument", from: `"retain": true`, to: `"retain": false`, dispatch: `session.process.request("job/finish", map[string]any{"retain": false, "final": final})`, want: "параметры"},
		{name: "different method forwarded", from: forward, to: `p.transmit("job/start", params)`, forward: `p.transmit("job/start", params)`, want: "параметры"},
		{name: "different parseable sink", from: "input: pipe", to: "backup: pipe", want: "StdinPipe"},
		{name: "pipe belongs to a different command", from: "pipe, err := command.StdinPipe()", to: "second := exec.Command(\"second\")\n\tpipe, err := second.StdinPipe()", want: "StdinPipe"},
		{name: "receiver input overwritten", from: "_, writeErr := ", to: "p.input = p.backup\n\t_, writeErr := ", want: "stdin"},
		{name: "different serialized contents", from: "}{method, params})", to: "}{method, nil})", want: "параметры"},
		{name: "different JSON key", from: `json:"params"`, to: `json:"other"`, want: "параметры"},
		{name: "write before marshal error checked", from: "if err != nil { return err }\n\t_, writeErr := " + wire, to: "_, writeErr := " + wire + "\n\tif err != nil { return err }", want: "ошибке"},
		{name: "write in unreachable block", from: "_, writeErr :=", to: "return nil\n\t_, writeErr :=", want: "достижим"},
		{name: "omits stdin line delimiter", from: wire, to: "p.input.Write(body)", wire: "p.input.Write(body)", want: "JSONL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Replace(fixture, tc.from, tc.to, 1)
			if tc.from == "" {
				input = fixture
			}
			pick := func(defaultValue, changed string) string {
				if changed != "" {
					return changed
				}
				return defaultValue
			}
			actualWire := pick(wire, tc.wire)
			firstCall := pick(dispatch, tc.dispatch)
			secondCall := pick(forward, tc.forward)
			_, firstArgs, _ := strings.Cut(firstCall, "(")
			_, firstParams, _ := strings.Cut(firstArgs, ", ")
			argument := strings.TrimSuffix(firstParams, ")")
			_, nextArgs, _ := strings.Cut(secondCall, "(")
			forwardedMethod, _, _ := strings.Cut(nextArgs, ", ")
			value := strings.TrimSuffix(strings.TrimPrefix(actualWire, "p.input.Write("), ")")
			source, at := nameCurrentProofFixture(t, input)
			ref := at(actualWire)
			fact := ReviewFact{Location: at(firstCall), Quote: firstCall, Value: `"job/finish"`, Text: "Отправляет процедуре команду завершения."}
			effect := NameSystemWrite{Kind: "stdin_jsonl", Stdin: &NameProcessInput{
				Factory: at("func open"), Receiver: "session.process", Method: "job/finish",
				Params: `map[string]any{"retain": true, "final": final}`, MethodKey: "method", ParamsKey: "params",
			}}

			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{"fixture", "Finish"}, Actual: "input", ActualAt: ref,
					Proof: &NameObjectProof{Expression: actualWire, Effect: &effect, Words: []NameProofWord{
						{Word: "fixture", Role: "context", Fact: fact}, {Word: "Finish", Role: "context", Fact: fact},
					}},
				},
				WriteEvidence: &WriteEvidence{Word: new("Finish"), Target: "p.input", Value: value, WriteAt: ref,
					Calls: []NameWriteCall{
						{At: at(firstCall), Declaration: at("func (p *Process) request"), Bindings: []NameCallBinding{{"method", `"job/finish"`}, {"params", argument}}},
						{At: at(secondCall), Declaration: at("func (p *Process) transmit"), Bindings: []NameCallBinding{{"method", forwardedMethod}, {"params", "params"}}},
					},
				},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func fixtureFinish"), identifierWords("fixtureFinish"), source), tc.want)
		})
	}
}
