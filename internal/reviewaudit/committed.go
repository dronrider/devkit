package reviewaudit

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/taskhead"
)

// ValidateAt assesses the commit being shipped without treating unrelated local
// work as part of that commit. It does not modify the caller's tree or index.
func ValidateAt(root, path, id, sha string) error {
	top, e := git(root, "rev-parse", "--show-toplevel")
	if e != nil {
		return e
	}
	root = strings.TrimSpace(top)
	resolved, e := git(root, "rev-parse", "--verify", sha+"^{commit}")
	if e != nil {
		return e
	}
	r, e := readReport(path)
	if e != nil {
		return fmt.Errorf("отчёт ревью не читается (%s): %w; создайте review audit %s --base <база>", path, e, id)
	}
	home, _ := os.UserHomeDir()
	standards := taskhead.Devkit(root, home)
	if standards == "" {
		return fmt.Errorf("не найден чекаут общих правил devkit; подключите .devkit/devkit или задайте DEVKIT_HOME")
	}
	tree, cleanup, e := auditCheckout(root, resolved)
	if e != nil {
		return e
	}
	defer cleanup()
	metadata := auditPathAtCheckout(root, tree, path)
	r, e = proofReportAtCommit(root, tree, path, id, r)
	if e != nil {
		return e
	}
	if containsRuntimeProof(r) {
		if _, e = nameRuntimeAllowedSigners(root); e != nil {
			return e
		}
		metadata, e = Path(tree, id, true)
		if e != nil {
			return e
		}
	}
	now, e := snapshot(tree, metadata, id, r.BaseSHA, standards, r.RequestPath)
	if e != nil {
		return e
	}
	if err := validateSnapshot(tree, metadata, path, r, now, id); err != nil {
		return err
	}
	return checkDelegationGate(root, tree, metadata, r, now)
}

func auditCheckout(root, sha string) (string, func(), error) {
	tmp, err := os.MkdirTemp("", "devkit-review-audit-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(tmp) }
	tree := filepath.Join(tmp, "tree")
	if _, err := git(root, "-c", "core.hooksPath="+os.DevNull, "clone", "--quiet", "--shared", "--no-checkout", "--", root, tree); err != nil {
		cleanup()
		return "", nil, err
	}
	if _, err := git(tree, "-c", "core.hooksPath="+os.DevNull, "checkout", "--quiet", "--detach", sha); err != nil {
		cleanup()
		return "", nil, err
	}
	return tree, cleanup, nil
}

func containsRuntimeProof(report Report) bool {
	return slices.ContainsFunc(report.Rules, func(rule Rule) bool {
		return rule.ID == namingRule && slices.ContainsFunc(rule.Evidence, func(entry Evidence) bool {
			return entry.ObjectComparison != nil && entry.ObjectComparison.Proof != nil && entry.ObjectComparison.Proof.Runtime != nil
		})
	})
}

func proofReportAtCommit(root, tree, livePath, id string, live Report) (Report, error) {
	expected, err := Path(root, id, true)
	reviewProof := containsRuntimeProof(live) || live.Delegation != nil
	canonicalError := fmt.Errorf("доказательство ревью требует штатный файл аудита задачи доски")
	if err != nil {
		if reviewProof {
			return Report{}, canonicalError
		}
		return live, nil
	}
	canonical := filepath.Base(livePath) == filepath.Base(expected) &&
		canonicalPath(filepath.Dir(livePath)) == canonicalPath(filepath.Dir(expected))
	if reviewProof && !canonical {
		return Report{}, canonicalError
	}
	relative, err := filepath.Rel(root, expected)
	if err != nil {
		return Report{}, err
	}
	name := filepath.ToSlash(relative)
	entry, err := gitRaw(tree, "--no-replace-objects", "ls-tree", "--full-tree", "HEAD", "--", ":(literal)"+name)
	if err != nil || (!strings.HasPrefix(entry, "100644 blob ") && !strings.HasPrefix(entry, "100755 blob ")) {
		if reviewProof {
			return Report{}, fmt.Errorf("доказательство ревью требует обычный файл аудита в выпускаемом коммите")
		}
		return live, nil
	}
	blob, err := gitRaw(tree, "--no-replace-objects", "cat-file", "blob", "HEAD:"+name)
	if err != nil {
		return Report{}, err
	}
	committed, err := decodeReport(strings.NewReader(blob))
	if !reviewProof && !containsRuntimeProof(committed) && committed.Delegation == nil {
		return live, nil
	}
	if !canonical {
		return Report{}, canonicalError
	}
	if err != nil {
		return Report{}, fmt.Errorf("доказательство ревью требует отчёт в выпускаемом коммите: %w", err)
	}
	if live.Delegation != nil && committed.Delegation == nil {
		return Report{}, fmt.Errorf("отметка распределения отсутствует в аудите выпускаемого коммита")
	}
	liveBytes, err := os.ReadFile(livePath)
	if err != nil {
		return Report{}, err
	}
	if !bytes.Equal(liveBytes, []byte(blob)) {
		return Report{}, fmt.Errorf("рабочий отчёт отличается от отчёта в выпускаемом коммите")
	}
	return committed, nil
}
