// Package reviewaudit checks completeness and freshness of review evidence.
package reviewaudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/dronrider/devkit/internal/gitrun"
	"github.com/dronrider/devkit/internal/kvconf"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/taskhead"
)

type Source struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Status string `json:"status"`
	Hash   string `json:"hash"`
}
type Evidence struct {
	Object       string                  `json:"object"`
	Check        string                  `json:"check,omitempty"`
	Location     string                  `json:"location"`
	Observation  string                  `json:"observation"`
	Result       string                  `json:"result,omitempty"`
	Heading      string                  `json:"heading,omitempty"`
	CommentQuote string                  `json:"comment_quote,omitempty"`
	MissingFile  *MissingFileEvidence    `json:"missing_file,omitempty"`
	Kind         string                  `json:"kind,omitempty"`
	Facts        map[string][]ReviewFact `json:"facts,omitempty"`
	Dependencies []string                `json:"dependencies,omitempty"`
	FollowUps    []FollowUpReference     `json:"follow_ups,omitempty"`

	Symbol             string                `json:"symbol,omitempty"`
	WordChecks         []WordCheck           `json:"word_checks,omitempty"`
	ObjectComparison   *NameObjectComparison `json:"object_comparison,omitempty"`
	ResultEvidence     *ResultEvidence       `json:"result_evidence,omitempty"`
	WriteEvidence      *WriteEvidence        `json:"write_evidence,omitempty"`
	QueryCalls         *QueryCalls           `json:"query_calls,omitempty"`
	QueryInputs        *QueryInputs          `json:"query_inputs,omitempty"`
	QueryJustification string                `json:"query_justification,omitempty"`
	ListDecision       string                `json:"list_decision,omitempty"`
	BindingChange      *bool                 `json:"binding_change,omitempty"`
	SQLProposal        *SQLBindingProposal   `json:"sql_proposal,omitempty"`
	ReadScenario       *ReadScenario         `json:"read_scenario,omitempty"`
}

type MissingFileEvidence struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}
type Rule struct {
	ID            string                        `json:"id"`
	Source        string                        `json:"source"`
	Text          string                        `json:"text"`
	Applicability string                        `json:"applicability"`
	Result        string                        `json:"result"`
	Reason        string                        `json:"reason"`
	Checks        []string                      `json:"checks,omitempty"`
	Files         []FileReview                  `json:"files,omitempty"`
	Targets       []Target                      `json:"targets,omitempty"`
	QueryEntries  map[string][]QueryEntryTarget `json:"query_entries,omitempty"`
	Objects       []string                      `json:"objects,omitempty"`
	Evidence      []Evidence                    `json:"evidence"`
}
type Architecture struct {
	Goal          string   `json:"goal"`
	Decision      string   `json:"decision"`
	Boundaries    string   `json:"boundaries"`
	Alternative   string   `json:"alternative"`
	Justification string   `json:"justification"`
	Result        string   `json:"result"`
	Evidence      []string `json:"evidence"`
	Reason        string   `json:"reason,omitempty"`
	Heading       string   `json:"heading,omitempty"`
}
type Report struct {
	Version      int                   `json:"version"`
	ID           string                `json:"id"`
	BaseSHA      string                `json:"base_sha"`
	HeadSHA      string                `json:"head_sha"`
	CodeHash     string                `json:"code_hash"`
	TaskHash     string                `json:"task_hash"`
	RequestPath  string                `json:"request_path,omitempty"`
	Sources      []Source              `json:"sources"`
	Architecture Architecture          `json:"architecture"`
	Rules        []Rule                `json:"rules"`
	StaticReview *staticReviewSnapshot `json:"static_review,omitempty"`
	Refresh      *AuditRefresh         `json:"refresh,omitempty"`
	Delegation   *DelegationRecord     `json:"delegation,omitempty"`
	taskText     string
}

func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func gitRaw(root string, args ...string) (string, error) {
	limit, e := gitrun.Timeout()
	if e != nil {
		return "", e
	}
	return gitrun.RunRaw(root, args, limit)
}

func git(root string, args ...string) (string, error) {
	limit, e := gitrun.Timeout()
	if e != nil {
		return "", e
	}
	return gitrun.Run(root, args, limit)
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func Path(root, id string, board bool) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("пустой ярлык ревью")
	}
	if board {
		if !safeID.MatchString(id) {
			return "", fmt.Errorf("недопустимый ID задачи %q", id)
		}
		return filepath.Join(root, "docs", "tasks", id+".review-audit.json"), nil
	}
	return filepath.Join(root, ".devkit", "review-audits", digest(id)[:16]+".json"), nil
}

func readReport(path string) (Report, error) {
	f, e := os.Open(path)
	if e != nil {
		return Report{}, e
	}
	defer f.Close()
	return decodeReport(f)
}

func decodeReport(input io.Reader) (Report, error) {
	var r Report
	d := json.NewDecoder(input)
	d.DisallowUnknownFields()
	if e := d.Decode(&r); e != nil {
		return r, e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return r, fmt.Errorf("после отчёта есть лишние данные")
	}
	return r, nil
}

// Create creates the first audit or refreshes the existing one.
func Create(root, path, id, base string, refresh bool) (string, error) {
	return CreateWithRequest(root, path, id, base, "", refresh)
}

func CreateWithRequest(root, path, id, base, request string, refresh bool) (string, error) {
	if refresh {
		result, err := RefreshAudit(root, path, id, base, request)
		if err != nil {
			return "", err
		}
		return result.String(), nil
	}
	result, err := writeAuditSnapshot(root, path, id, base, request, false, nil)
	return result.AuditPath, err
}

func writeAuditSnapshot(root, path, id, base, request string, refresh bool, from *AuditRevision) (AuditRefreshResult, error) {
	var result AuditRefreshResult
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return result, err
	}
	root = strings.TrimSpace(top)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return result, err
	}
	lock, err := lockAuditDirectory(path)
	if err != nil {
		return result, err
	}
	defer lock.Close()

	var old Report
	previous, err := os.ReadFile(path)
	switch {
	case err == nil && !refresh:
		return result, fmt.Errorf("отчёт уже есть: %s; для нового снимка review audit %s --refresh", path, id)
	case err == nil:
		old, err = decodeReport(bytes.NewReader(previous))
		if err != nil {
			return result, fmt.Errorf("прочитать прежний отчёт: %w", err)
		}
		if old.Version != 1 || old.ID != id {
			return result, fmt.Errorf("версия или ID прежнего аудита не совпадают")
		}
		if base == "" {
			base = old.BaseSHA
		}
		if request == "" {
			request = old.RequestPath
		}
	case !os.IsNotExist(err):
		return result, fmt.Errorf("прочитать прежний отчёт: %w", err)
	case refresh:
		return result, fmt.Errorf("обновлять нечего: создайте review audit %s --base <база>", id)
	}
	if base == "" {
		return result, fmt.Errorf("первый отчёт требует явный --base <база всей правки>")
	}
	tree, fresh, err := newAuditScope(root, path, id, base, "", request)
	if err != nil {
		return result, err
	}
	if from != nil && sameReceiptSnapshot(old, fresh) {
		return resumeRefreshReceipt(tree, path, previous, old, fresh, *from)
	}
	if err := collectTargets(tree, path, fresh.BaseSHA, "", fresh.Rules); err != nil {
		return result, err
	}
	r := fresh
	resetConclusions(&r)
	r.StaticReview = captureStaticReview(root, path, r)
	result = refreshReceiptScope(path, r, old)
	if refresh {
		r.Delegation = pendingDelegation(old)
		refreshAuditEvidence(root, path, old, fresh, &r, &result)
		if err := checkRefreshInputs(root, path, previous, fresh); err != nil {
			return result, err
		}
		if err := checkRecordedDependencies(root, path, r, fresh); err != nil {
			return result, err
		}
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return result, err
	}
	data = append(data, '\n')
	result.AuditSHA = digest(string(data))
	if refresh {
		result.PreviousPath, err = archiveAuditReport(root, path, id, previous)
		if err != nil {
			return result, err
		}
		if err := saveRefreshReceipt(root, path, r, result, previous); err != nil {
			return result, err
		}
	}
	if err := replaceAuditFile(path, data, 0600); err != nil {
		return result, err
	}
	return result, nil
}

func resetConclusions(r *Report) {
	r.Architecture = Architecture{Result: "pending", Evidence: []string{}}
	r.Rules = slices.Clone(r.Rules)
	for i := range r.Rules {
		rule := &r.Rules[i]
		rule.Applicability = "pending"
		rule.Result = "pending"
		rule.Evidence = []Evidence{}
		rule.Files = slices.Clone(rule.Files)
		for _, target := range rule.Targets {
			rule.Objects = append(rule.Objects, target.Object)
		}
	}
}

func archiveAuditReport(root, path, id string, body []byte) (string, error) {
	dir := filepath.Dir(path)
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root = strings.TrimSpace(top)
	boardPath, err := Path(root, id, true)
	if err == nil && filepath.Base(path) == filepath.Base(boardPath) &&
		canonicalPath(dir) == canonicalPath(filepath.Dir(boardPath)) {
		// Archived evidence must not join the working tree observed and
		// signed for the next revision.
		resolved, err := git(root, "rev-parse", "--path-format=absolute", "--git-path", "devkit/review-audit-archives")
		if err != nil {
			return "", err
		}
		dir = strings.TrimSpace(resolved)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	}
	file, err := os.CreateTemp(dir, filepath.Base(path)+".previous-")
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(body)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func snapshot(root, path, id, base, standards, request string) (Report, error) {
	tree, r, err := newAuditScope(root, path, id, base, standards, request)
	if err == nil {
		err = collectTargets(tree, path, r.BaseSHA, "", r.Rules)
	}
	return r, err
}

func taskPath(report string) string {
	if strings.HasSuffix(report, ".review-audit.json") {
		return strings.TrimSuffix(report, ".review-audit.json") + ".md"
	}
	return ""
}

func (r *Report) loadTask(report, request string) error {
	path := taskPath(report)
	if request != "" {
		if path != "" {
			return fmt.Errorf("--request используется для ревью вне доски задач")
		}
		var err error
		path, err = filepath.Abs(request)
		if err != nil {
			return err
		}
		r.RequestPath = path
	}
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("файл постановки %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("файл постановки %s должен быть обычным файлом", path)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("файл постановки %s: %w", path, err)
	}
	r.taskText = string(body)
	if request == "" {
		r.taskText = taskContent(r.taskText)
	}
	r.TaskHash = digest(r.taskText)
	return nil
}
func canonicalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(canonicalPath(parent), filepath.Base(p))
}
func excluded(root, report, rel string) bool {
	p := canonicalPath(filepath.Join(root, rel))
	report = canonicalPath(report)
	normalized := filepath.ToSlash(rel)
	if strings.HasPrefix(normalized, "docs/tasks/") && strings.HasSuffix(normalized, ".md") {
		return true
	}
	if strings.HasPrefix(normalized, ".devkit/review-audits/") {
		return true
	}
	if filepath.Dir(normalized) == "docs/tasks" {
		name := filepath.Base(normalized)
		if strings.HasSuffix(name, ".review-audit.json") || strings.Contains(name, ".review-audit.json.previous-") {
			return true
		}
	}
	return p == report || strings.HasPrefix(p, report+".previous-") ||
		strings.HasPrefix(p, report+".bindings"+string(filepath.Separator)) ||
		strings.HasPrefix(p, report+".queries"+string(filepath.Separator)) ||
		p == taskPath(report) || p == strings.TrimSuffix(taskPath(report), ".md")+".review.md" ||
		rel == "docs/TASKS.md" || rel == "docs/TASKS-archive.md"
}
func codeSnapshot(root, report, output string) (string, error) {
	out, e := gitRaw(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if e != nil {
		return "", e
	}
	names := strings.Split(out, "\x00")
	sort.Strings(names)
	var data strings.Builder
	seen := map[string]bool{}
	for _, name := range names {
		if name == "" || name == output || seen[name] || excluded(root, report, name) {
			continue
		}
		seen[name] = true
		p := filepath.Join(root, name)
		info, e := os.Lstat(p)
		if os.IsNotExist(e) {
			// Sparse entries and uninitialized submodules remain reviewed content.
			stage, err := gitRaw(root, "ls-files", "--stage", "--", name)
			if err != nil {
				return "", err
			}
			fields := strings.Fields(stage)
			if len(fields) >= 3 {
				if fields[2] != "0" {
					return "", fmt.Errorf("неразрешённый конфликт индекса: %s", name)
				}
				if fields[0] == "160000" {
					fmt.Fprintf(&data, "%s\x00gitlink\x00%s\x00", name, fields[1])
					continue
				}
				flags, err := gitRaw(root, "ls-files", "-v", "--", name)
				if err != nil {
					return "", err
				}
				if strings.HasPrefix(flags, "S ") || strings.HasPrefix(flags, "s ") {
					blob, err := gitRaw(root, "cat-file", "blob", fields[1])
					if err != nil {
						return "", err
					}
					mode := os.FileMode(0)
					if fields[0] == "100755" {
						mode = 0111
					}
					if fields[0] == "120000" {
						mode = os.ModeSymlink
					}
					fmt.Fprintf(&data, "%s\x00%v\x00%s\x00", name, mode, digest(blob))
				}
			}
			continue
		}
		if e != nil {
			return "", e
		}
		var b []byte
		if info.Mode()&os.ModeSymlink != 0 {
			v, e := os.Readlink(p)
			if e != nil {
				return "", e
			}
			b = []byte(v)
		} else if info.IsDir() {
			stage, err := gitRaw(root, "ls-files", "--stage", "--", name)
			if err != nil {
				return "", err
			}
			fields := strings.Fields(stage)
			if len(fields) < 3 || fields[0] != "160000" {
				return "", fmt.Errorf("неожиданный каталог в индексе: %s", name)
			}
			sha := fields[1]
			if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
				head, err := git(p, "rev-parse", "HEAD")
				if err != nil {
					return "", err
				}
				status, err := git(p, "status", "--porcelain", "--untracked-files=all")
				if err != nil {
					return "", err
				}
				if strings.TrimSpace(status) != "" {
					return "", fmt.Errorf("подмодуль %s содержит незакоммиченные изменения; завершите его отдельное ревью", name)
				}
				sha = strings.TrimSpace(head)
			}
			fmt.Fprintf(&data, "%s\x00gitlink\x00%s\x00", name, sha)
			continue
		} else {
			b, e = os.ReadFile(p)
			if e != nil {
				return "", e
			}
		}
		fmt.Fprintf(&data, "%s\x00%v\x00%s\x00", name, info.Mode()&(os.ModeSymlink|0111), digest(string(b)))
	}
	return digest(data.String()), nil
}
func taskContent(text string) string {
	lines := strings.Split(text, "\n")
	mask, unclosed := taskform.FenceMask(lines)
	if unclosed > 0 {
		return text
	}
	var out []string
	skip := false
	for i, line := range lines {
		if !mask[i] && strings.HasPrefix(line, "## ") {
			h := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			skip = h == "Ход работы" || h == "Ревью" || h == "Выкат" || h == "Проверка"
		}
		if !skip {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

const testsRuleSection = "Тесты обязательны"

func inventory(root, standards string) ([]Source, []Rule, error) {
	home, _ := os.UserHomeDir()
	dk := standards
	if dk == "" {
		dk = taskhead.Devkit(root, home)
	}
	if dk == "" {
		return nil, nil, fmt.Errorf("не найден чекаут общих правил devkit; подключите .devkit/devkit или задайте DEVKIT_HOME")
	}
	specs := []struct {
		name, path, section string
		required            bool
	}{
		{"common-architecture", filepath.Join(dk, "RULES.architecture.md"), "", true},
		{"common-style", filepath.Join(dk, "RULES.style.md"), "", true},
		{"common-tests", filepath.Join(dk, "RULES.md"), testsRuleSection, true},
		{"project-architecture", filepath.Join(root, "docs", "ARCHITECTURE.md"), "", false},
		{"project-style", filepath.Join(root, "docs", "STYLEGUIDE.md"), "", false}}
	pairs, err := kvconf.Read(filepath.Join(root, ".devkit", "review.conf"))
	if err != nil {
		return nil, nil, err
	}
	seenPaths := map[string]bool{}
	for _, spec := range specs {
		seenPaths[canonicalPath(spec.path)] = true
	}
	seenKey := false
	for _, pair := range pairs {
		if pair.Key != "rule_sources" {
			continue
		}
		if seenKey {
			return nil, nil, fmt.Errorf("rule_sources указан повторно")
		}
		seenKey = true
		if strings.TrimSpace(pair.Value) == "" {
			continue
		}
		for _, entry := range strings.Split(pair.Value, ",") {
			rel := strings.TrimSpace(entry)
			if rel == "" || filepath.IsAbs(rel) || filepath.ToSlash(filepath.Clean(rel)) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
				return nil, nil, fmt.Errorf("недопустимый путь rule_sources %q", rel)
			}
			full := filepath.Join(root, filepath.FromSlash(rel))
			resolved := canonicalPath(full)
			resolvedRoot := canonicalPath(root)
			inside, e := filepath.Rel(resolvedRoot, resolved)
			if e != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || seenPaths[resolved] {
				return nil, nil, fmt.Errorf("rule_sources выходит из проекта или повторяет источник: %s", rel)
			}
			seenPaths[resolved] = true
			specs = append(specs, struct {
				name, path, section string
				required            bool
			}{"project-extra:" + rel, full, "", true})
		}
	}
	var sources []Source
	var rules []Rule
	for _, spec := range specs {
		b, e := os.ReadFile(spec.path)
		sourcePath := "project:"
		sourceRoot := root
		common := strings.HasPrefix(spec.name, "common-")
		if common {
			sourcePath = "common:"
			sourceRoot = dk
		}
		rel, _ := filepath.Rel(sourceRoot, spec.path)
		s := Source{Name: spec.name, Path: sourcePath + filepath.ToSlash(rel), Status: "present"}
		if os.IsNotExist(e) && !spec.required {
			s.Status = "absent"
			sources = append(sources, s)
			continue
		}
		if e != nil {
			return nil, nil, fmt.Errorf("источник %s: %w", spec.name, e)
		}
		text := string(b)
		if spec.section != "" {
			text, e = section(text, spec.section)
			if e != nil {
				return nil, nil, fmt.Errorf("%s: %w", spec.name, e)
			}
			if text == "" {
				return nil, nil, fmt.Errorf("источник %s: нет раздела %s", spec.name, spec.section)
			}
		}
		s.Hash = digest(text)
		sources = append(sources, s)
		rr, e := parseRules(spec.name, text, common)
		if e != nil {
			return nil, nil, e
		}
		rules = append(rules, rr...)
	}
	return sources, rules, nil
}
func section(text, name string) (string, error) {
	lines := strings.Split(text, "\n")
	start, end, err := sectionBounds(lines, name)
	if err != nil || start < 0 {
		return "", err
	}
	return strings.Join(lines[start:end], "\n"), nil
}

func sectionBounds(lines []string, name string) (int, int, error) {
	mask, unclosed := taskform.FenceMask(lines)
	if unclosed > 0 {
		return -1, 0, fmt.Errorf("незакрытый блок кода, строка %d", unclosed)
	}
	start := -1
	for i, l := range lines {
		if mask[i] {
			continue
		}
		if l == "## "+name {
			start = i + 1
			continue
		}
		if start >= 0 && strings.HasPrefix(l, "## ") {
			return start, i, nil
		}
	}
	return start, len(lines), nil
}

var listBlock = regexp.MustCompile(`^(?:[-*+] |[0-9]+[.)] )`)

var ruleID = regexp.MustCompile(`^[-*] \*\*([A-Z][A-Z0-9-]+)\.\*\*\s+`)

func parseRules(source, text string, common bool) ([]Rule, error) {
	var blocks []string
	var current []string
	blankAfterList := false
	lines := strings.Split(text, "\n")
	mask, unclosed := taskform.FenceMask(lines)
	if unclosed > 0 {
		return nil, fmt.Errorf("%s: незакрытый блок кода, строка %d", source, unclosed)
	}
	flush := func() {
		blankAfterList = false
		if len(current) > 0 {
			blocks = append(blocks, strings.TrimSpace(strings.Join(current, "\n")))
			current = nil
		}
	}
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if mask[i] {
			if !common {
				current = append(current, line)
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			flush()
			if !common {
				blocks = append(blocks, strings.TrimSpace(line))
			}
			continue
		}
		if listBlock.MatchString(line) {
			flush()
			current = append(current, line)
			continue
		}
		if t == "" {
			if len(current) > 0 {
				if listBlock.MatchString(current[0]) {
					blankAfterList = true
				} else {
					flush()
				}
			}
			continue
		}
		if blankAfterList && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			flush()
		}
		blankAfterList = false
		current = append(current, line)
	}
	flush()
	var rules []Rule
	seen := map[string]bool{}
	occurrences := map[string]int{}
	for _, b := range blocks {
		m := ruleID.FindStringSubmatch(b)
		tag := ""
		if len(m) > 0 {
			tag = m[1]
		} else if common {
			if listBlock.MatchString(b) {
				return nil, fmt.Errorf("%s: правило без устойчивого ID: %s", source, strings.Split(b, "\n")[0])
			}
			continue
		} else {
			tag = "block-" + digest(strings.Join(strings.Fields(b), " "))[:16]
		}
		id := source + ":" + tag
		if !common && len(m) == 0 {
			occurrences[id]++
			if occurrences[id] > 1 {
				id = fmt.Sprintf("%s:%d", id, occurrences[id])
			}
		}
		if seen[id] {
			return nil, fmt.Errorf("повтор правила %s", id)
		}
		seen[id] = true
		rules = append(rules, Rule{ID: id, Source: source, Text: b, Checks: requiredChecks(id)})
	}
	if common && len(rules) == 0 {
		return nil, fmt.Errorf("%s: источник не содержит правил с ID", source)
	}
	return rules, nil
}

func Validate(root, path, id string) error {
	return ValidateWithRequest(root, path, id, "")
}

func ValidateWithRequest(root, path, id, request string) error {
	_, _, _, err := validatedSnapshot(root, path, id, request)
	return err
}

func validatedSnapshot(root, path, id, request string) (string, Report, Report, error) {
	root, r, now, e := currentSnapshot(root, path, id, request)
	if e != nil {
		return "", Report{}, Report{}, e
	}
	if e := validateRecordedSnapshot(root, path, id, r, now); e != nil {
		return "", Report{}, Report{}, e
	}
	return root, r, now, nil
}

func validateRecordedSnapshot(root, path, id string, r, now Report) error {
	if e := validateSnapshot(root, path, path, r, now, id); e != nil {
		return e
	}
	if err := validateReviewedWorktree(root, path, now.HeadSHA); err != nil {
		return err
	}
	return checkDelegationGate(root, root, path, r, now)
}

func validateReviewedWorktree(root, path, sha string) error {
	// A verdict is attached to HEAD, so reviewed working files must have reached it.
	out, e := gitRaw(root, "diff", "--name-only", "-z", "HEAD")
	if e != nil {
		return e
	}
	untracked, e := gitRaw(root, "ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return e
	}
	for _, name := range strings.Split(out+untracked, "\x00") {
		if name != "" && !excluded(root, path, name) {
			return fmt.Errorf("код %s ещё не закоммичен; закоммитьте проверенный код перед clean", name)
		}
	}
	head, e := git(root, "rev-parse", "HEAD")
	if e != nil {
		return e
	}
	if head != sha {
		return fmt.Errorf("HEAD изменился при проверке аудита")
	}
	return nil
}

func currentSnapshot(root, path, id, request string) (string, Report, Report, error) {
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", Report{}, Report{}, err
	}
	root = strings.TrimSpace(top)
	r, e := readReport(path)
	if e != nil {
		return "", Report{}, Report{}, fmt.Errorf("отчёт ревью не читается (%s): %w; создайте review audit %s --base <база>", path, e, id)
	}
	if r.Version != 1 || r.ID != id {
		return "", Report{}, Report{}, fmt.Errorf("версия или ID отчёта не совпадают")
	}
	if request == "" {
		request = r.RequestPath
	} else if r.RequestPath == "" {
		return "", Report{}, Report{}, fmt.Errorf("постановка не привязана к аудиту; review audit %s --refresh --request <файл>", id)
	}
	now, e := snapshot(root, path, id, r.BaseSHA, "", request)
	return root, r, now, e
}

func validateInventory(r, now Report, id string) (gaps, invalid error) {
	if r.Version != 1 || r.ID != id {
		return nil, fmt.Errorf("версия или ID отчёта не совпадают")
	}
	if r.BaseSHA != now.BaseSHA {
		return nil, fmt.Errorf("base_sha должен быть полным SHA, а не перемещаемой ссылкой")
	}
	if now.CodeHash != r.CodeHash || now.TaskHash != r.TaskHash {
		return nil, fmt.Errorf("код или постановка изменились после отчёта; review audit %s --refresh", id)
	}
	if len(now.Sources) != len(r.Sources) {
		return nil, fmt.Errorf("неполный перечень источников")
	}
	for i, s := range now.Sources {
		if s != r.Sources[i] {
			return nil, fmt.Errorf("источник %s изменён, отсутствует или подменён; обновите отчёт", s.Name)
		}
	}
	if len(now.Rules) != len(r.Rules) {
		return nil, fmt.Errorf("отчёт не покрывает все правила: нужно %d, записано %d", len(now.Rules), len(r.Rules))
	}
	expected := map[string]Rule{}
	for _, rr := range now.Rules {
		expected[rr.ID] = rr
	}
	seen := map[string]bool{}
	var issues []error
	for _, rr := range r.Rules {
		want, ok := expected[rr.ID]
		if !ok || seen[rr.ID] {
			return nil, fmt.Errorf("лишнее или повторное правило %q", rr.ID)
		}
		seen[rr.ID] = true
		if rr.Source != want.Source || rr.Text != want.Text {
			return nil, fmt.Errorf("содержание правила %s изменено в отчёте", rr.ID)
		}
		if err := validateTargetList(rr, want.Targets); err != nil {
			return nil, err
		}
		if err := validateQueryEntries(rr, want.QueryEntries); err != nil {
			return nil, err
		}
		issues = append(issues, validateTargetCoverage(rr, want.Targets), validateFileReviews(rr, want.Files))
	}
	return errors.Join(issues...), nil
}

func validateSnapshot(root, path, auditPath string, r, now Report, id string) error {
	gaps, invalid := validateInventory(r, now, id)
	if invalid != nil {
		return errors.Join(invalid, gaps)
	}
	issues := []error{gaps, checkRecordedDependencies(root, path, r, now)}
	if r.Architecture.Result != "checked" {
		issues = append(issues, fmt.Errorf("архитектурная оценка не завершена или выявила нарушение"))
	} else {
		issues = append(issues, checkArchitecture(r.Architecture))
	}
	for _, rr := range r.Rules {
		issues = append(issues, checkRuleVerdict(rr))
	}
	return errors.Join(append(issues, checkAuditEvidence(root, path, "", auditPath, r, now))...)
}

func checkAuditEvidence(root, path, output, auditPath string, report, snapshot Report) error {
	return errors.Join(checkNames(root, path, output, report), checkQueryEvidence(root, path, output, auditPath, report),
		checkComments(root, path, output, report), checkMissingFiles(root, report, snapshot),
		checkReviewFacts(root, path, output, auditPath, report, snapshot.taskText))
}

func checkRuleVerdict(rr Rule) error {
	if rr.Result != "checked" {
		return &ruleVerdictIssue{rule: rr.ID, result: rr.Result}
	}
	if strings.TrimSpace(rr.Reason) == "" {
		return fmt.Errorf("у правила %s нет основания вывода", rr.ID)
	}
	if checks := objectChecks(rr.ID); len(checks) > 0 {
		return errors.Join(checkSplitRule(rr, checks)...)
	}
	if rr.Applicability == "applicable" && tracksObjects(rr.ID) {
		return errors.Join(checkObjects(rr, []string{""})...)
	}
	if err := checkEvidenceVerdicts(rr); err != nil {
		return err
	}
	switch rr.Applicability {
	case "not_applicable":
	case "applicable":
		if len(rr.Evidence) == 0 {
			return fmt.Errorf("у правила %s нет проверенных объектов", rr.ID)
		}
		for _, ev := range rr.Evidence {
			if strings.TrimSpace(ev.Object) == "" || strings.TrimSpace(ev.Location) == "" || strings.TrimSpace(ev.Observation) == "" {
				return fmt.Errorf("у правила %s неполное свидетельство", rr.ID)
			}
		}
	default:
		return fmt.Errorf("применимость правила %s не разобрана", rr.ID)
	}
	return nil
}

type ruleVerdictIssue struct {
	rule   string
	result string
}

func (e *ruleVerdictIssue) Error() string {
	return fmt.Sprintf("правило %s не завершено или нарушено (%s)", e.rule, e.result)
}

func checkArchitecture(a Architecture) error {
	switch a.Result {
	case "checked":
		for _, field := range []string{a.Goal, a.Decision, a.Boundaries, a.Alternative, a.Justification} {
			if strings.TrimSpace(field) == "" {
				return fmt.Errorf("архитектурная оценка неполна")
			}
		}
	case "violated", "pending":
		if strings.TrimSpace(a.Reason) == "" {
			return fmt.Errorf("архитектурная оценка %s: укажите дефект или недостающий факт", a.Result)
		}
	default:
		return fmt.Errorf("архитектурная оценка: укажите checked, violated или pending")
	}
	if a.Result != "pending" && len(a.Evidence) == 0 {
		return fmt.Errorf("нет свидетельств архитектурной оценки")
	}
	for _, item := range a.Evidence {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("пустое свидетельство архитектурной оценки")
		}
	}
	return nil
}
