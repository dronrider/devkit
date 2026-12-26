package reviewaudit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type storedRefreshReceipt struct {
	ArchivePath string `json:"archive_path"`
	ArchiveSHA  string `json:"archive_sha"`
}

func sameReceiptSnapshot(recorded, fresh Report) bool {
	return recorded.Version == fresh.Version && recorded.ID == fresh.ID &&
		recorded.HeadSHA == fresh.HeadSHA && recorded.BaseSHA == fresh.BaseSHA &&
		recorded.CodeHash == fresh.CodeHash && recorded.TaskHash == fresh.TaskHash &&
		recorded.RequestPath == fresh.RequestPath && slices.Equal(recorded.Sources, fresh.Sources)
}

func refreshReceiptScope(path string, current, old Report) AuditRefreshResult {
	return AuditRefreshResult{
		AuditPath: path, HeadSHA: current.HeadSHA, BaseSHA: current.BaseSHA, CodeHash: current.CodeHash,
		TaskHash: current.TaskHash, Sources: current.Sources,
		PreviousHeadSHA: old.HeadSHA, PreviousBaseSHA: old.BaseSHA, PreviousCodeHash: old.CodeHash,
		PreviousTaskHash: old.TaskHash, PreviousSources: old.Sources,
	}
}

func refreshReceiptFile(root, path string, report Report, from AuditRevision) (string, error) {
	// Registering another assignment can replace this field after publication.
	report.Delegation = nil
	body, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	dir, err := git(root, "rev-parse", "--path-format=absolute", "--git-path", "devkit/review-audit-receipts")
	if err != nil {
		return "", err
	}
	name := digest(string(body)) + "-" + from.HeadSHA + "-" + from.BaseSHA + ".json"
	return filepath.Join(strings.TrimSpace(dir), digest(canonicalPath(path)), name), nil
}

func saveRefreshReceipt(root, path string, report Report, result AuditRefreshResult, archive []byte) error {
	from := AuditRevision{HeadSHA: result.PreviousHeadSHA, BaseSHA: result.PreviousBaseSHA}
	if !fullNameRuntimeCommit.MatchString(from.HeadSHA) || !fullNameRuntimeCommit.MatchString(from.BaseSHA) {
		return nil
	}
	file, err := refreshReceiptFile(root, path, report, from)
	if err != nil {
		return err
	}
	body, err := json.Marshal(storedRefreshReceipt{ArchivePath: result.PreviousPath, ArchiveSHA: digest(string(archive))})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	// Publication can be interrupted after either atomic write. Only a
	// receipt whose destination report exists is eligible on retry.
	return replaceAuditFile(file, body, 0600)
}

func resumeRefreshReceipt(root, path string, body []byte, report, fresh Report, from AuditRevision) (AuditRefreshResult, error) {
	result := refreshReceiptScope(path, report, report)
	result.AuditSHA = digest(string(body))
	if err := checkRefreshInputs(root, path, body, fresh); err != nil {
		return result, err
	}
	if err := validateReviewedWorktree(root, path, fresh.HeadSHA); err != nil {
		return result, err
	}
	file, err := refreshReceiptFile(root, path, report, from)
	if err != nil {
		return result, err
	}
	if archive, old, ok := readRefreshArchive(file, report, from); ok && currentRefreshChecker(root, report.StaticReview) {
		if err := checkRecordedDependencies(root, path, report, fresh); err == nil {
			receipt := refreshReceiptScope(path, report, old)
			receipt.AuditSHA, receipt.PreviousPath = result.AuditSHA, archive
			receipt.Checks = report.Refresh.Checks
			applyRefreshDecisions(report, &receipt)
			return receipt, nil
		}
	}

	if report.Refresh == nil {
		report.Refresh = &AuditRefresh{}
	}
	result.Checks = []AuditRefreshCheck{}
	applyRefreshDecisions(report, &result)
	result.Retained = []AuditRefreshGoal{}
	return result, nil
}

func currentRefreshChecker(root string, current *staticReviewSnapshot) bool {
	if current == nil {
		return false
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return false
	}
	defer files.Close()
	config, err := staticReviewConfig(files)
	if err != nil || config != current.Config {
		return false
	}
	checker, err := staticReviewChecker()
	return err == nil && checker == current.Checker
}

func readRefreshArchive(file string, current Report, from AuditRevision) (string, Report, bool) {
	if current.Refresh == nil || current.Refresh.PreviousSHA != from.HeadSHA {
		return "", Report{}, false
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return "", Report{}, false
	}
	var stored storedRefreshReceipt
	if err := json.Unmarshal(body, &stored); err != nil {
		return "", Report{}, false
	}
	archive, err := os.ReadFile(stored.ArchivePath)
	if err != nil || digest(string(archive)) != stored.ArchiveSHA {
		return "", Report{}, false
	}
	old, err := decodeReport(strings.NewReader(string(archive)))
	if err != nil || old.Version != current.Version || old.ID != current.ID ||
		old.HeadSHA != from.HeadSHA || old.BaseSHA != from.BaseSHA {
		return "", Report{}, false
	}
	return stored.ArchivePath, old, true
}
