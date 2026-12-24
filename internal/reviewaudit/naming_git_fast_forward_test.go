package reviewaudit

import (
	"fmt"
	"testing"
)

func TestNameGitFastForward(t *testing.T) {
	const before = `git(root, "rev-parse", "HEAD")`
	const merge = `git(root, "merge", "--ff-only", branch)`
	const success = "if ffErr == nil { return old, nil }"
	for _, tc := range []struct {
		name, wrapper, write, suffix, condition, want string
	}{
		{"current head", "root", merge, "", success, ""},
		{"another directory", "root", `git(other, "merge", "--ff-only", branch)`, "", success, "достижимый git"},
		{"merge commit", "root", `git(root, "merge", "--no-ff", branch)`, "", success, "достижимый git"},
		{"wrong ref", "root", `git(root, "merge", "--ff-only", other)`, "", success, "достижимый git"},
		{"wrong wrapper", `"other"`, merge, "", success, "передаёт root и argv"},
		{"unreachable", "root", merge, `return "", err`, success, "достижимый git"},
		{"rebound root", "root", merge, "root = other", success, "том же дереве"},
		{"error ignored", "root", merge, "", "if err == nil { return old, nil }", "покажите условие"},
		{"unrelated range", "root", merge, "", "if ffErr == nil { return branch, nil }", "прежнюю вершину"},
		{"failure on success", "root", merge, "", "if ffErr == nil { return old, err }", "прежнюю вершину"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := nameCurrentProofFixture(t, fmt.Sprintf(
				"package sample\nimport \"github.com/dronrider/devkit/internal/gitrun\"\nfunc git(root string, args ...string) (string, error) {\n limit, err := gitrun.Timeout()\n if err != nil { return \"\", err }\n return gitrun.Run(%s, args, limit)\n}\nfunc ffCatchUp(root, other, branch string) (string, error) {\n old, err := %s\n if err != nil { return \"\", err }\n %s\n _, ffErr := %s\n %s\n return \"\", ffErr\n}\n", tc.wrapper, before, tc.suffix, tc.write, tc.condition))
			word := "Up"
			writeAt := at(tc.write)
			e := Evidence{Check: "writes", Result: "checked",
				ObjectComparison: &NameObjectComparison{Expected: []string{"ff", "Catch", word}, Actual: "HEAD", ActualAt: writeAt,
					Proof: &NameObjectProof{Expression: tc.write,
						Effect: &NameSystemWrite{Kind: "git_fast_forward", FastForward: &NameFastForward{
							Runner: at("func git("), Root: "root", BeforeAt: at(before), BeforeRef: `"HEAD"`, SuccessAt: at(tc.condition),
						}},
						Words: []NameProofWord{
							{Word: "ff", Role: "context", Fact: ReviewFact{Location: writeAt, Quote: tc.write, Value: "git", Text: "Слияние Git."}},
							{Word: "Catch", Role: "context", Fact: ReviewFact{Location: writeAt, Quote: tc.write, Value: "git", Text: "Добирает текущее дерево."}},
							{Word: word, Role: "context", Fact: ReviewFact{Location: writeAt, Quote: tc.write, Value: "git", Text: "Продвигает текущую ссылку."}},
						}}},
				WriteEvidence: &WriteEvidence{Word: &word, Target: "HEAD", Value: "branch", WriteAt: writeAt},
			}
			assertTargetCheck(t, checkNameEntry(e, at("func ffCatchUp("), identifierWords("ffCatchUp"), source), tc.want)
		})
	}
}
