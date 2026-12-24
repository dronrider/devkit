package reviewaudit

import "testing"

func TestNameJSONStreamBindsConnectionAndPayload(t *testing.T) {
	const socket = "json.NewEncoder(conn).Encode(payload)"
	const stdout = "json.NewEncoder(os.Stdout).Encode(payload)"
	const accepted = "conn, err := listener.AcceptUnix()"
	for _, tc := range []struct {
		name, before, call, target, actual, payload, open, want string
	}{
		{name: "socket", call: socket, target: "conn", actual: "conn"},
		{name: "stdout", call: stdout, target: "os.Stdout", actual: "Stdout"},
		{name: "stdout_rebound", before: "os.Stdout = os.Stderr", call: stdout, target: "os.Stdout", actual: "Stdout", want: "исходным выходным потоком"},
		{name: "stdout_closed", before: "_ = os.Stdout.Close()", call: stdout, target: "os.Stdout", actual: "Stdout", want: "исходным выходным потоком"},
		{name: "reads_and_deferred_close", before: "defer conn.Close(); _, _ = read(conn)", call: socket, target: "conn", actual: "conn"},
		{name: "cancellation", before: "stop := context.AfterFunc(ctx, func() { _ = conn.Close() }); defer stop()", call: socket, target: "conn", actual: "conn"},
		{name: "typed_accept", before: accepted + "; if err != nil { return err }", call: socket, target: "conn", actual: "conn", open: accepted},
		{name: "unchecked_accept", before: accepted + "; _ = err", call: socket, target: "conn", actual: "conn", open: accepted, want: "тот же открытый UnixConn"},
		{name: "immediately_closed", before: "_ = conn.Close()", call: socket, target: "conn", actual: "conn", want: "тот же открытый UnixConn"},
		{name: "nested_defer", before: "func() { defer conn.Close() }()", call: socket, target: "conn", actual: "conn", want: "тот же открытый UnixConn"},
		{name: "connection_rebound", before: "conn = other", call: socket, target: "conn", actual: "conn", want: "тот же открытый UnixConn"},
		{name: "connection_alias", before: "alias := conn; _ = alias.Close()", call: socket, target: "conn", actual: "conn", want: "тот же открытый UnixConn"},
		{name: "unverified_reader", before: "closingRead(conn)", call: socket, target: "conn", actual: "conn", want: "тот же открытый UnixConn"},
		{name: "another_target", call: socket, target: "other", actual: "conn", want: "фактический поток"},
		{name: "another_payload", call: socket, target: "conn", actual: "conn", payload: "otherPayload", want: "точного значения JSON"},
		{name: "before_unconditional_return", before: "return nil", call: stdout, target: "os.Stdout", actual: "Stdout", want: "достижимое кодирование"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parameters := "ctx context.Context, conn, other *net.UnixConn, payload, otherPayload any"
			if tc.open != "" {
				parameters = "listener *net.UnixListener, payload any"
			}
			source, at := nameCurrentProofFixture(t, `package sample
import "context"
import "encoding/json"
import "io"
import "net"
import "os"
func read(r io.Reader) ([]byte, error) { return io.ReadAll(io.LimitReader(r, 1024)) }
func closingRead(conn *net.UnixConn) { _ = conn.Close() }
func send(`+parameters+`) error {
 `+tc.before+`
 return `+tc.call+`
}
`)
			value, open := tc.payload, ""
			if value == "" {
				value = "payload"
			}
			if tc.open != "" {
				open = at(tc.open)
			}
			word, encodeAt := "send", at(tc.call)
			evidence := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: tc.actual, ActualAt: encodeAt,
					Proof: &NameObjectProof{Expression: tc.call, Effect: &NameSystemWrite{Kind: "json_stream", OpenAt: open},
						Words: []NameProofWord{{Word: word, Role: "context", Fact: ReviewFact{
							Location: encodeAt, Quote: tc.call, Value: "payload", Text: "Ответ кодируется в заданный поток.",
						}}}},
				},
				WriteEvidence: &WriteEvidence{Word: &word, Target: tc.target, Value: value, WriteAt: encodeAt},
			}
			assertTargetCheck(t, checkNameEntry(evidence, at("func send"), []string{word}, source), tc.want)
		})
	}
}
