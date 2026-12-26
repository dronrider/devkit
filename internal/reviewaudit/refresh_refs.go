package reviewaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type reviewTreePair struct {
	from, to string
}

type reviewTreeDelta struct {
	root       string
	head, base map[string]bool
	dirty      map[string]bool
	changes    map[bool]map[string]bool
	pairs      map[bool]reviewTreePair
	trees      map[string]map[string]string
	maps       map[reviewTreePair]map[string]reviewLineMap
}

func compareReviewTrees(root, path string, old, fresh Report) (*reviewTreeDelta, error) {
	delta, err := readReviewTrees(root, path, old, fresh)
	if err != nil {
		return nil, err
	}
	delta.head = codeChanges(root, path, delta.changes[false])
	delta.base = codeChanges(root, path, delta.changes[true])
	return delta, delta.addWorktreeChanges(path, fresh.HeadSHA)
}

func codeChanges(root, path string, changes map[string]bool) map[string]bool {
	code := make(map[string]bool)
	for name := range changes {
		if !excluded(root, path, name) {
			code[name] = true
		}
	}
	return code
}

func readReviewTrees(root, auditPath string, old, fresh Report) (*reviewTreeDelta, error) {
	delta := &reviewTreeDelta{
		root: root,
		pairs: map[bool]reviewTreePair{
			false: {old.HeadSHA, fresh.HeadSHA},
			true:  {old.BaseSHA, fresh.BaseSHA},
		},
		trees: make(map[string]map[string]string),
		maps:  make(map[reviewTreePair]map[string]reviewLineMap),
	}
	for _, rev := range []string{old.HeadSHA, old.BaseSHA, fresh.HeadSHA, fresh.BaseSHA} {
		if delta.trees[rev] != nil {
			continue
		}
		sha, err := git(root, "--no-replace-objects", "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
		if err != nil || sha != rev {
			return nil, fmt.Errorf("ожидается доступный полный SHA ревизии %q", rev)
		}
		body, err := gitRaw(root, "--no-replace-objects", "ls-tree", "-r", "-z", rev)
		if err != nil {
			return nil, err
		}
		tree := make(map[string]string)
		for _, row := range strings.Split(body, "\x00") {
			info, name, ok := strings.Cut(row, "\t")
			if ok {
				tree[name] = info
			}
		}
		delta.trees[rev] = tree
	}
	delta.changes = make(map[bool]map[string]bool)
	task := attachedTaskInTree(root, auditPath)
	for fromBase, pair := range delta.pairs {
		changes := changedTreeEntries(delta.trees[pair.from], delta.trees[pair.to])
		if changes[task] {
			fromMode, fromBody, fromErr := nameRuntimeBlob(root, pair.from, task)
			toMode, toBody, toErr := nameRuntimeBlob(root, pair.to, task)
			if fromErr == nil && toErr == nil && fromMode == toMode && taskContent(fromBody) == taskContent(toBody) {
				delete(changes, task)
			}
		}
		delta.changes[fromBase] = changes
	}
	return delta, nil
}

func changedTreeEntries(old, fresh map[string]string) map[string]bool {
	changes := make(map[string]bool)
	for name, entry := range old {
		if fresh[name] != entry {
			changes[name] = true
		}
	}
	for name := range fresh {
		if old[name] == "" {
			changes[name] = true
		}
	}
	return changes
}

func (d *reviewTreeDelta) transfer(prior, rule *Rule, ev Evidence) (Evidence, string) {
	if len(ev.Dependencies) == 0 {
		return ev, "изменился код или база, граница зависимостей свидетельства неизвестна"
	}
	if reason := d.checkDependencies(ev.Dependencies, true); reason != "" {
		return ev, reason
	}
	location, err := d.transferReference(ev.Location, ev.Dependencies, true)
	if err != nil {
		return ev, err.Error()
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return ev, err.Error()
	}
	var doc map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&doc); err != nil {
		return ev, err.Error()
	}
	if _, err := d.transferReferences(doc, ev.Dependencies); err != nil {
		return ev, err.Error()
	}
	body, err = json.Marshal(doc)
	if err != nil {
		return ev, err.Error()
	}
	updated := Evidence{}
	if err := json.Unmarshal(body, &updated); err != nil {
		return ev, err.Error()
	}
	updated.Location = location
	if err := d.matchTarget(prior, rule, ev, updated); err != nil {
		return ev, err.Error()
	}
	return updated, ""
}

func (d *reviewTreeDelta) matchTarget(prior, rule *Rule, ev, updated Evidence) error {
	index := slices.IndexFunc(prior.Targets, func(t Target) bool { return t.Object == ev.Object })
	if index == -1 {
		return nil
	}
	target := prior.Targets[index]
	target.Object = updated.Object
	var err error
	target.Location, err = d.transferReference(target.Location, ev.Dependencies, true)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rule.Targets, func(t Target) bool { return sameTarget(t, target) }) {
		return fmt.Errorf("цель изменилась или исчезла из нового диффа")
	}
	if prior.ID != queryRule {
		return nil
	}
	previous, current := prior.QueryEntries[ev.Object], rule.QueryEntries[updated.Object]
	if !slices.EqualFunc(previous, current, func(a, b QueryEntryTarget) bool {
		if a.Symbol != b.Symbol || len(a.Calls) != len(b.Calls) {
			return false
		}
		refs := append([]string{a.Object, a.Location}, a.Calls...)
		fresh := append([]string{b.Object, b.Location}, b.Calls...)
		for i, ref := range refs {
			location, err := d.transferReference(ref, ev.Dependencies, true)
			if err != nil || location != fresh[i] {
				return false
			}
		}
		return true
	}) {
		return fmt.Errorf("изменились установленные входы запроса или места вызова")
	}
	return nil
}

func checkRecordedDependencies(root, auditPath string, report, snapshot Report) error {
	var delta *reviewTreeDelta
	var issues []error
	for _, rule := range report.Rules {
		for _, entry := range rule.Evidence {
			if len(entry.Dependencies) == 0 {
				continue
			}
			if delta == nil {
				var err error
				delta, err = readReviewTrees(root, auditPath, report, snapshot)
				if err == nil {
					err = delta.addWorktreeChanges(auditPath, snapshot.HeadSHA)
				}
				if err != nil {
					return fmt.Errorf("сверка зависимостей аудита: %w", err)
				}
			}
			if reason := delta.checkDependencies(entry.Dependencies, false); reason != "" {
				issues = append(issues, newObjectIssue(rule.ID, evidenceKey{entry.Object, entry.Check}, "%s", reason))
			}
		}
	}
	return errors.Join(issues...)
}

func (d *reviewTreeDelta) checkDependencies(dependencies []string, relocateLines bool) string {
	for _, dep := range dependencies {
		if reason := d.checkDependency(dep, relocateLines); reason != "" {
			return reason
		}
	}
	return ""
}

func (d *reviewTreeDelta) checkDependency(dep string, relocateLines bool) string {
	name := strings.TrimSuffix(dep, "/")
	if name == "." || !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return fmt.Sprintf("недопустимая зависимость %q", dep)
	}
	known := false
	// Consult both sides of a rebase even when HEAD and the task patch match.
	for _, fromBase := range []bool{true, false} {
		boundary := "код"
		if fromBase {
			boundary = "база"
		}
		changes := d.changes[fromBase]
		pair := d.pairs[fromBase]
		old, fresh := d.trees[pair.from], d.trees[pair.to]
		for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
			if old[parent] != "" || fresh[parent] != "" {
				return fmt.Sprintf("зависимость %s проходит через файл или ссылку %s (%s)", dep, parent, boundary)
			}
		}
		if dep == name {
			previous := old[name]
			if previous != "" && !regularTreeFile(previous) {
				return fmt.Sprintf("зависимость %s не является обычным файлом снимка", dep)
			}
			known = known || previous != ""
			if changes[name] && (!relocateLines || d.lineMap(pair, name).err != nil) {
				return fmt.Sprintf("изменилась зависимость %s (%s)", dep, boundary)
			}
			continue
		}
		if old[name] != "" || fresh[name] != "" {
			return fmt.Sprintf("зависимость %s должна быть каталогом (%s)", dep, boundary)
		}
		for path, entry := range old {
			if strings.HasPrefix(path, dep) {
				if !regularTreeFile(entry) {
					return fmt.Sprintf("в зависимости %s есть ссылка или подмодуль", dep)
				}
				known = true
			}
		}
		for path := range changes {
			if strings.HasPrefix(path, dep) {
				return fmt.Sprintf("изменился состав или содержание зависимости %s (%s)", dep, boundary)
			}
		}
	}
	if !known {
		return fmt.Sprintf("зависимость %s отсутствует в прежнем снимке", dep)
	}
	for changed := range d.dirty {
		if changed == name || (dep != name && strings.HasPrefix(changed, dep)) {
			return fmt.Sprintf("незакоммиченное изменение зависимости %s", dep)
		}
	}
	return ""
}

func (d *reviewTreeDelta) transferReferences(value any, dependencies []string) (any, error) {
	switch node := value.(type) {
	case string:
		return d.transferReference(node, dependencies, false)
	case map[string]any:
		keys := make([]string, 0, len(node))
		for key := range node {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			if key == "dependencies" || key == "heading" {
				continue
			}
			next, err := d.transferReferences(node[key], dependencies)
			if err != nil {
				return nil, err
			}
			node[key] = next
		}
	case []any:
		for i, child := range node {
			next, err := d.transferReferences(child, dependencies)
			if err != nil {
				return nil, err
			}
			node[i] = next
		}
	}
	return value, nil
}

func (d *reviewTreeDelta) transferReference(ref string, dependencies []string, required bool) (string, error) {
	if strings.HasPrefix(ref, "task:") {
		if line, err := strconv.Atoi(strings.TrimPrefix(ref, "task:")); err == nil && line > 0 {
			return ref, nil
		}
	}
	if strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://") {
		return "", fmt.Errorf("нужна повторная сверка внешнего источника %q", ref)
	}
	location, symbol, hasSymbol := strings.Cut(ref, "#")
	name, line, base, err := evidenceLocation(location)
	pair := d.pairs[base]
	if err != nil || d.trees[pair.from][name] == "" {
		looksLikeFile := err == nil && !strings.ContainsAny(name, " \t") &&
			(base || filepath.Ext(name) != "" || strings.Contains(name, "/"))
		if required || looksLikeFile {
			return "", fmt.Errorf("место %q не подтверждено прежним деревом", ref)
		}
		for _, changed := range d.changes {
			for path := range changed {
				if strings.Contains(ref, path+":") {
					return "", fmt.Errorf("ссылку в свободном тексте нужно сверить после изменения дерева")
				}
			}
		}
		return ref, nil
	}
	if !slices.ContainsFunc(dependencies, func(dep string) bool {
		return dep == name || (strings.HasSuffix(dep, "/") && strings.HasPrefix(name, dep))
	}) {
		return "", fmt.Errorf("источник %s не входит в границу зависимостей", name)
	}
	mapping := d.lineMap(pair, name)
	next, ok := mapping.line(line)
	if !ok {
		return "", fmt.Errorf("ссылку %s нельзя однозначно перенести", ref)
	}
	if next == line {
		return ref, nil
	}
	location = fmt.Sprintf("%s:%d", name, next)
	if base {
		location = "base@" + location
	}
	if hasSymbol {
		location += "#" + symbol
	}
	return location, nil
}

type reviewLineMap struct {
	count, before, after int
	err                  error
}

func (m reviewLineMap) line(number int) (int, bool) {
	if m.err != nil || number <= m.before || number > m.count {
		return 0, false
	}
	return number - m.before + m.after, true
}

func (d *reviewTreeDelta) lineMap(pair reviewTreePair, name string) reviewLineMap {
	byName := d.maps[pair]
	if byName == nil {
		byName = make(map[string]reviewLineMap)
		d.maps[pair] = byName
	}
	mapping, ok := byName[name]
	if !ok {
		mapping = d.readLineMap(pair, name)
		byName[name] = mapping
	}
	return mapping
}

func (d *reviewTreeDelta) readLineMap(pair reviewTreePair, name string) reviewLineMap {
	old, fresh := d.trees[pair.from][name], d.trees[pair.to][name]
	mode, _, _ := strings.Cut(old, " ")
	if (mode != "100644" && mode != "100755") || !strings.HasPrefix(fresh, mode+" blob ") {
		return reviewLineMap{err: fmt.Errorf("путь удалён или изменился тип файла")}
	}
	before, err := gitRaw(d.root, "--no-replace-objects", "cat-file", "blob", pair.from+":"+name)
	if err != nil {
		return reviewLineMap{err: err}
	}
	mapping := reviewLineMap{}
	if before != "" {
		mapping.count = 1 + strings.Count(strings.TrimSuffix(before, "\n"), "\n")
	}
	if old == fresh {
		return mapping
	}
	// A prefix offset leaves the contents and internal line relationships intact.
	after, err := gitRaw(d.root, "--no-replace-objects", "cat-file", "blob", pair.to+":"+name)
	if err != nil {
		return reviewLineMap{err: err}
	}
	oldBody := strings.TrimLeft(before, "\n")
	newBody := strings.TrimLeft(after, "\n")
	if !strings.HasSuffix(name, ".go") || oldBody != newBody || !strings.HasPrefix(oldBody, "package ") {
		return reviewLineMap{err: fmt.Errorf("содержимое источника изменилось")}
	}
	mapping.before = len(before) - len(oldBody)
	mapping.after = len(after) - len(newBody)
	return mapping
}
