package reviewaudit

import (
	"go/ast"
	"go/token"
	"path"
)

// The enclosing anonymous struct inherits methods of its embedded payload.
// A promoted decoder could intercept the object before json.Unmarshal sees id.
func (g *queryGoSource) channelStandardJSON(fn queryFunc, embedded ast.Expr) bool {
	tree, err := g.parseFile(fn.file, fn.base)
	if err != nil {
		return false
	}
	dir := path.Dir(fn.file)
	names := g.source.names
	if fn.base {
		raw, err := gitRaw(g.source.root, "ls-tree", "-r", "-z", "--name-only", g.source.base)
		if err != nil {
			return false
		}
		names = pathSet(raw)
	}
	types := make(map[string][]*ast.TypeSpec)
	custom := make(map[string]bool)
	for name := range names {
		if path.Dir(name) != dir || path.Ext(name) != ".go" {
			continue
		}
		file, err := g.parseFile(name, fn.base)
		if err != nil {
			return false
		}
		if file.Name.Name != tree.Name.Name {
			continue
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.GenDecl:
				if decl.Tok == token.TYPE {
					for _, spec := range decl.Specs {
						typ := spec.(*ast.TypeSpec)
						types[typ.Name.Name] = append(types[typ.Name.Name], typ)
					}
				}
			case *ast.FuncDecl:
				if decl.Recv != nil && (decl.Name.Name == "UnmarshalJSON" || decl.Name.Name == "UnmarshalText") {
					custom[recvType(decl)] = true
				}
			}
		}
	}
	return channelDefaultJSONFields(embedded, types, custom, make(map[string]bool))
}

func channelDefaultJSONFields(expr ast.Expr, types map[string][]*ast.TypeSpec, custom, active map[string]bool) bool {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.StarExpr:
		return channelDefaultJSONFields(expr.X, types, custom, active)
	case *ast.Ident:
		name := expr.Name
		if len(types[name]) != 1 || custom[name] || active[name] {
			return false
		}
		active[name] = true
		defer delete(active, name)
		return channelDefaultJSONFields(types[name][0].Type, types, custom, active)
	case *ast.StructType:
		for _, field := range expr.Fields.List {
			if len(field.Names) == 0 && !channelDefaultJSONFields(field.Type, types, custom, active) {
				return false
			}
		}
		return true
	}
	return false
}
