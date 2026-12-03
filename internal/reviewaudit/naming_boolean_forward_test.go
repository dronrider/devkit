package reviewaudit

import (
	"strings"
	"testing"
)

func TestNameBooleanForwardThroughReturnedPredicate(t *testing.T) {
	const source = `package sample
	type verifier struct{}
	type otherVerifier struct{}
	type answer bool
	const disabled = false
	func (q *verifier) amountExpected(a, b int) bool {
		return a == b && b != 0
	}
	func (q *otherVerifier) amountExpected(a, b int) bool { return true }
	func (q *verifier) compare(mode int, enabled bool, a, b int) bool {
		switch mode {
		case 0:
			return enabled && q.amountExpected(a, b) || a > b
		}
		return false
	}
	func unused(bool) bool { return false }
	func (q *verifier) show(mode int, enabled bool, a, b int) bool {
		if !q.compare(mode, enabled, a, b) { return false }
		return true
	}
	`
	const expr = "a == b && b != 0"
	const intermediate = "return enabled && q.amountExpected(a, b) || a > b"
	const consumer = "!q.compare(mode, enabled, a, b)"
	for _, tc := range []struct {
		name, from, to, returned, call, condition, stated, want string
	}{
		{name: "compound return in switch case"},
		{name: "ignored computation", from: intermediate, to: "q.amountExpected(a, b)\n\t\t\treturn enabled", returned: "return enabled", want: "возвращаемом предикате"},
		{name: "unrelated return anchor", returned: "return false\n\t}", want: "возвращаемом предикате"},
		{name: "masked by a preceding constant", from: intermediate, to: "return disabled && q.amountExpected(a, b) || a > b", returned: "return disabled", want: "возвращаемом предикате"},
		{name: "masked by a following constant", from: intermediate, to: "return q.amountExpected(a, b) || true", returned: "return q.amountExpected", want: "возвращаемом предикате"},
		{name: "masked by a constant argument", from: consumer, to: "!q.compare(mode, false, a, b)", condition: "!q.compare(mode, false, a, b)", want: "возвращаемом предикате"},
		{name: "different method on a local receiver", from: intermediate, to: "another := &otherVerifier{}\n\t\t\treturn enabled && another.amountExpected(a, b) || a > b", returned: "return enabled", call: "another.amountExpected(a, b)", want: "к указанным объявлениям"},
		{name: "different result type", from: "compare(mode int, enabled bool, a, b int) bool", to: "compare(mode int, enabled bool, a, b int) answer", want: "возвращающим bool"},
		{name: "wrong condition evidence", stated: "q.compare(mode, enabled, a, b)", want: "условие конечного потребителя"},
		{name: "masked final condition", from: consumer, to: "true || !q.compare(mode, enabled, a, b)", condition: "true || !q.compare(mode, enabled, a, b)", want: "условие конечного потребителя"},
		{name: "call passed to an unrelated helper", from: consumer, to: "unused(q.compare(mode, enabled, a, b))", condition: "unused(q.compare(mode, enabled, a, b))", want: "условие конечного потребителя"},
		{name: "unreachable return", from: "switch mode {", to: "switch 1 {", want: "возвращаемом предикате"},
		{name: "unreachable return after dynamic case", from: "switch mode {", to: "switch 1 {\n\t\tcase a: return false", want: "возвращаемом предикате"},
		{name: "case returns before predicate", from: "case 0:", to: "case 0: return false", want: "возвращаемом предикате"},
		{name: "case can continue after conditional return", from: "case 0:", to: "case 0: if a < 0 { return false }"},
		{name: "unreachable source return", from: "return " + expr, to: "if false { return " + expr + " }\n\t\treturn false", want: "возвращаемом предикате"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := source
			if tc.from != "" {
				body = strings.Replace(body, tc.from, tc.to, 1)
			}
			input, at := nameCurrentProofFixture(t, body)
			returnAt := at("return " + expr)
			sourceAt := at("func (q *verifier) amountExpected")
			returnSite := intermediate
			if tc.returned != "" {
				returnSite = tc.returned
			}
			callSite := "q.amountExpected(a, b)"
			if tc.call != "" {
				callSite = tc.call
			}
			condition := consumer
			if tc.condition != "" {
				condition = tc.condition
			}
			use := condition
			if tc.stated != "" {
				use = tc.stated
			}
			consumerAt := at("if " + condition)
			word := "Expected"
			e := Evidence{
				Object: sourceAt + "#verifier.amountExpected", Check: "result", Result: "checked", Location: sourceAt,
				ObjectComparison: &NameObjectComparison{
					Expected: []string{"amount", word}, Actual: expr, ActualAt: returnAt,
					Proof: &NameObjectProof{Expression: expr, Type: "bool", Words: []NameProofWord{
						{Word: "amount", Role: "object", Fact: ReviewFact{Location: returnAt, Quote: "a == b", Value: "a == b", Text: "Сравнивается сумма."}},
						{Word: word, Role: "condition", Fact: ReviewFact{Location: returnAt, Quote: "b != 0", Value: "b != 0", Text: "Ожидается ненулевая сумма."}},
					}},
				},
				ResultEvidence: &ResultEvidence{
					Word: &word, Returned: expr, ReturnAt: returnAt, Consumer: "show", ConsumerAt: consumerAt,
					Flow: &NameResultFlow{
						Caller: at("func (q *verifier) compare"), CallAt: at(callSite), UseExpression: use,
						Forward: []NameResultHop{{ReturnAt: at(returnSite), Caller: at("func (q *verifier) show"), CallAt: consumerAt}},
					},
				},
			}
			assertTargetCheck(t, checkNameEntry(e, sourceAt, identifierWords("amountExpected"), input), tc.want)
		})
	}
}
