package plannext

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/plans"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/trace"
)

// Назначение живёт под ключом этапа в фактах задачи. Work отличает
// повторную выдачу даже на той же редакции плана и том же дереве.
type assignment struct {
	Track, Role, Work, Parent, Profile string
	Start, End                         time.Time
	Before, Model                      string
	workerReply
}

// Исполнитель оставляет свой ответ отдельно от журнала плана. В связанном
// чате право менять план есть только у исходного потока даже в рабочем клоне.
type workerReply struct {
	Child, Turn, After, Outcome, Note string
}

func (a *assignment) replyPath() string {
	return filepath.Join(stage.Dir(stage.Home()), "codex-"+digest(a.Parent, a.Work)+".json")
}

func codexRole(step plans.Stage) string {
	if step.By != "субагент" {
		return ""
	}
	switch {
	case step.Trace == trace.StageWord(stage.Proof) && step.Agent == "proofread":
		return stage.Proof
	case step.Trace == trace.WordReview && strings.HasPrefix(step.Agent, "review-"):
		return stage.Review
	}
	return ""
}

// Карточка исключена из TreeSubject. Учитываем её авторские разделы,
// оставляя служебные отметки стенда и обкатки за пределами вычитки.
func (s *task) edition(role string) string {
	review := role == stage.Review
	paths := s.paths
	if !review && s.hasTaskTree {
		base, err := git(s.ctx.LogRoot, "merge-base", s.ctx.Main, s.ctx.Branch)
		if err != nil {
			return ""
		}
		paths, err = trace.ChangedWorkFiles(s.ctx.LogRoot, base)
		if err != nil {
			return ""
		}
	}
	texts, err := trace.ChangedTexts(s.ctx.LogRoot, s.id, paths, review)
	if err != nil {
		return ""
	}
	rows := strings.Split(s.ctx.Doc, "\n")
	mask, _ := taskform.FenceMask(rows)
	parts := []any{texts}
	skip := false
	for i, row := range rows {
		if !mask[i] && strings.HasPrefix(row, "## ") {
			skip = strings.HasPrefix(row, taskform.Stages) || strings.HasPrefix(row, taskform.Merged) ||
				strings.HasPrefix(row, taskform.Verification) || strings.HasPrefix(row, taskform.Review)
		}
		if !skip {
			parts = append(parts, row)
		}
	}
	if review {
		parts = append(parts, s.subject, taskform.SectionLines(s.docFor(taskform.Review), taskform.Review))
	}
	return digest(parts...)
}

func (s *task) assignedEvidence(step plans.Stage, a *assignment) outcome {
	retry := "Запросите новое поручение через agentctl plan dispatch " + s.id + " " + step.Key + "."
	if a.Track != s.track() || a.Role != codexRole(step) {
		return transition(Ready, "assignment_changed", "Сохранённое назначение этапа изменилось.", retry)
	}
	if a.End.IsZero() {
		resume := "Дождитесь ответа " + a.Work + " и выполните agentctl plan collect " + s.id + " " + step.Key + ". Если работа прервана, выполните agentctl plan cancel " + s.id + " " + step.Key + "."
		return transition(Waiting, "worker_running", "Этап «"+step.Title+"» поручен "+a.Work+".", resume)
	}
	if a.Outcome != "passed" {
		return transition(Ready, "worker_failed", "Этап остался открыт. "+a.Note, retry)
	}
	last, ok := s.latestStage(a.Role)
	if !ok || !last.Ended() || last.Work != a.Work || last.Session != a.Child || a.After == "" || s.edition(a.Role) != a.After {
		return transition(Ready, "worker_stale", "Изменился исполнитель, круг или проверенная редакция.", retry)
	}
	if a.Role == stage.Review {
		if err := s.review(); err != nil {
			return transition(Ready, "review_required", err.Error(), retry)
		}
	}
	return pass("worker_completed", "Исполнитель "+a.Child+" подтвердил этап. "+a.Note)
}

// CodexWork сохраняет решения координатора через plan facts и отделяет
// предварительный ответ исполнителя от зачтённого результата.
func CodexWork(root, id, key, action, result, note string) (string, error) {
	thread := os.Getenv("CODEX_THREAD_ID")
	if !threadID.MatchString(thread) {
		return "", fmt.Errorf("запустите команду в обычном чате Codex")
	}
	if action == "report" {
		s, err := load(root, id)
		if err != nil {
			return "", err
		}
		if s.fatal.state != "" || s.snapshot == nil || !s.hasTaskTree || s.subject == "" {
			return "", fmt.Errorf("план или дерево недоступны, сверьте agentctl plan next %s", id)
		}
		a := s.facts.Assignments[key]
		if a == nil || a.Track != s.track() {
			return "", fmt.Errorf("нет поручения на этом круге")
		}
		step, _ := s.snapshot.Current().Template.Stage(key)
		if codexRole(step) != a.Role || s.section != "in-progress" && s.section != "check" {
			return "", fmt.Errorf("роль или статус задачи изменились")
		}
		return s.reportWork(a, thread, result, note)
	}
	var reply string
	err := update(root, id, func(s *task) error {
		step, ok := s.snapshot.Current().Template.Stage(key)
		role := codexRole(step)
		if !ok || role == "" || !s.hasTaskTree || s.subject == "" {
			return fmt.Errorf("нужен этап вычитки или ревью с назначенным субагентом в дереве задачи")
		}
		a := s.facts.Assignments[key]
		if action == "dispatch" {
			if a != nil && a.Track == s.track() && a.End.IsZero() {
				return fmt.Errorf("поручение %s ещё открыто. Сверьте agentctl plan next %s", a.Work, s.id)
			}
			d := s.evaluate()
			if d.StepKey == nil || *d.StepKey != key || d.State != Ready {
				return fmt.Errorf("этап не готов к выдаче: %s", d.Text())
			}
			if s.facts.Assignments == nil {
				s.facts.Assignments = make(map[string]*assignment)
			}
			a = &assignment{
				Track: s.track(), Role: role, Work: "dk" + strings.ToLower(rand.Text()[:16]),
				Parent: thread, Start: time.Now(), Before: s.edition(role), Profile: codexHome(),
			}
			if a.Before == "" {
				return fmt.Errorf("не удалось определить редакцию поручения")
			}
			s.facts.Assignments[key] = a
			reply = fmt.Sprintf("%s [%s] %s. Запустите отдельного исполнителя %s без истории с task_name %s в %s. "+
				"Исполнитель вызывает agentctl plan report %s %s --outcome passed|failed --note <итог> и возвращает точную строку вывода. "+
				"Дождитесь ответа и выполните agentctl plan collect %s %s.", s.id, key, role, step.Agent, a.Work, s.ctx.LogRoot, s.id, key, s.id, key)
			return nil
		}
		if a == nil || a.Track != s.track() || role != a.Role {
			return fmt.Errorf("нет актуального поручения, сверьте agentctl plan next %s", s.id)
		}
		if thread != a.Parent {
			return fmt.Errorf("результат принимает только выдавший поручение чат")
		}
		if !a.End.IsZero() {
			if action == "collect" && a.Child != "" && a.Outcome != "cancelled" {
				reply = s.evaluate().Text()
				return nil
			}
			return fmt.Errorf("поручение уже закрыто")
		}
		switch action {
		case "cancel":
			a.End, a.Outcome, a.Note = time.Now(), "cancelled", "Поручение отменено."
		case "collect":
			data, err := os.ReadFile(a.replyPath())
			if err != nil {
				return fmt.Errorf("нет отчёта отдельного исполнителя %s. Дождитесь его или отмените прерванное поручение", a.Work)
			}
			var r workerReply
			if err := json.Unmarshal(data, &r); err != nil {
				return err
			}
			if r.Outcome != "passed" && r.Outcome != "failed" {
				return fmt.Errorf("исполнитель не сообщил исход")
			}
			a.workerReply = r
			if err := a.finish(); err != nil {
				return err
			}
			if a.Outcome == "passed" {
				if s.edition(role) != a.After {
					return fmt.Errorf("редакция изменилась после отчёта, отмените поручение и повторите этап")
				}
				if role == stage.Review {
					if err := s.validateReview(false); err != nil {
						return err
					}
				}
			}
			if err := s.recordWork(a); err != nil {
				return err
			}
		default:
			return fmt.Errorf("неизвестное действие с поручением")
		}
		reply = s.evaluate().Text()
		return nil
	})
	return reply, err
}

func (s *task) reportWork(a *assignment, thread, result, note string) (string, error) {
	if err := s.checkReport(a, thread, result, note); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(a.replyPath()), 0700); err != nil {
		return "", err
	}
	data, err := json.Marshal(a.workerReply)
	if err != nil {
		return "", err
	}
	// Ответ становится видим целиком и только один раз. До публикации файла
	// исполнитель может повторить запись после сбоя.
	tmp, err := os.CreateTemp(filepath.Dir(a.replyPath()), ".codex-*")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	defer os.Remove(path)
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := drafttx.WriteLocal(path, data); err != nil {
		return "", err
	}
	if err := os.Link(path, a.replyPath()); err != nil {
		return "", fmt.Errorf("не удалось сохранить ответ исполнителя: %w", err)
	}
	return a.response(), nil
}

func (s *task) checkReport(a *assignment, thread, result, note string) error {
	if a.Child != "" || !a.End.IsZero() {
		return fmt.Errorf("поручение уже получило ответ или отменено")
	}
	if (result != "passed" && result != "failed") || strings.TrimSpace(note) == "" || strings.ContainsAny(note, "\r\n") {
		return fmt.Errorf("нужны исход passed либо failed и непустой итог одной строкой")
	}
	turn, err := readTurn(thread, a)
	if err != nil {
		return err
	}
	if turn.Answer != "" {
		return fmt.Errorf("ход уже закрыт")
	}
	lines, pending := s.stageSources()
	for _, author := range stage.CircleAuthors(lines, pending) {
		if author.Session == thread {
			return fmt.Errorf("исполнитель участвовал в разработке")
		}
	}
	after := s.edition(a.Role)
	if after == "" {
		return fmt.Errorf("не удалось определить проверенную редакцию")
	}
	if a.Role == stage.Review && result == "passed" {
		if a.Before == after {
			return fmt.Errorf("в этом круге нет свежего вердикта, обновите ревью и аудит")
		}
		if err := s.validateReview(false); err != nil {
			return err
		}
	}
	a.workerReply = workerReply{thread, turn.ID, after, result, strings.TrimSpace(note)}
	return nil
}

func (a *assignment) response() string {
	return fmt.Sprintf("%s %s %s %s %s", a.Work, a.Child, a.Outcome, a.After, a.Note)
}

func (s *task) recordWork(a *assignment) error {
	last, found := s.latestStage(a.Role)
	if found && last.Session == a.Child && last.Ended() &&
		(last.Work == a.Work || strings.HasPrefix(last.Note, "поручение "+a.Work+", ")) {
		return nil
	}
	if found && last.Start.After(a.Start) {
		return fmt.Errorf("начался другой круг работы")
	}
	item := stage.Stage{
		Kind: a.Role, Session: a.Child, Work: a.Work, Start: a.Start, End: a.End,
		Note: "субагент " + a.Model + " по определению Codex, " + a.Outcome + ", " + a.Note,
	}
	if a.Outcome != "passed" {
		item.Note = "поручение " + a.Work + ", " + item.Note
		item.Work = ""
	}
	return stage.PutLocked(stage.Home(), s.root, s.id, item)
}
