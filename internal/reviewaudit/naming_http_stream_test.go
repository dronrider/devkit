package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameHTTPEventStream(t *testing.T) {
	const fixture = `package sample
import (
	"encoding/json"
	"fmt"
	"net/http"
)
type Reply struct { Status string; Text string }
var other http.ResponseWriter
var backup Reply
func modelFinal(w http.ResponseWriter, final Reply) {
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(kind string, fields map[string]any) {
		fields["type"] = kind
		data, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	text, _ := json.Marshal(final)
	part := map[string]any{"type": "output_text", "text": string(text)}
	key := "response_" + final.Status
	item := map[string]any{"type": "message", "phase": "final_answer", "content": []any{part}}
	send("created", map[string]any{"id": key, "output": []any{}})
	send("added", map[string]any{"index": 0, "item": item})
	send("done", map[string]any{"index": 0, "item": item})
	send("completed", map[string]any{"response": map[string]any{"output": []any{item}}})
}
`
	const wire = `fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)`
	for _, tc := range []struct{ name, from, to, wire, writer, want string }{
		{name: "ordered events and supplied final"},
		{name: "different writer", from: wire, to: `fmt.Fprintf(other, "event: %s\ndata: %s\n\n", kind, data)`, wire: `fmt.Fprintf(other, "event: %s\ndata: %s\n\n", kind, data)`, writer: "other", want: "proof.effect"},
		{name: "wrong event order", from: `send("added"`, to: `send("done"`, want: "порядок"},
		{name: "wrong event type", from: `fields["type"] = kind`, to: `fields["type"] = "created"`, want: "proof.effect"},
		{name: "wrong phase in final frame", from: `"phase": "final_answer"`, to: `"phase": "commentary"`, want: "поле"},
		{name: "wrong final", from: "json.Marshal(final)", to: "json.Marshal(backup)", want: "proof.effect"},
		{name: "same final path carries other text", from: `"text": string(text)`, to: `"text": "other", "unused": string(text)`, want: "финал"},
		{name: "final detached from outgoing event", from: "[]any{item}}})", to: "[]any{part}}})", want: "поле"},
		{name: "reassigned writer", from: "text, _ :=", to: "w = other\n\ttext, _ :=", want: "proof.effect"},
		{name: "unreached final event", from: `send("completed"`, to: "return\n\tsend(\"completed\"", want: "proof.effect"},
		{name: "wrong media type", from: "text/event-stream", to: "application/json", want: "proof.effect"},
		{name: "replaced marshalled payload", from: "kind, data)", to: "kind, kind)", wire: `fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, kind)`, want: "proof.effect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := strings.Replace(fixture, tc.from, tc.to, 1)
			if tc.from == "" {
				input = fixture
			}
			actualWire := wire
			if tc.wire != "" {
				actualWire = tc.wire
			}
			writer := tc.writer
			if writer == "" {
				writer = "w"
			}
			source, at := nameCurrentProofFixture(t, input)
			ref := at(actualWire)
			fact := ReviewFact{Location: ref, Quote: actualWire, Value: "kind", Text: "Тип события передаётся в кадре."}
			effect := NameSystemWrite{Kind: "http_sse", Stream: &NameEventStream{
				Events:      []string{"created", "added", "done", "completed"},
				PayloadPath: []string{"response", "output", "0", "content", "0", "text"},
				Properties: []NameEventStreamProperty{
					{Event: 1, Path: []string{"item", "type"}, Value: "message"},
					{Event: 2, Path: []string{"item", "content", "0", "type"}, Value: "output_text"},
					{Event: 3, Path: []string{"response", "output", "0", "phase"}, Value: "final_answer"},
				},
			}}

			e := Evidence{
				Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{
					Expected: []string{"model", "Final"}, Actual: writer, ActualAt: ref,
					Proof: &NameObjectProof{Expression: actualWire, Effect: &effect, Words: []NameProofWord{
						{Word: "model", Role: "context", Fact: fact}, {Word: "Final", Role: "context", Fact: fact},
					}},
				},
				WriteEvidence: &WriteEvidence{Word: new("Final"), Target: writer, Value: "data", WriteAt: ref},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func modelFinal"), identifierWords("modelFinal"), source), tc.want)
		})
	}
}

func TestNameTransportTemplates(t *testing.T) {
	for _, kind := range []string{"http_sse", "stdin_jsonl"} {
		t.Run(kind, func(t *testing.T) {
			templates, err := EvidenceTemplates("", "STYLE-001", "writes", "sample.go:1#fixtureFinish", "checked", kind)
			if err != nil {
				t.Fatal(err)
			}
			entry := templates[0]
			proof := entry.ObjectComparison.Proof
			if proof == nil || proof.Effect == nil || proof.Effect.Kind != kind || proof.Expression == "" ||
				entry.WriteEvidence.Target == "" || entry.WriteEvidence.Value == "" {
				t.Fatalf("нет формы записи для %q", kind)
			}
			switch kind {
			case "http_sse":
				if stream := proof.Effect.Stream; stream == nil || len(stream.Events) == 0 || len(stream.PayloadPath) == 0 {
					t.Fatalf("форма потока не содержит событий или пути к финалу")
				}
			case "stdin_jsonl":
				if stdin := proof.Effect.Stdin; stdin == nil || stdin.Factory == "" || len(entry.WriteEvidence.Calls) == 0 {
					t.Fatalf("форма stdin не содержит фабрики или вызова")
				}
			}
		})
	}
}
