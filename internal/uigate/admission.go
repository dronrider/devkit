package uigate

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/gitrun"
)

type Admission struct {
	Enforced bool
	Missing  bool
	Section  string
	Result   Result
	Proof    *AdmissionProof

	missingUISection bool
	waitingUI        string

	record          *Record
	legacySubjectID string
	confirm         func() error
	confirmCode     func() error
	codeRoot        string
	codeRef         string
}

type AdmissionProof struct {
	Version    int              `json:"version"`
	Commit     string           `json:"commit,omitempty"`
	Subject    string           `json:"subject,omitempty"`
	Material   string           `json:"material,omitempty"`
	Snapshot   string           `json:"snapshot,omitempty"`
	Historical *HistoricalStart `json:"historical,omitempty"`
	Basis      string           `json:"basis,omitempty"`
}

// NeedsClassificationForLaunch identifies the single refusal a new work order
// can resolve by classifying the card before beginning work.
func (a Admission) NeedsClassificationForLaunch() bool {
	return a.Enforced && a.Section == "backlog" && a.missingUISection &&
		a.Result.Code == "classification-required"
}

// RequirePreparation authorizes a material-only pass for a manual Backlog order.
func (a Admission) RequirePreparation() error {
	if a.Enforced && a.Section == "backlog" && a.Result.Status == NotReady {
		switch a.Result.Code {
		case "classification-required", "subject-incomplete", "minor-incomplete", "waiver-incomplete",
			"design-required", "consent-required", "consent-rejected", "subject-changed",
			"material-changed", "prerequisite-open", "prerequisite-scope":
			if a.waitingUI != "" {
				a.Result.Snapshot = a.waitingUI
				return a.Result.outcome(NotReady, "ui-waiting", "ожидается ответ на снимок "+a.waitingUI,
					"ответьте в чате задачи").Refusal()
			}
			return a.Confirm()
		}
	}
	if err := a.Require(); err != nil {
		return err
	}
	return fmt.Errorf("%s: отдельный ход подготовки UI не требуется", a.Result.Task)
}

func IsWaitingForUI(err error) bool {
	var refusal RefusalError
	return errors.As(err, &refusal) && refusal.Result.Code == "ui-waiting"
}

func (a Admission) NeedsImplementationReceipt() bool {
	return a.Proof != nil && a.Proof.Historical == nil
}

func (a Admission) Require() error {
	if !a.Enforced {
		return nil
	}
	if err := a.Result.Refusal(); err != nil {
		return err
	}
	if a.Section == "in-progress" || a.Section == "check" {
		if err := a.RequireReceipt(); err != nil {
			return err
		}
	}
	return a.Confirm()
}

func (a Admission) RequireReceipt() error {
	if a.Enforced && a.NeedsImplementationReceipt() {
		return a.Result.outcome(NotReady, "admission-required", "действующий допуск к реализации ещё не записан в коммите захвата", "сохраните его через taskctl move "+a.Result.Task+" in-progress -m").Refusal()
	}
	return nil
}

// Confirm rechecks captured paths and local ref tips. Git objects were read
// before the caller acquired its mutation lock.
func (a Admission) Confirm() error {
	if a.confirm != nil {
		if err := a.confirm(); err != nil {
			return SnapshotChanged(a.Result.Task, err).Refusal()
		}
	}
	return nil
}

func SnapshotChanged(id string, err error) Result {
	return (Result{Version: Version, Task: id}).outcome(NotReady, "snapshot-changed", err.Error(), "повторите команду")
}

// ConfirmCode rechecks the selected material after a board publication. The
// publication itself advances the board commit and updates its files.
func (a Admission) ConfirmCode() error {
	if a.confirmCode == nil {
		return nil
	}
	if err := a.confirmCode(); err != nil {
		return SnapshotChanged(a.Result.Task, err).Refusal()
	}
	return nil
}

// ConfirmPublication checks the board and the source of consent in the
// unpublished Git commit. Git hooks can change what is staged for the commit.
func (a Admission) ConfirmPublication(boardRoot, revision string) error {
	current := LoadAdmissionFromRef(boardRoot, revision, a.codeRoot, a.codeRef, a.Result.Task)
	if err := current.Result.Refusal(); err != nil {
		return err
	}
	if !current.Enforced || current.Section != "in-progress" || current.NeedsImplementationReceipt() ||
		!reflect.DeepEqual(current.Result, a.Result) {
		return SnapshotChanged(a.Result.Task, fmt.Errorf("в коммите захвата изменились статус или основание допуска")).Refusal()
	}
	return nil
}

// ConfirmIncoming rejects an incoming change to the contract in the Git
// candidate a caller is about to merge.
func (a Admission) ConfirmIncoming(doc string) error {
	if !a.Enforced {
		return nil
	}
	record, err := ReadRecord(doc)
	if err == nil && reflect.DeepEqual(a.record, record) &&
		(a.legacySubjectID == "" || legacySubjectID(doc) == a.legacySubjectID) {
		return nil
	}
	return a.Result.outcome(NotReady, "snapshot-changed", "в сливаемой ветке отличается предмет, материал или согласие", "сверьте файл задачи с действующим допуском и повторите слияние").Refusal()
}

type diskSnapshot struct {
	root   string
	images map[string]drafttx.Image
}

func (s *diskSnapshot) read(rel string) (string, bool, error) {
	if image, ok := s.images[rel]; ok {
		return string(image.Data), image.Exists, nil
	}
	image, err := drafttx.Read(filepath.Join(s.root, filepath.FromSlash(rel)))
	if err == nil {
		s.images[rel] = image
	}
	return string(image.Data), image.Exists, err
}

func (s *diskSnapshot) confirm() error {
	for rel, before := range s.images {
		now, err := drafttx.Read(filepath.Join(s.root, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		if now.Exists != before.Exists || now.Mode != before.Mode || !bytes.Equal(now.Data, before.Data) {
			return fmt.Errorf("%s изменился во время проверки", rel)
		}
	}
	return nil
}

type materialSnapshot struct {
	root     string
	selected []struct {
		material Material
		files    Files
	}
	code        *gitSnapshot
	preparation *materialSnapshot
}

func (s *materialSnapshot) read(material Material) (Files, error) {
	if s.code != nil {
		return readMaterialAt(s.root, material, s.code.commit)
	}
	files, err := ReadMaterial(s.root, material)
	if err == nil {
		s.selected = append(s.selected, struct {
			material Material
			files    Files
		}{material, files})
	}
	return files, err
}

func (s *materialSnapshot) confirm() error {
	if s.preparation != nil {
		if err := s.preparation.confirm(); err != nil {
			return err
		}
	}
	if s.code != nil {
		return s.code.confirm()
	}
	for _, chosen := range s.selected {
		if err := chosen.files.ConfirmWorktree(s.root, chosen.material); err != nil {
			return err
		}
	}
	return nil
}

func readInput(read readDoc, board, doc, boardRoot, codeRoot, codeRef, id string, presenting bool) (Input, *materialSnapshot) {
	in := Input{Task: id}
	in.Record, in.RecordError = ReadRecord(doc)
	m := &materialSnapshot{root: codeRoot}
	r := in.Record
	if in.RecordError != nil || r == nil || r.Validate() != nil ||
		(!presenting && r.Role == Preparation) || r.ConsentTask == id {
		return in, m
	}
	if r.ConsentTask != "" {
		in.Source = readPrerequisite(read, board, r.ConsentTask)
	}
	source := in.Source
	readSource := source != nil && source.Err == nil && source.Record != nil &&
		source.Record.Validate() == nil && source.Record.Material != nil
	if readSource && !source.Closed {
		// The material of an active design task can still be in its own
		// checkout. Waiting there does not grant admission on this checkout.
		if location, err := LocateTaskCode(boardRoot, "", source.Task); err == nil {
			observation := &materialSnapshot{root: location.Root}
			if location.Ref != "" {
				if git, err := captureGit(location.Root, location.Ref); err == nil {
					observation.code = &git
				} else {
					observation = nil
				}
			}
			if observation != nil {
				source.Files, _ = observation.read(*source.Record.Material)
				m.preparation = observation
			}
		}
		readSource = false
	}
	if r.Material == nil && !readSource {
		return in, m
	}
	if codeRoot == "" {
		codeRoot = boardRoot
	}
	if codeRoot != boardRoot {
		limit, err := gitrun.Timeout()
		if err != nil {
			in.MaterialError = err
			return in, m
		}
		top, err := gitrun.RunRaw(codeRoot, []string{"rev-parse", "--show-toplevel"}, limit)
		if err != nil {
			in.MaterialError = err
			return in, m
		}
		codeRoot = strings.TrimSuffix(top, "\n")
	}
	m.root = codeRoot
	if codeRef != "" {
		g, err := captureGit(codeRoot, codeRef)
		if err != nil {
			in.MaterialError = err
			return in, m
		}
		m.code = &g
	}
	if r.Material != nil {
		in.Files, in.MaterialError = m.read(*r.Material)
	}
	if readSource && in.MaterialError == nil {
		source.Files, source.Err = m.read(*source.Record.Material)
	}
	return in, m
}

var errTaskAbsent = errors.New("нет на активной доске")

func readTask(read readDoc, id string) (board, doc string, row boardRow, err error) {
	if !taskID.MatchString(id) {
		err = fmt.Errorf("%q не похож на ID задачи", id)
		return board, doc, row, err
	}
	if board, err = requireDoc(read, boardPath); err != nil {
		return board, doc, row, err
	}
	row, err = activeRow(board, id)
	if err != nil {
		return board, doc, row, err
	}
	if row.section == "" {
		err = fmt.Errorf("%s %w", id, errTaskAbsent)
		return board, doc, row, err
	}
	doc, err = requireDoc(read, taskPath(id))
	return board, doc, row, err
}

// LoadInput loads the sources used by displaying and saving a human decision.
func LoadInput(boardRoot, codeRoot, id string) (Input, func() error) {
	return LoadInputAt(boardRoot, codeRoot, "", id)
}

func LoadInputAt(boardRoot, codeRoot, codeRef, id string) (Input, func() error) {
	disk := diskSnapshot{root: boardRoot, images: make(map[string]drafttx.Image)}
	board, doc, _, err := readTask(disk.read, id)
	if err != nil {
		return Input{Task: id, RecordError: err}, disk.confirm
	}
	// A decision may present the selected files of a preparation task.
	const includePreparation = true
	in, material := readInput(disk.read, board, doc, boardRoot, codeRoot, codeRef, id, includePreparation)
	return in, func() error {
		if err := disk.confirm(); err != nil {
			return err
		}
		return material.confirm()
	}
}

func LoadAdmission(boardRoot, codeRoot, id string) Admission {
	return LoadAdmissionFromRef(boardRoot, "", codeRoot, "", id)
}

func LoadAdmissionAt(boardRoot, codeRoot, codeRef, id string) Admission {
	return LoadAdmissionFromRef(boardRoot, "", codeRoot, codeRef, id)
}

// LoadAdmissionFromRef reads the current task contract and selected material.
// An explicit ref substitutes a Git snapshot for the corresponding worktree.
func LoadAdmissionFromRef(boardRoot, boardRef, codeRoot, codeRef, id string) Admission {
	return loadProject(boardRoot, boardRef).admission(codeRoot, codeRef, id, nil)
}

func (p Project) LoadAdmission(codeRoot, id string) Admission {
	return p.LoadAdmissionAt(codeRoot, "", id)
}

func (p Project) LoadAdmissionAt(codeRoot, codeRef, id string) Admission {
	return p.admission(codeRoot, codeRef, id, nil)
}

func LoadWorkAdmissionFromRef(boardRoot, boardRef, codeRoot, codeRef, id string) Admission {
	return loadProject(boardRoot, boardRef).workAdmission(codeRoot, codeRef, id, nil)
}

// LoadWorkAdmission locates the task checkout after reading the board section.
func (p Project) LoadWorkAdmission(codeRoot, id string) Admission {
	return p.workAdmission(codeRoot, "", id, func() (CodeLocation, error) {
		return LocateTaskCode(p.root, codeRoot, id)
	})
}

func (p Project) workAdmission(codeRoot, codeRef, id string, locateCode func() (CodeLocation, error)) Admission {
	if !p.Enforced {
		return Admission{Result: Result{Version: Version, Task: id}, confirm: p.Confirm}
	}
	return p.admission(codeRoot, codeRef, id, locateCode)
}

func (p Project) admission(codeRoot, codeRef, id string, locateCode func() (CodeLocation, error)) Admission {
	g := p.git
	disk := diskSnapshot{root: p.root, images: make(map[string]drafttx.Image)}
	a := Admission{Enforced: p.Enforced, Result: Result{Version: Version, Task: id}}
	read := disk.read
	if p.ref != "" {
		read = g.read
	}
	if p.err != nil {
		return a.fail(p.code, p.err.Error(), "восстановите Git-редакцию и исходный коммит файла политики")
	}
	board, doc, row, taskErr := readTask(read, id)
	a.Section = row.section
	a.Missing = errors.Is(taskErr, errTaskAbsent)
	if taskErr != nil {
		a.Result = Check(Input{Task: id, RecordError: taskErr})
		return a
	}
	if locateCode != nil {
		if a.Section == "check" {
			return a
		}
		code, err := locateCode()
		if err != nil {
			return a.fail("material-unavailable", "рабочее дерево не прочитано: "+err.Error(), "восстановите доступ к рабочему дереву задачи и повторите")
		}
		codeRoot, codeRef = code.Root, code.Ref
	}
	in, material := readInput(read, board, doc, p.root, codeRoot, codeRef, id, false)
	a.Result = Check(in)
	if a.Section == "backlog" && a.Result.Status == NotReady {
		a.waitingUI = pendingPresentationID(in)
	}
	if in.Record == nil && in.RecordError == nil {
		first, last, _, _ := section(doc)
		a.missingUISection = first == last
	}
	a.record, a.codeRoot, a.codeRef = in.Record, codeRoot, codeRef
	a.confirmCode = material.confirm
	a.confirm = func() error {
		if err := disk.confirm(); err != nil {
			return err
		}
		if err := p.Confirm(); err != nil {
			return err
		}
		return material.confirm()
	}
	if !a.Enforced {
		return a
	}
	if unclassified(in.Record) && in.RecordError == nil && row.section != "backlog" {
		start, err := historicalStart(g, p.policy, id, doc)
		if start != nil {
			a.legacySubjectID = legacySubjectID(doc)
			a.Result.Historical = start
			proof := AdmissionProof{Version: Version, Historical: start, Subject: a.legacySubjectID}
			if in.Record == nil || !slices.ContainsFunc(in.Record.Admissions, func(previous AdmissionProof) bool {
				return reflect.DeepEqual(previous, proof)
			}) {
				a.Proof = &proof
			}
			a.Result = a.Result.outcome(Ready, "historical-start", "начало работы до включения политики подтверждено историей доски", "продолжайте в прежних границах")
		} else if err != nil {
			a.Result = a.Result.outcome(NotReady, "historical-start-unconfirmed", "начало до включения политики не подтверждено. "+err.Error(), "восстановите историю либо классифицируйте задачу командой taskctl ui set")
		}
		return a
	}
	if !a.Result.AllowsWork() || in.Record.Role != Implementation {
		return a
	}
	commitDoc, err := requireDoc(g.read, taskPath(id))
	if err != nil {
		return a.fail("admission-uncommitted", err.Error(), "сохраните предмет и согласие в Git до старта")
	}
	commitRecord, err := ReadRecord(commitDoc)
	if err != nil || !sameRecord(in.Record, commitRecord) || !slices.EqualFunc(in.Record.Admissions, commitRecord.Admissions, func(a, b AdmissionProof) bool {
		return reflect.DeepEqual(a, b)
	}) {
		return a.fail("admission-uncommitted", "предмет, согласие или след допуска отличаются от зафиксированного в Git", "зафиксируйте действующий допуск и повторите")
	}
	if in.Source != nil {
		commitBoard, err := requireDoc(g.read, boardPath)
		if err != nil || !samePrerequisite(in.Source, readPrerequisite(g.read, commitBoard, in.Source.Task)) {
			return a.fail("admission-uncommitted", "предпосылка отличается от зафиксированного в Git", "сохраните приёмку и согласие в Git до старта")
		}
	}
	proof := AdmissionProof{
		Version: Version, Commit: g.commit, Basis: admissionBasis(id, in.Record, in.Source),
		Subject: a.Result.Subject, Material: a.Result.Material, Snapshot: a.Result.Snapshot,
	}
	if row.section == "backlog" || !hasAdmission(g, id, commitRecord, proof) {
		a.Proof = &proof
	}
	return a
}

func (a Admission) fail(code, reason, next string) Admission {
	a.Result = a.Result.outcome(Error, code, reason, next)
	return a
}

func unclassified(r *Record) bool {
	return r == nil || (reflect.DeepEqual(r.Classification, Classification{Version: Version}) && r.Presented == nil && len(r.Decisions) == 0)
}

func sameRecord(a, b *Record) bool {
	if unclassified(a) && unclassified(b) {
		return true
	}
	return reflect.DeepEqual(withoutAdmissions(a), withoutAdmissions(b))
}

func withoutAdmissions(r *Record) *Record {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Admissions = nil
	return &cp
}

func samePrerequisite(a, b *Prerequisite) bool {
	return a.Err == nil && b.Err == nil && a.Closed == b.Closed && a.UserAcceptance == b.UserAcceptance &&
		a.ConsentBarrier == b.ConsentBarrier && sameRecord(a.Record, b.Record)
}

// DocumentWithAdmission appends an immutable source reference without
// replacing prior starts or revisions.
func DocumentWithAdmission(doc string, proof AdmissionProof) (string, error) {
	record, err := ReadRecord(doc)
	if err != nil {
		return "", err
	}
	if record == nil {
		record = &Record{Classification: Classification{Version: Version}}
	}
	if slices.ContainsFunc(record.Admissions, func(previous AdmissionProof) bool {
		return reflect.DeepEqual(previous, proof)
	}) {
		return doc, nil
	}
	record.Admissions = append(record.Admissions, proof)
	return DocumentWithRecord(doc, *record)
}

func admissionBasis(id string, record *Record, source *Prerequisite) string {
	var prerequisite *Record
	if source != nil {
		prerequisite = withoutAdmissions(source.Record)
	}
	return digest("admit1-", struct {
		Task         string
		TaskRecord   *Record
		Prerequisite *Record
	}{id, withoutAdmissions(record), prerequisite})
}

func hasAdmission(g gitSnapshot, id string, record *Record, proof AdmissionProof) bool {
	for _, previous := range record.Admissions {
		if previous.Version != Version || previous.Historical != nil || previous.Basis != proof.Basis ||
			previous.Subject != proof.Subject || previous.Material != proof.Material || previous.Snapshot != proof.Snapshot ||
			!commitID.MatchString(previous.Commit) || previous.Commit == g.commit {
			continue
		}
		if _, err := g.run("merge-base", "--is-ancestor", previous.Commit, g.commit); err != nil {
			continue
		}
		source := g
		source.commit = previous.Commit
		doc, err := requireDoc(source.read, taskPath(id))
		if err != nil {
			continue
		}
		stored, err := ReadRecord(doc)
		if err != nil || !sameRecord(record, stored) {
			continue
		}
		var prerequisite *Prerequisite
		if stored.ConsentTask != "" {
			board, err := requireDoc(source.read, boardPath)
			if err != nil {
				continue
			}
			prerequisite = readPrerequisite(source.read, board, stored.ConsentTask)
			if prerequisite.Err != nil || !prerequisite.Closed || !prerequisite.UserAcceptance || !prerequisite.ConsentBarrier {
				continue
			}
		}
		if admissionBasis(id, stored, prerequisite) == previous.Basis && capturedInProgress(g, id, previous) {
			return true
		}
	}
	return false
}

// A receipt written while the row is still in Backlog does not replace the
// capture commit. A subsequent capture or re-admission must write its receipt.
func capturedInProgress(g gitSnapshot, id string, proof AdmissionProof) bool {
	changes, err := g.run("log", "--first-parent", "--format=%H %P", "-G"+proof.Basis, proof.Commit+".."+g.commit, "--", taskPath(id))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(changes, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		at, parent := g, g
		at.commit, parent.commit = fields[0], fields[1]
		if !containsReceipt(at, id, proof) ||
			containsReceipt(parent, id, proof) {
			continue
		}
		board, err := requireDoc(at.read, boardPath)
		if err != nil {
			continue
		}
		row, err := activeRow(board, id)
		if err != nil || row.section != "in-progress" {
			continue
		}
		before, err := requireDoc(parent.read, boardPath)
		if err != nil {
			continue
		}
		from, err := activeRow(before, id)
		if err == nil && from.section != "" {
			return true
		}
	}
	return false
}

func containsReceipt(g gitSnapshot, id string, proof AdmissionProof) bool {
	doc, err := requireDoc(g.read, taskPath(id))
	if err != nil {
		return false
	}
	record, err := ReadRecord(doc)
	return err == nil && record != nil && slices.ContainsFunc(record.Admissions, func(previous AdmissionProof) bool {
		return reflect.DeepEqual(previous, proof)
	})
}
