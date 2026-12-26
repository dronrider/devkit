package reviewaudit

import (
	"go/ast"
	"os"
	"slices"
	"strings"
)

const refreshedPublication = "Публикация требует независимого наблюдения на новом снимке."

func reopenPublicationChecks(root, reportPath string, old Report, current *Report) {
	previous, next := staticNamingRule(&old), staticNamingRule(current)
	if previous == nil || next == nil || len(next.Targets) == 0 ||
		!slices.ContainsFunc(previous.Evidence, publicationObservationHint) {
		return
	}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return
	}
	root = strings.TrimSpace(top)
	if validateReviewedWorktree(root, reportPath, current.HeadSHA) != nil {
		return
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer files.Close()
	source := &evidenceSource{root: root, reportPath: reportPath, taskID: current.ID, base: current.BaseSHA, files: files, cache: make(map[string][]string)}
	g := newQueryGoSource(source)
	previousSource := *source
	previousSource.base = old.HeadSHA
	previousSource.cache = make(map[string][]string)
	previousGo := newQueryGoSource(&previousSource)
	previousTargets := make(map[string]Target, len(previous.Targets))
	for _, target := range previous.Targets {
		previousTargets[target.Object] = target
	}
	targets := make(map[publicationTargetKey][]Target, len(next.Targets))
	for _, target := range next.Targets {
		key := publicationTargetIdentity(target)
		targets[key] = append(targets[key], target)
	}
	used := make(map[string]bool)
	for _, entry := range previous.Evidence {
		before := previousTargets[entry.Object]
		candidates := targets[publicationTargetIdentity(before)]
		if len(candidates) != 1 || !publicationObservationHint(entry) || !previousPublicationSite(previousGo, before, entry) {
			continue
		}
		target := candidates[0]
		if used[target.Object] {
			continue
		}
		at := currentPublicationSite(g, target)
		if at == "" {
			continue
		}
		check := Evidence{
			Object: target.Object, Check: "writes", Result: "pending", Kind: "contract",
			Location: at, Observation: refreshedPublication,
			Facts: map[string][]ReviewFact{"question": {{
				Location: at,
				Text:     "Сохраняются ли исходные байты после публикации и прежние байты при занятом пути?",
			}}},
		}
		if runtimeAnalyzerIssue(check, target.Location, target.Symbol, source) == nil {
			continue
		}
		next.Evidence = slices.DeleteFunc(next.Evidence, func(e Evidence) bool {
			return e.Object == check.Object && e.Check == check.Check
		})
		next.Evidence = append(next.Evidence, check)
		next.Result = "pending"
		used[target.Object] = true
		for i := range current.Refresh.Checks {
			decision := &current.Refresh.Checks[i]
			if decision.Rule == namingRule && decision.Check == check.Check &&
				(decision.Object == entry.Object || decision.PreviousObject == entry.Object) {
				if decision.Object != target.Object {
					decision.PreviousObject = decision.Object
					decision.Object = target.Object
				}
				decision.Result = "observe"
				decision.Reason = "текущий вызов os.Link требует квитанции наблюдения для нового снимка"
			}
		}
	}
}

type publicationTargetKey struct {
	file     string
	function string
}

func publicationTargetIdentity(target Target) publicationTargetKey {
	file, _, _, _ := evidenceLocation(target.Location)
	_, function, _ := strings.Cut(target.Object, "#")
	return publicationTargetKey{file: file, function: function}
}

func publicationObservationHint(e Evidence) bool {
	if e.Check != "writes" {
		return false
	}
	if e.Result == "pending" {
		return e.Kind != "missing_file" && len(e.Facts["question"]) == 1
	}
	if e.Result != "checked" || e.WriteEvidence == nil {
		return false
	}
	if e.WriteEvidence.File != nil {
		return true
	}
	pair := e.ObjectComparison
	if pair == nil || pair.Proof == nil || pair.Proof.Runtime == nil {
		return false
	}
	version, err := runtimePayloadVersion(pair.Proof.Runtime.Payload)
	return err == nil && version == runtimePublicationVersion
}

func previousPublicationSite(g *queryGoSource, target Target, entry Evidence) bool {
	if !fullNameRuntimeCommit.MatchString(g.source.base) || !isGoRef(target.Location) || strings.HasPrefix(target.Location, "base@") {
		return false
	}
	// Only the source location carries over. Inspect the old and new call
	// sites independently, even if the old evidence already had a receipt.
	at := ""
	if entry.Result == "pending" {
		at = entry.Facts["question"][0].Location
	} else {
		at = entry.WriteEvidence.WriteAt
	}
	return !strings.HasPrefix(at, "base@") && g.nameHardLinkAt("base@"+target.Location, target.Symbol, &WriteEvidence{WriteAt: "base@" + at})
}

func currentPublicationSite(g *queryGoSource, target Target) string {
	fn, err := g.declaration(target.Location)
	if err != nil || fn.base || fn.node.Body == nil || fn.node.Name.Name != target.Symbol {
		return ""
	}
	var at string
	foundMultiple := false
	ast.Inspect(fn.node.Body, func(node ast.Node) bool {
		if _, nested := node.(*ast.FuncLit); nested {
			return false
		}
		if call, ok := node.(*ast.CallExpr); ok && g.namePackageSelector(fn, call.Fun, "os", "Link") {
			if at != "" {
				foundMultiple = true
			}
			at = nameRef(fn, g.fset.PositionFor(call.Pos(), false).Line)
		}
		return !foundMultiple
	})
	if foundMultiple {
		return ""
	}
	return at
}
