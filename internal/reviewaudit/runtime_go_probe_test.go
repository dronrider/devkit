package reviewaudit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestObserveManagedGoRecordsWriteAndConsumedResultOnNewRevision(t *testing.T) {
	root, audit := fixture(t)
	base := gitT(t, root, "rev-parse", "HEAD")
	key := nameRuntimeTestKey(t)
	const runner = "independent-reviewer"
	binding := RuntimeAttestation{ProjectID: strings.Repeat("a", 64),
		Assignment: "10000000-1111-4111-8111-111111111111", Session: "20000000-2222-4222-8222-222222222222"}
	for _, attempt := range []struct {
		replacement string
		want        string
	}{
		{`"result:" + input`, "result:devkit-first"},
		{`input + ":updated"`, "devkit-first:updated"},
		{`"same"`, ""},
	} {
		write(t, filepath.Join(root, "code.go"), strings.Replace(runtimeReadinessGo, `"result:" + input`, attempt.replacement, 1))
		gitT(t, root, "add", "code.go")
		gitT(t, root, "commit", "-qm", "revise producer")
		if err := os.Remove(audit); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if _, err := Create(root, audit, "XR-1", base, false); err != nil {
			t.Fatal(err)
		}
		report, err := readReport(audit)
		if err != nil {
			t.Fatal(err)
		}
		rule := findTargetRule(t, &report, namingRule)
		rule.Evidence = nil
		for _, entry := range rule.Targets {
			var check string
			switch entry.Symbol {
			case "SetDraft":
				check = "writes"
			case "CreateSummary":
				check = "result"
			default:
				continue
			}
			rule.Evidence = append(rule.Evidence, Evidence{Object: entry.Object, Check: check, Result: "pending"})
		}
		save(t, audit, report)
		gitT(t, root, "add", audit)
		gitT(t, root, "commit", "-qm", "record open audit goals")
		head, targets, err := RuntimeTargets(root, "XR-1")
		if err != nil || len(targets) != 2 {
			t.Fatalf("цели новой ревизии: %v, %v", targets, err)
		}
		unsigned, err := ObserveManagedGo(t.Context(), root, "", "XR-1", head, targets)
		if attempt.want == "" {
			if len(unsigned) != 0 || err == nil || !strings.Contains(err.Error(), "контроль не изменил результат") {
				t.Fatalf("неразличающий контроль: пакет %s, ошибка %v", unsigned, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		signed, err := SignManagedRuntime(root, "", "XR-1", head, runner, targets, binding, unsigned, func(data []byte) (string, error) {
			return signRuntimePayload(t, key, data), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var entries []Evidence
		if err := json.Unmarshal(signed, &entries); err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			payload := entry.ObjectComparison.Proof.Runtime.Payload
			switch entry.Check {
			case "writes":
				run, err := readNameRuntimeRecord(payload)
				if err != nil || *run.Write.Value != "write:devkit observation" || *run.Negative.Read.Value != "initial" || *run.Negative.TargetWrites != 0 {
					t.Fatalf("запись и контроль: %+v, %v", run, err)
				}
			case "result":
				var run nameRuntimeGoResultRecord
				err := decodeNameRuntimePayload(payload, &run)
				if err != nil || *run.Returned.Value != attempt.want || *run.Read.Value != attempt.want || *run.Negative.Read.Value == attempt.want {
					t.Fatalf("возвращаемое значение и потребитель: %+v, %v", run, err)
				}
			}
		}
	}
}

func TestRuntimeReadinessReceiptCannotEnterProductAudit(t *testing.T) {
	_, _ = fixture(t)
	directory := t.TempDir()
	head, targets, err := PrepareRuntimeProbe(directory, os.Getenv("DEVKIT_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	packet, err := ObserveManagedGo(cancelled, directory, os.Getenv("DEVKIT_HOME"), RuntimeProbeTask, head, targets)
	if !errors.Is(err, context.Canceled) || len(packet) != 0 {
		t.Fatalf("отменённое наблюдение: пакет %s, ошибка %v", packet, err)
	}
	packet, err = ObserveManagedGo(t.Context(), directory, os.Getenv("DEVKIT_HOME"), RuntimeProbeTask, head, targets)
	if err != nil {
		t.Fatal(err)
	}
	binding := RuntimeAttestation{ProjectID: strings.Repeat("a", 64), Probe: true,
		Assignment: "10000000-1111-4111-8111-111111111111", Session: "20000000-2222-4222-8222-222222222222"}
	const runner = "independent-reviewer"
	key := nameRuntimeTestKey(t)
	signed, err := SignManagedRuntime(directory, os.Getenv("DEVKIT_HOME"), RuntimeProbeTask, head, runner, targets, binding, packet, func(body []byte) (string, error) {
		return signRuntimePayload(t, key, body), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var evidence []Evidence
	if err := json.Unmarshal(signed, &evidence); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(t.TempDir(), "allowed_signers")
	writeNameRuntimeAllowed(t, list, key)
	if err := VerifyRuntimeProbeWithSigners(list, runner, signed, binding); err != nil {
		t.Fatalf("штатный пакет готовности отклонён: %v", err)
	}
	t.Run("виды наблюдений", func(t *testing.T) {
		for _, checks := range [][2]string{{"writes", "meaning"}, {evidence[1].Check, evidence[0].Check}} {
			changed := [2]Evidence{evidence[0], evidence[1]}
			changed[0].Check, changed[1].Check = checks[0], checks[1]
			if err := VerifyRuntimeProbeWithSigners(list, runner, encodeRuntimePacket(t, changed), binding); err == nil {
				t.Errorf("приняты несовместимые виды наблюдений: %q", checks)
			}
		}
	})
	binding.Probe = false
	if err := CheckRuntimeAttestation(signed, binding); err == nil {
		t.Fatal("проверка задачи приняла пакет готовности")
	}
	source := evidenceSource{runtimeTrust: &runtimeTrust{managed: true, allowed: list, project: binding.ProjectID}}
	for _, e := range evidence {
		proof := e.ObjectComparison.Proof.Runtime
		if err := verifyRuntimeSignature(proof, source.runtimeTrust); err != nil {
			t.Fatal(err)
		}
		if err := source.checkRuntimeSignature(proof); err == nil || !strings.Contains(err.Error(), "неприменима к задаче") {
			t.Fatalf("ворота проверки задачи приняли квитанцию готовности: %v", err)
		}
	}
}
