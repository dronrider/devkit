package reviewaudit

import (
	"fmt"
	"testing"
)

func TestNameUnixSocketWrite(t *testing.T) {
	const dial = `dialer.DialContext(ctx, "unix", socket)`
	const write = `conn.Write(body)`
	const read = `io.ReadAll(io.LimitReader(conn, 128))`
	const delegated = `requestSocket(ctx, profile.Socket, body)`
	for _, tc := range []struct {
		name, dial, beforeWrite, read, route, want string
		conditionalWrite                           bool
	}{
		{name: "same socket"},
		{name: "mode from input", route: `switch profile.Mode { case "local": return ` + delegated + ` }; return nil`},
		{name: "dead mode", route: `switch "team" { case "local": return ` + delegated + ` }; return nil`, want: "достижимый вызов"},
		{name: "call after return in case", route: `switch profile.Mode { case "local": return nil; return ` + delegated + ` }; return nil`, want: "достижимый вызов"},
		{name: "duplicate mode", route: `switch profile.Mode { case "local": return nil; case "local": return ` + delegated + ` }; return nil`, want: "достижимый вызов"},
		{name: "changed mode", route: `profile.Mode = "team"; switch profile.Mode { case "local": return ` + delegated + ` }; return nil`, want: "достижимый вызов"},
		{name: "TCP dial", dial: `dialer.DialContext(ctx, "tcp", socket)`, want: "Unix"},
		{name: "replacement connection", beforeWrite: `conn = unrelated`, want: "том же соединении"},
		{name: "deferred close", beforeWrite: `defer conn.Close()`},
		{name: "connection closed", beforeWrite: `_ = conn.Close()`, want: "сокет закрывается"},
		{name: "connection escaped", beforeWrite: `save(conn)`, want: "неизвестной операции"},
		{name: "unrelated reader", read: `io.ReadAll(io.LimitReader(unrelated, 128))`, want: "тот же сокет"},
		{name: "unreachable write", beforeWrite: "return nil", want: "достижимый вызов Write"},
		{name: "write only in another branch", conditionalWrite: true, want: "достижимый вызов Write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open, receive := dial, read
			if tc.dial != "" {
				open = tc.dial
			}
			if tc.read != "" {
				receive = tc.read
			}
			send := "_, _ = " + write
			if tc.conditionalWrite {
				send = "if len(body) != 0 { " + send + " }"
			}
			source, at := nameCurrentProofFixture(t, fmt.Sprintf(`package sample
import ("context"; "io"; "net")
var unrelated net.Conn
func save(net.Conn) {}
type Profile struct { Mode, Socket string }
func requestSocket(ctx context.Context, socket string, body []byte) error {
	dialer := net.Dialer{}
	conn, err := %s
	if err != nil { return err }
	%s
	%s
	_, err = %s
	return err
}
func exchange(ctx context.Context, profile Profile, body []byte) error {
	%s
}
`, open, tc.beforeWrite, send, receive, tc.route))
			word, symbol, declaration := "Socket", "requestSocket", at("func requestSocket")
			words := []string{"request", word}
			var calls []NameWriteCall
			if tc.route != "" {
				word, symbol, declaration = "exchange", "exchange", at("func exchange")
				words = []string{word}
				calls = []NameWriteCall{{At: at(delegated), Declaration: at("func requestSocket"), Bindings: []NameCallBinding{
					{Parameter: "ctx", Argument: "ctx"}, {Parameter: "socket", Argument: "profile.Socket"}, {Parameter: "body", Argument: "body"},
				}}}
			}
			fact := ReviewFact{Location: at(open), Quote: open, Value: "socket", Text: "Устанавливает соединение с указанным путём."}
			wordProof := make([]NameProofWord, 0, len(words))
			for _, term := range words {
				role := "context"
				if term == "Socket" {
					role = "object"
				}
				wordProof = append(wordProof, NameProofWord{Word: term, Role: role, Fact: fact})
			}
			entry := Evidence{Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: words, Actual: "conn", ActualAt: at(write),
					Proof: &NameObjectProof{Expression: write, Words: wordProof, Effect: &NameSystemWrite{
						Kind: "unix_socket_write", OpenAt: at(open), Path: "socket",
						Use: &NameCodeUse{Declaration: at("func requestSocket"), At: at(receive), Expression: receive},
					}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "conn", Value: "body", WriteAt: at(write), Calls: calls}}
			assertTargetCheck(t, checkNameEntry(entry, declaration, identifierWords(symbol), source), tc.want)
		})
	}
}
