package plannext

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/tasklink"
	"github.com/dronrider/devkit/internal/trace"
)

func (s *task) testScope(step plans.Stage) string {
	if s.scope != "" {
		return digest(s.scope, s.id, s.track(), step.Key)
	}
	if step.Trace == trace.WordRegcheck {
		count := 0
		for _, stage := range s.snapshot.Current().Template.Stages {
			if stage.Trace == trace.WordRegcheck {
				count++
			}
		}
		if count == 1 {
			return ""
		}
	}
	return digest(s.id, s.track(), step.Key)
}

// RunTests runs the supplied test command in the selected task worktree.
// A concurrent change of the subject invalidates its result.
func RunTests(root, id, key string, argv []string, out, stderr io.Writer) error {
	if len(argv) == 0 {
		return fmt.Errorf("назовите команду тестов после --")
	}
	s, err := load(root, id)
	if err != nil {
		return err
	}
	if s.scope != "" {
		if err := tasklink.RequireActive(plans.BoardRoot(root), id); err != nil {
			return err
		}
	}
	d := s.evaluate()
	if d.State != Ready || d.StepKey == nil || *d.StepKey != key ||
		!s.hasTaskTree || (d.Instruction.Trace != trace.WordTests && d.Instruction.Trace != trace.WordRegcheck) {
		return fmt.Errorf("этап тестов не готов: %s", d.Reason.Message)
	}
	step, _ := s.snapshot.Current().Template.Stage(key)
	if step.Trace == trace.WordRegcheck && filepath.Base(argv[0]) != "regcheck" {
		return fmt.Errorf("этап регрессии требует команды regcheck")
	}
	runErr := runTestCommand(s.ctx.LogRoot, argv, out, stderr)
	result := trace.RunPassed
	if runErr != nil {
		result = trace.RunFailed
	}
	release, err := tasklink.LockWriter(plans.BoardRoot(root), id)
	if err != nil {
		return err
	}
	defer release()
	if s.scope == "" {
		if linked, err := tasklink.Exists(s.root, id); err != nil || linked {
			return fmt.Errorf("владелец изменился во время прогона. Повторите проверку в рабочей копии %s", id)
		}
	} else {
		current, err := loadWithBoardLock(root, id, drafttx.TryAcquireSnapshot)
		if err != nil {
			return err
		}
		if current.scope != s.scope || current.root != s.root || current.subject != s.subject || current.snapshot == nil || current.track() != s.track() {
			return fmt.Errorf("передача, снимок или версия изменились во время теста. Сверьте результат и повторите тест")
		}
	}
	if err := trace.StoreScopedRunResultAt(s.authority, s.ctx.LogRoot, step.Trace, s.testScope(step), s.subject, result); err != nil {
		return err
	}
	if runErr != nil {
		return fmt.Errorf("тесты завершились ошибкой: %w", runErr)
	}
	return nil
}

func runTestCommand(tree string, argv []string, out, stderr io.Writer) error {
	if filepath.Base(argv[0]) == "go" {
		index, err := goTestIndex(tree, argv)
		if err != nil {
			return err
		}
		if index > 0 {
			args := append([]string(nil), argv[:index+1]...)
			args = append(args, "-json")
			return runGoTests(tree, append(args, argv[index+1:]...), out, stderr)
		}
		return fmt.Errorf("для записи результата go требуется команда go test")
	}
	if index := devkitTestTarget(argv); index > 0 {
		if len(argv) <= index || strings.HasPrefix(argv[index], "-") {
			return fmt.Errorf("назовите каталог тестов для devkitctl test")
		}
		path, err := containedTestPath(tree, argv[index])
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			path = filepath.Dir(path)
		}
		if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
			args := append([]string(nil), argv[:index+1]...)
			args = append(args, "-json")
			return runGoTests(tree, append(args, argv[index+1:]...), out, stderr)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = tree, out, stderr
	return cmd.Run()
}

func devkitTestTarget(argv []string) int {
	index := 1
	name := filepath.Base(argv[0])
	if strings.HasPrefix(name, "python") && len(argv) > 1 {
		index, name = 2, filepath.Base(argv[1])
	}
	if (name == "devkitctl" || name == "devkitctl.py") &&
		len(argv) > index && argv[index] == "test" {
		return index + 1
	}
	return 0
}

func containedTestPath(tree, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(tree, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	base, err := filepath.EvalSymlinks(tree)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("команда тестов должна выполняться в дереве задачи")
	}
	return resolved, nil
}

func goTestIndex(tree string, argv []string) (int, error) {
	index, dir := 1, ""
	if len(argv) > 2 && argv[1] == "-C" {
		index, dir = 3, argv[2]
	} else if len(argv) > 1 {
		if value, ok := strings.CutPrefix(argv[1], "-C="); ok {
			index, dir = 2, value
		}
	}
	if len(argv) <= index || argv[index] != "test" {
		return 0, nil
	}
	if dir != "" {
		if _, err := containedTestPath(tree, dir); err != nil {
			return 0, err
		}
	}
	return index, nil
}

func runGoTests(tree string, argv []string, out, stderr io.Writer) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stderr = tree, stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	stream := io.TeeReader(pipe, out)
	type event struct{ Action, Test string }
	lines := bufio.NewReader(stream)
	passed := false
	for {
		line, readErr := lines.ReadBytes('\n')
		var item event
		if json.Unmarshal(line, &item) == nil {
			passed = passed || item.Action == "pass" && item.Test != ""
		}
		if readErr != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return err
	}
	if passed {
		return nil
	}
	return fmt.Errorf("go test не выполнил ни одного теста с успешным результатом")
}

// CheckStep reports the shared proof for a saved stage, for the session view.
func CheckStep(root, id, key string) (bool, string, error) {
	s, err := load(root, id)
	if err != nil {
		return false, "", err
	}
	if s.snapshot == nil || s.fatal.state != "" {
		return false, s.evaluate().Reason.Message, nil
	}
	step, ok := s.snapshot.Current().Template.Stage(key)
	if !ok {
		return false, "эта редакция плана не содержит этап", nil
	}
	proof := s.applicable(step)
	if proof.passed {
		return true, proof.reason.Message, nil
	}
	if proof.state != "" {
		return false, proof.reason.Message, nil
	}
	proof = s.step(step)
	return proof.passed || proof.reason.Code == "close_required", proof.reason.Message, nil
}
