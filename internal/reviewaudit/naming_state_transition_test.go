package reviewaudit

import "testing"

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
