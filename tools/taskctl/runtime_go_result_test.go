package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/reviewaudit"
)

const goResultPercentExpression = "100 * p.Answered / p.Total"
const goResultURLExpression = `"/express/" + routeID + "?attempt=" + strconv.FormatInt(attemptID, 10)`
const goResultRedirect = "http.Redirect(w, r, expressAttemptURL(routeID, attemptID), http.StatusSeeOther)"
const goResultTemplate = "<strong>{{.Progress.Percent}}</strong>{{if .ShowUnrelated}}{{.Unrelated.Percent}}{{end}}\n"

const goResultSource = `package main

import (
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
)

type expressProgress struct { Answered, Total int }

type unrelatedProgress struct{}
func (unrelatedProgress) Percent() int { return 99 }

type expressPageData struct {
	Progress expressProgress
	Unrelated unrelatedProgress
	ShowUnrelated bool
}

func (p expressProgress) Percent() int {
	if p.Total == 0 {
		return 0
	}
	return ` + goResultPercentExpression + `
}

func expressAttemptURL(routeID string, attemptID int64) string {
	return ` + goResultURLExpression + `
}

func redirect(w http.ResponseWriter, r *http.Request, routeID string, attemptID int64) {
	` + goResultRedirect + `
}

func discardAttemptURL(routeID string, attemptID int64) {
	_ = expressAttemptURL(routeID, attemptID)
}

func main() {
	number, err := strconv.ParseInt(os.Args[2], 10, 64)
	if err != nil {
		panic(err)
	}
	if os.Args[1] == "url" {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/express", nil)
		redirect(w, r, "go", number)
		fmt.Println(expressAttemptURL("go", number))
		fmt.Println(w.Header().Get("Location"))
		return
	}
	total, err := strconv.Atoi(os.Args[3])
	if err != nil {
		panic(err)
	}
	p := expressProgress{Answered: int(number), Total: total}
	var rendered strings.Builder
	page := template.Must(template.ParseFiles("express.html"))
	if err := page.Execute(&rendered, expressPageData{Progress: p}); err != nil {
		panic(err)
	}
	fmt.Println(p.Percent())
	fmt.Println(strings.TrimSuffix(strings.TrimPrefix(rendered.String(), "<strong>"), "</strong>\n"))
}
`

type goResultObservation struct {
	At         string `json:"at"`
	Quote      string `json:"quote"`
	Expression string `json:"expression"`
	Identity   string `json:"identity"`
	Value      string `json:"value"`
}

type goResultRun struct {
	Command  []string            `json:"command"`
	Returned goResultObservation `json:"returned"`
	Read     goResultObservation `json:"read"`
}

type goResultReceipt struct {
	Version     int                         `json:"version"`
	Task        string                      `json:"task"`
	Commit      string                      `json:"commit"`
	Object      string                      `json:"object"`
	Declaration string                      `json:"declaration"`
	Actual      string                      `json:"actual"`
	Expected    []string                    `json:"expected"`
	Words       []reviewaudit.NameProofWord `json:"words"`
	goResultRun
	Negative     goResultRun   `json:"negative"`
	Branches     []goResultRun `json:"branches,omitempty"`
	TemplateData string        `json:"template_data,omitempty"`
}

// The old CLI rejects both signed results at the language check.
func TestCLIRuntimeGoResult(t *testing.T) {
	const id = "XR-005"
	const goFile = "sample.go"
	artifact := os.Getenv("DEVKIT_TASKCTL_ARTIFACT")
	root := setup(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	sourcePath := filepath.Join(root, goFile)
	baseCode := strings.Replace(goResultSource, goResultPercentExpression, "10 * p.Answered / p.Total", 1)
	baseCode = strings.Replace(baseCode, "?attempt=", "?old=", 1)
	writeRuntimeResultFile(t, sourcePath, []byte(baseCode))
	writeRuntimeResultFile(t, filepath.Join(root, "express.html"), []byte(goResultTemplate))
	reportPath := completeReviewAudit(t, root, id)
	base := gitOut(t, root, "rev-parse", "HEAD")
	writeRuntimeResultFile(t, sourcePath, []byte(goResultSource))
	gitOut(t, root, "add", goFile)
	gitOut(t, root, "commit", "-qm", "calculate percent and attempt URL")
	commit := gitOut(t, root, "rev-parse", "HEAD")

	lineAt := func(quote string) string {
		t.Helper()
		for i, line := range strings.Split(goResultSource, "\n") {
			if strings.Contains(line, quote) {
				return fmt.Sprintf("%s:%d", goFile, i+1)
			}
		}
		t.Fatalf("цитата отсутствует в фикстуре: %s", quote)
		return ""
	}
	printAt := func(at, quote, expression string) goResultObservation {
		return goResultObservation{At: at, Quote: quote, Expression: expression, Identity: "result"}
	}
	returnAt := func(expression string) goResultObservation {
		quote := "return " + expression
		return printAt(lineAt(quote), quote, expression)
	}

	reviewer := t.TempDir()
	probe := filepath.Join(reviewer, "probe")
	build := exec.Command("go", "build", "-o", probe, goFile)
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка пробы: %v\n%s", err, out)
	}
	observe := func(returned, read goResultObservation, want string, args ...string) goResultRun {
		t.Helper()
		cmd := exec.Command(probe, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + os.Getenv("HOME")}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("probe %v: %v\n%s", args, err, out)
		}
		values := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(values) != 2 || values[0] != want || values[1] != want {
			t.Fatalf("probe %v: ожидалось %q на возврате и у потребителя, получено %q", args, want, out)
		}
		returned.Value, read.Value = values[0], values[1]
		return goResultRun{Command: cmd.Args, Returned: returned, Read: read}
	}

	percentRead := printAt("express.html:1", "{{.Progress.Percent}}", ".Progress.Percent")
	percentReturn := returnAt(goResultPercentExpression)
	urlRead := printAt(lineAt(goResultRedirect), goResultRedirect, goResultRedirect)
	urlReturn := returnAt(goResultURLExpression)
	percent := goResultReceipt{
		Declaration:  lineAt("func (p expressProgress) Percent()"),
		TemplateData: lineAt("type expressPageData struct"),
		Expected:     []string{"Percent"},
		goResultRun:  observe(percentReturn, percentRead, "75", "percent", "3", "4"),
		Negative:     observe(percentReturn, percentRead, "25", "percent", "1", "4"),
		Branches:     []goResultRun{observe(returnAt("0"), percentRead, "0", "percent", "0", "0")},
	}
	attempt := goResultReceipt{
		Declaration: lineAt("func expressAttemptURL("),
		Expected:    []string{"express", "Attempt", "URL"},
		goResultRun: observe(urlReturn, urlRead, "/express/go?attempt=42", "url", "42"),
		Negative:    observe(urlReturn, urlRead, "/express/go?attempt=9", "url", "9"),
	}
	for _, target := range []struct {
		receipt *goResultReceipt
		key     string
	}{{&percent, "expressProgress.Percent"}, {&attempt, "expressAttemptURL"}} {
		r := target.receipt
		r.Version, r.Task, r.Commit = 2, id, commit
		r.Object, r.Actual = r.Declaration+"#"+target.key, r.Returned.Expression
		for _, word := range r.Expected {
			r.Words = append(r.Words, reviewaudit.NameProofWord{Word: word, Role: "format", Fact: reviewaudit.ReviewFact{
				Location: r.Returned.At, Quote: r.Returned.Quote, Value: r.Returned.Expression,
				Text: "Формат вычисленного результата виден в исходнике.",
			}})
		}
	}

	// Both consumers have run before the signing key is created.
	const principal = "test-reviewer"
	key := filepath.Join(reviewer, "reviewer")
	sshKeygen := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ssh-keygen", args...).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen %v: %v\n%s", args, err, out)
		}
	}
	sshKeygen("-q", "-t", "ed25519", "-N", "", "-f", key)
	allowed := filepath.Join(reviewer, "allowed_signers")
	writeRuntimeResultFile(t, allowed, []byte(principal+" "+string(readRuntimeResultFile(t, key+".pub"))))
	t.Setenv("DEVKIT_STYLE_RUN_ALLOWED_SIGNERS", allowed)
	sign := func(r goResultReceipt) *reviewaudit.NameRuntimeProof {
		t.Helper()
		file := filepath.Join(t.TempDir(), "receipt.json")
		payload := marshalRuntimeResult(t, r)
		writeRuntimeResultFile(t, file, payload)
		sshKeygen("-Y", "sign", "-f", key, "-n", "devkit-style-001", file)
		return &reviewaudit.NameRuntimeProof{
			Runner: principal, Payload: string(payload), Signature: string(readRuntimeResultFile(t, file+".sig")),
		}
	}

	cli := func(args ...string) (string, error) {
		t.Helper()
		args = append([]string{"-C", root, "review"}, args...)
		if artifact == "" {
			return runCLI(t, args...)
		}
		out, err := exec.Command(artifact, args...).CombinedOutput()
		return string(out), err
	}
	if out, err := cli("audit", id, "--refresh"); err != nil {
		t.Fatalf("audit: %v\n%s", err, out)
	}
	fillReviewAudit(t, reportPath)
	var report reviewaudit.Report
	if err := json.Unmarshal(readRuntimeResultFile(t, reportPath), &report); err != nil {
		t.Fatal(err)
	}
	for i := range report.Rules {
		r := &report.Rules[i]
		if r.ID == "common-style:STYLE-001" {
			r.Applicability = "applicable"
			r.Reason = "Изменены вычисления процента и адреса."
		}
	}
	writeRuntimeResultFile(t, reportPath, marshalRuntimeResult(t, report))

	record := func(r goResultReceipt, symbol string, proof *reviewaudit.NameRuntimeProof) string {
		t.Helper()
		meaning := reviewaudit.Evidence{
			Object: r.Object, Check: "meaning", Result: "checked", Symbol: symbol, Location: r.Declaration,
			Observation: "Имя описывает вычисленный результат.",
		}
		for _, word := range r.Expected {
			meaning.WordChecks = append(meaning.WordChecks, reviewaudit.WordCheck{
				Word: word, Meaning: "Часть имени результата.", Fact: "Соответствует вычислению.",
				Location: r.Returned.At, Result: "checked",
			})
		}
		word := r.Expected[0]
		entries := []reviewaudit.Evidence{meaning,
			{Object: r.Object, Check: "writes", Result: "not_applicable", Location: r.Declaration, Observation: "Функция вычисляет возвращаемое значение."},
			{Object: r.Object, Check: "result", Result: "checked", Location: r.Returned.At, Observation: "Независимый прогон подтвердил возврат и чтение.",
				ObjectComparison: &reviewaudit.NameObjectComparison{
					Expected: r.Expected, Actual: r.Actual, ActualAt: r.Returned.At,
					Proof: &reviewaudit.NameObjectProof{Expression: r.Actual, Words: r.Words, Runtime: proof},
				},
				ResultEvidence: &reviewaudit.ResultEvidence{
					Word: &word, Returned: r.Actual, ReturnAt: r.Returned.At, Consumer: r.Read.Expression, ConsumerAt: r.Read.At,
				},
			},
		}
		input := filepath.Join(reviewer, "evidence.json")
		writeRuntimeResultFile(t, input, marshalRuntimeResult(t, entries))
		out, err := cli("audit-record", id, "--rule", "STYLE-001", "--object", r.Object, "--input", input)
		if err != nil {
			t.Fatalf("audit-record %s: %v\n%s", r.Object, err, out)
		}
		return out
	}

	percentProof, attemptProof := sign(percent), sign(attempt)
	if out := record(percent, "Percent", percentProof); !strings.Contains(out, "result: checked") {
		t.Errorf("audit-record не подтвердил процент и ранний возврат:\n%s", out)
	}
	if out := record(attempt, "expressAttemptURL", attemptProof); !strings.Contains(out, "result: checked") {
		t.Errorf("audit-record не подтвердил адрес:\n%s", out)
	}
	if out, err := cli("audit-check", id); err != nil {
		t.Fatalf("audit-check не принял оба результата: %v\n%s", err, out)
	}
	t.Log("audit-record подтвердил Percent и expressAttemptURL; audit-check принял оба результата")

	reject := func(r goResultReceipt, symbol string, proof *reviewaudit.NameRuntimeProof, issue string) {
		t.Helper()
		if out := record(r, symbol, proof); strings.Contains(out, "result: checked") || !strings.Contains(out, issue) {
			t.Fatalf("audit-record должен отклонить %s:\n%s", issue, out)
		}
		out, err := cli("audit-check", id)
		if err == nil || !strings.Contains(out, r.Object+" / result:") || !strings.Contains(out, issue) {
			t.Fatalf("audit-check должен отклонить %s для %s: %v\n%s", issue, r.Object, err, out)
		}
		t.Logf("audit-record и audit-check отклонили %s для %s", issue, symbol)
	}
	noZeroBranch := percent
	noZeroBranch.Branches = nil
	reject(noZeroBranch, "Percent", sign(noZeroBranch), "proof.runtime.payload.branches")

	wrongZero := percent
	wrongZero.Branches = []goResultRun{percent.Branches[0]}
	wrongZero.Branches[0].Returned.Value = "1"
	wrongZero.Branches[0].Read.Value = "1"
	reject(wrongZero, "Percent", sign(wrongZero), "proof.runtime.payload.returned.value")

	impossibleControl := percent
	impossibleControl.Actual = "0"
	impossibleControl.goResultRun = percent.Branches[0]
	impossibleControl.Branches = []goResultRun{percent.goResultRun}
	impossibleControl.Negative.Returned = impossibleControl.Returned
	impossibleControl.Negative.Returned.Value = "1"
	impossibleControl.Negative.Read.Value = "1"
	impossibleControl.Words = []reviewaudit.NameProofWord{{
		Word: "Percent", Role: "format", Fact: reviewaudit.ReviewFact{
			Location: impossibleControl.Returned.At, Quote: "return 0", Value: "0", Text: "Пустой курс имеет нулевой результат.",
		},
	}}
	reject(impossibleControl, "Percent", sign(impossibleControl), "proof.runtime.payload.negative: proof.runtime.payload.returned.value")

	wrongTemplateConsumer := percent
	wrongTemplateConsumer.Read.Quote, wrongTemplateConsumer.Read.Expression = "{{.Unrelated.Percent}}", ".Unrelated.Percent"
	wrongTemplateConsumer.Negative.Read = wrongTemplateConsumer.Read
	wrongTemplateConsumer.Negative.Read.Value = percent.Negative.Read.Value
	wrongTemplateConsumer.Branches = []goResultRun{percent.Branches[0]}
	wrongTemplateConsumer.Branches[0].Read = wrongTemplateConsumer.Read
	wrongTemplateConsumer.Branches[0].Read.Value = "0"
	reject(wrongTemplateConsumer, "Percent", sign(wrongTemplateConsumer), "proof.runtime.payload.read")
	record(percent, "Percent", percentProof)

	wrongExpression := attempt
	wrongExpression.Actual = `"/express/" + routeID`
	wrongExpression.Returned.Expression = wrongExpression.Actual
	wrongExpression.Negative.Returned.Expression = wrongExpression.Actual
	reject(wrongExpression, "expressAttemptURL", sign(wrongExpression), "proof.runtime.payload.returned")

	wrongConsumer := attempt
	wrongConsumer.Read.Expression = "r"
	wrongConsumer.Negative.Read.Expression = "r"
	reject(wrongConsumer, "expressAttemptURL", sign(wrongConsumer), "proof.runtime.payload.read")

	discardedResult := attempt
	discardedResult.Read.At = lineAt("_ = expressAttemptURL(routeID, attemptID)")
	discardedResult.Read.Quote = "_ = expressAttemptURL(routeID, attemptID)"
	discardedResult.Read.Expression = "expressAttemptURL(routeID, attemptID)"
	discardedResult.Negative.Read = discardedResult.Read
	discardedResult.Negative.Read.Value = attempt.Negative.Read.Value
	reject(discardedResult, "expressAttemptURL", sign(discardedResult), "proof.runtime.payload.read")

	wrongValue := attempt
	wrongValue.Read.Value = "/express/go?attempt=43"
	reject(wrongValue, "expressAttemptURL", sign(wrongValue), "одно значение")

	sameControl := attempt
	sameControl.Negative.Returned.Value = sameControl.Returned.Value
	sameControl.Negative.Read.Value = sameControl.Read.Value
	reject(sameControl, "expressAttemptURL", sign(sameControl), "proof.runtime.payload.negative")

	wrongSnapshot := attempt
	wrongSnapshot.Commit = base
	reject(wrongSnapshot, "expressAttemptURL", sign(wrongSnapshot), "proof.runtime.payload.commit")

	wrongSignature := *attemptProof
	wrongSignature.Payload += "\n"
	reject(attempt, "expressAttemptURL", &wrongSignature, "proof.runtime.signature")
}
