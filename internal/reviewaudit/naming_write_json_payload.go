package reviewaudit

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"path"
	"reflect"
	"slices"
	"strings"
)

func (s *nameStateSource) nameDurablePayload(fn queryFunc, expr, declaration ast.Expr, words []string, checkName bool) bool {
	if durableRecord(s.TypeOf(expr), nil, words, checkName) {
		return true
	}
	// The usual type checker uses import stubs. Resolve the payload type
	// from the reviewed declarations when its fields need real imports.
	loader := newDurableTypeImports(s.queryGoSource, fn)
	files := loader.packageFiles(path.Dir(fn.file))
	if len(files) == 0 {
		return false
	}
	info := types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	config := loader.config()
	_, _ = config.Check(loader.rootModule.name, s.fset, files, &info)
	return durableRecord(info.TypeOf(declaration), loader.timePackage, words, checkName)
}

type durableTypeImports struct {
	source      *queryGoSource
	base        bool
	names       []string
	rootModule  nameFileModule
	modules     []nameFileModule
	packages    map[string]*types.Package
	timePackage *types.Package
}

func newDurableTypeImports(g *queryGoSource, fn queryFunc) *durableTypeImports {
	loader := &durableTypeImports{source: g, base: fn.base, rootModule: g.nameSnapshotModule(fn),
		packages: make(map[string]*types.Package)}
	if fn.base {
		out, err := gitRaw(g.source.root, "ls-tree", "-rz", "--name-only", g.source.base)
		if err != nil {
			return loader
		}
		loader.names = strings.Split(out, "\x00")
	} else {
		for file := range g.source.names {
			loader.names = append(loader.names, file)
		}
	}
	slices.Sort(loader.names)
	loader.modules = append(loader.modules, loader.rootModule)
	if workspace, err := g.source.read("go.work", fn.base); err == nil {
		for line := range strings.SplitSeq(workspace, "\n") {
			fields := nameModuleLine(line)
			if len(fields) != 0 && fields[0] == "replace" {
				return loader
			}
		}
	}
	for _, file := range loader.names {
		if path.Base(file) != "go.mod" || path.Dir(file) == loader.rootModule.dir {
			continue
		}
		module := g.nameSnapshotModule(queryFunc{file: file, base: fn.base})
		if module.dir == path.Dir(file) && loader.rootModule.replacesModule(module) {
			loader.modules = append(loader.modules, module)
		}
	}
	return loader
}

func (l *durableTypeImports) config() types.Config {
	return types.Config{Importer: l, IgnoreFuncBodies: true, DisableUnusedImportCheck: true, Error: func(error) {}}
}

func (l *durableTypeImports) Import(importPath string) (*types.Package, error) {
	if pkg := l.packages[importPath]; pkg != nil {
		return pkg, nil
	}
	stub, _ := (nameStateImports{}).Import(importPath)
	l.packages[importPath] = stub
	if importPath == "time" {
		pkg, err := importer.ForCompiler(token.NewFileSet(), "source", nil).Import("time")
		if err == nil {
			l.timePackage, l.packages[importPath] = pkg, pkg
			return pkg, nil
		}
		return stub, nil
	}
	for _, module := range l.modules {
		if module.name == "" || (importPath != module.name && !strings.HasPrefix(importPath, module.name+"/")) {
			continue
		}
		dir := path.Join(module.dir, strings.TrimPrefix(strings.TrimPrefix(importPath, module.name), "/"))
		snapshot := l.source.nameSnapshotModule(queryFunc{file: path.Join(dir, "payload.go"), base: l.base})
		if snapshot.name != module.name || snapshot.dir != module.dir {
			continue
		}
		if files := l.packageFiles(dir); len(files) > 0 {
			config := l.config()
			if pkg, _ := config.Check(importPath, l.source.fset, files, nil); pkg != nil {
				l.packages[importPath] = pkg
				return pkg, nil
			}
		}
	}
	return stub, nil
}

func (l *durableTypeImports) packageFiles(dir string) []*ast.File {
	var files []*ast.File
	pkg := ""
	for _, file := range l.names {
		if path.Dir(file) != dir || !goTargetPath(file) || strings.HasSuffix(file, "_test.go") {
			continue
		}
		body, err := l.source.source.read(file, l.base)
		if err != nil || !unconditionalDurableSource(file, body) {
			return nil
		}
		tree, err := l.source.parseFile(file, l.base)
		if err != nil || pkg != "" && tree.Name.Name != pkg {
			return nil
		}
		pkg = tree.Name.Name
		files = append(files, tree)
	}
	return files
}

func unconditionalDurableSource(file, body string) bool {
	if strings.Contains(body, "//go:build") || strings.Contains(body, "// +build") {
		return false
	}
	context := build.Context{GOOS: "audit", GOARCH: "audit", OpenFile: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(body)), nil
	}}
	match, err := context.MatchFile(path.Dir(file), path.Base(file))
	return err == nil && match
}

func durableRecord(typ types.Type, timePackage *types.Package, words []string, checkName bool) bool {
	named, ok := types.Unalias(typ).(*types.Named)
	if !ok || checkName && !nameDurableSuffix(identifierWords(named.Obj().Name()), words) {
		return false
	}
	record, ok := named.Underlying().(*types.Struct)
	if !ok || durableCustomMarshaler(named) {
		return false
	}
	visible, scalar := durableJSONFields(record, timePackage, make(map[types.Type]bool))
	return visible && scalar
}

func durableCustomMarshaler(named *types.Named) bool {
	methods := types.NewMethodSet(types.NewPointer(named))
	return methods.Lookup(nil, "MarshalJSON") != nil || methods.Lookup(nil, "MarshalText") != nil
}

func durableJSONType(typ types.Type, timePackage *types.Package, active map[types.Type]bool) bool {
	typ = types.Unalias(typ)
	if active[typ] {
		return false
	}
	active[typ] = true
	defer delete(active, typ)
	switch node := typ.(type) {
	case *types.Basic:
		// Floating-point values can carry NaN or infinity.
		return node.Info()&(types.IsBoolean|types.IsInteger|types.IsString) != 0
	case *types.Named:
		if timePackage != nil && node.Obj().Pkg() == timePackage && node.Obj().Name() == "Time" {
			// MarshalJSON is the standard representation of time.Time.
			// Its error is checked before the writer opens a file.
			return true
		}
		return !durableCustomMarshaler(node) && durableJSONType(node.Underlying(), timePackage, active)
	case *types.Pointer:
		return durableJSONType(node.Elem(), timePackage, active)
	case *types.Slice:
		return durableJSONType(node.Elem(), timePackage, active)
	case *types.Array:
		return durableJSONType(node.Elem(), timePackage, active)
	case *types.Struct:
		visible, _ := durableJSONFields(node, timePackage, active)
		return visible
	}
	return false
}

func durableJSONFields(record *types.Struct, timePackage *types.Package, active map[types.Type]bool) (visible, scalar bool) {
	keys := make(map[string]bool, record.NumFields())
	for i := range record.NumFields() {
		field := record.Field(i)
		if field.Embedded() {
			return false, false
		}
		tag := reflect.StructTag(record.Tag(i)).Get("json")
		if !field.Exported() || tag == "-" {
			continue
		}
		key, _, _ := strings.Cut(tag, ",")
		if key == "" {
			key = field.Name()
		} else if strings.IndexFunc(key, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-' || r == '_')
		}) >= 0 {
			return false, false
		}
		if keys[key] || !durableJSONType(field.Type(), timePackage, active) {
			return false, false
		}
		keys[key] = true
		_, basic := types.Unalias(field.Type()).Underlying().(*types.Basic)
		scalar = scalar || basic
	}
	return len(keys) != 0, scalar
}
