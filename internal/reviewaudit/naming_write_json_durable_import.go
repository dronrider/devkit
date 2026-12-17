package reviewaudit

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/types"
	"path"
	"slices"
	"strings"
)

// Imported types must come from the reviewed snapshot, not the installed module.
type nameDurableImports struct {
	g        *queryGoSource
	caller   nameFileModule
	base     bool
	names    map[string]bool
	cache    map[string]*types.Package
	loading  map[string]bool
	standard types.Importer
}

func (d *nameDurableImports) Import(importPath string) (*types.Package, error) {
	if pkg := d.cache[importPath]; pkg != nil {
		return pkg, nil
	}
	if d.loading[importPath] {
		return nil, fmt.Errorf("циклический импорт %s", importPath)
	}
	d.loading[importPath] = true
	defer delete(d.loading, importPath)
	var selected nameFileModule
	for file := range d.names {
		if path.Base(file) != "go.mod" {
			continue
		}
		module := d.g.nameSnapshotModule(queryFunc{file: path.Join(path.Dir(file), "placeholder.go"), base: d.base})
		if module.name == "" || importPath != module.name && !strings.HasPrefix(importPath, module.name+"/") ||
			module.dir != d.caller.dir && !d.caller.replacesModule(module) {
			continue
		}
		if len(module.name) > len(selected.name) {
			selected = module
		}
	}
	if selected.name == "" {
		if !strings.Contains(strings.Split(importPath, "/")[0], ".") {
			return d.standard.Import(importPath)
		}
		return nil, fmt.Errorf("нет исходников импорта %s в снимке", importPath)
	}
	if selected.name == "time" || strings.HasPrefix(selected.name, "time/") {
		return nil, fmt.Errorf("локальный пакет не может подменять стандартный time")
	}
	dir := selected.dir
	if importPath != selected.name {
		dir = path.Join(dir, strings.TrimPrefix(importPath, selected.name+"/"))
	}
	var filenames []string
	for file := range d.names {
		if path.Dir(file) == dir && strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			filenames = append(filenames, file)
		}
	}
	slices.Sort(filenames)
	var trees []*ast.File
	for _, file := range filenames {
		tree, err := d.g.parseFile(file, d.base)
		if err != nil {
			return nil, err
		}
		trees = append(trees, tree)
	}
	if len(trees) == 0 {
		return nil, fmt.Errorf("пакет %s отсутствует в снимке", importPath)
	}
	config := types.Config{Importer: d, IgnoreFuncBodies: true, Error: func(error) {}}
	pkg, err := config.Check(importPath, d.g.fset, trees, nil)
	if err != nil {
		return nil, err
	}
	d.cache[importPath] = pkg
	return pkg, nil
}

func (s *nameStateSource) nameDurableImportedPayload(fn queryFunc, expr ast.Expr, words []string, checkName bool) bool {
	names := s.source.names
	if fn.base {
		files, err := gitRaw(s.source.root, "ls-tree", "-r", "-z", "--name-only", s.source.base)
		if err != nil {
			return false
		}
		names = pathSet(files)
	}
	imports := &nameDurableImports{g: s.queryGoSource, caller: s.nameSnapshotModule(fn), base: fn.base, names: names,
		cache: make(map[string]*types.Package), loading: make(map[string]bool), standard: importer.Default()}
	standardTime, err := imports.standard.Import("time")
	if err != nil || standardTime.Scope().Lookup("Time") == nil {
		return false
	}
	info := types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	var trees []*ast.File
	for _, tree := range s.files {
		trees = append(trees, tree)
	}
	slices.SortFunc(trees, func(a, b *ast.File) int { return int(a.Pos() - b.Pos()) })
	config := types.Config{Importer: imports, Error: func(error) {}}
	_, _ = config.Check(path.Dir(fn.file), s.fset, trees, &info)
	checked := &nameStateSource{Info: info, durableTime: standardTime.Scope().Lookup("Time").Type()}
	return checked.nameDurablePayload(expr, words, checkName)
}
