package trace

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
)

// RunResult различает результат прогона и факт запуска инструмента.
type RunResult string

const (
	RunMissing RunResult = ""
	RunPassed  RunResult = "passed"
	RunFailed  RunResult = "failed"
)

// TreeSubject отличает коммит и изменения проверяемых файлов. Общая
// доска и её служебные карточки могут меняться во время прогона.
func TreeSubject(root string) (string, error) {
	part := sha256.New()
	if err := hashTree(part, root, "HEAD"); err != nil {
		return "", err
	}
	exclusions := []string{"--", ".", ":(exclude)docs/TASKS.md", ":(exclude)docs/TASKS-archive.md",
		":(glob,exclude)docs/tasks/**/*.md", ":(glob,exclude)docs/tasks/**/*.review-audit.json",
		":(exclude)" + RunLogPath, ":(exclude).devkit/test-runs.log"}
	diff, err := subjectGit(root, append([]string{"diff", "--no-ext-diff", "--no-textconv", "--binary", "HEAD"}, exclusions...)...)
	if err != nil {
		return "", err
	}
	files, err := subjectGit(root, append([]string{"ls-files", "--others", "--exclude-standard", "-z"}, exclusions...)...)
	if err != nil {
		return "", err
	}
	part.Write(diff)
	for name := range strings.SplitSeq(string(files), "\x00") {
		if name == "" {
			continue
		}
		part.Write([]byte("\x00" + name + "\x00"))
		if err := hashFile(part, filepath.Join(root, name)); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", part.Sum(nil)), nil
}

// ChangedWorkFiles compares the worktree to one base in either Git state.
// Both names of a rename take part in the comparison.
func ChangedWorkFiles(root, base string) ([]string, error) {
	changed, err := subjectGit(root, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := subjectGit(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return strings.Split(string(changed)+string(untracked), "\x00"), nil
}

// ChangedTextsFingerprint covers Markdown in the diff by contents, including edits
// before commit. Review already accounts for paths outside docs/tasks.
func ChangedTextsFingerprint(root, id string, changed []string, taskFilesOnly bool) (string, error) {
	paths := slices.Clone(changed)
	slices.Sort(paths)
	hash := sha256.New()
	for _, name := range slices.Compact(paths) {
		if !strings.HasSuffix(name, ".md") || name == "docs/TASKS.md" || name == "docs/TASKS-archive.md" ||
			name == "docs/tasks/"+id+".md" || taskFilesOnly && !strings.HasPrefix(name, "docs/tasks/") {
			continue
		}
		hash.Write([]byte("\x00" + name + "\x00"))
		if err := hashFile(hash, filepath.Join(root, name)); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// CommittedSubject identifies the checked content of a recorded revision.
func CommittedSubject(root, rev string) (string, error) {
	part := sha256.New()
	if err := hashTree(part, root, rev); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", part.Sum(nil)), nil
}

func hashTree(part io.Writer, root, rev string) error {
	head, err := subjectGit(root, "ls-tree", "-r", "-z", rev)
	if err != nil {
		return err
	}
	for record := range strings.SplitSeq(string(head), "\x00") {
		_, path, ok := strings.Cut(record, "\t")
		if ok && !PlanMetadata(path) {
			part.Write([]byte(record + "\x00"))
		}
	}
	return nil
}

// PlanMetadata marks edits that record the workflow rather than change the tested code.
func PlanMetadata(path string) bool {
	return path == "docs/TASKS.md" || path == "docs/TASKS-archive.md" ||
		path == RunLogPath || path == ".devkit/test-runs.log" ||
		strings.HasPrefix(path, "docs/tasks/") &&
			(strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".review-audit.json"))
}

func hashFile(out io.Writer, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, target)
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("не удаётся проверить тип %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fileHash := sha256.New()
	if _, err := io.Copy(fileHash, f); err != nil {
		return err
	}
	_, err = out.Write(fileHash.Sum(nil))
	return err
}

func subjectGit(root string, args ...string) ([]byte, error) {
	return exec.Command("git", append([]string{"--no-optional-locks", "-C", root}, args...)...).Output()
}

func runResultPath(root, word, subject string) (string, error) {
	common, err := drafttx.ServiceDir(root)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%x.json", sha256.Sum256([]byte(word+"\x00"+subject)))
	return filepath.Join(common, "plan-runs", name), nil
}

// StoreRunResult records the exit status only for an unchanged subject.
func StoreRunResult(root, word, before string, result RunResult) error {
	return StoreScopedRunResult(root, word, "", before, result)
}

// StoreScopedRunResult records a run for one stage of one revision.
func StoreScopedRunResult(root, word, scope, before string, result RunResult) error {
	return StoreScopedRunResultAt(root, root, word, scope, before, result)
}

func StoreScopedRunResultAt(store, root, word, scope, before string, result RunResult) error {
	if before == "" || (word != WordTests && word != WordRegcheck) || (result != RunPassed && result != RunFailed) {
		return fmt.Errorf("неверный результат прогона")
	}
	after, err := TreeSubject(root)
	if err != nil {
		return err
	}
	if before != after {
		return fmt.Errorf("дерево изменилось во время прогона")
	}
	path, err := runResultPath(store, word+"\x00"+scope, before)
	if err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return drafttx.WriteLocal(path, data)
}

// ReadRunResult reads the result for this exact subject.
func ReadRunResult(root, word, subject string) (RunResult, error) {
	return ReadScopedRunResult(root, word, "", subject)
}

// ReadScopedRunResult only accepts results of the requested stage.
func ReadScopedRunResult(root, word, scope, subject string) (RunResult, error) {
	if subject == "" {
		return RunMissing, nil
	}
	path, err := runResultPath(root, word+"\x00"+scope, subject)
	if err != nil {
		return RunMissing, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return RunMissing, nil
	}
	if err != nil {
		return RunMissing, err
	}
	var result RunResult
	if err := json.Unmarshal(data, &result); err != nil {
		return RunMissing, err
	}
	if result != RunPassed && result != RunFailed {
		return RunMissing, fmt.Errorf("неизвестный результат прогона")
	}
	return result, nil
}
