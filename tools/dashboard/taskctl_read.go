package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"slices"
)

// These lines match taskctl's optional Git diagnostics in json_read.go.
var taskctlGitWarnings = [...]struct{ line, description string }{
	{"предупреждение: Git не прочитал список веток, пометка простоя недоступна", "список веток недоступен"},
	{"предупреждение: Git не прочитал сведения о слиянии задач", "сведения о слиянии задач недоступны"},
	{"предупреждение: Git не прочитал даты изменений строк доски", "даты изменений строк доски недоступны"},
}

func taskctlReadOperation(args []string) string {
	if !slices.Contains(args, "--json") {
		return ""
	}
	switch args[0] {
	case "list", "show":
		return args[0]
	case "dep":
		if len(args) > 1 && args[1] == "list" {
			return "dep list"
		}
	}
	return ""
}

func runTaskctlRead(logf func(string, ...any), env []string, stdin, bin string, args ...string) ([]byte, error) {
	op := taskctlReadOperation(args)
	if logf == nil || op == "" {
		return runProcEnv(env, stdin, bin, args...)
	}

	var stderr taskctlReadStderr
	out, err := runProcEnvStderr(env, stdin, bin, &stderr, args...)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			exit.Stderr = stderr.failureText()
		}
		return out, err
	}
	stderr.finishLine()
	for i, warning := range taskctlGitWarnings {
		if stderr.warnings[i] {
			logf("taskctl %s: предупреждение Git: %s", op, warning.description)
		}
	}
	return out, nil
}

const taskctlStderrEdgeBytes = 32 << 10

// Like exec.Cmd.Output, retain the start and end of stderr for a nonzero exit.
// Independently match complete warning lines, even after a long unknown line.
type taskctlReadStderr struct {
	start, end []byte
	next       int
	total      int64
	line       [160]byte
	lineLen    int
	warnings   [len(taskctlGitWarnings)]bool
}

func (s *taskctlReadStderr) Write(p []byte) (int, error) {
	s.saveFailureText(p)
	size := len(p)
	for len(p) != 0 {
		chunk, rest, newline := bytes.Cut(p, []byte{'\n'})
		if len(chunk) <= len(s.line)-s.lineLen {
			s.lineLen += copy(s.line[s.lineLen:], chunk)
		} else {
			s.lineLen = len(s.line) + 1
		}
		if newline {
			s.finishLine()
		}
		p = rest
	}
	return size, nil
}

func (s *taskctlReadStderr) finishLine() {
	if s.lineLen <= len(s.line) {
		for i, warning := range taskctlGitWarnings {
			if string(s.line[:s.lineLen]) == warning.line {
				s.warnings[i] = true
				break
			}
		}
	}
	s.lineLen = 0
}

func (s *taskctlReadStderr) saveFailureText(p []byte) {
	s.total += int64(len(p))
	start := min(len(p), taskctlStderrEdgeBytes-len(s.start))
	s.start = append(s.start, p[:start]...)
	p = p[start:]

	// A full chunk replaces the ring with its own trailing bytes.
	if len(p) >= taskctlStderrEdgeBytes {
		s.end = append(s.end[:0], p[len(p)-taskctlStderrEdgeBytes:]...)
		s.next = 0
		return
	}
	fill := min(len(p), taskctlStderrEdgeBytes-len(s.end))
	s.end = append(s.end, p[:fill]...)
	p = p[fill:]

	// Any remaining bytes overwrite the oldest bytes in the full ring.
	copied := copy(s.end[s.next:], p)
	copy(s.end, p[copied:])
	s.next = (s.next + len(p)) % taskctlStderrEdgeBytes
}

func (s *taskctlReadStderr) failureText() []byte {
	out := s.start
	if omitted := s.total - int64(len(s.start)+len(s.end)); omitted > 0 {
		out = fmt.Appendf(out, "\n... omitting %d bytes ...\n", omitted)
	}
	out = append(out, s.end[s.next:]...)
	return append(out, s.end[:s.next]...)
}
