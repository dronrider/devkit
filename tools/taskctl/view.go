package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/taskform"
)

// Сколько строк Backlog показывает list без аргумента. Верх отсортирован по R,
// хвост редко нужен, а доска на десятки задач съедает контекст сессии.
const listBacklogTop = 10

var sectTitles = map[string]string{
	SectInProgress: "In progress",
	SectCheck:      "Check",
	SectBacklog:    "Backlog",
	SectBlocked:    "Blocked",
}

// ensureTaskFile создаёт файл задачи docs/tasks/<ID>.md со строкой-заголовком,
// если его ещё нет, и отвечает, был ли он создан. Общая часть между cmdAdd,
// cmdFile и cmdReviewAdd (LLD DK-133, решение 4): файл обязан стоять у строки
// с минуты заведения, а ссылке в ячейке эти команды находят своё место
// по-разному (см. cmdReviewAdd). Болванка несёт заголовки формы у task/bug
// (TASKFORM.md, taskFormSkeleton): наполняет их тот, кто заводит строку, и они
// уживаются с «Приёмкой», которую add дописывает неагентскому виду своим
// заголовком на его место по форме.
func ensureTaskFile(root, id string, row *Row) (bool, error) {
	abs := taskFileAbs(root, id)
	if _, err := os.Stat(abs); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(abs, taskFileSkeleton(id, row), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func taskFileSkeleton(id string, row *Row) []byte {
	base, deps, _, _, _, _, _, _, _, _, _ := splitTitle(row.Title)
	title := joinTitle(base, deps, "", "", "", "", "", "", "", "", "")
	body := fmt.Sprintf("# %s: %s\n", id, title)
	if needsDoD(row.Type, row.Title) {
		body += taskFormSkeleton()
	}
	return []byte(body)
}

// dodHeading это пустой заголовок болванки файла задачи: пометка «конец работы
// назван», которую наполняет тот, кто заводит строку (LLD DK-133, решение 4).
const dodHeading = "## DoD"

// goalRow узнаёт строку цели по заголовку от слова «Цель:» (goal-start, п. 3):
// признак цели в доске один, и DoD такой строке не положен, он живёт в разделе
// «Цель» файла цели.
func goalRow(title string) bool {
	base, _, _, _, _, _, _, _, _, _, _ := splitTitle(title)
	return strings.HasPrefix(base, "Цель:")
}

// needsDoD говорит, просит ли строка заголовок DoD: типам task и bug ворота
// заведения спрашивают, чем кончается работа, а LLD описывает конец работы
// в дизайн-документе, на который ссылается файл.
func needsDoD(typ, title string) bool {
	if goalRow(title) {
		return false
	}
	for _, part := range strings.Split(typ, "/") {
		if part == "task" || part == "bug" {
			return true
		}
	}
	return false
}

// needTaskFile это машинная опора перехода для строк, заведённых до рубежа
// (LLD DK-133, решение 4): изменяющая команда отказывает, пока у строки нет
// файла задачи, и отказ называет команду, которая его заведёт. У строк,
// заведённых после рубежа, отказ мёртв: файл кладёт сам add.
func needTaskFile(root, id string) error {
	if _, err := os.Stat(taskFileAbs(root, id)); err == nil {
		return nil
	}
	return fmt.Errorf("у %s нет файла задачи, заведите его: taskctl file %s", id, id)
}

// appendUnderHeading вписывает строку в файл задачи сразу под заголовок
// «# <ID>: ...»: ссылку на файл цели add кладёт туда через --link, чтобы связь
// читалась с первой строки файла, а не из глубины текста.
func appendUnderHeading(abs, line string) error {
	body, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	text := string(body)
	nl := strings.IndexByte(text, '\n')
	if nl < 0 {
		return fmt.Errorf("%s без строки заголовка", abs)
	}
	text = text[:nl+1] + "\n" + line + "\n" + text[nl+1:]
	return os.WriteFile(abs, []byte(text), 0o644)
}

// appendSection дописывает раздел в конец файла задачи через пустую строку:
// к ненулевому телу раздел иначе приклеился бы вплотную к последней строке.
func appendSection(body []byte, section string) []byte {
	return []byte(strings.TrimRight(string(body), "\n") + "\n\n" + section)
}

// cmdFile создаёт файл задачи docs/tasks/<ID>.md со строкой-заголовком и
// ставит ссылку на него в строку доски. Обе части идемпотентны: существующий
// файл не трогается, совпавшая ссылка не переписывается, а если на входе уже
// есть и то и другое, команда об этом сообщает и выходит с нулём, не пытаясь
// закоммитить пустое изменение (при -m/--push второй подряд вызов не создаёт
// нового коммита).
func cmdFile(root, id string, c CommitOpts) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	if err := boardGuard(root, "file"); err != nil {
		return "", err
	}
	b, err := c.loadBoardForCommit(root, id, false)
	if err != nil {
		return "", err
	}
	row := b.find(id)
	if row == nil {
		return "", fmt.Errorf("%s нет на доске", id)
	}
	if c.cleanSnapshot != nil {
		return commitCleanTaskFile(root, id, b, row, c)
	}
	rel := fmt.Sprintf("tasks/%s.md", id)
	var done []string
	created, err := ensureTaskFile(root, id, row)
	if err != nil {
		return "", err
	}
	if created {
		done = append(done, fmt.Sprintf("docs/%s создан", rel))
	} else if needsDoD(row.Type, row.Title) {
		// Файл, заведённый до формы или из черновика без болванки, получает
		// недостающий «Ход работы» на месте по форме: иначе пакет этапов от
		// первого перехода вставал бы за разделами, которые по форме идут
		// позже. Другие контрактные разделы заводят их утилиты сами.
		if _, found, ok := readSectionFromPath(taskFileAbs(root, id), stageSection); ok && !found {
			data, err := os.ReadFile(taskFileAbs(root, id))
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(taskFileAbs(root, id), []byte(taskform.InsertSection(string(data), stageSection, "")), 0o644); err != nil {
				return "", err
			}
			done = append(done, "раздел «Ход работы» дописан по форме")
		}
	}
	paths := []string{boardPath(""), filepath.Join("docs", rel)}
	if want := fmt.Sprintf("[%s](%s)", rel, rel); row.Link != want {
		row.Link = want
		b.updateLine(row.LineIdx, formatRow(row))
		if err := b.Save(); err != nil {
			return "", err
		}
		done = append(done, "ссылка в строке обновлена")
	}
	if len(done) == 0 {
		return fmt.Sprintf("у %s уже есть и файл, и ссылка на него", id), nil
	}
	tail, err := c.apply(root, paths)
	if err != nil {
		return "", err
	}
	return strings.Join(done, ", ") + tail, nil
}

func commitCleanTaskFile(root, id string, b *Board, row *Row, c CommitOpts) (string, error) {
	snapshot := c.cleanSnapshot
	rel := filepath.Join("tasks", id+".md")
	card := filepath.Join("docs", rel)
	before := snapshot.files[card].After
	after := before
	var done []string
	if !before.Exists {
		after = drafttx.Image{Exists: true, Mode: 0o644, Data: taskFileSkeleton(id, row)}
		done = append(done, card+" создан")
	} else if wantsTaskStageSection(row, string(before.Data)) {
		after.Data = []byte(taskform.InsertSection(string(before.Data), stageSection, ""))
		done = append(done, "раздел «Ход работы» дописан по форме")
	}
	var writes []drafttx.Change
	if !captureImageMatches(before, after) {
		writes = append(writes, drafttx.Change{Path: card, Before: before, After: after})
	}
	if want := fmt.Sprintf("[%s](%s)", rel, rel); row.Link != want {
		row.Link = want
		b.updateLine(row.LineIdx, formatRow(row))
		writes = append(writes, snapshot.boardChange(b))
		done = append(done, "ссылка в строке обновлена")
	}
	if len(writes) == 0 {
		if err := snapshot.capture(root, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf("у %s уже есть и файл, и ссылка на него", id), nil
	}
	if err := snapshot.install(root, writes); err != nil {
		return "", err
	}
	var paths []string
	for _, write := range writes {
		paths = append(paths, write.Path)
	}
	tail, err := c.apply(root, paths)
	if err != nil {
		return "", errors.Join(err, snapshot.rollback(root, paths))
	}
	return strings.Join(done, ", ") + tail, nil
}

func wantsTaskStageSection(row *Row, data string) bool {
	_, found, ok := readSectionFromText(data, stageSection)
	return needsDoD(row.Type, row.Title) && ok && !found
}

// cmdList печатает доску по секциям без прозы; без аргумента Backlog обрезан
// до listBacklogTop строк, с аргументом секция выводится целиком. debtOnly
// оставляет только строки с меткой технического долга и снимает обрезку
// Backlog: запас долга спрашивают целиком, и в него укладываются десятки
// строк, а не сотни.
func cmdList(root, sect string, debtOnly bool) (string, error) {
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	// Архив нужен только пометке взвода, и печать доски из-за него не падает:
	// без архива ребро на закрытую строку читается неснятым, а сама доска
	// печатается как прежде.
	arch, _ := LoadArchive(archivePath(root))
	ed, err := newEdgesChecked(root, b, arch)
	if err != nil {
		return "", err
	}
	times, err := boardTimesChecked(root)
	if err != nil {
		return "", err
	}
	sv := loadStageView(root)
	var out []string
	note, err := staleBoardNoteChecked(root)
	if err != nil {
		return "", err
	}
	if note != "" {
		out = append(out, note)
	}
	section := func(key string, limit int) {
		sec := b.Sects[key]
		rows := sec.Rows
		if debtOnly {
			var kept []*Row
			for _, r := range rows {
				if isDebt(r.Title) {
					kept = append(kept, r)
				}
			}
			rows = kept
			limit = 0
		}
		head := fmt.Sprintf("%s (%d)", sectTitles[key], len(rows))
		if limit > 0 && len(rows) > limit {
			head = fmt.Sprintf("%s (%d, первые %d; целиком: taskctl list %s)",
				sectTitles[key], len(rows), limit, key)
			rows = rows[:limit]
		}
		out = append(out, head)
		if len(rows) == 0 {
			out = append(out, "Нет.")
		}
		for _, r := range rows {
			out = append(out, b.Lines[r.LineIdx])
			out = append(out, rowNotes(root, ed, key, r, times, sv)...)
		}
	}
	if sect != "" {
		key := normalizeStatus(sect)
		if _, ok := b.Sects[key]; !ok {
			return "", fmt.Errorf("неизвестная секция %q, жду backlog / in-progress / check / blocked", sect)
		}
		section(key, 0)
	} else {
		for _, key := range []string{SectInProgress, SectCheck, SectBacklog, SectBlocked} {
			limit := 0
			if key == SectBacklog {
				limit = listBacklogTop
			}
			section(key, limit)
		}
		drafts, err := loadDrafts(root)
		if err != nil {
			return "", err
		}
		if line := draftsLine(drafts); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), nil
}

// rowNotes собирает пометки строки, которые list и show печатают отдельной
// строкой под самой строкой таблицы: они выводятся на лету и в саму доску
// не пишутся (RULES.board.md запрещает заводить под них колонку). Метки
// Check печатаются только в её секции, возраст, когда его удалось посчитать,
// в любой; нет ни того, ни другого, значит nil, и вывод не меняется вовсе.
// Строка этапа идёт второй строкой под пометками у всякой строки с открытым
// этапом, в какой бы секции та ни стояла (DK-910): на Check и Blocked строки
// тоже стоят на этапах, и их простой как раз надо видеть.
func rowNotes(root string, ed *edges, sect string, r *Row, times map[int]int64, sv *stageView) []string {
	var out []string
	held := func() bool { return holdsRow(root, r, sv) != "" }
	if notes := rowNoteParts(root, ed, sect, r, times, held); len(notes) > 0 {
		out = append(out, "  "+strings.Join(notes, ", "))
	}
	if n := sv.note(r.ID); n != "" {
		out = append(out, "  "+n)
	}
	return out
}

// rowNoteParts отдаёт те же пометки списком без вёрстки: печать склеивает их
// в строку с отступом, --json кладёт как есть.
func rowNoteParts(root string, ed *edges, sect string, r *Row, times map[int]int64, held func() bool) []string {
	var notes []string
	kind := acceptOf(r.Title)
	// Взвод и его три состояния идут первыми: это ответ на вопрос «стартует ли
	// строка сама», а он у строки Backlog главный (решение 1 LLD DK-933).
	if n := armNote(root, ed, r); n != "" {
		notes = append(notes, n)
	}
	if sect == SectCheck {
		// В Check вид печатается всегда: это момент приёмки, и кто её
		// принимает (агент, пользователь или оба) здесь главный вопрос.
		notes = append(notes, checkMarkLabel(root, r.ID, r.Title))
	} else if kind != acceptAgent {
		// В остальных секциях вид печатается только у user и mixed: агентский
		// это умолчание, и пометка на четырёх строках из пяти глаза не стоит
		// (LLD DK-292, решение 2).
		notes = append(notes, "вид "+kind)
	}
	if a := ageLabel(times, r.LineIdx); a != "" {
		notes = append(notes, a)
	}
	// Пометка брошенной строки (DK-1417): взявший долг умирает вместе со
	// сессией, и без пометки простой в In progress виден одному возрасту. До
	// срока пометка называет простой, после срока обещает возврат тиком, а у
	// строки со следом работы пометки нет: место занимает сам след.
	if canShowIdleNote(sect, r) && !held() {
		note := "работы за строкой нет"
		if abandonedOverdue(times, r.LineIdx) {
			note += ", тик вернёт её в очередь"
		}
		notes = append(notes, note)
	}
	// Пометка строки ревью чужого MR: её ведёт опрос тредов, и без неё
	// «автор ответил» и «MR закрыт» видны только тому, кто откроет журнал
	// ревью (LLD DK-756, решения 5 и 7).
	if m := reviewMark(root, r.ID); m != "" {
		notes = append(notes, m)
	}
	return notes
}

func canShowIdleNote(sect string, r *Row) bool {
	return sect == SectInProgress && !goalRow(r.Title)
}

// cmdShow печатает строку задачи, её секцию и путь файла задачи; закрытые
// задачи ищутся в архиве.
func cmdShow(root, id string) (string, error) {
	b, err := LoadBoard(boardPath(root))
	if err != nil {
		return "", err
	}
	note, err := staleBoardNoteChecked(root)
	if err != nil {
		return "", err
	}
	sides := depSides(b)
	if row := b.find(id); row != nil {
		// Живой строке архив нужен только пометкой взвода, и отсутствие архива
		// её печать не роняет.
		arch, _ := LoadArchive(archivePath(root))
		out := []string{fmt.Sprintf("%s в %s", id, row.Sect), b.Lines[row.LineIdx]}
		if note != "" {
			out = append([]string{note}, out...)
		}
		ed, err := newEdgesChecked(root, b, arch)
		if err != nil {
			return "", err
		}
		times, err := boardTimesChecked(root)
		if err != nil {
			return "", err
		}
		out = append(out, rowNotes(root, ed, row.Sect, row, times, loadStageView(root))...)
		s := sides[id]
		if s == nil {
			s = &struct{ after, blocks []string }{}
		}
		out = append(out, fmt.Sprintf("после: %s", joinOrDash(s.after)), fmt.Sprintf("держит: %s", joinOrDash(s.blocks)))
		rel := fmt.Sprintf("tasks/%s.md", id)
		if _, err := os.Stat(filepath.Join(root, "docs", rel)); err == nil {
			out = append(out, "файл задачи: docs/"+rel)
			for _, p := range lldRefs(root, rel) {
				out = append(out, "дизайн: "+p)
			}
		} else if p := linkedDoc(root, row.Link, rel); p != "" {
			out = append(out, "постановка по ссылке строки: "+p)
		} else {
			out = append(out, fmt.Sprintf("файла задачи нет (создаст taskctl file %s)", id))
		}
		return strings.Join(out, "\n"), nil
	}
	arch, err := LoadArchive(archivePath(root))
	if err != nil {
		return "", err
	}
	if r := arch.find(id); r != nil {
		out := []string{fmt.Sprintf("%s в архиве (закрыта %s)", id, r.Cells[4]), arch.Lines[r.LineIdx]}
		if note != "" {
			out = append([]string{note}, out...)
		}
		// Зависимости печатаются, как у живой строки: «держит» считается по
		// доске и у закрытой, а «после» закрытие снимает, и об этом сказано
		// словами, а не прочерком.
		blocks := []string(nil)
		if s := sides[id]; s != nil {
			blocks = s.blocks
		}
		out = append(out, "после: "+archiveAfterNote, "держит: "+joinOrDash(blocks))
		if rel, ok := archiveTaskFile(root, id, r.Cells[4]); ok {
			out = append(out, "файл задачи: "+rel)
		} else {
			out = append(out, "файла задачи нет: закрытая задача осталась одной строкой архива")
		}
		return strings.Join(out, "\n"), nil
	}
	drafts, err := loadDrafts(root)
	if err != nil {
		return "", err
	}
	if d := findDraft(drafts, id); d != nil {
		text, err := os.ReadFile(d.Path)
		if err != nil {
			return "", err
		}
		head := fmt.Sprintf("%s черновик (записан %s), docs/tasks/drafts/%s.md, оформить: taskctl add --id %s ...",
			id, ageWords(d.Age), id, id)
		if note != "" {
			head = note + "\n" + head
		}
		return head + "\n" + strings.TrimRight(string(text), "\n"), nil
	}
	return "", fmt.Errorf("%s нет ни на доске, ни в архиве, ни в черновиках", id)
}

// linkedDoc отвечает путём документа, когда ссылка строки ведёт не в файл
// задачи, а в другой документ, обычно LLD (RULES.board.md, «Трекинг задач»
// п. 6): постановка у такой строки есть, и «файла нет» про неё врёт.
func linkedDoc(root, link, rel string) string {
	m := linkRe.FindStringSubmatch(link)
	if m == nil {
		return ""
	}
	target := strings.TrimSpace(m[1])
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target = target[:i]
	}
	if target == "" || target == rel || strings.HasPrefix(target, "/") || hasDotDotSeg(target) {
		return ""
	}
	if _, err := os.Stat(filepath.Join(root, "docs", filepath.FromSlash(target))); err != nil {
		return ""
	}
	return "docs/" + target
}

// lldRefRe ловит путь в docs/lld как угодно записанный: markdown-ссылкой от
// docs/ или docs/tasks/ («lld/...», «../lld/...») и прозой в бэктиках
// («docs/lld/...»), потому что в живых файлах задач встречаются все три
// написания, а читателю show нужен путь от корня.
var lldRefRe = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])(lld/[A-Za-z0-9._-]+\.md)`)

// hasDotDotSeg отвечает, есть ли в слэш-пути сегмент «..»: filepath.Join
// такой путь молча причистит к родителю, и os.Stat уйдёт за пределы docs.
// Точки внутри имени файла («a..b.md») сегментом «..» не считаются.
func hasDotDotSeg(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// lldRefs собирает из файла задачи ссылки на дизайн: до сих пор путь к LLD
// жил только прозой внутри файла, и со строки show его было не достать.
func lldRefs(root, rel string) []string {
	data, err := os.ReadFile(filepath.Join(root, "docs", filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range lldRefRe.FindAllStringSubmatch(string(data), -1) {
		p := m[1]
		if seen[p] {
			continue
		}
		seen[p] = true
		// Регулярка сегодня ловит один сегмент после lld/, но отсев держим
		// отдельным инвариантом: класс символов могут расширить на вложенные
		// пути, и обход не должен начать пролезать вместе с ним.
		if hasDotDotSeg(p) {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "docs", filepath.FromSlash(p))); err != nil {
			continue
		}
		out = append(out, "docs/"+p)
	}
	return out
}
