package reviewaudit

import (
	"go/ast"
	"os"
	"slices"
	"strings"
)

const refreshedPublication = "Публикация требует независимого наблюдения на новом снимке."

func reopenPublicationChecks(root, reportPath string, old Report, current *Report) []string {
	previous, next := staticNamingRule(&old), staticNamingRule(current)
	if previous == nil || next == nil || len(next.Targets) == 0 ||
		!slices.ContainsFunc(previous.Evidence, publicationObservationHint) {
		return nil
	}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	root = strings.TrimSpace(top)
	if validateReviewedWorktree(root, reportPath, current.HeadSHA) != nil {
		return nil
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer files.Close()
	source := &evidenceSource{root: root, reportPath: reportPath, taskID: current.ID, base: current.BaseSHA, files: files, cache: make(map[string][]string)}
	g := newQueryGoSource(source)
	targets := make(map[string]Target, len(next.Targets))
	for _, target := range next.Targets {
		targets[target.Object] = target
	}
	var reopened []string
	for _, entry := range previous.Evidence {
		target, found := targets[entry.Object]
		if !found || !publicationObservationHint(entry) {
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
		next.Evidence = append(next.Evidence, check)
		delete(targets, entry.Object)
		reopened = append(reopened, entry.Object+" / writes")
		if current.Refresh != nil {
			for i := range current.Refresh.Checks {
				decision := &current.Refresh.Checks[i]
				if decision.Object == entry.Object && decision.Check == entry.Check {
					decision.Result = "observe"
					decision.Reason = "Текущий вызов os.Link требует квитанции наблюдения для нового снимка."
				}
			}
		}
	}
	return reopened
}

func publicationObservationHint(e Evidence) bool {
	if e.Check != "writes" {
		return false
	}
	if e.Result == "pending" && e.Kind == "contract" && e.Observation == refreshedPublication {
		return true
	}
	pair := e.ObjectComparison
	if e.Result != "checked" || pair == nil || pair.Proof == nil || pair.Proof.Runtime == nil {
		return false
	}
	// The old receipt only identifies a candidate. Even after key rotation,
	// a current source check may ask for a new run. No data from the receipt
	// enters the refreshed evidence.
	version, err := runtimePayloadVersion(pair.Proof.Runtime.Payload)
	return err == nil && version == runtimePublicationVersion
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
