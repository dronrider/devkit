package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
)

type confirmationPlan struct {
	Key      string
	Results  []draftproposal.Receipt
	Changes  []drafttx.Change
	Repeated bool
}

// prepareConfirmation builds all images before a caller performs live writes.
// Hold the shared lock for validation and installation. After an external check,
// guardOutsideLock reacquires it and verifies the inputs before installation.
func prepareConfirmation(root string, request draftproposal.ConfirmRequest) (confirmationPlan, error) {
	return projectConfirmation(root, root, request, false)
}

// Словарь в снимке привязан к пути проекта даже при проверке на копии.
func projectConfirmation(root, project string, request draftproposal.ConfirmRequest, requireRepeated bool) (out confirmationPlan, finalErr error) {
	if len(request.Decisions) == 0 {
		return out, fmt.Errorf("не выбрана ни одна задача")
	}
	sort.Slice(request.Snapshots, func(i, j int) bool { return request.Snapshots[i].Source < request.Snapshots[j].Source })
	sort.Slice(request.Decisions, func(i, j int) bool {
		a, b := request.Decisions[i], request.Decisions[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Proposal < b.Proposal
	})
	keyBytes, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	out.Key = draftproposal.Digest(keyBytes)
	snapshots := map[string]string{}
	for _, s := range request.Snapshots {
		if !idRe.MatchString(s.Source) || s.Digest == "" || snapshots[s.Source] != "" {
			return out, fmt.Errorf("неверный снимок %s", s.Source)
		}
		snapshots[s.Source] = s.Digest
	}
	decisions := map[string][]draftproposal.Decision{}
	seen := map[string]bool{}
	for _, d := range request.Decisions {
		key := d.Source + "\x00" + d.Proposal
		if !idRe.MatchString(d.Source) || d.Proposal == "" || d.Revision < 1 || seen[key] || snapshots[d.Source] == "" {
			return out, fmt.Errorf("неверное решение %s/%s", d.Source, d.Proposal)
		}
		seen[key] = true
		if d.Action != "accept" && d.Action != "reject" {
			return out, fmt.Errorf("%s: неизвестное решение", d.Proposal)
		}
		if d.Action == "reject" && strings.TrimSpace(d.Reason) == "" {
			return out, fmt.Errorf("%s: нужна причина отказа", d.Proposal)
		}
		decisions[d.Source] = append(decisions[d.Source], d)
	}
	if len(decisions) != len(snapshots) {
		return out, fmt.Errorf("снимок не совпадает с выбранными записями")
	}
	type record struct {
		data   []byte
		state  draftproposal.State
		header draftmeta.Header
	}
	records := map[string]record{}
	prior := map[string]draftproposal.State{}
	allRepeated := true
	for _, snap := range request.Snapshots {
		data, err := os.ReadFile(draftPath(root, snap.Source))
		if err != nil {
			return out, err
		}
		state, err := draftproposal.Load(root, snap.Source, data)
		if err != nil {
			return out, err
		}
		header, err := draftmeta.Parse(data)
		if err != nil {
			return out, err
		}
		records[snap.Source] = record{data, state, header}
		prior[snap.Source] = copyState(state)
		for _, d := range decisions[snap.Source] {
			matched := false
			for _, r := range state.Receipts {
				if r.Key == out.Key && r.Proposal == d.Proposal && r.Revision == d.Revision {
					out.Results = append(out.Results, r)
					matched = true
					break
				}
			}
			if !matched {
				allRepeated = false
			}
		}
	}
	if allRepeated {
		sortReceipts(out.Results)
		out.Repeated = true
		return out, nil
	}
	if requireRepeated {
		return out, fmt.Errorf("подтверждённый разбор изменился до публикации")
	}
	out.Results = nil
	for _, snap := range request.Snapshots {
		rec := records[snap.Source]
		effective, reason := resolvePrepared(root, snap.Source, rec.data, rec.state)
		if reason != "" {
			return out, fmt.Errorf("%s: %s", snap.Source, reason)
		}
		rec.state = effective
		records[snap.Source] = rec
		if snap.Revision != 0 && snap.Revision != rec.state.PackRevision {
			return out, fmt.Errorf("%s: редакция разбора изменилась", snap.Source)
		}
		pending := 0
		for _, p := range rec.state.Proposals {
			if p.Status == "" {
				pending++
			}
		}
		if len(decisions[snap.Source]) != pending {
			return out, fmt.Errorf("%s: подтвердите весь разбор целиком", snap.Source)
		}
		for _, d := range decisions[snap.Source] {
			if d.Action != "accept" {
				return out, fmt.Errorf("%s: подтвердите весь разбор целиком; отказ обсудите в чате", snap.Source)
			}
		}
	}
	for _, d := range request.Decisions {
		if d.Action == "accept" {
			if err := boardGuard(root, "draft prepared confirm"); err != nil {
				return out, err
			}
			break
		}
	}
	for _, snap := range request.Snapshots {
		rec := records[snap.Source]
		basis, err := projectionBasis(root, project, rec.data, prior[snap.Source])
		if err != nil {
			return out, err
		}
		matches, err := preparedBasisMatches(project, snap.Source, basis, snap.Digest)
		if err != nil {
			return out, err
		}
		if !matches {
			return out, fmt.Errorf("%s: показанный снимок устарел", snap.Source)
		}
		for _, d := range decisions[snap.Source] {
			found := false
			for _, p := range rec.state.Proposals {
				if p.ID == d.Proposal {
					found = true
					if p.Status != "" || p.Revision != d.Revision {
						return out, fmt.Errorf("%s: решение уже принято или редакция изменилась", p.ID)
					}
					break
				}
			}
			if !found {
				return out, fmt.Errorf("%s: задача %s не найдена", snap.Source, d.Proposal)
			}
		}
	}
	// Состояние до применения решений: финальная сверка снимка обязана
	// смотреть на тот же исходник, что видел спрашиваемый, а не на уже
	// изменённое нами состояние с квитками и статусами.
	staged, err := newStagingBoard(root)
	if err != nil {
		return out, err
	}
	defer func() {
		if err := staged.Close(); err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("не удалось удалить временную копию доски: %w", err))
		}
	}()
	set, err := draftTypeSet(project)
	if err != nil {
		return out, err
	}
	sourcePaths := map[string]bool{}
	for _, snap := range request.Snapshots {
		rec := records[snap.Source]
		stageSource := draftPath(staged.root, snap.Source)
		data, err := os.ReadFile(stageSource)
		if err != nil || !bytes.Equal(data, rec.data) {
			return out, fmt.Errorf("%s: исходник изменился при подготовке", snap.Source)
		}
		def, ok := set.Types[rec.header.Type]
		if !ok {
			return out, fmt.Errorf("тип %s не найден", rec.header.Type)
		}
		var selected []string
		for _, d := range decisions[snap.Source] {
			if d.Action == "accept" {
				selected = append(selected, d.Proposal)
			}
		}
		receipts, err := staged.planProposals(snap.Source, rec.header, def, rec.state, selected)
		if err != nil {
			return out, err
		}
		byID := map[string]draftproposal.Receipt{}
		for _, r := range receipts {
			r.Key = out.Key
			r.Source = snap.Source
			byID[r.Proposal] = r
		}
		for _, d := range decisions[snap.Source] {
			if d.Action == "reject" {
				byID[d.Proposal] = draftproposal.Receipt{Key: out.Key, Source: snap.Source, Proposal: d.Proposal, Revision: d.Revision, Result: "отклонено", Reason: strings.TrimSpace(d.Reason)}
			}
		}
		done := len(rec.state.Proposals) > 0
		for i := range rec.state.Proposals {
			p := &rec.state.Proposals[i]
			if r, ok := byID[p.ID]; ok {
				if r.Outcome == "" {
					r.Outcome = p.Outcome
				}
				p.Result = &r
				if r.Result == "отклонено" {
					p.Status = "rejected"
				} else {
					p.Status = "accepted"
				}
				rec.state.Receipts = append(rec.state.Receipts, r)
				out.Results = append(out.Results, r)
			}
			if p.Status == "" {
				done = false
			}
		}
		if done {
			rec.state.State = "history"
			rec.state.Receipts = append(rec.state.Receipts, draftproposal.Receipt{Key: out.Key, Source: snap.Source, Revision: rec.state.PackRevision, Outcome: "bundle", Result: "разбор подтверждён"})
		}
		// Состояние пишется в prepared-файл staging-дерева, а старый блок
		// срезается из записи материала, если он там ещё был.
		if err = draftproposal.SavePrepared(staged.root, snap.Source, rec.state); err != nil {
			return out, err
		}
		if material, had, merr := draftproposal.Material(rec.data); merr != nil {
			return out, merr
		} else if had {
			if err = os.WriteFile(stageSource, material, 0644); err != nil {
				return out, err
			}
		}
		sourcePaths[draftRel(snap.Source)] = true
	}
	out.Changes, err = staged.changes(sourcePaths)
	if err != nil {
		return out, err
	}
	for _, snap := range request.Snapshots {
		current, err := os.ReadFile(draftPath(root, snap.Source))
		if err != nil {
			return out, err
		}
		basis, err := projectionBasis(root, project, current, prior[snap.Source])
		if err != nil {
			return out, err
		}
		matches, err := preparedBasisMatches(project, snap.Source, basis, snap.Digest)
		if err != nil {
			return out, err
		}
		if !matches {
			return out, fmt.Errorf("%s: снимок изменился при подготовке", snap.Source)
		}
	}
	sortReceipts(out.Results)
	return out, nil
}

// copyState снимает копию состояния с глубоким переносом задач и квитков:
// карточки правятся на месте через срез, и мелкая копия делила бы массив
// с оригиналом.
func copyState(s draftproposal.State) draftproposal.State {
	out := s
	out.Proposals = append([]draftproposal.Proposal(nil), s.Proposals...)
	for i := range out.Proposals {
		if s.Proposals[i].Result != nil {
			r := *s.Proposals[i].Result
			out.Proposals[i].Result = &r
		}
		out.Proposals[i].After = append([]string(nil), s.Proposals[i].After...)
	}
	out.Receipts = append([]draftproposal.Receipt(nil), s.Receipts...)
	out.RetiredIDs = append([]string(nil), s.RetiredIDs...)
	return out
}

func sortReceipts(receipts []draftproposal.Receipt) {
	sort.Slice(receipts, func(i, j int) bool {
		if receipts[i].Source != receipts[j].Source {
			return receipts[i].Source < receipts[j].Source
		}
		return receipts[i].Proposal < receipts[j].Proposal
	})
}

type confirmationResult struct {
	Key         string                  `json:"key"`
	Results     []draftproposal.Receipt `json:"results"`
	Paths       []string                `json:"paths,omitempty"`
	Repeated    bool                    `json:"repeated"`
	Publication string                  `json:"publication,omitempty"`
}

func cmdDraftPreparedConfirm(root string, input []byte, opts CommitOpts) (resultText string, finalErr error) {
	if err := opts.validate(); err != nil {
		return "", err
	}
	var request draftproposal.ConfirmRequest
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&request); err != nil {
		return "", fmt.Errorf("неверное подтверждение: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", fmt.Errorf("лишние данные после подтверждения")
	}
	var destination string
	if opts.Msg != "" {
		destination = headBranch(root)
	}
	if opts.Push {
		if err := refreshRetryBranch(root, destination, request); err != nil {
			return "", err
		}
	}
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	plan, err := projectConfirmation(root, root, request, opts.requireRepeated)
	var pendingRevision string
	if err == nil && plan.Repeated && opts.Msg != "" {
		plan.Changes, pendingRevision, err = prepareConfirmationPublicationRetry(root, request, plan, opts, destination)
	}
	var cloudLocks []*draftmeta.CloudLock
	var targets []string
	if err == nil && !plan.Repeated {
		cloudLocks, targets, err = confirmationCloudLocks(root, lock.ServiceDir(), request)
	}
	if err == nil && len(targets) > 0 {
		lock, err = guardOutsideLock(root, lock, targets)
	}
	if err == nil && !plan.Repeated {
		err = lock.Apply(root, plan.Changes)
	}
	publication := ""
	if err == nil && (len(plan.Changes) > 0 || pendingRevision != "") && opts.Msg != "" {
		publication, err = lock.BeginPublication()
		if err != nil {
			err = fmt.Errorf("применено, публикация не начата: %w", err)
		}
	}
	for i := len(cloudLocks) - 1; i >= 0; i-- {
		cloudLocks[i].Close()
	}
	var closeErr error
	if lock != nil {
		closeErr = lock.Close()
	}
	if err != nil {
		return "", confirmationLockError(err, closeErr)
	}
	if publication != "" {
		defer func() {
			if err := drafttx.FinishPublication(root, publication); err != nil {
				if finalErr != nil {
					finalErr = fmt.Errorf("%w; журнал публикации не снят: %w", finalErr, err)
				} else {
					finalErr = fmt.Errorf("применено, журнал публикации не снят: %w", err)
				}
			}
		}()
	}
	if closeErr != nil {
		return "", fmt.Errorf("после обработки разбора не удалось закрыть замок: %w", closeErr)
	}
	result := confirmationResult{Key: plan.Key, Results: plan.Results, Repeated: plan.Repeated}
	if pendingRevision != "" {
		result.Publication, err = pushRecoveredBoard(root, destination, pendingRevision)
		if err != nil {
			return "", fmt.Errorf("коммит не отправлен: %w", err)
		}
	}
	for _, change := range plan.Changes {
		result.Paths = append(result.Paths, change.Path)
	}
	if len(result.Paths) > 0 {
		if !plan.Repeated && opts.Msg != "" {
			for _, snap := range request.Snapshots {
				rel := draftRel(snap.Source)
				if !slices.Contains(result.Paths, rel) {
					result.Paths = append(result.Paths, rel)
				}
			}
		}
		if plan.Repeated {
			var revision string
			revision, err = commitRepeatedAnswer(root, opts.Msg, destination, plan.Changes)
			if err == nil {
				result.Publication = ", коммит " + revision
				if opts.Push {
					var tail string
					tail, err = pushRecoveredBoard(root, destination, revision)
					result.Publication += tail
				}
			}
		} else {
			result.Publication, err = opts.apply(root, result.Paths)
		}
		if err != nil {
			return "", fmt.Errorf("применено, публикация не завершена: %w", err)
		}
	}
	return marshal(result)
}

func confirmationCloudLocks(root, serviceDir string, request draftproposal.ConfirmRequest) ([]*draftmeta.CloudLock, []string, error) {
	targets := map[string]bool{}
	for _, decision := range request.Decisions {
		if decision.Action != "accept" {
			continue
		}
		data, err := os.ReadFile(draftPath(root, decision.Source))
		if err != nil {
			return nil, nil, err
		}
		header, err := draftmeta.Parse(data)
		if err != nil {
			return nil, nil, err
		}

		state, err := draftproposal.Load(root, decision.Source, data)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range state.Proposals {
			if p.ID != decision.Proposal || p.Status != "" || p.Target == "" {
				continue
			}
			if header.Lock == "locked" && p.Outcome == "attach" {
				targets[p.Target] = true
			}
			if p.Outcome == "drop" || p.Outcome == "defer" {
				if active, err := preparedTargetActive(root, p.Target); err == nil && active {
					targets[p.Target] = true
				} else if err != nil {
					return nil, nil, err
				}
			}
		}
	}
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	sort.Strings(names)
	var locks []*draftmeta.CloudLock
	for _, name := range names {
		l, err := draftmeta.CloudExclusiveIn(serviceDir, name)
		if err != nil {
			if l != nil {
				l.Close()
			}
			for _, held := range locks {
				held.Close()
			}
			return nil, nil, err
		}
		locks = append(locks, l)
	}
	return locks, names, nil
}

var errConfirmationLockClose = errors.New("не удалось закрыть замок разбора")

func confirmationLockError(operation, closeErr error) error {
	if closeErr == nil {
		return operation
	}
	return errors.Join(operation, fmt.Errorf("%w: %w", errConfirmationLockClose, closeErr))
}
