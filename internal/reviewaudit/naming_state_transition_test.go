package reviewaudit

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNameAssignmentRequiresVerifiedNestedFieldRead(t *testing.T) {
	source, at := nameProofFixture(t, `package samples
	type item struct{ text string }
	type entry struct{ final item }
	func store(first, second *entry) string {
		before := first.final.text
		first.final.text = "saved"
		return second.final.text + before
	}
	`)
	g := newQueryGoSource(source)
	declaration := at("func store")
	fn, err := g.declaration(declaration)
	if err != nil {
		t.Fatal(err)
	}
	writeAt := at("first.final.text =")
	proof := &NameObjectProof{Expression: "first.final.text", Assignment: &NameAssignmentWrite{
		Writes: []NameAssignmentSite{{At: writeAt, Target: "first.final.text", Value: `"saved"`}},
	}}
	e := Evidence{
		ObjectComparison: &NameObjectComparison{Actual: "text", ActualAt: writeAt, Proof: proof},
		WriteEvidence:    &WriteEvidence{WriteAt: writeAt},
	}
	for _, tc := range []struct {
		name, line, expression string
	}{
		{"before write", "before :=", "first.final.text"},
		{"different instance", "return second", "second.final.text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof.Assignment.Use = NameCodeUse{Declaration: declaration, At: at(tc.line), Expression: tc.expression}
			assertTargetCheck(t, g.checkNameAssignment(e, fn, fn), "читает text")
		})
	}
}

func TestNameAssignmentReadsAdjacentNestedField(t *testing.T) {
	for _, tc := range []struct {
		name, tag, before, between, receiver, want string
	}{
		{name: "same field", tag: "kind", receiver: "first"},
		{name: "different receiver", tag: "kind", receiver: "second", want: "читает text"},
		{name: "unreachable case", tag: `"other"`, receiver: "first", want: "читает text"},
		{name: "unreachable write", tag: "kind", before: "return \"\"", receiver: "first", want: "читает text"},
		{name: "intervening write", tag: "kind", between: `second.final.text = "replaced"`, receiver: "first", want: "читает text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := tc.receiver + ".final.text"
			source, at := nameCurrentProofFixture(t, `package sample
type item struct{ text string }
type entry struct{ final item }
func fill(first, second *entry, kind string, enabled bool) string {
	switch `+tc.tag+` {
	case "names":
		if enabled {
			`+tc.before+`
			first.final.text = "saved"
			`+tc.between+`
			observed := `+read+`
			return observed
		}
	}
	return ""
}
`)
			g := newQueryGoSource(source)
			declaration := at("func fill")
			fn, err := g.declaration(declaration)
			if err != nil {
				t.Fatal(err)
			}
			writeAt := at("first.final.text =")
			proof := &NameObjectProof{Expression: "first.final.text", Assignment: &NameAssignmentWrite{
				Writes: []NameAssignmentSite{{At: writeAt, Target: "first.final.text", Value: `"saved"`}},
				Use:    NameCodeUse{Declaration: declaration, At: at("observed :="), Expression: read},
			}}
			e := Evidence{
				ObjectComparison: &NameObjectComparison{Actual: "text", ActualAt: writeAt, Proof: proof},
				WriteEvidence:    &WriteEvidence{WriteAt: writeAt},
			}
			assertTargetCheck(t, g.checkNameAssignment(e, fn, fn), tc.want)
		})
	}
}

func transitionProofFixture(t *testing.T, writer, observer string) (*queryGoSource, func(string) string, func(string) string) {
	t.Helper()
	source, writeAt := nameCurrentProofFixture(t, writer)
	const test = "sample_test.go"
	write(t, filepath.Join(source.root, test), observer)
	source.names[test] = true
	return newQueryGoSource(source), writeAt, func(pattern string) string {
		pos := strings.Index(observer, pattern)
		if pos < 0 {
			t.Fatalf("нет строки %q в тесте", pattern)
		}
		return test + ":" + strconv.Itoa(1+strings.Count(observer[:pos], "\n"))
	}
}

func TestNameStateTestBindsDeletedKey(t *testing.T) {
	const writer = `package sample
	type registry struct {
	   values map[string]*int
	}
	func (r *registry) erase(key string) {
		delete(r.values, key)
	}
	`
	const test = `package sample
	import "testing"
	func TestEntry(t *testing.T) {
		item := 1
		r := &registry{values: map[string]*int{"one": &item, "two": &item}}
		r.erase("one")
		if _, present := r.values["one"]; present { t.Fatal("still present") }
	}
	`
	for _, tc := range []struct{ name, key, read, source, want string }{
		{"accepted", "one", `r.values["one"]`, writer, ""},
		{"different key", "two", `r.values["one"]`, writer, "того же ключа"},
		{"different reader key", "one", `r.values["two"]`, writer, "того же ключа"},
		{"restored before reading", "one", `r.values["one"]`, strings.Replace(writer, "delete(r.values, key)", "delete(r.values, key)\n r.values[key] = nil", 1), "того же ключа"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(test, `r.erase("one")`, `r.erase("`+tc.key+`")`, 1)
			code = strings.Replace(code, `r.values["one"]`, tc.read, 1)
			g, src, probe := transitionProofFixture(t, tc.source, code)
			fn, err := g.declaration(src("func (r"))
			if err != nil {
				t.Fatal(err)
			}
			call := probe("r.erase(")
			decl := probe("func TestEntry")
			e := stateWriteEvidence(src("delete("), "values", src("values map"), "r.values", "key",
				NameCodeUse{decl, probe("if _, present"), tc.read},
				&NameStateWrite{Kind: "map_delete_test", Calls: []NameStateCall{{decl, call}}})
			e.ObjectComparison.Proof.Expression = "delete(r.values, key)"
			assertTargetCheck(t, g.checkNameWriteProof(e, fn), tc.want)
		})
	}
}

func TestNameStateTestBindsFieldAndGeneration(t *testing.T) {
	const writer = `package sample
	import "sync"
	type packet struct{ generation string }
	type summary struct {
		answer *packet
	}
	type queue struct{ latest summary; next string; mu sync.Mutex }
	func (q *queue) acknowledge(p packet) {
		q.mu.Lock()
		defer q.mu.Unlock()
		switch {
		case q.next == p.generation && q.latest.answer != nil:
			q.latest.answer = nil
		}
	}
	`
	const test = `package sample
	import "testing"
	func packetFor(id string) packet { return packet{generation: id} }
	func TestAcknowledgement(t *testing.T) {
		input := packetFor("next")
		q := &queue{next: input.generation, latest: summary{answer: &input}}
		other := &queue{}
		q.acknowledge(input)
		if q.latest.answer != nil { t.Fatal("still pending", other) }
	}
	`
	for _, tc := range []struct{ name, source, code, observe, want string }{
		{"accepted", writer, test, "q.latest.answer", ""},
		{"wrong generation", writer, strings.Replace(test, "q.acknowledge(input)", `q.acknowledge(packetFor("other"))`, 1), "q.latest.answer", "того же поколения"},
		{"wrong object", writer, strings.Replace(test, "if q.latest.answer", "if other.latest.answer", 1), "other.latest.answer", "исходного экземпляра"},
		{"read before call", writer, strings.Replace(test, "q.acknowledge(input)\n\t\tif q.latest.answer != nil { t.Fatal(\"still pending\", other) }", "if q.latest.answer != nil { t.Fatal(\"still pending\", other) }\n q.acknowledge(input)", 1), "q.latest.answer", "сразу после вызова"},
		{"inverted guard", strings.Replace(writer, "q.next == p.generation", "q.next != p.generation", 1), test, "q.latest.answer", "того же поколения"},
		{"deferred replacement", strings.Replace(writer, "defer q.mu.Unlock()", "defer func(){ q.latest.answer = &p }()", 1), test, "q.latest.answer", "того же поколения"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, src, probe := transitionProofFixture(t, tc.source, tc.code)
			fn, err := g.declaration(src("func (q"))
			if err != nil {
				t.Fatal(err)
			}
			decl := probe("func TestAcknowledgement")
			e := stateWriteEvidence(src("q.latest.answer = nil"), "answer", src("answer *packet"), "q.latest.answer", "nil",
				NameCodeUse{decl, probe("if " + tc.observe), tc.observe},
				&NameStateWrite{Kind: "field_test", GuardAt: src("case q.next"), Calls: []NameStateCall{{decl, probe("q.acknowledge(")}}})
			assertTargetCheck(t, g.checkNameWriteProof(e, fn), tc.want)
		})
	}
}

func TestNameStateTestUsesTheObservedGenerationMember(t *testing.T) {
	const writer = `package sample
	type packet struct{ generation, scope string }
	type queue struct{ next, scope string; latest packet }
	func (q *queue) publish(p packet) bool {
		if q.next == p.generation {
			q.latest = p
			return true
		}
		return false
	}
	`
	const test = `package sample
	import "testing"
	func TestGeneration(t *testing.T) {
		q := &queue{next: "next", scope: "chat"}
		if q.publish(packet{generation: "old", scope: "chat"}) { t.Fatal("replaced by old generation") }
		if !q.publish(packet{generation: "next", scope: "chat"}) { t.Fatal("valid generation refused") }
		if got := q.latest; got.generation != "next" { t.Fatal("unexpected generation") }
	}
	`
	for _, tc := range []struct{ name, comparison, want string }{
		{"confirmed generation", "q.next == p.generation", ""},
		{"same scope is not the generation", "q.scope == p.scope", "того же поколения"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := strings.Replace(writer, "q.next == p.generation", tc.comparison, 1)
			g, src, probe := transitionProofFixture(t, code, test)
			fn, err := g.declaration(src("func (q"))
			if err != nil {
				t.Fatal(err)
			}
			decl := probe("func TestGeneration")
			e := stateWriteEvidence(src("q.latest = p"), "latest", src("type queue struct"), "q.latest", "p",
				NameCodeUse{decl, probe("if got := q.latest"), "q.latest"},
				&NameStateWrite{Kind: "field_test", GuardAt: src(tc.comparison), Calls: []NameStateCall{{decl, probe("if !q.publish")}}})
			assertTargetCheck(t, g.checkNameWriteProof(e, fn), tc.want)
		})
	}
}
