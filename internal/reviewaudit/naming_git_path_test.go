package reviewaudit

import (
	"go/ast"
	"testing"
)

func TestNameGitPathFollowReturnsNext(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
func entry() {
 publish("origin")
}
func publish(remote string) {}
`)
	g := newQueryGoSource(source)
	entry, err := g.declaration(at("func entry"))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := g.nameStateSource(entry)
	if err != nil {
		t.Fatal(err)
	}
	path := nameGitPath{g: g, fn: entry, typed: typed}
	next, err := path.follow(NameWriteCall{
		At: at(`publish("origin")`), Declaration: at("func publish"),
		Bindings: []NameCallBinding{{Parameter: "remote", Argument: `"origin"`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if path.fn != entry || len(path.bindings) != 0 || next.fn.node.Name.Name != "publish" {
		t.Fatal("переход должен вернуть другую функцию и сохранить исходный путь")
	}
	if next.typed != typed {
		t.Fatal("переход между функциями одного пакета заново разобрал исходники")
	}
	remote := next.fn.node.Type.Params.List[0].Names[0].Obj
	if bound := next.bindings[remote]; bound == nil || bound.ExactString() != `"origin"` {
		t.Fatalf("аргумент remote не перенесён: %v", bound)
	}
}

func TestNameGitBranchConditionsKeepsInput(t *testing.T) {
	source, at := nameCurrentProofFixture(t, `package sample
func entry(remote string) {
 if remote == "origin" {
  publish()
 }
}
func publish() {}
`)
	g := newQueryGoSource(source)
	entry, err := g.declaration(at("func entry"))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := g.nameStateSource(entry)
	if err != nil {
		t.Fatal(err)
	}
	call, _, err := g.call(entry, at("publish()"), func(fun ast.Expr) bool { return calledName(fun) == "publish" })
	if err != nil {
		t.Fatal(err)
	}
	path := nameGitPath{g: g, fn: entry, typed: typed}
	initial := make(nameGitConditions, 0, 1)
	condition := entry.node.Body.List[0].(*ast.IfStmt).Cond
	then := path.branchConditions(initial, condition, true, call)
	if len(then) != 1 || initial[:1][0].object != nil {
		t.Fatal("факт должен добавляться только в новый снимок")
	}
	if path.branchConditions(then, condition, false, call) != nil {
		t.Fatal("снимок с противоречием должен обозначать невозможный путь")
	}
	if otherwise := path.branchConditions(initial, condition, false, call); len(otherwise) != 1 {
		t.Fatal("исходный снимок должен допускать противоположную ветвь")
	}
}
