package reviewaudit

import "testing"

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
	path := nameGitPath{g: g, fn: entry, packages: map[queryFunc]*nameStateSource{}}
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
	remote := next.fn.node.Type.Params.List[0].Names[0].Obj
	if bound := next.bindings[remote]; bound == nil || bound.ExactString() != `"origin"` {
		t.Fatalf("аргумент remote не перенесён: %v", bound)
	}
}
