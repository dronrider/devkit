package reviewaudit

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"strings"
)

func (s *nameStateSource) nameDurableSignature(fn queryFunc, parameters, results int) *types.Signature {
	if fn.node == nil {
		return nil
	}
	function, ok := s.Defs[fn.node.Name].(*types.Func)
	if !ok {
		return nil
	}
	signature, ok := function.Type().(*types.Signature)
	if !ok || signature.Params().Len() != parameters || signature.Results().Len() != results ||
		signature.TypeParams().Len() != 0 || signature.Variadic() ||
		!types.Identical(signature.Results().At(results-1).Type(), types.Universe.Lookup("error").Type()) {
		return nil
	}
	return signature
}

func (s *nameStateSource) nameDurableForwardSignature(fn queryFunc) bool {
	return s.nameDurableSignature(fn, 2, 1) != nil
}

func (s *nameStateSource) nameDurablePathSignature(fn queryFunc, parameters int) *types.Signature {
	signature := s.nameDurableSignature(fn, parameters, 2)
	if signature == nil || fn.node.Recv != nil || !types.Identical(signature.Results().At(0).Type(), types.Typ[types.String]) {
		return nil
	}
	for i := range parameters {
		if !types.Identical(signature.Params().At(i).Type(), types.Typ[types.String]) {
			return nil
		}
	}
	return signature
}

func (s *nameStateSource) nameDurablePayload(expr ast.Expr, words []string, checkName bool) bool {
	named, ok := types.Unalias(s.TypeOf(expr)).(*types.Named)
	if !ok {
		return false
	}
	record, ok := named.Underlying().(*types.Struct)
	if !ok || checkName && !nameDurableSuffix(identifierWords(named.Obj().Name()), words) {
		return false
	}
	methods := types.NewMethodSet(types.NewPointer(named))
	if methods.Lookup(nil, "MarshalJSON") != nil || methods.Lookup(nil, "MarshalText") != nil {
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
		fieldType := types.Unalias(field.Type())
		basic, scalar := fieldType.(*types.Basic)
		if scalar {
			// NaN и бесконечность приводят к ошибке json.Marshal.
			if basic.Info()&(types.IsBoolean|types.IsInteger|types.IsString) == 0 {
				return false
			}
		} else if slice, ok := fieldType.(*types.Slice); !ok || types.Unalias(slice.Elem()) != types.Typ[types.String] {
			return false
		}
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

func (s *nameStateSource) nameDurablePath(call *ast.CallExpr, words []string, checkName bool) bool {
	if len(call.Args) == 2 {
		return s.nameDurableSharedPath(call, words, checkName)
	}
	builder := s.localFunction(call.Fun)
	signature := s.nameDurablePathSignature(builder, 1)
	if signature == nil ||
		checkName && !sameObjectName(identifierWords(builder.node.Name.Name), append(words, "Path")) {
		return false
	}
	root := signature.Params().At(0)
	body := builder.node.Body.List
	if len(body) == 1 {
		if delegate, ok := nameFileReturn(body[0]).(*ast.CallExpr); ok {
			return len(delegate.Args) == 2 && s.object(delegate.Args[0]) == root &&
				s.nameDurableSharedPath(delegate, words, checkName)
		}
		value, err := nameDurableReturn(body[0])
		join, _ := value.(*ast.CallExpr)
		if !s.nameDurableCall(builder, join, "path/filepath", "Join", 2) {
			return false
		}
		filename, ok := nameLiteralString(join.Args[1])
		return ok && s.object(join.Args[0]) == root && nameDurableFilename(filename, words, checkName) &&
			s.namePointerBuiltin(builder, err, "nil")
	}
	return len(body) == 4 && s.nameDurableGitPath(builder, root, func(argument ast.Expr) bool {
		filename, ok := nameLiteralString(argument)
		return ok && nameDurableFilename(filename, words, checkName)
	})
}

func (s *nameStateSource) nameDurableSharedPath(call *ast.CallExpr, words []string, checkName bool) bool {
	builder := s.localFunction(call.Fun)
	signature := s.nameDurablePathSignature(builder, 2)
	if signature == nil || call.Ellipsis.IsValid() || len(builder.node.Body.List) != 4 {
		return false
	}
	filename, ok := s.nameDurableStringConstant(call.Args[1])
	if !ok || path.Base(filename) != filename || !nameDurableFilename(filename, words, checkName) {
		return false
	}
	root, name := signature.Params().At(0), signature.Params().At(1)
	return s.nameDurableGitPath(builder, root, func(argument ast.Expr) bool {
		if s.object(argument) == name {
			return true
		}
		joined, ok := ast.Unparen(argument).(*ast.BinaryExpr)
		if !ok || joined.Op != token.ADD || s.object(joined.Y) != name {
			return false
		}
		prefix, ok := s.nameDurableStringConstant(joined.X)
		relative := prefix + filename
		return ok && path.Base(relative) == filename && nameDurableFilename(relative, words, checkName)
	})
}

func (s *nameStateSource) nameDurableStringConstant(expr ast.Expr) (string, bool) {
	value := s.Types[ast.Unparen(expr)].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

func (s *nameStateSource) nameDurableGitPath(builder queryFunc, root types.Object, checkArgument func(ast.Expr) bool) bool {
	body := builder.node.Body.List
	git, destination, resolveErr := nameDurableBinding(body[0])
	if git == nil || resolveErr == nil || len(git.Args) != 4 || git.Ellipsis.IsValid() ||
		s.object(git.Args[0]) != root || nameSettingKey(git.Args[1]) != "rev-parse" ||
		nameSettingKey(git.Args[2]) != "--git-path" || !checkArgument(git.Args[3]) {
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
	return s.nameDurableCall(builder, join, "path/filepath", "Join", 2) && s.object(join.Args[0]) == root &&
		nameUsesObject(join.Args[1], destination) && nameUsesObject(value, destination) &&
		s.namePointerBuiltin(builder, err, "nil")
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

func nameDurableFilename(file string, words []string, checkName bool) bool {
	if path.IsAbs(file) || path.Clean(file) != file || strings.HasPrefix(file, "../") ||
		strings.ContainsAny(file, ":\\\x00") || path.Ext(file) != ".json" {
		return false
	}
	return !checkName || nameDurableSuffix(identifierWords(strings.TrimSuffix(path.Base(file), ".json")), words)
}

func nameDurableSuffix(actual, want []string) bool {
	return len(want) != 0 && len(actual) >= len(want) && sameObjectName(want, actual[len(actual)-len(want):])
}
