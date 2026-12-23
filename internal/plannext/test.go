package plannext

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/trace"
)

func (s *task) testScope(step plans.Stage) string {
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
	if err := trace.StoreScopedRunResult(s.ctx.LogRoot, step.Trace, s.testScope(step), s.subject, result); err != nil {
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
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = tree, out, stderr
	return cmd.Run()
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
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(tree, dir)
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return 0, err
		}
		base, err := filepath.EvalSymlinks(tree)
		if err != nil {
			return 0, err
		}
		rel, err := filepath.Rel(base, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return 0, fmt.Errorf("команда тестов должна выполняться в дереве задачи")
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
	dec := json.NewDecoder(stream)
	passed := false
	for {
		var item event
		if err := dec.Decode(&item); err != nil {
			break
		}
		passed = passed || item.Action == "pass" && item.Test != ""
	}
	_, _ = io.Copy(io.Discard, stream)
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
