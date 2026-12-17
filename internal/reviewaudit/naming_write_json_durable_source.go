package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"strconv"
	"strings"
)

func (s *nameStateSource) nameDurablePayload(expr ast.Expr, words []string, checkName bool) bool {
	named, ok := types.Unalias(s.TypeOf(expr)).(*types.Named)
	if !ok {
		return false
	}
	record, ok := named.Underlying().(*types.Struct)
	if !ok || checkName && !nameDurableSuffix(identifierWords(named.Obj().Name()), words) {
		return false
	}
	if !nameDurableJSONType(named, make(map[types.Type]bool), s.durableTime) {
		return false
	}
	// Поле с уникальным ключом связывает JSON с исходной записью.
	keys := make(map[string]bool, record.NumFields())
	for i := range record.NumFields() {
		field := record.Field(i)
		if field.Embedded() {
			return false
		}
		if !field.Exported() {
			continue
		}
		tag := reflect.StructTag(record.Tag(i)).Get("json")
		if tag == "-" {
			continue
		}
		key, _, _ := strings.Cut(tag, ",")
		if key == "" {
			key = field.Name()
		} else if strings.IndexFunc(key, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-' || r == '_')
		}) >= 0 {
			return false
		}
		_, scalar := types.Unalias(field.Type()).(*types.Basic)
		_, duplicate := keys[key]
		keys[key] = !duplicate && scalar
	}
	for _, scalar := range keys {
		if scalar {
			return true
		}
	}
	return false
}

func nameDurableJSONType(typ types.Type, active map[types.Type]bool, standardTime types.Type) bool {
	if typ == nil {
		return false
	}
	typ = types.Unalias(typ)
	if standardTime != nil && types.Identical(typ, standardTime) {
		return true
	}
	if active[typ] {
		return false
	}
	active[typ] = true
	defer delete(active, typ)
	if named, ok := typ.(*types.Named); ok {
		if named.Obj().Name() == "Time" && (standardTime == nil || !types.Identical(named, standardTime)) {
			return false
		}
		methods := types.NewMethodSet(types.NewPointer(named))
		if methods.Lookup(nil, "MarshalJSON") != nil || methods.Lookup(nil, "MarshalText") != nil {
			return false
		}
		typ = named.Underlying()
	}
	switch typ := typ.(type) {
	case *types.Basic:
		return typ.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Pointer:
		return nameDurableJSONType(typ.Elem(), active, standardTime)
	case *types.Slice:
		return nameDurableJSONType(typ.Elem(), active, standardTime)
	case *types.Struct:
		keys := make(map[string]bool)
		for i := range typ.NumFields() {
			field := typ.Field(i)
			if field.Embedded() {
				return false
			}
			if !field.Exported() {
				continue
			}
			tag := reflect.StructTag(typ.Tag(i)).Get("json")
			if tag == "-" {
				continue
			}
			key, _, _ := strings.Cut(tag, ",")
			if key == "" {
				key = field.Name()
			} else if strings.IndexFunc(key, func(r rune) bool {
				return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-' || r == '_')
			}) >= 0 {
				return false
			}
			if keys[key] || !nameDurableJSONType(field.Type(), active, standardTime) {
				return false
			}
			keys[key] = true
		}
		return len(keys) != 0
	default:
		return false
	}
}

func (s *nameStateSource) nameDurablePath(call *ast.CallExpr, words []string, checkName bool) bool {
	builder := s.localFunction(call.Fun)
	if builder.node == nil || builder.node.Recv != nil {
		return false
	}
	params := builder.node.Type.Params.List
	var names []*ast.Ident
	for _, field := range params {
		names = append(names, field.Names...)
	}
	if len(names) != len(call.Args) || len(names) < 1 || len(names) > 2 {
		return false
	}
	root := names[0].Obj
	body := builder.node.Body.List
	if len(body) == 1 {
		if len(names) != 1 || checkName && !sameObjectName(identifierWords(builder.node.Name.Name), append(words, "Path")) {
			return false
		}
		if ret, ok := body[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			inner, ok := ret.Results[0].(*ast.CallExpr)
			return ok && len(inner.Args) == 2 && nameUsesObject(inner.Args[0], root) && s.nameDurablePath(inner, words, checkName)
		}
		value, err := nameDurableReturn(body[0])
		join, _ := value.(*ast.CallExpr)
		return s.nameDurableCall(builder, join, "path/filepath", "Join", 2) &&
			nameUsesObject(join.Args[0], root) && nameDurableFilename(join.Args[1], words, checkName) &&
			s.namePointerBuiltin(builder, err, "nil")
	}
	if len(body) != 4 {
		return false
	}
	if len(names) == 1 {
		return (!checkName || sameObjectName(identifierWords(builder.node.Name.Name), append(words, "Path"))) && s.nameDurableGitPath(builder, root, words, checkName, nil)
	}
	value := s.Types[call.Args[1]].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	filename := constant.StringVal(value)
	if !nameDurableFilename(&ast.BasicLit{Kind: token.STRING, Value: strconv.Quote("devkit/" + filename)}, words, checkName) {
		return false
	}
	return s.nameDurableGitPath(builder, root, words, checkName, names[1].Obj)
}

func (s *nameStateSource) nameDurableGitPath(builder queryFunc, root *ast.Object, words []string, checkName bool, name *ast.Object) bool {
	body := builder.node.Body.List
	git, destination, resolveErr := nameDurableBinding(body[0])
	if git == nil || resolveErr == nil || len(git.Args) != 4 || git.Ellipsis.IsValid() ||
		!nameUsesObject(git.Args[0], root) || nameSettingKey(git.Args[1]) != "rev-parse" ||
		nameSettingKey(git.Args[2]) != "--git-path" || !nameDurableGitFilename(git.Args[3], words, checkName, name) {
		return false
	}
	wrapper := s.localFunction(git.Fun)
	if !s.nameDurableGitWrapper(wrapper) || !s.nameDurablePathError(builder, body[1], resolveErr) {
		return false
	}

	relative, ok := body[2].(*ast.IfStmt)
	if !ok || relative.Init != nil || relative.Else != nil || len(relative.Body.List) != 1 {
		return false
	}
	negation, ok := relative.Cond.(*ast.UnaryExpr)
	if !ok || negation.Op != token.NOT {
		return false
	}
	absolute, _ := negation.X.(*ast.CallExpr)
	if !s.nameDurableCall(builder, absolute, "path/filepath", "IsAbs", 1) || !nameUsesObject(absolute.Args[0], destination) {
		return false
	}
	assign, ok := relative.Body.List[0].(*ast.AssignStmt)
	if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 ||
		!nameUsesObject(assign.Lhs[0], destination) {
		return false
	}
	join, _ := assign.Rhs[0].(*ast.CallExpr)
	value, err := nameDurableReturn(body[3])
	return s.nameDurableCall(builder, join, "path/filepath", "Join", 2) && nameUsesObject(join.Args[0], root) &&
		nameUsesObject(join.Args[1], destination) && nameUsesObject(value, destination) &&
		s.namePointerBuiltin(builder, err, "nil")
}

func nameDurableGitFilename(expr ast.Expr, words []string, checkName bool, name *ast.Object) bool {
	if name == nil {
		return nameDurableFilename(expr, words, checkName)
	}
	joined, ok := expr.(*ast.BinaryExpr)
	return ok && joined.Op == token.ADD && nameSettingKey(joined.X) == "devkit/" && nameUsesObject(joined.Y, name)
}

func (s *nameStateSource) nameDurableGitWrapper(fn queryFunc) bool {
	if fn.node == nil || fn.node.Recv != nil || len(fn.node.Body.List) != 3 {
		return false
	}
	params := fn.node.Type.Params.List
	if len(params) != 2 || len(params[0].Names) != 1 || len(params[1].Names) != 1 {
		return false
	}
	const gitrun = "github.com/dronrider/devkit/internal/gitrun"
	body := fn.node.Body.List
	timeout, limit, timeoutErr := nameDurableBinding(body[0])
	run, _ := nameFileReturn(body[2]).(*ast.CallExpr)
	return s.nameDurableCall(fn, timeout, gitrun, "Timeout", 0) && timeoutErr != nil &&
		s.nameDurablePathError(fn, body[1], timeoutErr) && s.nameDurableCall(fn, run, gitrun, "Run", 3) &&
		nameUsesObject(run.Args[0], params[0].Names[0].Obj) && nameUsesObject(run.Args[1], params[1].Names[0].Obj) &&
		nameUsesObject(run.Args[2], limit)
}

func (g *queryGoSource) nameDurablePathError(fn queryFunc, stmt ast.Stmt, err *ast.Object) bool {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
		return false
	}
	cond, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ ||
		!nameUsesObject(cond.X, err) || !g.namePointerBuiltin(fn, cond.Y, "nil") {
		return false
	}
	value, returnedErr := nameDurableReturn(branch.Body.List[0])
	empty, literal := nameLiteralString(value)
	return literal && empty == "" && nameUsesObject(returnedErr, err)
}

func nameDurableReturn(stmt ast.Stmt) (ast.Expr, ast.Expr) {
	ret, ok := stmt.(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 2 {
		return nil, nil
	}
	return ret.Results[0], ret.Results[1]
}

func nameDurableFilename(expr ast.Expr, words []string, checkName bool) bool {
	file, ok := nameLiteralString(expr)
	if !ok || path.IsAbs(file) || path.Clean(file) != file || strings.HasPrefix(file, "../") ||
		strings.ContainsAny(file, "\\\x00") || path.Ext(file) != ".json" {
		return false
	}
	return !checkName || nameDurableSuffix(identifierWords(strings.TrimSuffix(path.Base(file), ".json")), words)
}

func nameDurableSuffix(actual, want []string) bool {
	return len(want) != 0 && len(actual) >= len(want) && sameObjectName(want, actual[len(actual)-len(want):])
}
