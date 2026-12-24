package reviewaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// RuntimeAttestation is signed inside each managed runtime receipt.
type RuntimeAttestation struct {
	ProjectID  string `json:"project"`
	Assignment string `json:"assignment"`
	Session    string `json:"session"`
	Probe      bool   `json:"probe,omitempty"`
}

var (
	runtimeProjectID = regexp.MustCompile(`^[0-9a-f]{64}$`)
	runtimeSessionID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

func (a RuntimeAttestation) valid() bool {
	return runtimeProjectID.MatchString(a.ProjectID) && runtimeSessionID.MatchString(a.Assignment) &&
		runtimeSessionID.MatchString(a.Session) && a.Assignment != a.Session
}

func readRuntimeAttestation(payload string) (*RuntimeAttestation, error) {
	var fields struct {
		Assignment *RuntimeAttestation `json:"managed_assignment"`
	}
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return nil, err
	}
	if fields.Assignment != nil && !fields.Assignment.valid() {
		return nil, fmt.Errorf("proof.runtime: неверное подписанное назначение")
	}
	return fields.Assignment, nil
}

// CheckRuntimeAttestation checks assignment binding before the caller submits
// the package to RecordRuntimeAttestation for signature and audit validation.
func CheckRuntimeAttestation(packet []byte, expected RuntimeAttestation) error {
	if !expected.valid() {
		return fmt.Errorf("некорректное назначение независимой проверки")
	}
	if err := CheckRuntimeJSON(packet); err != nil {
		return err
	}
	var entries []Evidence
	if err := json.Unmarshal(packet, &entries); err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("нет квитанций независимой проверки")
	}
	for _, entry := range entries {
		pair := entry.ObjectComparison
		if pair == nil || pair.Proof == nil || pair.Proof.Runtime == nil {
			return fmt.Errorf("%s / %s: нет квитанции независимой проверки", entry.Object, entry.Check)
		}
		got, err := readRuntimeAttestation(pair.Proof.Runtime.Payload)
		if err != nil || got == nil || *got != expected {
			return fmt.Errorf("%s / %s: квитанция относится к другому назначению", entry.Object, entry.Check)
		}
	}
	return nil
}

// VerifyManagedRuntimeProbe uses the project's production trust to verify a
// synthetic assignment. Product audits reject its signed probe marker.
func VerifyManagedRuntimeProbe(root, runner string, packet []byte, expected RuntimeAttestation) error {
	trust, err := managedRuntimeTrust("/etc", 0, root)
	if err != nil {
		return err
	}
	if !trust.managed || trust.project != expected.ProjectID {
		return fmt.Errorf("проверка готовности относится к другому профилю")
	}
	return VerifyRuntimeProbeWithSigners(trust.allowed, runner, packet, expected)
}

// VerifyRuntimeProbeWithSigners validates a probe before activating its trust.
func VerifyRuntimeProbeWithSigners(allowed, runner string, packet []byte, expected RuntimeAttestation) error {
	if !expected.Probe {
		return fmt.Errorf("квитанция не относится к проверке готовности")
	}
	if err := CheckRuntimeAttestation(packet, expected); err != nil {
		return err
	}
	trust := runtimeTrust{allowed: allowed, managed: true}
	var entries []Evidence
	if err := json.Unmarshal(packet, &entries); err != nil {
		return err
	}
	if len(entries) != 2 || entries[0].Check == entries[1].Check {
		return fmt.Errorf("проверка готовности должна подтвердить запись и результат")
	}
	var commit string
	for _, e := range entries {
		if e.Check != "writes" && e.Check != "result" {
			return fmt.Errorf("проверка готовности должна подтвердить запись и результат")
		}
		if !isGoRef(e.Location) {
			return fmt.Errorf("в проверке готовности требуется объявление Go")
		}
		proof := e.ObjectComparison.Proof.Runtime
		var receipt struct {
			Commit string `json:"commit"`
		}
		if err := json.Unmarshal([]byte(proof.Payload), &receipt); err != nil {
			return fmt.Errorf("квитанция проверки готовности: %w", err)
		}
		if !fullNameRuntimeCommit.MatchString(receipt.Commit) || (commit != "" && commit != receipt.Commit) {
			return fmt.Errorf("квитанции проверки готовности должны относиться к одному полному SHA")
		}
		commit = receipt.Commit
		if err := checkRuntimePacketEntry(e, RuntimeProbeTask, commit, e.Location, runner); err != nil {
			return fmt.Errorf("проверка готовности %s: %w", e.Check, err)
		}
		if err := verifyRuntimeSignature(proof, &trust); err != nil {
			return err
		}
	}
	return nil
}

// CheckManagedRuntimeScope checks the request against the independent checkout.
func CheckManagedRuntimeScope(root, standards, id, commit string, targets []RuntimeTarget) error {
	scope, err := readRuntimeScopeWithStandards(root, id, standards)
	if err != nil {
		return err
	}
	return matchRuntimeAssignment(scope, commit, targets)
}

// SignManagedRuntime validates the complete observer packet before using the
// key. It returns a packet without modifying the independent checkout.
func SignManagedRuntime(root, standards, id, commit, runner string, targets []RuntimeTarget, a RuntimeAttestation, unsigned []byte, sign func([]byte) (string, error)) ([]byte, error) {
	if !a.valid() || !runtimePrincipal.MatchString(runner) || sign == nil {
		return nil, fmt.Errorf("нужно назначение и доверенный подписант независимой проверки")
	}
	scope, err := readRuntimeScopeWithStandards(root, id, standards)
	if err != nil {
		return nil, err
	}
	if err := matchRuntimeAssignment(scope, commit, targets); err != nil {
		return nil, err
	}
	entries, err := prepareRuntimePacket(scope, id, "", unsigned)
	if err != nil {
		return nil, err
	}
	files, err := os.OpenRoot(scope.root)
	if err != nil {
		return nil, err
	}
	defer files.Close()
	source := evidenceSource{root: scope.root, reportPath: scope.path, taskID: id, files: files, cache: make(map[string][]string)}
	for _, entry := range entries {
		proof := entry.ObjectComparison.Proof.Runtime
		source.unsignedRun = proof
		if err := checkNameEntry(entry, scope.declarations[entry.Object], identifierWords(scope.symbols[entry.Object]), &source); err != nil {
			return nil, fmt.Errorf("%s / %s: %w", entry.Object, entry.Check, err)
		}
		body := strings.TrimSpace(proof.Payload)
		if !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
			return nil, fmt.Errorf("квитанция наблюдателя должна быть JSON-объектом")
		}
		assignment, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		payload := body[:len(body)-1] + `,"managed_assignment":` + string(assignment) + "}"
		if err := CheckRuntimeJSON([]byte(payload)); err != nil {
			return nil, fmt.Errorf("наблюдатель вернул собственное назначение: %w", err)
		}
		proof.Payload = payload
	}
	for _, entry := range entries {
		proof := entry.ObjectComparison.Proof.Runtime
		signature, err := sign([]byte(proof.Payload))
		if err != nil {
			return nil, fmt.Errorf("%s / %s: подпись прогона: %w", entry.Object, entry.Check, err)
		}
		if strings.TrimSpace(signature) == "" {
			return nil, fmt.Errorf("получена пустая подпись прогона")
		}
		proof.Runner, proof.Signature = runner, signature
	}
	return json.Marshal(entries)
}
