package uigate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

const Version = 1

const (
	None           = "none"
	Implementation = "implementation"
	Preparation    = "preparation"

	Design = "design"
	Minor  = "minor"
	Waiver = "waiver"

	Approve = "approve"
	Reject  = "reject"
)

type Classification struct {
	Version      int        `json:"version"`
	Role         string     `json:"role"`
	Reason       string     `json:"reason,omitempty"`
	Verification string     `json:"verification,omitempty"`
	Basis        string     `json:"basis,omitempty"`
	Subject      *Subject   `json:"subject,omitempty"`
	Minor        *Exception `json:"minor,omitempty"`
	Waiver       *Limits    `json:"waiver,omitempty"`
	Material     *Material  `json:"material,omitempty"`
	ConsentTask  string     `json:"consent_task,omitempty"`
}

type Subject struct {
	Summary     string            `json:"summary"`
	Scenarios   map[string]string `json:"scenarios"`
	Elements    map[string]string `json:"elements"`
	Constraints map[string]string `json:"constraints"`
	Consumers   map[string]string `json:"consumers"`
	Changes     map[string]string `json:"changes"`
}

type Exception struct {
	ExactResult   string `json:"exact_result"`
	PreservedFlow string `json:"preserved_flow"`
	Accessibility string `json:"accessibility"`
	Boundary      string `json:"boundary"`
	Verification  string `json:"verification"`
}

type Limits struct {
	Boundary   string `json:"boundary"`
	Acceptance string `json:"acceptance"`
}

type Material struct {
	Commit   string            `json:"commit"`
	Files    []string          `json:"files"`
	Elements map[string]string `json:"elements"`
	View     string            `json:"view"`
}

type Record struct {
	Classification
	Presented  *Snapshot        `json:"presented,omitempty"`
	Decisions  []Decision       `json:"decisions,omitempty"`
	Admissions []AdmissionProof `json:"admissions,omitempty"`
}

type Snapshot struct {
	ID             string         `json:"snapshot"`
	Task           string         `json:"task"`
	Classification Classification `json:"classification"`
	SubjectID      string         `json:"subject"`
	MaterialID     string         `json:"material,omitempty"`
}

type Decision struct {
	Snapshot Snapshot `json:"shown"`
	Verdict  string   `json:"verdict"`
	By       string   `json:"by"`
	Source   string   `json:"source"`
	Answer   string   `json:"answer"`
	At       string   `json:"at"`
}

var (
	elementID = regexp.MustCompile("^[a-z][a-z0-9_-]*$")
	taskID    = regexp.MustCompile("^[A-ZА-Я]+-[0-9]+$")
	commitID  = regexp.MustCompile("^(?:[a-f0-9]{40}|[a-f0-9]{64})$")
	cardPath  = regexp.MustCompile("^docs/tasks/(?:archive/[0-9]{4}/)?[A-ZА-Я]+-[0-9]+[.]md$")
)

func nonempty(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func fieldsValid(fields map[string]string) bool {
	if len(fields) == 0 {
		return false
	}
	for key, value := range fields {
		if !elementID.MatchString(key) || !nonempty(value) {
			return false
		}
	}
	return true
}

func (s *Subject) valid() bool {
	return s != nil && nonempty(s.Summary) && fieldsValid(s.Scenarios) &&
		fieldsValid(s.Elements) && fieldsValid(s.Constraints) &&
		fieldsValid(s.Consumers) && fieldsValid(s.Changes)
}

func (m Material) validate() error {
	if !commitID.MatchString(m.Commit) {
		return fmt.Errorf("укажите полный хеш Git-коммита")
	}
	if len(m.Files) == 0 || !fieldsValid(m.Elements) || !nonempty(m.View) {
		return fmt.Errorf("укажите файлы, выбранные элементы и способ просмотра редакции")
	}
	files := make(map[string]bool, len(m.Files))
	for _, file := range m.Files {
		if !validMaterialPath(file) || files[file] {
			return fmt.Errorf("недопустимый или повторный путь материала %q", file)
		}
		files[file] = true
	}
	for id, selector := range m.Elements {
		file, selected, found := strings.Cut(selector, "#")
		if !files[file] || !found || !nonempty(selected) {
			return fmt.Errorf("элемент %s должен указывать на часть выбранного файла в форме путь#элемент", id)
		}
	}
	return nil
}

func validMaterialPath(file string) bool {
	if file == "" || file == "." || path.IsAbs(file) || path.Clean(file) != file ||
		strings.ContainsAny(file, "\\#\x00\r\n\t") || cardPath.MatchString(file) ||
		file == "docs/TASKS.md" || file == "docs/TASKS-archive.md" {
		return false
	}
	for part := range strings.SplitSeq(file, "/") {
		if part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

func (c Classification) canonical() Classification {
	if c.Material != nil {
		m := *c.Material
		m.Files = slices.Clone(m.Files)
		slices.Sort(m.Files)
		c.Material = &m
	}
	return c
}

// subjectID excludes service fields and the location used to show identical
// material. Selected elements themselves belong to the subject.
func (c Classification) subjectID() string {
	var selectors map[string]string
	if c.Material != nil {
		selectors = c.Material.Elements
	}
	return digest("sub1-", struct {
		Version                     int
		Role, Basis, Reason, Verify string
		Subject                     *Subject
		Minor                       *Exception
		Waiver                      *Limits
		Elements                    map[string]string
	}{c.Version, c.Role, c.Basis, c.Reason, c.Verification, c.Subject, c.Minor, c.Waiver, selectors})
}

func digest(prefix string, value any) string {
	// All inputs are typed strings, numbers, slices, maps or structs.
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	hash := sha256.Sum256(data)
	return prefix + hex.EncodeToString(hash[:])
}

func makeSnapshot(task string, c Classification, materialID string) Snapshot {
	s := Snapshot{Task: task, Classification: c.canonical(), SubjectID: c.subjectID(), MaterialID: materialID}
	s.ID = digest("ui1-", s)
	return s
}

func (s Snapshot) valid(task string) bool {
	return s.Task == task && s.Classification.ConsentTask == "" &&
		presentable(s.Classification) && s.ID == makeSnapshot(task, s.Classification, s.MaterialID).ID &&
		s.SubjectID == s.Classification.subjectID() &&
		((s.Classification.Basis == Design && validDigest("mat1-", s.MaterialID)) ||
			(s.Classification.Basis == Waiver && s.MaterialID == ""))
}

func validDigest(prefix, hash string) bool {
	raw, found := strings.CutPrefix(hash, prefix)
	decoded, err := hex.DecodeString(raw)
	return found && err == nil && len(decoded) == sha256.Size
}

func (d Decision) valid(task string) bool {
	return d.By == "человек" && nonempty(d.Source, d.Answer, d.At) &&
		(d.Verdict == Approve || d.Verdict == Reject) && d.Snapshot.valid(task)
}
