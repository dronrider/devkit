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
	"net/http/httptest"
	"testing"
)
type Reply struct {
	Status string ` + "`json:\"status\"`" + `
	Text string ` + "`json:\"text\"`" + `
}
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
func TestFixture(t *testing.T) {
	t.Run("handler", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/responses" {
				http.NotFound(w, r)
				return
			}
			reply := Reply{Status:"done", Text:"готово"}
			modelFinal(w, reply)
		}))
		defer server.Close()
	})
}
func dormant(name string, test func(*testing.T)) {}
`
	const wire = `fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)`
	for _, tc := range []struct{ name, from, to, wire, writer, handlerCall, want string }{
		{name: "ordered events and supplied final"},
		{
			name: "serialized final passes through a local alias",
			from: `part := map[string]any{"type": "output_text", "text": string(text)}`,
			to:   "copyText := text\n\t" + `part := map[string]any{"type": "output_text", "text": string(copyText)}`,
		},
		{
			name: "local frame is reassigned",
			from: `key := "response_" + final.Status`,
			to:   "part = map[string]any{}\n\t" + `key := "response_" + final.Status`,
			want: "proof.effect: данные кадров должны исходить из неизменяемых локальных значений",
		},
		{name: "different writer", from: wire, to: `fmt.Fprintf(other, "event: %s\ndata: %s\n\n", kind, data)`, wire: `fmt.Fprintf(other, "event: %s\ndata: %s\n\n", kind, data)`, writer: "other", want: "proof.effect"},
		{name: "added index disagrees with completed", from: `send("added", map[string]any{"index": 0`, to: `send("added", map[string]any{"index": 5`, want: "позиция"},
		{name: "done index disagrees with completed", from: `send("done", map[string]any{"index": 0`, to: `send("done", map[string]any{"index": 5`, want: "позиция"},
		{name: "different message object", from: `"index": 0, "item": item`, to: `"index": 0, "item": map[string]any{"type": "message", "phase": "final_answer", "content": []any{part}}`, want: "позиция"},
		{name: "wrong event order", from: `send("added"`, to: `send("done"`, want: "порядок"},
		{name: "wrong event type", from: `fields["type"] = kind`, to: `fields["type"] = "created"`, want: "proof.effect"},
		{name: "wrong phase in final frame", from: `"phase": "final_answer"`, to: `"phase": "commentary"`, want: "поле"},
		{name: "wrong final", from: "json.Marshal(final)", to: "json.Marshal(backup)", want: "proof.effect"},
		{name: "same final path carries other text", from: `"text": string(text)`, to: `"text": "other", "unused": string(text)`, want: "финал"},
		{name: "final detached from outgoing event", from: "[]any{item}}})", to: "[]any{part}}})", want: "поле"},
		{name: "reassigned writer", from: "text, _ :=", to: "w = other\n\ttext, _ :=", want: "proof.effect"},
		{name: "unreached final event", from: `send("completed"`, to: "return\n\tsend(\"completed\"", want: "proof.effect"},
		{name: "wrong final JSON tag", from: `json:"text"`, to: `json:"other"`, want: "input_fields"},
		{name: "omitted final JSON field", from: `json:"text"`, to: `json:"-"`, want: "input_fields"},
		{name: "skipped HTTP registration", from: "t.Run(", to: "dormant(", want: "handler"},
		{name: "unreachable call from handler", from: "modelFinal(w, reply)", to: "return\n\t\t\tmodelFinal(w, reply)", want: "handler"},
		{name: "different writer from handler", from: "modelFinal(w, reply)", to: "modelFinal(other, reply)", handlerCall: "modelFinal(other, reply)", want: "handler"},
		{name: "different handler input source", from: `Reply{Status:"done", Text:"готово"}`, to: "backup", want: "handler"},
		{name: "different final from handler", from: "modelFinal(w, reply)", to: "modelFinal(w, backup)", handlerCall: "modelFinal(w, backup)", want: "handler"},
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
			handlerCall := tc.handlerCall
			if handlerCall == "" {
				handlerCall = "modelFinal(w, reply)"
			}
			fact := ReviewFact{Location: ref, Quote: actualWire, Value: "kind", Text: "Тип события передаётся в кадре."}
			effect := NameSystemWrite{Kind: "http_sse", Stream: &NameEventStream{
				Events:      []string{"created", "added", "done", "completed"},
				PayloadPath: []string{"response", "output", "0", "content", "0", "text"},
				InputFields: []NameEventStreamField{{Field: "Status", JSON: "status"}, {Field: "Text", JSON: "text"}},
				Handler: &NameEventStreamHandler{
					Declaration: at("func TestFixture"), RegisterAt: at("httptest.NewServer"), CallAt: at(handlerCall), Input: "reply", InputValue: `Reply{Status: "done", Text: "готово"}`,
				},
				OutputLinks: []NameEventStreamOutputLink{
					{Event: 1, IndexPath: []string{"index"}, ItemPath: []string{"item"}, OutputPath: []string{"response", "output"}},
					{Event: 2, IndexPath: []string{"index"}, ItemPath: []string{"item"}, OutputPath: []string{"response", "output"}},
				},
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
				if stdin := proof.Effect.Stdin; stdin == nil || stdin.Peer == nil || stdin.Peer.CommandAt == "" || len(entry.WriteEvidence.Calls) == 0 {
					t.Fatalf("форма stdin не содержит фабрики или вызова")
				}
			}
		})
	}
}
