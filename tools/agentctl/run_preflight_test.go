package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunPreflightBeforeModel(t *testing.T) {
	for _, tc := range []struct{ role, refusal string }{
		{roleExec, ""}, {roleExec, "agentctl plan set"}, {roleExec, "taskctl guard"},
		{roleReview, ""}, {roleReview, "taskctl review"}, {roleExec, "timeout"},
	} {
		refusal := tc.refusal
		t.Run(tc.role+"/"+refusal, func(t *testing.T) {
			kit := fakeKit(t)
			root := writeBoard(t)
			work := realPath(t, t.TempDir())
			for _, dir := range []string{root, work} {
				writeFile(t, filepath.Join(dir, "docs", "tasks"), "T-001.md", "# T-001\n")
			}
			client := filepath.Join(t.TempDir(), "codex")
			source := `#!/bin/sh
test "$1" = "-c" && test "$2" = 'sandbox_mode="workspace-write"' || exit 12
test "$PWD" = "$EXPECTED_WORK" && test "$DEVKIT_TASK" = "T-001" || exit 13
test "$3" = "-c" || exit 16
expected="$HOME/.devkit/plans/$DEVKIT_DELEGATE_PLAN_SID-sub-$DEVKIT_PLAN_LABEL.json"
test "$4" = "sandbox_workspace_write.writable_roots=[\"$expected\",\"$expected.tmp\"]" || exit 17
shift 2
case "$3" in
sandbox)
  if test "$REFUSAL" = "timeout"; then
    touch probe-waiting
    sleep 4
  fi
  test "$4" = "--" && test "$6" = "delegate-check" && test "$7" = "T-001" && test "$8" = "$EXPECTED_ROLE" || exit 14
  if test -n "$REFUSAL"; then echo "$REFUSAL unavailable" >&2; exit 1; fi
  touch preflight-ran ;;
exec)
  touch model-ran ;;
*) exit 15 ;;
esac
`
			if err := os.WriteFile(client, []byte(source), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("EXPECTED_WORK", work)
			t.Setenv("EXPECTED_ROLE", tc.role)
			t.Setenv("REFUSAL", refusal)
			writeProfile(t, kit, "echocli", fmt.Sprintf("[delegate]\nmode = \"cli\"\npreflight = \"codex-workspace\"\ncommand = [%q, \"-c\", \"sandbox_mode=\\\"workspace-write\\\"\", \"exec\", \"{prompt}\"]\n\n[hooks]\n\n[quota]\n", client))
			writeMachine(t, kit, "enabled = [\"echocli\"]\ndefault = \"echocli\"\n\n[echocli]\nmini = \"cheap\"\nbase = \"cheap\"\npro = \"strong\"\nmax = \"strong\"\n")
			if refusal == "timeout" {
				previous := codexDelegateProbeTimeout
				codexDelegateProbeTimeout = 2 * time.Second
				t.Cleanup(func() { codexDelegateProbeTimeout = previous })
			}
			var output bytes.Buffer
			code, err := cmdRun(root, "T-001", tc.role, "", work, &output, &output)
			_, modelErr := os.Stat(filepath.Join(work, "model-ran"))
			if refusal == "timeout" {
				if _, probeErr := os.Stat(filepath.Join(work, "probe-waiting")); probeErr != nil {
					t.Fatalf("blocking probe did not start: %v", probeErr)
				}
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), work) || !os.IsNotExist(modelErr) {
					t.Fatalf("timeout: err=%v model=%v", err, modelErr)
				}
				t.Setenv("REFUSAL", "")
				code, err = cmdRun(root, "T-001", tc.role, "", work, &output, &output)
				if _, modelErr := os.Stat(filepath.Join(work, "model-ran")); err != nil || code != 0 || modelErr != nil {
					t.Fatalf("retry after timeout: code=%d err=%v model=%v", code, err, modelErr)
				}
				return
			}
			if refusal != "" {
				if err == nil || !strings.Contains(err.Error(), refusal) || !os.IsNotExist(modelErr) {
					t.Fatalf("refusal %q: err=%v model=%v", refusal, err, modelErr)
				}
				return
			}
			_, probeErr := os.Stat(filepath.Join(work, "preflight-ran"))
			if err != nil || code != 0 || modelErr != nil || probeErr != nil {
				t.Fatalf("delegate: code=%d err=%v model=%v probe=%v", code, err, modelErr, probeErr)
			}
		})
	}
}
