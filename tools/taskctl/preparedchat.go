package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/dronrider/devkit/internal/chat"
	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/draftproposal"
	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/stage"
)

type preparedChatAnswer struct {
	Tree      string                   `json:"tree"`
	Snapshots []draftproposal.Snapshot `json:"snapshots"`
	Decisions []draftproposal.Decision `json:"decisions"`
}

// preparedQuestionShape собирает короткий вид вопроса согласования (DK-1469,
// решение 4): реплика агента, строка-ссылка на каждую задачу и опция
// подтверждения. Тела задач остаются в prepared-файле, чат их не носит.
func preparedQuestionShape(tree string, shown chat.PreparedQuestion) (string, []chat.Option) {
	project := filepath.Base(tree)
	text := "Подготовил заключение разбора и задачи. Согласуй весь результат."
	var options []chat.Option
	for _, s := range shown.Sources {
		options = append(options, chat.Option{Label: "Подтвердить разбор " + s.Source, Recommended: true})
		text += fmt.Sprintf("\n\nЗаключение %s: #%s/draft/%s", s.Source, project, s.Source)
		if s.Conclusion != "" {
			text += "\n\n" + s.Conclusion
		}
		for _, p := range s.Proposals {
			if p.Outcome != "add" || strings.Contains(s.Conclusion, "### Состав разбора") {
				continue
			}
			title := p.Title
			if title == "" {
				title = p.ID
			}
			text += fmt.Sprintf("\n\n%s: #%s/draft/%s/prepared/%s", title, project, s.Source, p.ID)
		}
	}
	return text, options
}

func preparedChatQuestion(root, anchor string, also []string) (chat.Question, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return chat.Question{}, err
	}
	root = filepath.Clean(root)
	ids := append([]string{anchor}, also...)
	shown := chat.PreparedQuestion{Version: 1, Tree: root, Anchor: anchor}
	seen := map[string]bool{}
	for _, id := range ids {
		if !idRe.MatchString(id) || seen[id] {
			return chat.Question{}, fmt.Errorf("неверный или повторный ID %s", id)
		}
		seen[id] = true
		raw, err := cmdDraftPrepared(root, id)
		if err != nil {
			return chat.Question{}, err
		}
		var view preparedView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			return chat.Question{}, err
		}
		if !view.Ready {
			return chat.Question{}, fmt.Errorf("%s: %s", id, view.Reason)
		}
		s := chat.PreparedSource{Source: id, Basis: view.Basis, Revision: view.State.PackRevision, Conclusion: view.Conclusion}
		for _, p := range view.State.Proposals {
			if p.Status == "" {
				p.Text = ""
				s.Proposals = append(s.Proposals, p)
			}
		}
		if len(s.Proposals) == 0 {
			return chat.Question{}, fmt.Errorf("%s: нет неподтверждённых задач", id)
		}
		shown.Sources = append(shown.Sources, s)
	}
	if err := shown.Validate(); err != nil {
		return chat.Question{}, err
	}
	text, options := preparedQuestionShape(root, shown)
	return chat.Question{Text: text, Multi: true, Options: options, Prepared: &shown}, nil
}

func cmdPreparedChatAsk(root, anchor string, also []string, d askDeps, env func(string) string) (string, error) {
	if raw := env("DEVKIT_CHAT_PROJECTS"); AskPanel(env) && raw != "" {
		var projects []string
		if err := json.Unmarshal([]byte(raw), &projects); err != nil {
			return "", err
		}
		main, err := os.Stat(stage.MainRoot(root))
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(projects, func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && os.SameFile(main, info)
		}) {
			return "", fmt.Errorf("дашборд не видит %s. Сверьте исходник и разбор в проекте панели, повторите prepared ask из него. Проекты: %s", root, strings.Join(projects, ", "))
		}
	}
	// Этот JSON уезжает спрашивающему агенту. Каждый показанный источник
	// держится под тем же резервированием, что и клиент облака, включая
	// основное дерево.
	var locks []*draftmeta.CloudLock
	defer func() {
		for _, lock := range locks {
			lock.Close()
		}
	}()
	roots := []string{root}
	if main := stage.MainRoot(root); main != root {
		roots = append(roots, main)
	}
	ids := append([]string{anchor}, also...)
	for _, tree := range roots {
		for _, id := range ids {
			lock, err := draftmeta.CloudShared(tree, id)
			if err != nil {
				return "", err
			}
			locks = append(locks, lock)
		}
	}
	for _, tree := range roots {
		for _, id := range ids {
			if err := draftmeta.GuardRecord(tree, id); err != nil {
				return "", err
			}
		}
	}
	q, err := preparedChatQuestion(root, anchor, also)
	if err != nil {
		return "", err
	}
	if _, err = runAsk(root, AskParams{ID: anchor, Draft: true, Pack: []chat.Question{q}, Quiet: true}, d, env); err != nil {
		return "", err
	}
	delivery := "text"
	if AskPanel(env) {
		delivery = "panel"
	} else if headlessSign(env) == "" {
		delivery = "dialog"
	}
	data, err := json.Marshal(struct {
		chat.Question
		Delivery string `json:"delivery"`
	}{q, delivery})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func parsePreparedChatAnswer(input []byte) (preparedChatAnswer, error) {
	var a preparedChatAnswer
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return a, fmt.Errorf("лишние данные ответа")
	}
	return a, nil
}

// shownPrepared достаёт из признака ожидания показанный вопрос согласования:
// до миграции ask-файлы несут прежнее поле proposal, миграция переписывает их
// на prepared.
func shownPrepared(ask chat.Ask) *chat.PreparedQuestion {
	var shown *chat.PreparedQuestion
	for _, q := range ask.Questions {
		if q.Prepared == nil && q.Proposal == nil {
			continue
		}
		if shown != nil || q.Scenario != nil {
			return nil
		}
		if q.Prepared != nil {
			shown = q.Prepared
		} else {
			shown = q.Proposal
		}
	}
	return shown
}

func cmdPreparedChatAnswer(root, anchor string, input []byte, opts CommitOpts) (string, error) {
	a, err := parsePreparedChatAnswer(input)
	if err != nil {
		return "", err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root = filepath.Clean(root)
	if !idRe.MatchString(anchor) || a.Tree != root {
		return "", fmt.Errorf("неверное дерево или адрес вопроса")
	}
	req := draftproposal.ConfirmRequest{Snapshots: a.Snapshots, Decisions: a.Decisions}
	if opts.originalDraftPath != "" && opts.Msg == "" {
		return "", fmt.Errorf("--original-draft требует -m")
	}
	if err := opts.validate(); err != nil {
		return "", err
	}
	if opts.Msg != "" {
		if out, found, repeatErr := recoverPreparedAnswer(root, anchor, req, opts); found {
			return out, repeatErr
		} else if opts.originalDraftPath != "" {
			return "", fmt.Errorf("проверка квитанции для --original-draft: %w", repeatErr)
		}
	}

	ask, ok := chat.ReadAsk(chat.AskPath(stage.MainRoot(root), chat.TaskName(anchor)))
	if ok {
		shown := shownPrepared(ask)
		if ask.Task != anchor || shown == nil || shown.Anchor != anchor {
			out, _, err := recoverPreparedAnswer(root, anchor, req, opts)
			return out, err
		}
		if err := chat.CheckPreparedAnswer(*shown, root, req); err != nil {
			if repeated, found, retryErr := recoverPreparedAnswer(root, anchor, req, opts); found {
				return repeated, retryErr
			}
			return "", err
		}
		// A generic Ask may contain a forged task. Verify the displayed fields
		// against the saved source without replacing the displayed snapshot.
		if repeated, found, err := recoverPreparedAnswer(root, anchor, req, opts); found {
			return repeated, err
		}
		if err := checkPreparedChatShown(root, *shown); err != nil {
			if repeated, found, retryErr := recoverPreparedAnswer(root, anchor, req, opts); found {
				return repeated, retryErr
			}
			return "", err
		}
		data, err := json.Marshal(req)
		if err != nil {
			return "", err
		}
		out, err := cmdDraftPreparedConfirm(root, data, opts)
		if err != nil {
			return "", err
		}
		return dropAnswerAsk(root, anchor, ask, out)
	}
	out, _, err := recoverPreparedAnswer(root, anchor, req, opts)
	return out, err
}

// With -m, every recovered receipt follows the same publication path,
// including a confirmation that completes concurrently with this answer.
func recoverPreparedAnswer(root, anchor string, req draftproposal.ConfirmRequest, opts CommitOpts) (string, bool, error) {
	out, err := preparedChatRepeated(root, req)
	if err != nil {
		return "", errors.Is(err, errConfirmationLockClose), err
	}
	if opts.Msg == "" {
		return out, true, nil
	}
	if !slices.ContainsFunc(req.Snapshots, func(s draftproposal.Snapshot) bool { return s.Source == anchor }) {
		return "", true, fmt.Errorf("адрес вопроса не входит в разбор")
	}
	data, err := json.Marshal(req)
	if err != nil {
		return "", true, err
	}
	opts.requireRepeated = true
	out, err = cmdDraftPreparedConfirm(root, data, opts)
	return out, true, err
}

type preparedChatAnswerResult struct {
	confirmationResult
	AskDropped bool   `json:"askDropped"`
	AskNote    string `json:"askNote,omitempty"`
}

// dropAnswerAsk гасит признак ожидания после применённого подтверждения
// тем же ask, что прочитан в начале ответа: заменённый тем временем вопрос
// DropAskIf не трогает (DK-1469). Подтверждение главное, поэтому провал
// снятия едет полем AskNote и не роняет команду.
func dropAnswerAsk(root, anchor string, ask chat.Ask, out string) (string, error) {
	var result preparedChatAnswerResult
	if err := json.Unmarshal([]byte(out), &result.confirmationResult); err != nil {
		return out, nil
	}
	dropped, err := chat.DropAskIf(stage.MainRoot(root), chat.TaskName(anchor), ask)
	result.AskDropped = dropped
	if err != nil {
		result.AskNote = err.Error()
	} else if !dropped {
		result.AskNote = "признак изменён, вопрос оставлен"
	}
	return marshal(result)
}

func checkPreparedChatShown(root string, shown chat.PreparedQuestion) error {
	for _, source := range shown.Sources {
		record, state, err := readPrepared(root, source.Source)
		if err != nil {
			return err
		}
		basis, err := preparedBasis(root, record, state)
		if err != nil {
			return err
		}
		matches, err := preparedBasisMatches(root, source.Source, basis, source.Basis)
		if err != nil {
			return err
		}

		compared := state
		compared.Proposals = append([]draftproposal.Proposal(nil), state.Proposals...)
		var cards []draftproposal.Proposal
		for i, p := range compared.Proposals {
			if p.Status == "" {
				p.Text = ""
				if matches && basis != source.Basis {
					for _, old := range source.Proposals {
						if old.ID == p.ID && old.BoardID == "" {
							p.BoardID = ""
							compared.Proposals[i].BoardID = ""
						}
					}
				}
				cards = append(cards, p)
			}
		}
		if !matches || !reflect.DeepEqual(cards, source.Proposals) {
			return fmt.Errorf("%s: показанные задачи изменились", source.Source)
		}
		if source.Conclusion != "" || state.Conclusion != "" {
			conclusion, err := preparedConclusion(root, source.Source, compared)
			if err != nil {
				return err
			}
			if source.Conclusion != conclusion {
				// Старое представление допустимо только после проверки тех же входов
				// и нормализации номера по служебному переходу adopt.
				legacy, err := preparedLegacyConclusion(root, source.Source, compared)
				if err != nil {
					return err
				}
				if source.Conclusion != legacy {
					return fmt.Errorf("%s: показанное заключение изменилось", source.Source)
				}
			}
		}
	}
	return nil
}

func cmdPreparedChatCheck(root, anchor string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root = filepath.Clean(root)
	ask, ok := chat.ReadAsk(chat.AskPath(stage.MainRoot(root), chat.TaskName(anchor)))
	shown := shownPrepared(ask)
	if !ok || ask.Task != anchor || shown == nil || shown.Anchor != anchor || shown.Tree != root || shown.Validate() != nil {
		return "", fmt.Errorf("нет показанного вопроса согласования")
	}
	for _, source := range shown.Sources {
		if err := draftmeta.GuardRecord(root, source.Source); err != nil {
			return "", err
		}
	}
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	for _, source := range shown.Sources {
		record, state, err := readPrepared(root, source.Source)
		if err != nil {
			return "", err
		}
		view, err := preparedViewOf(root, source.Source, record, state)
		if err != nil {
			return "", err
		}
		if !view.Ready || source.Revision == 0 || view.State.PackRevision != source.Revision {
			return "", fmt.Errorf("%s: показанный разбор не готов или изменился", source.Source)
		}
	}
	if err := checkPreparedChatShown(root, *shown); err != nil {
		return "", err
	}
	return marshal(shown)
}

func cmdPreparedChatReplay(root, anchor string, input []byte) (string, error) {
	a, err := parsePreparedChatAnswer(input)
	if err != nil {
		return "", err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root = filepath.Clean(root)
	if !idRe.MatchString(anchor) || a.Tree != root {
		return "", fmt.Errorf("неверное дерево или адрес вопроса")
	}
	return preparedChatRepeated(root, draftproposal.ConfirmRequest{Snapshots: a.Snapshots, Decisions: a.Decisions})
}

// This check only reads receipts. With -m, recoverPreparedAnswer handles publication separately.
func preparedChatRepeated(root string, req draftproposal.ConfirmRequest) (result string, finalErr error) {
	if len(req.Decisions) == 0 || len(req.Snapshots) == 0 {
		return "", fmt.Errorf("показанный вопрос не найден")
	}
	sort.Slice(req.Snapshots, func(i, j int) bool { return req.Snapshots[i].Source < req.Snapshots[j].Source })
	sort.Slice(req.Decisions, func(i, j int) bool {
		a, b := req.Decisions[i], req.Decisions[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Proposal < b.Proposal
	})
	snaps := map[string]bool{}
	used := map[string]bool{}
	seen := map[string]bool{}
	for _, s := range req.Snapshots {
		if !idRe.MatchString(s.Source) || s.Digest == "" || snaps[s.Source] {
			return "", fmt.Errorf("неверный снимок")
		}
		snaps[s.Source] = true
	}
	for _, d := range req.Decisions {
		key := d.Source + "\x00" + d.Proposal
		if !snaps[d.Source] || d.Proposal == "" || d.Revision < 1 || seen[key] || (d.Action != "accept" && d.Action != "reject") || (d.Action == "reject" && strings.TrimSpace(d.Reason) == "") {
			return "", fmt.Errorf("неверное решение")
		}
		seen[key] = true
		used[d.Source] = true
	}
	if len(used) != len(snaps) {
		return "", fmt.Errorf("лишний снимок")
	}
	b, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	key := draftproposal.Digest(b)
	lock, err := drafttx.Acquire(root)
	if err != nil {
		return "", err
	}
	defer func() { finalErr = confirmationLockError(finalErr, lock.Close()) }()
	var results []draftproposal.Receipt
	for _, d := range req.Decisions {
		_, state, err := readPrepared(root, d.Source)
		if err != nil {
			return "", err
		}
		found := false
		for _, receipt := range state.Receipts {
			if receipt.Key == key && receipt.Source == d.Source && receipt.Proposal == d.Proposal && receipt.Revision == d.Revision {
				results = append(results, receipt)
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("показанный вопрос не найден, повтор не подтверждён")
		}
	}
	sortReceipts(results)
	return marshal(confirmationResult{Key: key, Results: results, Repeated: true})
}
