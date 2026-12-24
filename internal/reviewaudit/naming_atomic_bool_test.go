package reviewaudit

import (
	"fmt"
	"testing"
)

func TestNameAtomicBoolStoreAndLoad(t *testing.T) {
	const store = "supervised.Store(true)"
	const load = "supervised.Load()"
	for _, tc := range []struct {
		name, family, preStore, preLoad, loadLine, want string
	}{
		{"same atomic", "sync/atomic", "", "", "value := " + load, ""},
		{"unrelated package", "example.org/atomic", "", "", "value := " + load, "переменную пакета"},
		{"shadowed writer", "sync/atomic", "var supervised atomic.Bool", "", "value := " + load, "переменную пакета"},
		{"shadowed reader", "sync/atomic", "", "var supervised atomic.Bool", "value := " + load, "Load той же"},
		{"other reader", "sync/atomic", "", "", "value := other.Load()", "proof.effect.use"},
		{"unreachable writer", "sync/atomic", "return", "", "value := " + load, "достижимый Store"},
		{"unreachable reader", "sync/atomic", "", "return", "value := " + load, "достижимый Load"},
		{"discarded read", "sync/atomic", "", "", "_ = " + load, "получение результата"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, fmt.Sprintf(
				"package sample\nimport atomic %q\nvar supervised, other atomic.Bool\nfunc useSupervised() {\n%s\n%s\n}\nfunc consume() {\n%s\n%s\n}\n",
				tc.family, tc.preStore, store, tc.preLoad, tc.loadLine))
			word := "Supervised"
			e := Evidence{
				Object: at("func useSupervised") + "#useSupervised", Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"use", word}, Actual: "supervised", ActualAt: at(store),
					Proof: &NameObjectProof{
						Expression: store,
						Words: []NameProofWord{
							{Word: "use", Role: "context", Fact: ReviewFact{Location: at(store), Quote: store, Value: store, Text: "Включает использование."}},
							{Word: word, Role: "object", Fact: ReviewFact{Location: at(store), Quote: store, Value: "supervised", Text: "Состояние режима наблюдения."}},
						},
						Effect: &NameSystemWrite{Kind: "atomic_bool", Use: &NameCodeUse{Declaration: at("func consume"), At: at(tc.loadLine), Expression: load}},
					}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "supervised", Value: "true", WriteAt: at(store)},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func useSupervised"), identifierWords("useSupervised"), source), tc.want)
			if tc.want == "" {
				e.Result, e.ObjectComparison, e.WriteEvidence = "not_applicable", nil, nil
				assertTargetCheck(t, checkNameEntry(e, at("func useSupervised"), identifierWords("useSupervised"), source), "Store переменной sync/atomic.Bool")
			}
		})
	}
}
