package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

func TestCLIGitTagAudit(t *testing.T) {
	const (
		id          = "XR-005"
		file        = "release.go"
		declaration = file + ":3"
		object      = declaration + "#publishTag"
		writeAt     = file + ":4"
		ref         = `"refs/tags/release"`
		commit      = `"HEAD"`
		remote      = `"origin"`
		command     = `gitrun.Run(".", []string{"push", "--no-mirror", "--no-follow-tags", "--recurse-submodules=no", "--", "origin", "HEAD" + ":" + "refs/tags/release"}, 0)`
		source      = "package release\nimport \"github.com/dronrider/devkit/internal/gitrun\"\nfunc publishTag() {\n " + command + "\n}\n"
	)
	root := setup(t)
	gitSetup(t, root)
	base := gitOut(t, root, "rev-parse", "HEAD")
	reportPath := completeReviewAudit(t, root, id)
	writeRuntimeResultFile(t, filepath.Join(root, file), []byte(source))
	gitOut(t, root, "add", file)
	gitOut(t, root, "commit", "-qm", "publish a tag")
	if _, err := reviewaudit.Create(root, reportPath, id, base, true); err != nil {
		t.Fatal(err)
	}
	fillReviewAudit(t, reportPath)
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var report reviewaudit.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	for i := range report.Rules {
		rule := &report.Rules[i]
		if rule.ID == "common-style:STYLE-001" {
			rule.Applicability = "applicable"
			rule.Reason = "Функция публикует Git-тег."
		}
	}
	writeRuntimeResultFile(t, reportPath, marshalRuntimeResult(t, report))
	artifact := os.Getenv("DEVKIT_TASKCTL_ARTIFACT")
	if artifact == "" {
		artifact = filepath.Join(t.TempDir(), "taskctl")
		if out, err := exec.Command("go", "build", "-o", artifact, ".").CombinedOutput(); err != nil {
			t.Fatalf("сборка taskctl: %v\n%s", err, out)
		}
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	sentinel := filepath.Join(bin, "push-called")
	gitShim := `#!/bin/sh
for arg in "$@"; do
 if [ "$arg" = push ]; then
  : > "$GIT_AUDIT_SENTINEL"
  exit 1
 fi
done
exec "$GIT_AUDIT_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(gitShim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_AUDIT_REAL_GIT", realGit)
	t.Setenv("GIT_AUDIT_SENTINEL", sentinel)
	cli := func(want string, args ...string) string {
		t.Helper()
		argv := append([]string{"-C", root, "review"}, args...)
		body, err := exec.Command(artifact, argv...).CombinedOutput()
		out := string(body)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(out, want)) {
			t.Fatalf("%v: %v\n%s\nожидание отказа %q", argv, err, out, want)
		}
		return out
	}
	const word = "Tag"
	words := []string{"publish", word}
	fact := reviewaudit.ReviewFact{Location: writeAt, Quote: command, Value: `"push"`, Text: "Команда Git публикует тег."}
	proof := json.RawMessage(`{"kind":"git_tag","remote":"\"origin\""}`)
	writes := map[string]any{
		"object": object, "location": writeAt, "observation": "Отправляет тег.",
		"result": "checked", "check": "writes",
		"object_comparison": map[string]any{
			"expected": words, "actual": "tag", "actual_at": writeAt,
			"proof": map[string]any{
				"expression": command, "effect": proof,
				"words": []reviewaudit.NameProofWord{
					{Word: "publish", Role: "context", Fact: fact}, {Word: word, Role: "object", Fact: fact},
				},
			},
		},
	}
	meaning := reviewaudit.Evidence{Object: object, Location: declaration, Symbol: "publishTag",
		Observation: "Публикует тег.", Result: "checked", Check: "meaning", WordChecks: []reviewaudit.WordCheck{
			{Word: "publish", Result: "checked", Meaning: "отправка", Fact: "Команда отправки push.", Location: writeAt},
			{Word: word, Result: "checked", Meaning: "тег", Fact: "Ссылка в refs/tags.", Location: writeAt},
		},
	}
	result := reviewaudit.Evidence{Object: object, Location: declaration, Observation: "Результат операции не возвращается.",
		Result: "not_applicable", Check: "result"}
	input := filepath.Join(t.TempDir(), "evidence.json")
	record := func(target, want string) {
		t.Helper()
		writes["write_evidence"] = map[string]string{"word": word, "target": target, "value": commit, "write_at": writeAt}
		writeRuntimeResultFile(t, input, marshalRuntimeResult(t, []any{meaning, result, writes}))
		out := cli("", "audit-record", id, "--rule", "STYLE-001", "--object", object, "--input", input)
		if want != "" && !strings.Contains(out, want) {
			t.Fatalf("audit-record: ожидался отказ %q, вывод:\n%s", want, out)
		}
	}

	template := cli("", "audit-template", "STYLE-001", "--check", "writes", "--kind", "git_tag", "--object", object)
	if !strings.Contains(template, `"kind": "git_tag"`) || !strings.Contains(template, `"remote": "remote"`) {
		t.Fatalf("audit-template не подготовил доказательство git_tag:\n%s", template)
	}
	for _, status := range []string{"pending", "not_applicable"} {
		template := cli("", "audit-template", "STYLE-001", "--check", "writes", "--kind", "git_tag", "--object", object, "--result", status)
		if strings.Contains(template, `"effect"`) {
			t.Fatalf("audit-template добавил доказательство для результата %s:\n%s", status, template)
		}
	}
	record(`"refs/tags/pre-release"`, "refspec")
	cli("refspec", "audit-check", id)
	record(ref, "")
	cli("", "audit-check", id)
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("аудит запустил команду публикации: %v", err)
	}
	t.Log("audit-record принял Git-тег, audit-check подтвердил аудиторскую запись, подменённый ref отклонён, git push не запущен")
}
