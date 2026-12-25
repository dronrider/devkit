package publication

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/deployconf"
)

type Options struct {
	Renew       bool
	Autonomous  bool
	BoardSync   bool
	ExpectedSHA string
	Validate    func(*Snapshot, Destination) error
	// ValidateCurrent checks an already observed composition before a caller
	// resumes follow-up work. There is no outgoing range or transport in this case.
	ValidateCurrent func(*Record, Destination) error
}

type Result struct {
	Deferred bool
	Record   *Record
	Request  *Request
	Message  string
}

// Publish serializes publications within a repository. The exact lease also
// protects against another clone advancing the branch during the send.
func Publish(root, ref string, opts Options) (Result, error) {
	if !Protected(ref) {
		return Result{}, fmt.Errorf("неизвестная ветка публикации %s", ref)
	}
	dir, unlock, err := lock(root)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if opts.BoardSync {
		cfg, err := deployconf.Load(root)
		if err != nil {
			return Result{}, err
		}
		opts.Autonomous = cfg.Autonomous
	}
	target, err := destination(root)
	if err != nil {
		return Result{}, err
	}
	conn, err := makeEndpoint(root, target)
	if err != nil {
		return Result{}, err
	}
	base, err := conn.tip(root, ref)
	if err != nil {
		return Result{}, err
	}
	tip, err := git(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return Result{}, err
	}
	if opts.ExpectedSHA != "" && tip != opts.ExpectedSHA {
		return Result{}, fmt.Errorf("локальная ветка изменилась после выбора состава")
	}
	if tip != base {
		if err := conn.restoreHistory(root, ref); err != nil {
			return Result{}, err
		}
	}
	if err := conn.fetchMissing(root, ref, base); err != nil {
		return Result{}, err
	}
	rec, err := reconcile(root, dir, conn.key, ref, base)
	if err != nil {
		return Result{}, err
	}
	if tip == base {
		if opts.ValidateCurrent != nil {
			if err := opts.ValidateCurrent(rec, Destination{root: root, target: target, endpoint: conn}); err != nil {
				return Result{}, err
			}
		}
		refreshTracking(root, target, ref, base)
		return Result{Record: rec, Message: "локальная ветка и origin совпадают, пушить нечего"}, nil
	}
	shas, kind, err := outgoing(root, base, tip)
	if err != nil {
		return Result{}, err
	}
	project, err := projectKey(root)
	if err != nil {
		return Result{}, err
	}
	s := Snapshot{ProjectKey: project, RemoteKey: key(target), Ref: ref,
		BaseSHA: base, PublishedSHA: tip, Commits: shas, Kind: kind}
	if opts.Validate != nil && kind == Mixed {
		if err := opts.Validate(&s, Destination{root: root, target: target, endpoint: conn}); err != nil {
			return Result{}, err
		}
	}
	request, err := read[Request](filepath.Join(dir, requestName))
	if err != nil {
		return Result{}, err
	}
	if request != nil {
		if err := checkWriter(root, request.Tasks); err != nil {
			return Result{}, err
		}
	}
	if err := checkWriter(root, s.Tasks); err != nil {
		return Result{}, err
	}
	if opts.Renew {
		if request == nil || request.Answer != "no" || !request.Snapshot.same(s) {
			return Result{}, fmt.Errorf("возобновление нужно для отклонённого запроса на тот же состав; иначе повторите shipctl push")
		}
		request.Invalidated = true
	}
	if kind == Mixed && (request != nil || !opts.Autonomous) {
		if request == nil || request.Invalidated || !request.Snapshot.same(s) {
			id, err := newID()
			if err != nil {
				return Result{}, err
			}
			request = &Request{ID: id, Snapshot: s, Text: questionText(root, s)}
			if err := write(dir, requestName, request); err != nil {
				return Result{}, err
			}
		}
		if request.Answer != "yes" {
			text := request.Text + "\nЗапрос " + request.ID
			if request.Answer == "no" {
				text = "Публикация этого состава отклонена. Для нового запроса вызовите shipctl push --renew.\n" + text
			}
			return Result{Request: request, Message: text}, nil
		}
	}
	if kind == Mixed && opts.BoardSync {
		return Result{Deferred: true, Message: "коммит доски сохранён локально, в исходящем диапазоне есть код; продолжить через shipctl push"}, nil
	}
	// The mutable ref and configuration are checked again after inspecting the
	// range. The send itself uses the two literal revisions and the chosen URL.
	current, err := git(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil || current != tip {
		return Result{}, fmt.Errorf("локальный состав изменился, повторить shipctl push")
	}
	currentTarget, err := destination(root)
	if err != nil || currentTarget != target {
		return Result{}, fmt.Errorf("назначение origin изменилось, повторить shipctl push")
	}
	return send(root, dir, target, conn, s)
}

func questionText(root string, s Snapshot) string {
	name := strings.TrimPrefix(s.Ref, "refs/heads/")
	var ids []string
	for _, task := range s.Tasks {
		ids = append(ids, task.ID)
	}
	// A board synchronization may be the first path that notices the range.
	// Keep the full list and subjects even when that caller has no task index.
	commits, err := git(root, "log", "--reverse", "--format=%H %s", s.BaseSHA+".."+s.PublishedSHA)
	if err != nil {
		commits = strings.Join(s.Commits, "\n")
	}
	text := fmt.Sprintf("Опубликовать %s в origin/%s?\nОснование %s\nВерсия %s",
		filepath.Base(root), name, s.BaseSHA, s.PublishedSHA)
	if len(ids) != 0 {
		text += "\nЗадачи " + strings.Join(ids, ", ")
	}
	return text + "\nКоммиты\n" + commits
}

var ErrExplicitDecision = errors.New("нужен ID запроса и явное решение yes или no")

// AddressedReply parses a decision that quotes the code printed with a chat notice.
func AddressedReply(text string) (decision, code string) {
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return "", ""
	}
	switch strings.ToLower(fields[0]) {
	case "yes", "да":
		decision = "yes"
	case "no", "нет":
		decision = "no"
	default:
		return "", ""
	}
	code = strings.ToUpper(fields[1])
	if len(code) != 12 || strings.IndexFunc(code, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	}) >= 0 {
		return "", ""
	}
	return decision, code
}

// Reply records a decision for the current snapshot. The caller verifies
// who supplied the answer. A later Publish checks the remote again.
func Reply(root, id, messageID, answer string) error {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "yes", "да":
		answer = "yes"
	case "no", "нет":
		answer = "no"
	}
	if id == "" || messageID == "" || (answer != "yes" && answer != "no") {
		return ErrExplicitDecision
	}
	dir, unlock, err := lock(root)
	if err != nil {
		return err
	}
	defer unlock()
	request, err := read[Request](filepath.Join(dir, requestName))
	if err != nil {
		return err
	}
	if request == nil || request.Invalidated || request.ID != id {
		return fmt.Errorf("ответ относится к прежнему составу публикации")
	}
	if err := checkWriter(root, request.Tasks); err != nil {
		return err
	}
	if !request.Matches(root) {
		return fmt.Errorf("состав публикации изменился, повторить shipctl push для нового запроса")
	}
	if request.MessageID == messageID && request.Answer == answer {
		return nil
	}
	if request.Answer != "" {
		return fmt.Errorf("по этому запросу решение уже записано")
	}
	request.MessageID, request.Answer = messageID, answer
	return write(dir, requestName, request)
}

func send(root, dir, target string, conn endpoint, s Snapshot) (Result, error) {
	attempts, err := records(dir)
	if err != nil {
		return Result{}, err
	}
	var record Record
	for _, r := range attempts {
		if r.State == "attempting" && r.Snapshot.same(s) {
			record = r
			break
		}
	}
	if record.ID == "" {
		id, err := newID()
		if err != nil {
			return Result{}, err
		}
		record = Record{Version: 1, ID: id, State: "attempting", Snapshot: s}
		if err := write(dir, record.ID+".json", record); err != nil {
			return Result{}, err
		}
	}
	sender, err := sendingLock(dir, record.ID)
	if err != nil {
		return Result{}, err
	}
	pushErr := conn.push(root, record)
	sender.Close()
	observed, observeErr := conn.tip(root, s.Ref)
	if observeErr != nil {
		return Result{}, fmt.Errorf("исход публикации %s требует сверки: %w", record.ID, observeErr)
	}
	if err := conn.fetchMissing(root, s.Ref, observed); err != nil {
		return Result{}, err
	}
	if _, err := reconcile(root, dir, conn.key, s.Ref, observed); err != nil {
		return Result{}, err
	}
	confirmed, err := readRecord(dir, record.ID)
	if err != nil {
		return Result{}, err
	}
	if confirmed != nil && confirmed.State == "confirmed" {
		refreshTracking(root, target, s.Ref, observed)
		return Result{Record: confirmed, Message: fmt.Sprintf("origin/%s принял %s",
			strings.TrimPrefix(s.Ref, "refs/heads/"), s.PublishedSHA)}, nil
	}
	if pushErr != nil && observed == s.BaseSHA {
		return Result{}, fmt.Errorf("публикация %s не принята: %s", record.ID,
			strings.ReplaceAll(pushErr.Error(), target, "origin"))
	}
	request, err := read[Request](filepath.Join(dir, requestName))
	if err != nil {
		return Result{}, err
	}
	if request != nil && request.Snapshot.same(s) {
		request.Invalidated = true
		if err := write(dir, requestName, request); err != nil {
			return Result{}, err
		}
	}
	return Result{}, fmt.Errorf("origin изменился, состав публикации нужно сверить заново")
}

func reconcile(root, dir, remoteKey, ref, observed string) (*Record, error) {
	attempts, err := records(dir)
	if err != nil {
		return nil, err
	}
	var found *Record
	for _, record := range attempts {
		if record.RemoteKey != remoteKey || record.Ref != ref {
			continue
		}
		if record.State == "attempting" {
			if _, err := git(root, "merge-base", "--is-ancestor", record.PublishedSHA, observed); err != nil {
				continue
			}
			now := time.Now().UTC()
			record.State, record.ObservedSHA = "confirmed", observed
			record.ConfirmedBy, record.ConfirmedAt = "remote_observation", &now
			if err := write(dir, record.ID+".json", record); err != nil {
				return nil, err
			}
			request, err := read[Request](filepath.Join(dir, requestName))
			if err != nil {
				return nil, err
			}
			if request != nil && request.Snapshot.same(record.Snapshot) {
				if err := os.Remove(filepath.Join(dir, requestName)); err != nil {
					return nil, err
				}
			}
		}
		if record.PublishedSHA == observed || found == nil {
			found = &record
		}
	}
	return found, nil
}
