package reviewaudit

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignManagedRuntimeValidatesControlsBeforeSigning(t *testing.T) {
	root, report, key, commit, targets, packet := runtimeAttestationFixture(t)
	binding := RuntimeAttestation{
		ProjectID:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Assignment: "10000000-1111-4111-8111-111111111111",
		Session:    "20000000-2222-4222-8222-222222222222",
	}
	before := readRuntimeAudit(t, report)
	proof := packet[len(packet)-1].ObjectComparison.Proof.Runtime
	original := proof.Payload
	// Remove the distinction in the negative control while keeping its commands and locations.
	var record nameRuntimeResultRecord
	if err := json.Unmarshal([]byte(original), &record); err != nil {
		t.Fatal(err)
	}
	record.Negative.Read.Value = record.Read.Value
	record.Negative.Returned.Value = record.Returned.Value
	proof.Payload = string(encodeRuntimePacket(t, record))
	calls := 0
	const runner = "independent-reviewer"
	sign := func(data []byte) (string, error) {
		calls++
		return signRuntimePayload(t, key, data), nil
	}
	if _, err := SignManagedRuntime(root, "", "XR-1", commit, runner, targets, binding, encodeRuntimePacket(t, packet), sign); err == nil || calls != 0 {
		t.Fatalf("неразличающий контроль: подписи %d, ошибка %v", calls, err)
	}
	proof.Payload = original
	signed, err := SignManagedRuntime(root, "", "XR-1", commit, runner, targets, binding, encodeRuntimePacket(t, packet), sign)
	if err != nil || calls != len(packet) || !bytes.Equal(before, readRuntimeAudit(t, report)) {
		t.Fatalf("валидное назначение: подписи %d, ошибка %v", calls, err)
	}
	if err := CheckRuntimeAttestation(signed, binding); err != nil {
		t.Fatal(err)
	}
	withAnotherNonce := binding
	withAnotherNonce.Assignment = "30000000-3333-4333-8333-333333333333"
	if err := CheckRuntimeAttestation(signed, withAnotherNonce); err == nil {
		t.Fatal("пакет принят для нового назначения")
	}

	var entries []Evidence
	if err := json.Unmarshal(signed, &entries); err != nil {
		t.Fatal(err)
	}
	allowed := filepath.Join(os.Getenv("HOME"), ".devkit", "style-runtime.allowed_signers")
	source := &evidenceSource{runtimeTrust: &runtimeTrust{allowed: allowed, project: binding.ProjectID, managed: true}}
	for _, entry := range entries {
		if err := source.checkRuntimeSignature(entry.ObjectComparison.Proof.Runtime); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range entries {
		proof := entry.ObjectComparison.Proof.Runtime
		proof.Payload = strings.Replace(proof.Payload, binding.Assignment, withAnotherNonce.Assignment, 1)
		if err := source.checkRuntimeSignature(proof); err == nil {
			t.Fatal("изменённое назначение сохранило валидную подпись")
		}
	}
	source.runtimeTrust.project = strings.Repeat("b", 64)
	if err := source.checkRuntimeSignature(entries[0].ObjectComparison.Proof.Runtime); err == nil || !strings.Contains(err.Error(), "другому проекту") {
		t.Fatalf("проверка привязки к проекту: %v", err)
	}
}
