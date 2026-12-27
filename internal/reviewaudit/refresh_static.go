package reviewaudit

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
)

type staticReviewSnapshot struct {
	Checker  string            `json:"checker"`
	Config   string            `json:"config"`
	Head     string            `json:"head"`
	Code     string            `json:"code"`
	Packages map[string]string `json:"packages"`
}

type AuditRefresh struct {
	PreviousSHA string              `json:"previous_sha"`
	Checks      []AuditRefreshCheck `json:"checks"`
}

type AuditRefreshCheck struct {
	Object string `json:"object"`
	Check  string `json:"check"`
	Result string `json:"result"`
	Reason string `json:"reason"`
}

var staticReviewChecker = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	return fmt.Sprintf("%x", hash.Sum(nil)), err
})

func captureStaticReview(root, reportPath string, report Report) *staticReviewSnapshot {
	rule := staticNamingRule(&report)
	if rule == nil || len(rule.Targets) == 0 {
		return nil
	}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	root = strings.TrimSpace(top)
	if validateReviewedWorktree(root, reportPath, report.HeadSHA) != nil {
		return nil
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer files.Close()
	config, err := files.ReadFile(".devkit/review.conf")
	if err != nil && !os.IsNotExist(err) {
		return nil
	}
	checker, err := staticReviewChecker()
	if err != nil {
		return nil
	}
	packages := make(map[string]string)
	for _, target := range rule.Targets {
		file, _, base, err := evidenceLocation(target.Location)
		if err != nil || base || !goTargetPath(file) {
			continue
		}
		dir := filepath.Dir(file)
		if _, seen := packages[dir]; !seen {
			packages[dir] = staticPackageHash(files, dir)
		}
	}
	if len(packages) == 0 {
		return nil
	}
	return &staticReviewSnapshot{Checker: checker, Config: digest(string(config)), Head: report.HeadSHA, Code: report.CodeHash, Packages: packages}
}

// The whole directory covers declarations, direct consumers and indirect
// calls in the package. Imported implementations and opaque bodies require
// a new review until their dependencies can be established.
func staticPackageHash(files *os.Root, dir string) string {
	folder, err := files.Open(dir)
	if err != nil {
		return ""
	}
	defer folder.Close()
	list, err := folder.ReadDir(-1)
	if err != nil {
		return ""
	}
	slices.SortFunc(list, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	var inputs strings.Builder
	var pkg string
	for _, node := range list {
		if !goTargetPath(node.Name()) {
			continue
		}
		if !node.Type().IsRegular() {
			return ""
		}
		name := filepath.Join(dir, node.Name())
		data, err := files.ReadFile(name)
		if err != nil {
			return ""
		}
		nameOfPackage := staticPackageName(name, data)
		if nameOfPackage == "" || pkg != "" && pkg != nameOfPackage {
			return ""
		}
		pkg = nameOfPackage
		fmt.Fprintf(&inputs, "%s\x00%s\x00", node.Name(), digest(string(data)))
	}
	if pkg == "" {
		return ""
	}
	return digest(inputs.String())
}

func staticPackageName(file string, data []byte) string {
	tree, err := parser.ParseFile(token.NewFileSet(), file, data, parser.SkipObjectResolution)
	if err != nil || len(tree.Imports) != 0 {
		return ""
	}
	for _, decl := range tree.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body == nil {
			return ""
		}
	}
	return tree.Name.Name
}

func staticNamingRule(report *Report) *Rule {
	i := slices.IndexFunc(report.Rules, func(rule Rule) bool { return rule.ID == namingRule })
	if i < 0 {
		return nil
	}
	return &report.Rules[i]
}

func reuseStaticReview(root, reportPath string, old Report, current *Report) string {
	previous, next := staticNamingRule(&old), staticNamingRule(current)
	if previous == nil || next == nil || len(previous.Evidence) == 0 {
		return ""
	}
	refresh := &AuditRefresh{PreviousSHA: old.HeadSHA}
	current.Refresh = refresh
	targets := make(map[string]Target, len(next.Targets))
	for _, target := range next.Targets {
		targets[target.Object] = target
	}
	reason := staticReviewResetReason(root, reportPath, old, *current, previous, next)
	if reason != "" {
		for _, entry := range previous.Evidence {
			decision := AuditRefreshCheck{Object: entry.Object, Check: entry.Check, Result: "recheck", Reason: reason}
			if _, found := targets[entry.Object]; !found {
				decision.Result, decision.Reason = "removed", "Цель отсутствует в новом перечне."
			}
			refresh.Checks = append(refresh.Checks, decision)
		}
		return "STYLE-001: прежние записи сброшены. " + reason
	}
	oldTargets := make(map[string]Target, len(previous.Targets))
	for _, target := range previous.Targets {
		oldTargets[target.Object] = target
	}
	counts := make(map[evidenceKey]int, len(previous.Evidence))
	for _, entry := range previous.Evidence {
		counts[evidenceKey{entry.Object, entry.Check}]++
	}
	for _, entry := range previous.Evidence {
		target, found := targets[entry.Object]
		refresh.Checks = append(refresh.Checks, AuditRefreshCheck{Object: entry.Object, Check: entry.Check, Result: "recheck"})
		decision := &refresh.Checks[len(refresh.Checks)-1]
		if !found {
			decision.Result, decision.Reason = "removed", "Цель отсутствует в новом перечне."
			continue
		}
		if !reflect.DeepEqual(target, oldTargets[entry.Object]) || counts[evidenceKey{entry.Object, entry.Check}] != 1 {
			decision.Reason = "Изменилось объявление цели или в прежнем отчёте были повторные записи."
			continue
		}
		file, _, base, err := evidenceLocation(target.Location)
		if err != nil || base {
			decision.Reason = "Объявление относится к другому снимку."
			continue
		}
		dir := filepath.Dir(file)
		hash := current.StaticReview.Packages[dir]
		if hash == "" || hash != old.StaticReview.Packages[dir] {
			decision.Reason = "Изменился пакет или не удалось установить его зависимости."
			continue
		}
		if !staticEvidenceInPackage(entry, target, dir) {
			decision.Reason = "Не подтверждена неизменность всех источников доказательства."
			continue
		}
		decision.Reason = "Доказательство не прошло повторную проверку."
		entry.Heading = ""
		next.Evidence = append(next.Evidence, entry)
	}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		next.Evidence = []Evidence{}
	} else {
		retainValidStaticRefreshEvidence(strings.TrimSpace(top), reportPath, current, next)
	}
	var message strings.Builder
	fmt.Fprintf(&message, "STYLE-001: перенесено %d из %d прежних проверок. Список решений есть в audit-progress --json.", len(next.Evidence), len(previous.Evidence))
	retained := make(map[evidenceKey]bool, len(next.Evidence))
	for _, e := range next.Evidence {
		retained[evidenceKey{e.Object, e.Check}] = true
		fmt.Fprintf(&message, "\n  %s / %s: пакет и источники доказательства неизменны", e.Object, e.Check)
	}
	for i := range refresh.Checks {
		decision := &refresh.Checks[i]
		if retained[evidenceKey{decision.Object, decision.Check}] {
			decision.Result = "reused"
			decision.Reason = "Пакет и источники доказательства неизменны, валидатор подтвердил запись."
		}
	}
	return message.String()
}

func staticReviewResetReason(root, reportPath string, old, current Report, previous, next *Rule) string {
	before, after := old.StaticReview, current.StaticReview
	if before == nil || after == nil || before.Head != old.HeadSHA || before.Code != old.CodeHash {
		return "В истории нет пригодного снимка исходников для переноса."
	}
	if old.Version != current.Version || old.BaseSHA != current.BaseSHA || old.TaskHash != current.TaskHash ||
		old.RequestPath != current.RequestPath || !slices.Equal(old.Sources, current.Sources) ||
		previous.Source != next.Source || previous.Text != next.Text {
		return "Изменились база, постановка или правила."
	}
	if before.Checker != after.Checker || before.Config != after.Config {
		return "Изменился валидатор или его конфигурация."
	}
	if !fullNameRuntimeCommit.MatchString(before.Head) {
		return "Прежняя ревизия не определена."
	}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "Не удалось сверить историю файлов."
	}
	root = strings.TrimSpace(top)
	if _, err := gitRaw(root, "--no-replace-objects", "merge-base", "--is-ancestor", before.Head, after.Head); err != nil {
		return "Прежняя ревизия не подтверждена в истории нового снимка."
	}
	changed, err := gitRaw(root, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-renames", "--name-only", "-r", "-z", before.Head, after.Head, "--")
	if err != nil {
		return "Не удалось сверить историю файлов."
	}
	dirs := map[string]bool{}
	for _, name := range strings.Split(changed, "\x00") {
		if name == "" || excluded(root, reportPath, name) {
			continue
		}
		if !goTargetPath(name) {
			return "Изменились файлы вне Go-исходников."
		}
		// A deleted import or opaque declaration can affect the old proof
		// even if the same directory is now independent.
		oldFile, err := gitRaw(root, "--no-replace-objects", "ls-tree", "-z", "--full-tree", before.Head, "--", ":(literal)"+name)
		if err != nil {
			return "Не удалось сверить прежние Go-исходники."
		}
		if oldFile != "" {
			_, data, err := nameRuntimeBlob(root, before.Head, name)
			if err != nil || staticPackageName(name, []byte(data)) == "" {
				return "У изменённого пакета были внешние или неразрешённые зависимости."
			}
		}
		dirs[filepath.Dir(name)] = true
	}
	if len(dirs) != 0 {
		files, err := os.OpenRoot(root)
		if err != nil {
			return "Не удалось проверить изменённые пакеты."
		}
		defer files.Close()
		for dir := range dirs {
			hash, known := after.Packages[dir]
			if !known {
				hash = staticPackageHash(files, dir)
			}
			if hash == "" {
				return "У изменённого пакета есть внешние или неразрешённые зависимости."
			}
		}
	}
	return ""
}

func retainValidStaticRefreshEvidence(root, reportPath string, report *Report, rule *Rule) {
	bad := map[evidenceKey]bool{}
	eachAuditIssue(checkNameEvidence(root, reportPath, "", report.BaseSHA, report.ID, *rule), func(err error) {
		if i, ok := err.(*objectIssue); ok {
			bad[i.key] = true
		} else {
			rule.Evidence = []Evidence{}
		}
	})
	rule.Evidence = slices.DeleteFunc(rule.Evidence, func(e Evidence) bool {
		return bad[evidenceKey{e.Object, e.Check}]
	})
}

func staticEvidenceInPackage(e Evidence, target Target, dir string) bool {
	if e.MissingFile != nil || e.Kind != "" || len(e.Facts) != 0 || !slices.Contains(requiredChecks(namingRule), e.Check) {
		return false
	}
	refs := []string{e.Location}
	switch e.Check {
	case "meaning":
		if e.Result != "checked" || ast.IsExported(target.Symbol) || e.ObjectComparison != nil {
			return false
		}
		for _, word := range e.WordChecks {
			refs = append(refs, word.Location)
		}
	case "writes":
		if e.Result == "not_applicable" {
			if e.ObjectComparison != nil || e.WriteEvidence != nil {
				return false
			}
		} else {
			assignment, ok := staticAssignmentRefs(e)
			if !ok {
				return false
			}
			refs = append(refs, assignment...)
		}
	default:
		return false
	}
	for _, ref := range refs {
		file, _, base, err := evidenceLocation(ref)
		if err != nil || base || filepath.Dir(file) != dir || !goTargetPath(file) {
			return false
		}
	}
	return true
}

func staticAssignmentRefs(e Evidence) ([]string, bool) {
	pair, w := e.ObjectComparison, e.WriteEvidence
	if e.Result != "checked" || pair == nil || pair.Proof == nil || w == nil || w.File != nil || w.Callback != nil ||
		w.Python != nil || w.Channel != nil || pair.EquivalentAt != "" || pair.EquivalentFlow != nil {
		return nil, false
	}
	p := pair.Proof
	a := p.Assignment
	if a == nil || a.State != nil || a.Handler != nil || a.PointerCallAt != "" || a.NextCallReturnAt != "" || p.Runtime != nil ||
		p.Reference != nil || p.API != nil || p.Setting != nil || p.Effect != nil || p.SQL != nil || p.CLI != nil {
		return nil, false
	}
	refs := []string{pair.ActualAt, w.WriteAt, a.Use.Declaration, a.Use.At}
	for _, site := range a.Writes {
		refs = append(refs, site.At)
	}
	for _, guard := range p.Guards {
		refs = append(refs, guard.Declaration, guard.At)
	}
	for _, word := range p.Words {
		refs = append(refs, word.Fact.Location)
		if word.Fact.Related != "" {
			refs = append(refs, word.Fact.Related)
		}
	}
	for _, call := range w.Calls {
		refs = append(refs, call.At, call.Declaration)
		if call.ReceiverAt != "" {
			refs = append(refs, call.ReceiverAt)
		}
	}
	for _, at := range []string{a.ResultCallAt, a.TypeAt} {
		if at != "" {
			refs = append(refs, at)
		}
	}
	return refs, true
}
