package reviewaudit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrRuntimeSigning     = errors.New("не удалось подписать результат независимого наблюдения")
	ErrRuntimeReceiptSave = errors.New("не удалось сохранить квитанцию независимого наблюдения")
)

type runtimeAttestationError struct {
	stage error
	cause error
}

func (err runtimeAttestationError) Error() string { return err.cause.Error() }
func (err runtimeAttestationError) Unwrap() error { return err.cause }
func (err runtimeAttestationError) Is(target error) bool {
	return err.stage == target
}

type RuntimeTarget struct {
	Object      string `json:"object"`
	Check       string `json:"check"`
	Observation string `json:"observation,omitempty"`
	Location    string `json:"location,omitempty"`
}

// RuntimeTargets selects open runtime checks for assignment at the current HEAD.
func RuntimeTargets(root, id string) (commit string, targets []RuntimeTarget, err error) {
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return "", nil, err
	}
	return scope.head, scope.targets, nil
}

// RuntimeBatches keeps legacy checks together and places each publication
// in its own batch.
func RuntimeBatches(targets []RuntimeTarget) [][]RuntimeTarget {
	var legacy []RuntimeTarget
	var publications [][]RuntimeTarget
	for _, target := range targets {
		if target.Observation == "" {
			legacy = append(legacy, target)
		} else {
			publications = append(publications, []RuntimeTarget{target})
		}
	}
	if len(legacy) != 0 {
		return append([][]RuntimeTarget{legacy}, publications...)
	}
	return publications
}

type runtimeScope struct {
	root, path, head string
	report, snapshot Report
	targets          []RuntimeTarget
	declarations     map[string]string
}

func readRuntimeScope(root, id string) (runtimeScope, error) {
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return runtimeScope{}, err
	}
	root = canonicalPath(strings.TrimSpace(top))
	path, err := Path(root, id, true)
	if err != nil {
		return runtimeScope{}, err
	}
	if err := checkRuntimeReportPath(path); err != nil {
		return runtimeScope{}, err
	}
	lock, err := lockAuditDirectory(path)
	if err != nil {
		return runtimeScope{}, err
	}
	defer lock.Close()

	root, report, snapshot, err := currentSnapshot(root, path, id, "")
	if err != nil {
		return runtimeScope{}, err
	}
	return runtimeScopeForReport(root, path, id, report, snapshot)
}

func runtimeScopeForReport(root, path, id string, report, snapshot Report) (runtimeScope, error) {
	if err := checkRuntimeReportPath(path); err != nil {
		return runtimeScope{}, err
	}
	if _, err := validateInventory(report, snapshot, id); err != nil {
		return runtimeScope{}, err
	}
	if err := checkRuntimeReportHead(root, path, report.HeadSHA, snapshot.HeadSHA); err != nil {
		return runtimeScope{}, err
	}
	index := slices.IndexFunc(report.Rules, func(rule Rule) bool { return rule.ID == namingRule })
	if index < 0 {
		return runtimeScope{}, fmt.Errorf("в отчёте нет правила STYLE-001")
	}
	rule := report.Rules[index]
	scope := runtimeScope{root: root, path: path, head: snapshot.HeadSHA, report: report, snapshot: snapshot, targets: []RuntimeTarget{},
		declarations: make(map[string]string)}
	for _, target := range rule.Targets {
		scope.declarations[target.Object] = target.Location
	}
	objects := make(map[string]bool, len(rule.Objects))
	for _, object := range rule.Objects {
		if strings.TrimSpace(object) == "" || objects[object] {
			return runtimeScope{}, fmt.Errorf("STYLE-001: пустая или повторная цель %q", object)
		}
		objects[object] = true
	}

	seen := make(map[evidenceKey]bool, len(rule.Evidence))
	symbols := make(map[string]string, len(rule.Targets))
	for _, target := range rule.Targets {
		symbols[target.Object] = target.Symbol
	}
	for _, entry := range rule.Evidence {
		key := evidenceKey{entry.Object, entry.Check}
		if !objects[entry.Object] || seen[key] {
			return runtimeScope{}, fmt.Errorf("STYLE-001: лишняя или повторная запись %q / %q", entry.Object, entry.Check)
		}
		seen[key] = true
		if entry.Check == "meaning" && scope.declarations[entry.Object] == "" {
			scope.declarations[entry.Object] = entry.Location
			symbols[entry.Object] = entry.Symbol
		}
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return runtimeScope{}, err
	}
	defer files.Close()
	source := evidenceSource{root: root, reportPath: path, taskID: id, base: snapshot.BaseSHA, files: files, cache: make(map[string][]string)}
	for _, entry := range rule.Evidence {
		target := RuntimeTarget{Object: entry.Object, Check: entry.Check}
		if issue := runtimeAnalyzerIssue(entry, scope.declarations[entry.Object], symbols[entry.Object], &source); issue != nil {
			target.Observation, target.Location = issue.code, issue.at
			scope.targets = append(scope.targets, target)
		} else if entry.Result == "pending" && (entry.Check == "writes" || entry.Check == "result") {
			scope.targets = append(scope.targets, target)
		}
	}
	for _, target := range scope.targets {
		if scope.declarations[target.Object] == "" {
			return runtimeScope{}, fmt.Errorf("STYLE-001: для %q укажите объявление в meaning", target.Object)
		}
	}
	slices.SortFunc(scope.targets, func(a, b RuntimeTarget) int {
		if a.Object != b.Object {
			return strings.Compare(a.Object, b.Object)
		}
		return strings.Compare(a.Check, b.Check)
	})
	return scope, nil
}

func runtimeAnalyzerIssue(entry Evidence, declaration, symbol string, source *evidenceSource) *nameAnalyzerIssue {
	if entry.Check != "writes" || !isGoRef(declaration) {
		return nil
	}
	if entry.Result != "pending" && (entry.Result != "checked" || entry.WriteEvidence == nil || entry.WriteEvidence.File == nil) {
		return nil
	}
	if pair := entry.ObjectComparison; pair != nil && pair.Proof != nil && pair.Proof.Runtime != nil {
		return nil
	}
	err := checkNameEntryFromSource(entry, declaration, identifierWords(symbol), source)
	var issue *nameAnalyzerIssue
	if errors.As(err, &issue) && issue.at != "" && onlyNameAnalyzerBlockers(entry.Check, err) {
		return issue
	}
	return nil
}

func checkRuntimeReportPath(path string) error {
	for _, name := range []string{path, taskPath(path)} {
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || canonicalPath(name) != name {
			return fmt.Errorf("прогон требует обычный файл по штатному пути %s", name)
		}
	}
	return nil
}

func checkRuntimeReportHead(root, path, recorded, head string) error {
	if !fullNameRuntimeCommit.MatchString(recorded) || !fullNameRuntimeCommit.MatchString(head) {
		return fmt.Errorf("прогон требует полный SHA отчёта и HEAD")
	}
	if recorded != head {
		if _, err := gitRaw(root, "--no-replace-objects", "merge-base", "--is-ancestor", recorded, head); err != nil {
			return fmt.Errorf("HEAD отчёта должен быть предком проверяемой ревизии: %w", err)
		}
		changed, err := gitRaw(root, "--no-replace-objects", "diff-tree", "--no-commit-id", "--no-renames", "--ignore-submodules=none", "--name-only", "-r", "-z", recorded, head, "--")
		if err != nil {
			return err
		}
		for _, file := range strings.Split(changed, "\x00") {
			if file != "" && !excluded(root, path, file) {
				return fmt.Errorf("HEAD аудита устарел: %q изменён после %s", file, recorded)
			}
		}
	}
	return checkRuntimeWorkingHead(root, path, head)
}

func checkRuntimeWorkingHead(root, path, head string) error {
	report, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	status, err := gitRaw(root, "--no-replace-objects", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none", "--no-renames", "--")
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(status, "\x00") {
		if len(entry) > 3 && entry[3:] != filepath.ToSlash(report) {
			return fmt.Errorf("для прогона закоммитьте изменение %q", entry[3:])
		}
	}
	current, err := gitRaw(root, "--no-replace-objects", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(current) != head {
		return fmt.Errorf("HEAD изменился во время проверки прогона")
	}
	return nil
}

// AttestRuntime signs the independent observer's complete unsigned packet and
// submits it to the same evidence checks as an external signed packet.
func AttestRuntime(root, id, commit, runner string, targets []RuntimeTarget, unsigned []byte, sign func([]byte) (string, error)) (NameEvidenceBatchResult, error) {
	var result NameEvidenceBatchResult
	if !fullNameRuntimeCommit.MatchString(commit) || runner == "" ||
		strings.ContainsAny(runner, " \t\r\n\x00") || sign == nil {
		return result, fmt.Errorf("прогон требует полный SHA и назначенного проверяющего с подписью")
	}
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return result, err
	}
	if err := matchRuntimeAssignment(scope, commit, targets); err != nil {
		return result, err
	}
	scope.targets = slices.Clone(targets)
	entries, err := prepareRuntimePacket(scope, id, unsigned)
	if err != nil {
		return result, err
	}
	if _, err := nameRuntimeAllowedSigners(scope.root); err != nil {
		return result, err
	}
	for _, entry := range entries {
		proof := entry.ObjectComparison.Proof.Runtime
		signature, err := sign([]byte(proof.Payload))
		if err != nil {
			return result, runtimeAttestationError{stage: ErrRuntimeSigning,
				cause: fmt.Errorf("%s / %s: подпись прогона: %w", entry.Object, entry.Check, err)}
		}
		if strings.TrimSpace(signature) == "" {
			return result, runtimeAttestationError{stage: ErrRuntimeSigning,
				cause: fmt.Errorf("%s / %s: получена пустая подпись прогона", entry.Object, entry.Check)}
		}
		proof.Runner, proof.Signature = runner, signature
	}
	input, err := json.Marshal(entries)
	if err != nil {
		return result, err
	}
	// Recheck the assignment under the same directory lock as the batch write.
	guard := func(root string, report, snapshot Report) error {
		current, err := runtimeScopeForReport(root, scope.path, id, report, snapshot)
		if err != nil {
			return err
		}
		if err := matchRuntimeAssignment(current, scope.head, scope.targets); err != nil {
			return err
		}
		for _, target := range scope.targets {
			if current.declarations[target.Object] != scope.declarations[target.Object] {
				return fmt.Errorf("объявление %q изменилось во время прогона", target.Object)
			}
		}
		return nil
	}
	result, _, err = recordNameEvidencePacket(scope.root, scope.path, id, "", "пакет прогона", input, "", "", guard)
	return result, err
}

func matchRuntimeAssignment(scope runtimeScope, commit string, assigned []RuntimeTarget) error {
	if commit != scope.head {
		return fmt.Errorf("ревизия прогона %s отличается от HEAD %s", commit, scope.head)
	}
	for _, batch := range RuntimeBatches(scope.targets) {
		if len(batch) != len(assigned) {
			continue
		}
		expected := make(map[RuntimeTarget]bool, len(batch))
		for _, target := range batch {
			expected[target] = true
		}
		for _, target := range assigned {
			delete(expected, target)
		}
		if len(expected) == 0 {
			return nil
		}
	}
	return fmt.Errorf("назначение должно совпадать с полной открытой партией writes/result STYLE-001")
}

func prepareRuntimePacket(scope runtimeScope, id string, body []byte) ([]Evidence, error) {
	if err := CheckRuntimeJSON(body); err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	if len(rows) != len(scope.targets) {
		return nil, fmt.Errorf("пакет должен покрывать все назначенные проверки")
	}
	objects := make([]string, 0, len(scope.targets))
	for _, target := range scope.targets {
		objects = append(objects, target.Object)
	}
	rowsWithEvidence, issues := prepareNameEvidence(objects, rows, "")
	if len(issues) != 0 {
		return nil, fmt.Errorf("строка %d: %s", issues[0].Row, issues[0].Message)
	}
	targets := make(map[evidenceKey]RuntimeTarget, len(scope.targets))
	for _, target := range scope.targets {
		targets[evidenceKey{target.Object, target.Check}] = target
	}
	entries := make([]Evidence, 0, len(rows))
	for _, row := range rowsWithEvidence {
		entry := row.entry
		target, found := targets[evidenceKey{entry.Object, entry.Check}]
		if !found {
			return nil, fmt.Errorf("чужая цель пакета %q / %q", entry.Object, entry.Check)
		}
		declaration := scope.declarations[entry.Object]
		if err := checkUnsignedRuntimeEntry(entry, id, scope.head, declaration); err != nil {
			return nil, fmt.Errorf("%s / %s: %w", entry.Object, entry.Check, err)
		}
		if err := checkRuntimePacketObservation(scope, id, target, entry); err != nil {
			return nil, fmt.Errorf("%s / %s: %w", entry.Object, entry.Check, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func checkRuntimePacketObservation(scope runtimeScope, id string, target RuntimeTarget, entry Evidence) error {
	payload := entry.ObjectComparison.Proof.Runtime.Payload
	version, err := runtimePayloadVersion(payload)
	if err != nil {
		return err
	}
	switch target.Observation {
	case "":
		if version == runtimePublicationVersion {
			return fmt.Errorf("квитанция публикации требует отдельное назначение os.Link")
		}
		return nil
	case runtimeHardLinkObservation:
		if err := checkNameRuntimeWriteWire(entry, identifierWords(nameObjectSymbol(entry.Object))); err != nil {
			return err
		}
		run, err := readNameRuntimePublication(payload)
		if err != nil {
			return err
		}
		if run.At != target.Location {
			return fmt.Errorf("точка публикации не совпадает с назначением")
		}
		files, err := os.OpenRoot(scope.root)
		if err != nil {
			return err
		}
		defer files.Close()
		source := evidenceSource{root: scope.root, reportPath: scope.path, taskID: id, files: files, cache: make(map[string][]string)}
		return run.checkSource(entry, &source)
	default:
		return fmt.Errorf("неподдерживаемое назначение независимого наблюдения")
	}
}

func checkUnsignedRuntimeEntry(entry Evidence, id, commit, declaration string) error {
	pair := entry.ObjectComparison
	if entry.Result != "checked" || pair == nil || pair.Proof == nil || pair.Proof.Runtime == nil {
		return fmt.Errorf("прогон требует checked и proof.runtime")
	}
	proof := pair.Proof.Runtime
	if proof.Runner != "" || proof.Signature != "" {
		return fmt.Errorf("в исходном пакете runner и signature должны быть пустыми")
	}
	if err := CheckRuntimeJSON([]byte(proof.Payload)); err != nil {
		return err
	}
	var task, revision, object, site, actual string
	switch entry.Check {
	case "writes":
		version, err := runtimePayloadVersion(proof.Payload)
		if err != nil {
			return err
		}
		if version == runtimePublicationVersion {
			run, err := readNameRuntimePublication(proof.Payload)
			if err != nil {
				return err
			}
			if run.Commit != commit {
				return fmt.Errorf("квитанция публикации относится к другой ревизии")
			}
			return run.checkEvidence(entry, id, declaration)
		}
		run, err := readNameRuntimeRecord(proof.Payload)
		if err != nil {
			return err
		}
		task, revision, object, site, actual = run.Task, run.Commit, run.Object, run.Declaration, run.Actual
	case "result":
		var record nameRuntimeGoResultRecord
		payload := any(&record.nameRuntimeResultRecord)
		if isGoRef(declaration) {
			payload = &record
		}
		if err := decodeNameRuntimePayload(proof.Payload, payload); err != nil {
			return err
		}
		if record.Version != 2 {
			return fmt.Errorf("proof.runtime.payload: для результата ожидается version 2")
		}
		if !slices.Equal(record.Expected, pair.Expected) || !reflect.DeepEqual(record.Words, pair.Proof.Words) {
			return fmt.Errorf("proof.runtime.payload: expected и роли proof.words должны совпадать с проверкой")
		}
		task, revision, object, site, actual = record.Task, record.Commit, record.Object, record.Declaration, record.Actual
	}
	if task != id || revision != commit || object != entry.Object || site != declaration || actual != pair.Actual {
		return fmt.Errorf("proof.runtime.payload: задача, ревизия, цель, объявление и actual должны совпадать с назначением")
	}
	return nil
}

// CheckRuntimeJSON rejects ambiguous JSON in the new signing path before a key is used. External
// receipts keep their existing decoding and signature rules.
func CheckRuntimeJSON(body []byte) error {
	if !utf8.Valid(body) || !json.Valid(body) {
		return errors.New("прогон требует один документ JSON в UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	return checkRuntimeJSONValue(decoder)
}

func checkRuntimeJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key := strings.Map(func(r rune) rune {
				// Match encoding/json's case folding for struct field names.
				for next := unicode.SimpleFold(r); next > r; next = unicode.SimpleFold(r) {
					r = next
				}
				return unicode.SimpleFold(r)
			}, token.(string))
			if seen[key] {
				return fmt.Errorf("повторное поле JSON %q", key)
			}
			seen[key] = true
			if err := checkRuntimeJSONValue(decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := checkRuntimeJSONValue(decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}
