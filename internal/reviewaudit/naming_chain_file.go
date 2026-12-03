package reviewaudit

import (
	"fmt"
	"go/ast"
	"path"
	"strings"
)

func (g *queryGoSource) nameFileWriteChain(fn queryFunc, hops []NameWriteCall) (queryFunc, map[string][]ast.Node, error) {
	operations := make(map[string][]ast.Node)
	for i, hop := range hops {
		next, err := g.declaration(hop.Declaration)
		if err != nil {
			return fn, nil, fmt.Errorf("write_evidence.calls[%d]: %w", i, err)
		}
		call, parents, err := g.call(fn, hop.At, func(expr ast.Expr) bool { return calledName(expr) == next.node.Name.Name })
		if err != nil || hop.ReceiverAt != "" || !g.nameLocalFileCall(fn, next, call) || !g.nameFileHopReachable(fn, call, parents) {
			return fn, nil, fmt.Errorf("write_evidence.calls[%d]: укажите достижимый вызов объявленной функции", i)
		}
		params := paramNames(next.node.Type.Params)
		if len(params) != len(call.Args) || len(hop.Bindings) != len(call.Args) || call.Ellipsis.IsValid() {
			return fn, nil, fmt.Errorf("write_evidence.calls[%d]: укажите все аргументы вызова", i)
		}
		for j, binding := range hop.Bindings {
			if binding.Parameter != params[j] || !sameNameExpression(call.Args[j], binding.Argument) {
				return fn, nil, fmt.Errorf("write_evidence.calls[%d].bindings[%d]: параметр %s получает %s", i, j, params[j], nameExpression(call.Args[j]))
			}
		}
		operations[hop.At] = append(operations[hop.At], call)
		fn = next
	}
	return fn, operations, nil
}

func (g *queryGoSource) nameFileHopReachable(fn queryFunc, call *ast.CallExpr, parents []ast.Node) bool {
	if len(parents) == 0 {
		return false
	}
	switch statement := parents[len(parents)-1].(type) {
	case *ast.ReturnStmt, *ast.ExprStmt:
		return g.nameOperationReachable(fn, call)
	case *ast.AssignStmt:
		if len(statement.Rhs) != 1 || statement.Rhs[0] != call {
			return false
		}
		if len(parents) > 1 {
			if branch, ok := parents[len(parents)-2].(*ast.IfStmt); ok && branch.Init == statement {
				return g.nameOperationReachable(fn, branch)
			}
		}
		return g.nameOperationReachable(fn, call)
	}
	return false
}

func (g *queryGoSource) nameLocalFileCall(from, to queryFunc, call *ast.CallExpr) bool {
	if call == nil || from.base != to.base || to.node.Recv != nil || calledName(call.Fun) != to.node.Name.Name {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		if from.file == to.file {
			return fn.Obj != nil && fn.Obj.Decl == to.node
		}
		fromTree, fromErr := g.parseFile(from.file, from.base)
		toTree, toErr := g.parseFile(to.file, to.base)
		return fn.Obj == nil && path.Dir(from.file) == path.Dir(to.file) && fromErr == nil && toErr == nil &&
			fromTree.Name.Name == toTree.Name.Name
	case *ast.SelectorExpr:
		pkg, ok := fn.X.(*ast.Ident)
		imported := g.nameSnapshotFileImport(from, to)
		return ok && pkg.Obj == nil && imported != "" && g.importPath(from, pkg.Name) == imported
	}
	return false
}

func (g *queryGoSource) nameSnapshotFileImport(from, to queryFunc) string {
	caller := g.nameSnapshotModule(from)
	callee := g.nameSnapshotModule(to)
	if caller.name == "" || callee.name == "" {
		return ""
	}
	if caller.dir != callee.dir && !caller.replacesModule(callee) {
		return ""
	}
	dir := path.Dir(to.file)
	if dir == callee.dir {
		return callee.name
	}
	if callee.dir == "." {
		return callee.name + "/" + dir
	}
	return callee.name + "/" + strings.TrimPrefix(dir, callee.dir+"/")
}

type nameFileModule struct {
	dir  string
	name string
	data string
}

func (g *queryGoSource) nameSnapshotModule(fn queryFunc) nameFileModule {
	for dir := path.Dir(fn.file); ; dir = path.Dir(dir) {
		if text, err := g.source.read(path.Join(dir, "go.mod"), fn.base); err == nil {
			for line := range strings.SplitSeq(text, "\n") {
				tokens := nameModuleLine(line)
				if len(tokens) == 2 && tokens[0] == "module" {
					return nameFileModule{dir: dir, name: tokens[1], data: text}
				}
			}
			return nameFileModule{}
		}
		if dir == "." {
			return nameFileModule{}
		}
	}
}

func nameModuleLine(line string) []string {
	text, _, _ := strings.Cut(line, "//")
	return strings.Fields(text)
}

func (caller nameFileModule) replacesModule(callee nameFileModule) bool {
	inBlock, matched := false, false
	for line := range strings.SplitSeq(caller.data, "\n") {
		tokens := nameModuleLine(line)
		if len(tokens) == 0 {
			continue
		}
		switch {
		case len(tokens) == 2 && tokens[0] == "replace" && tokens[1] == "(":
			inBlock = true
			continue
		case len(tokens) == 1 && tokens[0] == ")":
			inBlock = false
			continue
		case tokens[0] == "replace":
			tokens = tokens[1:]
		case !inBlock:
			continue
		}
		if len(tokens) == 0 || tokens[0] != callee.name {
			continue
		}
		if matched || len(tokens) != 3 || tokens[1] != "=>" ||
			!strings.HasPrefix(tokens[2], "./") && !strings.HasPrefix(tokens[2], "../") ||
			path.Join(caller.dir, tokens[2]) != callee.dir {
			return false
		}
		matched = true
	}
	return matched
}
