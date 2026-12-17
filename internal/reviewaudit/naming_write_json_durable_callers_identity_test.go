package reviewaudit

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReview1824UnrelatedMethod(t *testing.T) {
	code, wire := journalInput(journalFixture, "any")
	wire = strings.Replace(wire, `"declaration":"@func writeDeployJournal"`, `"declaration":"@func saveAttempt"`, 1)
	base := code
	code += `
type otherWriter struct{}
func (otherWriter) writeDeployJournal() {}
func unrelated(w otherWriter) { w.writeDeployJournal() }
`
	source0, at0 := nameCurrentProofFixture(t, base)
	e0 := namingWire(t, wire, at0)
	g0 := newQueryGoSource(source0)
	fn0, err := g0.declaration(at0("func writeDeployJournal"))
	if err != nil {
		t.Fatal(err)
	}
	if err := g0.checkNameDurableJSON(e0, fn0); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	source, at := nameCurrentProofFixture(t, code)
	evidence := namingWire(t, wire, at)
	g := newQueryGoSource(source)
	fn, err := g.declaration(at("func writeDeployJournal"))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.checkNameDurableJSON(evidence, fn); err != nil {
		t.Fatalf("unrelated method prevents proof: %v", err)
	}
}

func TestReview1824OtherFileIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, file, body string
		valid            bool
	}{
		{"method", "extra.go", `type other struct{}; func (other) writeDeployJournal() {}; func unrelated(x other) { x.writeDeployJournal() }`, true},
		{"test_local", "extra_test.go", `func unrelated() { writeDeployJournal := 1; _ = writeDeployJournal }`, true},
		{"test_method", "extra_test.go", `type other struct{}; func (other) writeDeployJournal() {}; func unrelated(x other) { x.writeDeployJournal() }`, true},
		{"test_helper_value", "extra_test.go", `var alias = writeDeployJournal`, false},
		{"duplicate_package_function", "extra.go", `func writeDeployJournal() {}`, false},
		{"unresolved", "extra.go", `func unrelated() { missing.writeDeployJournal() }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, wire := journalInput(journalFixture, "any")
			wire = strings.Replace(wire, `"declaration":"@func writeDeployJournal"`, `"declaration":"@func saveAttempt"`, 1)
			source, at := nameCurrentProofFixture(t, code)
			write(t, filepath.Join(source.root, tc.file), "package sample\n"+tc.body+"\n")
			source.names[tc.file] = true
			e := namingWire(t, wire, at)
			g := newQueryGoSource(source)
			fn, err := g.declaration(at("func writeDeployJournal"))
			if err != nil {
				t.Fatal(err)
			}
			err = g.checkNameDurableJSON(e, fn)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
}

func TestReview1824ReferenceIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"local_variable", `func unrelated() { writeDeployJournal := 1; _ = writeDeployJournal }`, true},
		{"local_function", `func unrelated() { writeDeployJournal := func() {}; writeDeployJournal() }`, true},
		{"parameter", `func unrelated(writeDeployJournal int) int { return writeDeployJournal }`, true},
		{"field", `type other struct { writeDeployJournal int }; func unrelated(x other) int { return x.writeDeployJournal }`, true},
		{"method_expression", `type other struct{}; func (other) writeDeployJournal() {}; var unrelated = other.writeDeployJournal`, true},
		{"helper_as_value", `var alias = writeDeployJournal`, false},
		{"helper_call_unlisted", `func extra(p string, a deployAttempt) error { return writeDeployJournal(p, a) }`, false},
		{"helper_in_closure", `var alias = func(p string, a deployAttempt) error { return writeDeployJournal(p, a) }`, false},
		{"unresolved_selector", `func unrelated() { missing.writeDeployJournal() }`, false},
		{"unresolved_receiver", `func unrelated(x missing) { x.writeDeployJournal() }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, wire := journalInput(journalFixture, "any")
			wire = strings.Replace(wire, `"declaration":"@func writeDeployJournal"`, `"declaration":"@func saveAttempt"`, 1)
			code += "\n" + tc.extra + "\n"
			source, at := nameCurrentProofFixture(t, code)
			e := namingWire(t, wire, at)
			g := newQueryGoSource(source)
			fn, err := g.declaration(at("func writeDeployJournal"))
			if err != nil {
				t.Fatal(err)
			}
			err = g.checkNameDurableJSON(e, fn)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
}
