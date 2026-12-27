package reviewaudit

import (
	"go/ast"
	"strings"
	"testing"
)

func TestBranchWriteProof(t *testing.T) {
	const wrapper = `package sample
import "github.com/dronrider/devkit/internal/gitrun"
func run(root string, args ...string) (string, error) {
 limit, err := gitrun.Timeout()
 if err != nil { return "", err }
 return gitrun.Run(root, args, limit)
}
func publish(root, branch, revision string) error {
`
	for _, tc := range []struct{ kind, init, command, target, value, actual string }{
		{"git_branch_push", `ref := "refs/heads/" + branch`, `run(root, "push", "origin", revision + ":" + ref)`, "ref", "revision", "ref"},
		{"git_branch_fetch", `spec := "refs/heads/" + branch + ":refs/remotes/origin/" + branch`, `run(root, "fetch", "--no-tags", "origin", spec)`, `"refs/remotes/origin/" + branch`, `"refs/heads/" + branch`, "spec"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			for _, bad := range []string{"", "direct", "wrapper", "import", "dead", "namespace", "remote", "changed", "command", "target", "source", "extra", "force option", "alias", "operation", "shadow", "guard", "mode", "tracking", "suffix", "forced", "extra metadata", "revision", "argument write", "same parameter", "timeout write"} {
				code := wrapper + tc.init + "\nif _, err := " + tc.command + "; err != nil { return err }\nreturn nil\n}"
				command := tc.command
				word := "publish"
				proof := &NameObjectProof{Effect: &NameSystemWrite{Kind: tc.kind, Remote: `"origin"`}}
				w := &WriteEvidence{Word: &word, Target: tc.target, Value: tc.value}
				switch bad {
				case "direct":
					command = "gitrun.Run(root, []string{" + strings.TrimSuffix(strings.TrimPrefix(command, "run(root, "), ")") + "}, 0)"
					code = strings.Replace(code, tc.command, command, 1)
				case "argument write", "timeout write":
					command = strings.Replace(command, "run(root,", "run(change(&"+tc.actual+"),", 1)
					if bad == "timeout write" {
						command = "gitrun.Run(root, []string{" + strings.TrimSuffix(strings.TrimPrefix(tc.command, "run(root, "), ")") + "}, change(&" + tc.actual + "))"
					}
					code = strings.Replace(code, tc.command, command, 1) + "\nfunc change(p *string)string{ *p=\"refs/tags/tag\";return \".\" }"
				case "same parameter":
					if tc.kind != "git_branch_push" {
						continue
					}
					command = strings.Replace(command, "revision +", "branch +", 1)
					code = strings.Replace(code, tc.command, command, 1)
					w.Value = "branch"
				case "tracking":
					if tc.kind != "git_branch_fetch" {
						continue
					}
					code = strings.Replace(code, "refs/remotes/origin/", "refs/remotes/other/", 1)
				case "suffix":
					if tc.kind != "git_branch_fetch" {
						continue
					}
					code = strings.Replace(code, tc.init, strings.TrimSuffix(tc.init, "branch")+"revision", 1)
				case "forced":
					if tc.kind != "git_branch_push" {
						continue
					}
					code = strings.Replace(code, tc.init, "revision = \"+HEAD\"\n"+tc.init, 1)
				case "extra metadata":
					proof.Type = "string"
				case "revision":
					if tc.kind != "git_branch_push" {
						continue
					}
					command = strings.Replace(command, "revision +", "branch +", 1)
					code = strings.Replace(code, tc.command, command, 1)
				case "wrapper":
					code = strings.Replace(code, "root, args, limit", "root, args[1:], limit", 1)
				case "import":
					code = strings.Replace(code, "github.com/dronrider/devkit", "example.org", 1)
				case "dead":
					code = strings.Replace(code, tc.init, "return nil\n"+tc.init, 1)
				case "namespace":
					code = strings.Replace(code, "refs/heads/", "refs/tags/", 1)
				case "remote":
					proof.Effect.Remote = `"other"`
				case "changed":
					code = strings.Replace(code, tc.init, tc.init+"\n"+tc.actual+" = revision", 1)
				case "command":
					command = strings.Replace(command, `"origin"`, `"second"`, 1)
				case "target":
					w.Target = "revision"
				case "source":
					w.Value = "branch"
				case "force option":
					command = strings.Replace(command, " \"origin\"", " \"--force\", \"origin\"", 1)
					code = strings.Replace(code, tc.command, command, 1)
				case "extra":
					command = strings.Replace(command, `"origin"`, `"origin", "other"`, 1)
					code = strings.Replace(code, tc.command, command, 1)
				case "alias":
					code = strings.Replace(code, tc.init, tc.init+"\n_ = &"+tc.actual, 1)
				case "operation":
					proof.Effect.Kind = map[string]string{"git_branch_push": "git_branch_fetch", "git_branch_fetch": "git_branch_push"}[tc.kind]
				case "shadow":
					code = strings.Replace(code, tc.init, "run := func(string,...string)(string,error){return \"\",nil}\n"+tc.init, 1)
				case "guard":
					code = strings.Replace(code, tc.init, "if false {\n"+tc.init, 1) + "\n}"
				case "mode":
					command = strings.Replace(command, `"origin"`, `"--force"`, 1)
					code = strings.Replace(code, tc.command, command, 1)
					proof.Effect.Remote = `"--force"`
				}
				src, at := nameCurrentProofFixture(t, code)
				w.WriteAt = at("if _, err := ")
				proof.Expression = command
				proof.Words = []NameProofWord{{Word: word, Role: "context", Fact: ReviewFact{Location: w.WriteAt, Quote: strings.Split(code, "\n")[strings.Count(code[:strings.Index(code, "if _, err := ")], "\n")], Value: tc.actual, Text: "Изменение ссылки Git."}}}
				e := Evidence{Check: "writes", Result: "checked", WriteEvidence: w, ObjectComparison: &NameObjectComparison{Expected: []string{word}, Actual: tc.actual, ActualAt: w.WriteAt, Proof: proof}}
				err := checkNameEntry(e, at("func publish"), []string{word}, src)
				if (err == nil) != (bad == "" || bad == "direct") {
					t.Errorf("%s: %v", bad, err)
				}
			}
		})
	}
}

func TestBoundResultWithSiblingField(t *testing.T) {
	for _, tc := range []struct {
		lhs, before, after string
		valid              bool
	}{
		{"plan.Files, revision, err", "", "", true},
		{"plan.Files, revision, err", "", "revision = other", false},
		{"plan.Files, revision, err", "_ = &revision", "", false},
		{"plan.Files, err, revision", "", "", false},
		{"plan.Files, revision, revision", "", "", false},
		{"plan.Files, revision, *(&revision)", "", "", false},
		{"plan.Files, revision, err", "", "revision++", false},
		{"plan.Files, revision, err", "", "revision.reset()", false},
		{"ptr.Files, revision, err", "", "", false},
	} {
		code := `package sample
type Plan struct{ Files int }
func read()(int,int,int){return 1,2,3}
func use(int){}
func caller(){
 plan:=Plan{}
 ptr:=&plan
 var revision, err, other int
 ` + tc.before + "\nif other == 0 {\n" + tc.lhs + " = read()\n}\n" + tc.after + "\nuse(revision)\n}"
		if tc.after == "revision.reset()" {
			code = strings.Replace(code, "type Plan", "type rev int\nfunc(r *rev) reset(){ *r=0 }\ntype Plan", 1)
			code = strings.Replace(code, "(int,int,int)", "(int,rev,int)", 1)
			code = strings.Replace(code, "var revision, err, other int", "var revision rev\nvar err, other int", 1)
			code = strings.Replace(code, "func use(int)", "func use(rev)", 1)
		}
		src, at := nameCurrentProofFixture(t, code)
		g := newQueryGoSource(src)
		fn, err := g.declaration(at("func caller"))
		if err != nil {
			t.Fatal(err)
		}
		call, parents, err := g.call(fn, at("= read()"), func(x ast.Expr) bool { return calledName(x) == "read" })
		if err != nil {
			t.Fatal(err)
		}
		use, _, err := g.call(fn, at("use(revision)"), func(x ast.Expr) bool { return calledName(x) == "use" })
		if err != nil {
			t.Fatal(err)
		}
		if g.nameBoundResultReachesUse(fn, call, parents, use, fn.node.Body, "revision", 1) != tc.valid {
			t.Errorf("unexpected verdict for %+v", tc)
		}
	}
}

func TestBranchProofTemplates(t *testing.T) {
	for _, kind := range []string{"git_branch_push", "git_branch_fetch"} {
		templates, err := EvidenceTemplates("", "STYLE-001", "writes", "sample.go:1#refreshBranch", "checked", kind)
		if err != nil || len(templates) != 1 {
			t.Fatalf("template %s: %v", kind, err)
		}
		pair := templates[0].ObjectComparison
		w := templates[0].WriteEvidence
		if pair == nil || pair.Proof == nil || pair.Proof.Effect == nil || pair.Proof.Effect.Kind != kind || pair.Proof.Effect.Remote != `"origin"` || w == nil || w.Word == nil || *w.Word != "Branch" {
			t.Fatalf("missing branch evidence: %+v", templates[0])
		}
		if kind == "git_branch_push" && (w.Target != "ref" || w.Value != "revision" || pair.Actual != "ref") {
			t.Fatal("push refspec")
		}
		if kind == "git_branch_fetch" && (w.Target != `"refs/remotes/origin/" + branch` || w.Value != `"refs/heads/" + branch` || pair.Actual != "refspec") {
			t.Fatal("fetch refspec")
		}
	}
}
