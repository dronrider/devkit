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
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type RuntimeTarget struct {
	Object string `json:"object"`
	Check  string `json:"check"`
}

// RuntimeTargets selects pending runtime checks for assignment at the current HEAD.
func RuntimeTargets(root, id string) (commit string, targets []RuntimeTarget, err error) {
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return "", nil, err
	}
	return scope.head, scope.targets, nil
}

// RuntimeAuditAnchors identifies the commits whose ancestry the observer must
// be able to check before it validates the audit in its disposable repository.
func RuntimeAuditAnchors(root, id string) ([2]string, error) {
	var anchors [2]string
	path, err := Path(root, id, true)
	if err != nil {
		return anchors, err
	}
	if err := checkRuntimeReportPath(path); err != nil {
		return anchors, err
	}
	report, err := readReport(path)
	if err != nil {
		return anchors, err
	}
	if report.Version != 1 || report.ID != id || !fullNameRuntimeCommit.MatchString(report.BaseSHA) ||
		!fullNameRuntimeCommit.MatchString(report.HeadSHA) {
		return anchors, errors.New("отчёт должен указывать задачу и полные SHA базы и проверенной вершины")
	}
	anchors = [2]string{report.BaseSHA, report.HeadSHA}
	return anchors, nil
}

type runtimeScope struct {
	root, path, head string
	targets          []RuntimeTarget
	declarations     map[string]string
	symbols          map[string]string
}

func readRuntimeScope(root, id string) (runtimeScope, error) {
	return readRuntimeScopeWithStandards(root, id, "")
}

func readRuntimeScopeWithStandards(root, id, standards string) (runtimeScope, error) {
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

	root, report, snapshot, err := currentSnapshotWithStandards(root, path, id, "", standards)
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
	scope := runtimeScope{root: root, path: path, head: snapshot.HeadSHA, targets: []RuntimeTarget{},
		declarations: make(map[string]string), symbols: make(map[string]string)}
	if index < 0 {
		return scope, nil
	}
	rule := report.Rules[index]
	for _, target := range rule.Targets {
		scope.declarations[target.Object] = target.Location
		scope.symbols[target.Object] = target.Symbol
	}
	objects := make(map[string]bool, len(rule.Objects))
	for _, object := range rule.Objects {
		if strings.TrimSpace(object) == "" || objects[object] {
			return runtimeScope{}, fmt.Errorf("STYLE-001: пустая или повторная цель %q", object)
		}
		objects[object] = true
	}

	seen := make(map[RuntimeTarget]bool, len(rule.Evidence))
	for _, entry := range rule.Evidence {
		target := RuntimeTarget{Object: entry.Object, Check: entry.Check}
		if !objects[entry.Object] || seen[target] {
			return runtimeScope{}, fmt.Errorf("STYLE-001: лишняя или повторная запись %q / %q", entry.Object, entry.Check)
		}
		seen[target] = true
		if entry.Check == "meaning" && scope.declarations[entry.Object] == "" {
			scope.declarations[entry.Object] = entry.Location
			scope.symbols[entry.Object] = entry.Symbol
		}
		if entry.Result == "pending" && (entry.Check == "writes" || entry.Check == "result") {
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
	report = filepath.ToSlash(report)
	for _, entry := range strings.Split(status, "\x00") {
		if len(entry) <= 3 {
			continue
		}
		name := entry[3:]
		if name == report || (strings.HasPrefix(entry, "?? ") && isPrivateRuntimeAuditBackup(root, report, name)) {
			continue
		}
		return fmt.Errorf("для прогона закоммитьте изменение %q", name)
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

func isPrivateRuntimeAuditBackup(root, report, name string) bool {
	suffix, found := strings.CutPrefix(name, report+".previous-")
	if !found {
		return false
	}
	if _, err := strconv.ParseUint(suffix, 10, 32); err != nil {
		return false
	}
	info, err := os.Lstat(filepath.Join(root, name))
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0
}

// AttestRuntime signs the independent observer's complete unsigned packet and
// submits it to the same evidence checks as an external signed packet.
func AttestRuntime(root, id, commit, runner string, targets []RuntimeTarget, unsigned []byte, sign func([]byte) (string, error)) (NameEvidenceBatchResult, error) {
	if sign == nil {
		return NameEvidenceBatchResult{}, fmt.Errorf("для прогона нужен доверенный подписант")
	}
	return recordRuntimeAttestation(root, id, commit, runner, targets, unsigned, sign)
}

// RecordRuntimeAttestation accepts a complete packet signed by an independent
// service. It uses the same evidence checks and atomic write as AttestRuntime.
func RecordRuntimeAttestation(root, id, commit, runner string, targets []RuntimeTarget, signed []byte) (NameEvidenceBatchResult, error) {
	return recordRuntimeAttestation(root, id, commit, runner, targets, signed, nil)
}

func recordRuntimeAttestation(root, id, commit, runner string, targets []RuntimeTarget, packet []byte, sign func([]byte) (string, error)) (NameEvidenceBatchResult, error) {
	var result NameEvidenceBatchResult
	if !fullNameRuntimeCommit.MatchString(commit) || runner == "" ||
		strings.ContainsAny(runner, " \t\r\n\x00") {
		return result, fmt.Errorf("прогон требует полный SHA и назначенного проверяющего с подписью")
	}
	scope, err := readRuntimeScope(root, id)
	if err != nil {
		return result, err
	}
	if err := matchRuntimeAssignment(scope, commit, targets); err != nil {
		return result, err
	}
	packetRunner := runner
	if sign != nil {
		packetRunner = ""
	}
	entries, err := prepareRuntimePacket(scope, id, packetRunner, packet)
	if err != nil {
		return result, err
	}
	if _, err := loadRuntimeTrust(scope.root, scope.root); err != nil {
		return result, err
	}
	if sign != nil {
		for _, entry := range entries {
			proof := entry.ObjectComparison.Proof.Runtime
			signature, err := sign([]byte(proof.Payload))
			if err != nil {
				return result, fmt.Errorf("%s / %s: подпись прогона: %w", entry.Object, entry.Check, err)
			}
			if strings.TrimSpace(signature) == "" {
				return result, fmt.Errorf("%s / %s: получена пустая подпись прогона", entry.Object, entry.Check)
			}
			proof.Runner, proof.Signature = runner, signature
		}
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
	if len(assigned) == 0 || len(assigned) != len(scope.targets) {
		return fmt.Errorf("назначение должно покрывать все открытые writes/result STYLE-001")
	}
	expected := make(map[RuntimeTarget]bool, len(scope.targets))
	for _, target := range scope.targets {
		expected[target] = true
	}
	for _, target := range assigned {
		if !expected[target] {
			return fmt.Errorf("чужая или повторная цель прогона %q / %q", target.Object, target.Check)
		}
		delete(expected, target)
	}
	return nil
}

func prepareRuntimePacket(scope runtimeScope, id, runner string, body []byte) ([]Evidence, error) {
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
	submitted := make([]RuntimeTarget, 0, len(rows))
	entries := make([]Evidence, 0, len(rows))
	for _, row := range rowsWithEvidence {
		submitted = append(submitted, RuntimeTarget{Object: row.entry.Object, Check: row.entry.Check})
		entries = append(entries, row.entry)
	}
	if err := matchRuntimeAssignment(scope, scope.head, submitted); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := checkRuntimePacketEntry(entry, id, scope.head, scope.declarations[entry.Object], runner); err != nil {
			return nil, fmt.Errorf("%s / %s: %w", entry.Object, entry.Check, err)
		}
	}
	return entries, nil
}

func checkRuntimePacketEntry(entry Evidence, id, commit, declaration, runner string) error {
	pair := entry.ObjectComparison
	if entry.Result != "checked" || pair == nil || pair.Proof == nil || pair.Proof.Runtime == nil {
		return fmt.Errorf("прогон требует checked и proof.runtime")
	}
	proof := pair.Proof.Runtime
	if runner == "" && (proof.Runner != "" || proof.Signature != "") {
		return fmt.Errorf("в исходном пакете runner и signature должны быть пустыми")
	}
	if runner != "" && (proof.Runner != runner || strings.TrimSpace(proof.Signature) == "") {
		return fmt.Errorf("квитанция должна быть подписана назначенным проверяющим %q", runner)
	}
	if err := CheckRuntimeJSON([]byte(proof.Payload)); err != nil {
		return err
	}
	var task, revision, object, site, actual string
	switch entry.Check {
	case "writes":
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
