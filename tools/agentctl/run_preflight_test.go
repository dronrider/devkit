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
)

func TestRunPreflightBeforeModel(t *testing.T) {
	for _, tc := range []struct{ role, refusal string }{
		{roleExec, ""}, {roleExec, "agentctl plan set"}, {roleExec, "taskctl guard"},
		{roleReview, ""}, {roleReview, "taskctl review"}, {roleExec, "timeout"},
		{roleExec, "config/read"}, {roleExec, "--profile"},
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
if test "$3" = "-p" && test "$5" = "app-server"; then exit 1; fi
if test "$3" = "app-server"; then
  IFS= read -r request || exit 18
  case "$request" in *'"method":"initialize"'*) ;; *) exit 19 ;; esac
  printf '%s\n' '{"id":1,"result":{}}'
  IFS= read -r request || exit 20
  case "$request" in *'"method":"initialized"'*) ;; *) exit 21 ;; esac
  IFS= read -r request || exit 22
  case "$request" in *'"method":"config/read"'*"$EXPECTED_WORK"*) ;; *) exit 23 ;; esac
  if test "$REFUSAL" = "config/read"; then
    printf '%s\n' '{"id":2,"error":{"code":-1,"message":"fixture refusal"}}'
    exit 0
  fi
  printf '{"id":2,"result":{"config":{"sandbox_workspace_write":{"writable_roots":["%s"]}}}}\n' "$ALLOWED_ROOT"
  exit 0
fi
test "$3" = "-c" || exit 16
expected="$HOME/.devkit/plans/$DEVKIT_DELEGATE_PLAN_SID-sub-$DEVKIT_PLAN_LABEL.json"
test "$4" = "sandbox_workspace_write.writable_roots=[\"$ALLOWED_ROOT\",\"$expected\",\"$expected.tmp\"]" || exit 17
shift 2
case "$3" in
sandbox)
  if test "$REFUSAL" = "timeout"; then
    touch probe-waiting
    sleep 20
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
			t.Setenv("ALLOWED_ROOT", realPath(t, t.TempDir()))
			t.Setenv("EXPECTED_WORK", work)
			t.Setenv("EXPECTED_ROLE", tc.role)
			t.Setenv("REFUSAL", refusal)
			options := ""
			if refusal == "--profile" {
				options = `"-p", "work-profile", `
			}
			writeProfile(t, kit, "echocli", fmt.Sprintf("[delegate]\nmode = \"cli\"\npreflight = \"codex-workspace\"\ncommand = [%q, \"-c\", \"sandbox_mode=\\\"workspace-write\\\"\", %s\"exec\", \"{prompt}\"]\n\n[hooks]\n\n[quota]\n", client, options))
			writeMachine(t, kit, "enabled = [\"echocli\"]\ndefault = \"echocli\"\n\n[echocli]\nmini = \"cheap\"\nbase = \"cheap\"\npro = \"strong\"\nmax = \"strong\"\n")
			var output bytes.Buffer
			code, err := cmdRun(root, "T-001", tc.role, "", work, "", &output, &output)
			_, modelErr := os.Stat(filepath.Join(work, "model-ran"))
			if refusal == "timeout" {
				if _, probeErr := os.Stat(filepath.Join(work, "probe-waiting")); probeErr != nil {
					t.Fatalf("blocking probe did not start: %v", probeErr)
				}
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), work) || !os.IsNotExist(modelErr) {
					t.Fatalf("timeout: err=%v model=%v", err, modelErr)
				}
				t.Setenv("REFUSAL", "")
				code, err = cmdRun(root, "T-001", tc.role, "", work, "", &output, &output)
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
