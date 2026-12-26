package plannext

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	ReviewTree                         string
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

func (a *assignment) removeReply() error {
	if err := os.Remove(a.replyPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("удалить временный отчёт поручения %s: %w", a.Work, err)
	}
	return nil
}

func acquireFactsReadLock(root, id string) (*os.File, error) {
	path, err := factPath(plans.BoardRoot(root), id)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("открыть замок исходного поручения: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH); err != nil {
		file.Close()
		return nil, fmt.Errorf("сверить замок исходного поручения: %w", err)
	}
	return file, nil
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
func (s *task) editionFingerprint(role string) (string, error) {
	review := role == stage.Review
	paths := s.paths
	if !review && s.hasTaskTree {
		base, err := git(s.ctx.LogRoot, "merge-base", s.ctx.Main, s.ctx.Branch)
		if err != nil {
			return "", fmt.Errorf("определить базу вычитки: %w", err)
		}
		paths, err = trace.ChangedWorkFiles(s.ctx.LogRoot, base)
		if err != nil {
			return "", fmt.Errorf("прочитать изменённые пути вычитки: %w", err)
		}
	}
	textsFingerprint, err := trace.ChangedTextsFingerprint(s.ctx.LogRoot, s.id, paths, review)
	if err != nil {
		return "", fmt.Errorf("прочитать содержание проверяемых текстов: %w", err)
	}
	rows := strings.Split(s.ctx.Doc, "\n")
	mask, _ := taskform.FenceMask(rows)
	parts := []any{textsFingerprint}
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
	return digest(parts...), nil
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
	if !ok || !last.Ended() || last.Work != a.Work || last.Session != a.Child || a.After == "" {
		return transition(Ready, "worker_stale", "Изменился исполнитель, круг или проверенная редакция.", retry)
	}
	edition, err := s.editionFingerprint(a.Role)
	if err != nil {
		return transition(Stopped, "worker_edition_unavailable", err.Error(), "Восстановите доступ к дереву и повторите agentctl plan next "+s.id+".")
	}
	if edition != a.After {
		return transition(Ready, "worker_stale", "Изменилась проверенная редакция.", retry)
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
		lock, err := acquireFactsReadLock(root, strings.ToUpper(strings.TrimSpace(id)))
		if err != nil {
			return "", err
		}
		defer lock.Close()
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
	var completed *assignment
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
			if a != nil {
				if err := a.removeReply(); err != nil {
					return err
				}
			}
			if s.facts.Assignments == nil {
				s.facts.Assignments = make(map[string]*assignment)
			}
			before, err := s.editionFingerprint(role)
			if err != nil {
				return err
			}
			a = &assignment{
				Track: s.track(), Role: role, Work: "dk" + strings.ToLower(rand.Text()[:16]),
				Parent: thread, Start: time.Now(), Before: before, Profile: codexHome(),
			}
			if role == stage.Review {
				a.ReviewTree = s.subject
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
			if action == "collect" && a.Child != "" && a.Outcome != "cancelled" || action == "cancel" && a.Outcome == "cancelled" {
				completed = a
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
			if os.IsNotExist(err) {
				return fmt.Errorf("нет отчёта отдельного исполнителя %s. Дождитесь его или отмените прерванное поручение", a.Work)
			}
			if err != nil {
				return fmt.Errorf("не удалось прочитать отчёт исполнителя %s: %w", a.Work, err)
			}
			var r workerReply
			if err := json.Unmarshal(data, &r); err != nil {
				return fmt.Errorf("не удалось разобрать отчёт исполнителя %s: %w", a.Work, err)
			}
			if r.Outcome != "passed" && r.Outcome != "failed" {
				return fmt.Errorf("исполнитель не сообщил исход")
			}
			a.workerReply = r
			if err := a.finish(); err != nil {
				return err
			}
			if a.Outcome == "passed" {
				edition, err := s.editionFingerprint(role)
				if err != nil {
					return err
				}
				if edition != a.After {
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
		completed = a
		reply = s.evaluate().Text()
		return nil
	})
	if err == nil && completed != nil {
		if cleanupErr := completed.removeReply(); cleanupErr != nil {
			return reply + "\nИтог сохранён. " + cleanupErr.Error(), nil
		}
	}
	return reply, err
}

func (s *task) reportWork(a *assignment, thread, result, note string) (string, error) {
	report, err := s.prepareWorkerReply(a, thread, result, note)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(a.replyPath()), 0700); err != nil {
		return "", err
	}
	data, err := json.Marshal(report)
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
	return report.response(a.Work), nil
}

func (s *task) prepareWorkerReply(a *assignment, thread, result, note string) (workerReply, error) {
	if a.Child != "" || !a.End.IsZero() {
		return workerReply{}, fmt.Errorf("поручение уже получило ответ или отменено")
	}
	if (result != "passed" && result != "failed") || strings.TrimSpace(note) == "" || strings.ContainsAny(note, "\r\n") {
		return workerReply{}, fmt.Errorf("нужны исход passed либо failed и непустой итог одной строкой")
	}
	turn, err := readTurn(thread, a)
	if err != nil {
		return workerReply{}, err
	}
	if turn.Answer != "" {
		return workerReply{}, fmt.Errorf("ход уже закрыт")
	}
	if err := s.checkIndependentWorker(thread); err != nil {
		return workerReply{}, err
	}
	after, err := s.editionFingerprint(a.Role)
	if err != nil {
		return workerReply{}, err
	}
	if a.Role == stage.Review && result == "passed" {
		if a.ReviewTree != s.subject {
			return workerReply{}, fmt.Errorf("код изменился после назначения ревью. Нужен новый круг на текущей редакции")
		}
		if a.Before == after {
			return workerReply{}, fmt.Errorf("в этом круге нет свежего вердикта, обновите ревью и аудит")
		}
		if err := s.validateReview(false); err != nil {
			return workerReply{}, err
		}
	}
	return workerReply{thread, turn.ID, after, result, strings.TrimSpace(note)}, nil
}

func (r workerReply) response(work string) string {
	return fmt.Sprintf("%s %s %s %s %s", work, r.Child, r.Outcome, r.After, r.Note)
}

func (s *task) checkIndependentWorker(thread string) error {
	lines, pending, err := s.readStageSources()
	if err != nil {
		return fmt.Errorf("сверить состав участников разработки: %w", err)
	}
	for _, author := range stage.CircleAuthors(lines, pending) {
		if author.Session == thread {
			return fmt.Errorf("исполнитель участвовал в разработке")
		}
	}
	return nil
}

func (s *task) recordWork(a *assignment) error {
	item := stage.Stage{
		Kind: a.Role, Session: a.Child, Work: a.Work, Start: a.Start, End: a.End,
		Note: "субагент " + a.Model + " по определению Codex, " + a.Outcome + ", " + a.Note,
	}
	if a.Outcome != "passed" {
		item.Note = "поручение " + a.Work + ", " + item.Note
		item.Work = ""
	}
	return stage.PutUnderTaskLock(stage.Home(), s.root, s.id, item, func() (bool, error) {
		if err := s.checkIndependentWorker(a.Child); err != nil {
			return false, err
		}
		last, found := s.latestStage(a.Role)
		if found && last.Session == a.Child &&
			(last.Ended() && last.Work == a.Work || strings.HasPrefix(last.Note, "поручение "+a.Work+", ")) {
			return false, nil
		}
		if found && last.Start.After(a.Start) {
			return false, fmt.Errorf("начался другой круг работы")
		}
		return true, nil
	})
}
