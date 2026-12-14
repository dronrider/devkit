package uigate

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	Ready            = "ready"
	PreparationReady = "preparation"
	NotReady         = "not-ready"
	Error            = "error"
)

type Result struct {
	Version          int              `json:"version"`
	Task             string           `json:"task"`
	Status           string           `json:"status"`
	Code             string           `json:"code"`
	Reason           string           `json:"reason"`
	Next             string           `json:"next"`
	Subject          string           `json:"subject,omitempty"`
	Material         string           `json:"material,omitempty"`
	PreviousSubject  string           `json:"previous_subject,omitempty"`
	PreviousMaterial string           `json:"previous_material,omitempty"`
	ConsentTask      string           `json:"consent_task,omitempty"`
	Snapshot         string           `json:"snapshot,omitempty"`
	Historical       *HistoricalStart `json:"historical,omitempty"`
}

func (r Result) outcome(status, code, reason, next string) Result {
	r.Status, r.Code, r.Reason, r.Next = status, code, reason, next
	return r
}

func (r Result) AllowsWork() bool {
	return r.Status == Ready || r.Status == PreparationReady
}

func (r Result) String() string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s (%s, %s)\n%s\n", r.Task, r.Status, r.Code, r.Reason)
	for _, value := range []struct{ label, id string }{
		{"Предмет", r.Subject}, {"Материал", r.Material},
		{"Прежний предмет", r.PreviousSubject}, {"Прежний материал", r.PreviousMaterial},
		{"Задача дизайна", r.ConsentTask}, {"Снимок", r.Snapshot},
	} {
		if value.id != "" {
			fmt.Fprintf(&out, "%s %s\n", value.label, value.id)
		}
	}
	if h := r.Historical; h != nil {
		fmt.Fprintf(&out, "Исторический переход %s (%s -> %s)\nИсходный коммит доски %s\n", h.Transition, h.From, h.To, h.BoardCommit)
	}
	fmt.Fprintf(&out, "Дальше\n%s", r.Next)
	return out.String()
}

type RefusalError struct {
	Result Result
}

func (e RefusalError) Error() string { return e.Result.String() }

func (r Result) Refusal() error {
	if r.AllowsWork() {
		return nil
	}
	return RefusalError{Result: r}
}

type Files struct {
	Committed   string
	Worktree    string
	rawWorktree string
}

// Input holds all read-side data. Check makes no Git or filesystem calls.
type Input struct {
	Task          string
	Record        *Record
	RecordError   error
	Files         Files
	MaterialError error
	Source        *Prerequisite
}

type Prerequisite struct {
	Task           string
	Closed         bool
	UserAcceptance bool
	ConsentBarrier bool
	Record         *Record
	Files          Files
	Err            error
}

func (c Classification) Validate() error {
	_, reason := classificationProblem(c)
	if reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

func classificationProblem(c Classification) (string, string) {
	if c.Version == 0 {
		return "classification-required", "укажите версию схемы классификации"
	}
	if c.Version != Version {
		return "unknown-version", fmt.Sprintf("схема допуска UI версии %d неизвестна", c.Version)
	}
	if c.ConsentTask != "" && (!taskID.MatchString(c.ConsentTask) || c.Role != Implementation || c.Basis != Design) {
		return "invalid-classification", "ссылка на согласие другой задачи допустима только для реализации по дизайну"
	}
	switch c.Role {
	case None:
		if !nonempty(c.Reason, c.Verification) {
			return "classification-required", "для отсутствия UI укажите основание и проверку сохранённого поведения"
		}
		if c.Basis != "" || c.Subject != nil || c.Material != nil || c.Minor != nil || c.Waiver != nil {
			return "invalid-classification", "для отсутствия UI достаточно основания и проверки"
		}
	case Preparation:
		if !nonempty(c.Reason, c.Verification) {
			return "classification-required", "для подготовки UI укажите состав работы и проверку того, что продукт сохраняется"
		}
		if c.Minor != nil || c.Waiver != nil || (c.Basis != "" && c.Basis != Design) ||
			(c.Basis == "" && (c.Subject != nil || c.Material != nil)) {
			return "invalid-classification", "для подготовки UI укажите пределы работы, готовый комплект можно добавить с основанием design"
		}
		if c.Basis == Design && !c.Subject.valid() {
			return "subject-incomplete", "для готового комплекта заполните предмет UI и его устойчивые идентификаторы"
		}
	case Implementation:
		if !c.Subject.valid() {
			return "subject-incomplete", "опишите предмет UI, сценарии, элементы, ограничения, потребителей и изменения"
		}
		switch c.Basis {
		case Design:
			if c.Minor != nil || c.Waiver != nil {
				return "invalid-classification", "для реализации выберите одно основание допуска"
			}
		case Minor:
			if c.Material != nil || c.Waiver != nil {
				return "invalid-classification", "для реализации выберите одно основание допуска"
			}
			m := c.Minor
			if m == nil || !nonempty(m.ExactResult, m.PreservedFlow, m.Accessibility, m.Boundary, m.Verification) {
				return "minor-incomplete", "для мелкой правки нужны точный результат, сохранённый поток, доступность, границы и объективная проверка"
			}
		case Waiver:
			if c.Material != nil || c.Minor != nil {
				return "invalid-classification", "для реализации выберите одно основание допуска"
			}
			if c.Waiver == nil || !nonempty(c.Waiver.Boundary, c.Waiver.Acceptance) {
				return "waiver-incomplete", "в разрешении без макета укажите границы работы и оставшиеся условия приёмки"
			}
		default:
			return "classification-required", "выберите основание реализации UI"
		}
	default:
		return "classification-required", "выберите роль задачи в проектировании UI"
	}
	if c.Material != nil {
		if err := c.Material.validate(); err != nil {
			return "invalid-material", err.Error()
		}
		for id := range c.Subject.Elements {
			if _, found := c.Material.Elements[id]; !found {
				return "invalid-material", fmt.Sprintf("для элемента %s из предмета нет адреса в выбранном комплекте", id)
			}
		}
	}
	return "", ""
}

func presentable(c Classification) bool {
	return c.Validate() == nil && c.ConsentTask == "" &&
		(c.Basis == Waiver || (c.Basis == Design && c.Material != nil))
}

func Check(in Input) Result {
	r := Result{Task: in.Task, Version: Version}
	if in.RecordError != nil {
		return r.outcome(Error, "record-unavailable", in.RecordError.Error(), "восстановите раздел «Проектирование UI» и повторите проверку")
	}
	if in.Record == nil {
		return r.outcome(NotReady, "classification-required", "раздел «Проектирование UI» отсутствует или пуст", "заполните «Проектирование UI» командой taskctl ui set")
	}
	c := in.Record.Classification
	if code, reason := classificationProblem(c); code != "" {
		status := NotReady
		if code == "unknown-version" {
			return r.outcome(Error, code, reason, "используйте версию taskctl с поддержкой этой схемы или восстановите известную редакцию карточки")
		}
		if code == "invalid-material" || code == "invalid-classification" {
			status = Error
		}
		return r.outcome(status, code, reason, "уточните классификацию командой taskctl ui set и повторите проверку")
	}
	r.Subject = c.subjectID()
	r.ConsentTask = c.ConsentTask
	if c.ConsentTask == in.Task {
		return r.outcome(Error, "invalid-classification", "ссылка на согласие ведёт на эту же задачу", "уберите consent_task и предъявите свой снимок")
	}
	switch {
	case c.Role == None:
		return r.outcome(Ready, "no-ui", c.Reason, c.Verification)
	case c.Role == Preparation:
		return r.outcome(PreparationReady, "preparation", c.Reason, "подготовьте материалы и предъявите выбранную редакцию человеку. "+c.Verification)
	case c.Basis == Minor:
		return r.outcome(Ready, "minor", c.Minor.ExactResult, c.Minor.Verification)
	case c.Basis == Design && c.Material == nil:
		return r.outcome(NotReady, "design-required", "требуется выбранный комплект дизайна", "подготовьте комплект, внесите его в классификацию и предъявите эту редакцию человеку")
	}
	if c.Basis == Design {
		if in.MaterialError != nil {
			return r.outcome(Error, "material-unavailable", in.MaterialError.Error(), "восстановите доступ к Git-коммиту и выбранным файлам")
		}
		if !validDigest("mat1-", in.Files.Committed) || !validDigest("mat1-", in.Files.Worktree) {
			return r.outcome(Error, "material-unavailable", "отпечаток выбранного комплекта недоступен", "прочитайте Git-коммит и выбранные файлы рабочего дерева")
		}
		r.Material = in.Files.Worktree
		if in.Files.Committed != in.Files.Worktree {
			r.PreviousMaterial = in.Files.Committed
			return r.outcome(NotReady, "material-changed", "содержимое выбранных файлов изменилось относительно Git-редакции", "верните выбранные файлы к Git-редакции либо зафиксируйте и предъявите новую редакцию")
		}
	}
	if c.ConsentTask != "" {
		return checkPrerequisite(r, c, in.Source)
	}
	return checkDecisions(r, in.Task, in.Record.Decisions, c.Basis)
}

func checkDecisions(r Result, task string, decisions []Decision, basis string) Result {
	noConsent := r.outcome(NotReady, "consent-required", "нет ответа человека на выбранный предмет", "предъявите снимок через taskctl decide --ui-present")
	var latest *Decision
	for i := len(decisions) - 1; i >= 0; i-- {
		d := &decisions[i]
		if !d.valid(task) {
			return r.outcome(Error, "invalid-consent", "ответ человека не связан с целым снимком предъявленного предмета", "восстановите запись decide или предъявите новый снимок")
		}
		if latest == nil && d.Snapshot.Classification.Basis == basis {
			latest = d
		}
		if d.Snapshot.SubjectID != r.Subject || d.Snapshot.MaterialID != r.Material {
			continue
		}
		r.Snapshot = d.Snapshot.ID
		switch {
		case d.Verdict == Reject:
			return r.outcome(NotReady, "consent-rejected", "человек отклонил предъявленный снимок", "уточните предмет и предъявите новую редакцию")
		case basis == Waiver:
			return r.outcome(Ready, "waiver-approved", "человек разрешил работу без макета в указанных границах", "выполните оставшиеся условия приёмки из предмета согласия")
		default:
			return r.outcome(Ready, "design-approved", "человек согласовал выбранный комплект и предмет", "реализуйте предмет в согласованных границах")
		}
	}
	if latest == nil {
		return noConsent
	}
	r.PreviousSubject, r.PreviousMaterial = latest.Snapshot.SubjectID, latest.Snapshot.MaterialID
	if r.Subject != r.PreviousSubject {
		return r.outcome(NotReady, "subject-changed", "предмет отличается от согласованного снимка", "предъявите новый предмет либо восстановите согласованный")
	}
	return r.outcome(NotReady, "material-changed", "редакция отличается от согласованного снимка", "предъявите новую редакцию либо восстановите согласованную")
}

func checkPrerequisite(r Result, c Classification, source *Prerequisite) Result {
	if source == nil || source.Task != c.ConsentTask || source.Err != nil {
		reason := "запись задачи дизайна недоступна"
		if source != nil && source.Err != nil {
			reason = source.Err.Error()
		}
		return r.outcome(Error, "prerequisite-unavailable", reason, "восстановите доступ к задаче дизайна и повторите проверку")
	}
	if !source.Closed {
		return r.outcome(NotReady, "prerequisite-open", "задача дизайна ещё открыта", "завершите её приёмку и закройте задачу обычным порядком")
	}
	sc := source.Record
	if !source.UserAcceptance || !source.ConsentBarrier || sc == nil || sc.Role != Preparation ||
		sc.Basis != Design || !presentable(sc.Classification) {
		return r.outcome(NotReady, "prerequisite-invalid", "закрытая задача не содержит подготовку UI с приёмкой user, барьером «согласие» и выбранным комплектом", "укажите подходящую задачу дизайна или получите отдельное согласие")
	}
	if source.Files.Committed != r.Material || source.Files.Worktree != r.Material ||
		!covers(sc.Subject, c.Subject) || !includes(sc.Material.Elements, c.Material.Elements) {
		r.PreviousSubject, r.PreviousMaterial = sc.Classification.subjectID(), source.Files.Committed
		return r.outcome(NotReady, "prerequisite-scope", "предмет или редакция выходит за пределы задачи дизайна", "верните согласованный комплект и параметры либо предъявите новый предмет")
	}
	sourceResult := checkDecisions(Result{Subject: sc.Classification.subjectID(), Material: r.Material}, source.Task, sc.Decisions, Design)
	if !sourceResult.AllowsWork() {
		r.PreviousSubject, r.PreviousMaterial = sourceResult.PreviousSubject, sourceResult.PreviousMaterial
		return r.outcome(sourceResult.Status, sourceResult.Code, sourceResult.Reason, "сверьте решение человека в задаче дизайна или получите отдельное согласие")
	}
	r.Snapshot = sourceResult.Snapshot
	return r.outcome(Ready, "design-approved", "задача дизайна закрыта и её согласие покрывает предмет", "реализуйте предмет в согласованных границах")
}

func covers(agreed, target *Subject) bool {
	return agreed.Summary == target.Summary && includes(agreed.Scenarios, target.Scenarios) &&
		includes(agreed.Elements, target.Elements) && maps.Equal(agreed.Constraints, target.Constraints) &&
		includes(agreed.Consumers, target.Consumers) && includes(agreed.Changes, target.Changes)
}

func includes(agreed, target map[string]string) bool {
	for id, value := range target {
		if agreed[id] != value {
			return false
		}
	}
	return true
}

func PrepareSnapshot(in Input) (Snapshot, error) {
	if in.RecordError != nil {
		return Snapshot{}, in.RecordError
	}
	if in.Record == nil || !presentable(in.Record.Classification) {
		return Snapshot{}, fmt.Errorf("заполните предмет и комплект дизайна или границы разрешения без макета командой taskctl ui set")
	}
	if in.MaterialError != nil {
		return Snapshot{}, in.MaterialError
	}
	if in.Record.Basis == Design && (!validDigest("mat1-", in.Files.Committed) || in.Files.Committed != in.Files.Worktree) {
		return Snapshot{}, fmt.Errorf("выбранные файлы отличаются от Git-редакции. Зафиксируйте новую редакцию либо восстановите выбранные файлы")
	}
	return makeSnapshot(in.Task, in.Record.Classification, in.Files.Committed), nil
}

func pendingPresentationID(in Input) string {
	if source := in.Source; source != nil {
		if source.Closed || source.Err != nil || source.Record == nil || source.Record.Role != Preparation ||
			source.Record.Subject == nil || in.Record == nil || in.Record.Subject == nil ||
			!covers(source.Record.Subject, in.Record.Subject) {
			return ""
		}
		in = Input{Task: source.Task, Record: source.Record, Files: source.Files}
	}
	if in.Record == nil || in.Record.Presented == nil {
		return ""
	}
	shown, err := PrepareSnapshot(in)
	if err != nil || !in.Record.Presented.valid(in.Task) || in.Record.Presented.ID != shown.ID {
		return ""
	}
	for _, decision := range in.Record.Decisions {
		if decision.valid(in.Task) && decision.Snapshot.ID == shown.ID {
			return ""
		}
	}
	return shown.ID
}

// RecordAnswer accepts a typed response to the most recently presented
// snapshot. An identical retry can publish an answer already saved on disk.
func RecordAnswer(in Input, key, verdict, by, source, answer string, now time.Time) (Record, error) {
	if by != "человек" || !nonempty(source, answer) || (verdict != Approve && verdict != Reject) {
		return Record{}, fmt.Errorf("укажите человеческого автора, источник, дословный ответ и решение approve или reject")
	}
	shown, err := PrepareSnapshot(in)
	if err != nil {
		return Record{}, err
	}
	record := *in.Record
	if record.Presented == nil || !record.Presented.valid(in.Task) || record.Presented.ID != key || shown.ID != key {
		return Record{}, fmt.Errorf("снимок %q не предъявлен или устарел. Повторите taskctl decide %s --ui-present", key, in.Task)
	}
	d := Decision{Snapshot: shown, Verdict: verdict, By: by, Source: source, Answer: answer, At: now.UTC().Format(time.RFC3339)}
	for _, previous := range record.Decisions {
		if previous.Snapshot.ID != key || previous.Source != source {
			continue
		}
		if previous.Verdict == verdict && previous.By == by && previous.Answer == answer {
			return record, nil
		}
		return Record{}, fmt.Errorf("по этому источнику уже записан другой ответ на предъявленный снимок")
	}
	record.Decisions = append(slices.Clone(record.Decisions), d)
	return record, nil
}
