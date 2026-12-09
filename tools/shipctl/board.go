package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dronrider/devkit/internal/merged"
)

// Ключи секций и заголовки те же, что в taskctl. Парсер здесь нарочно
// терпимый и только читающий: инварианты доски держит taskctl lint, а
// shipctl нужны лишь ID, заголовок и секция.
var sectByPrefix = []struct{ prefix, key string }{
	{"## In progress", "in-progress"},
	{"## Check", "check"},
	{"## Backlog", "backlog"},
	{"## Blocked", "blocked"},
}

// Link это ячейка ссылки строки. В корп-контуре она несёт ключ тикета
// зеркальной строки, и по ней start именует ветку (DK-124); дома ссылка ведёт
// на файл задачи, и никто её не читает.
type row struct {
	ID, Title, Type, Cost, Link string
	// Rank это число ранга из одноимённой колонки, ноль у доски без него.
	// Очередь слияний льёт ветки по нему (DK-1218): доска и так стоит
	// отсортированной, но порядок очереди обязан держаться на записанном
	// числе, а не на том, в каком виде строки легли в файл.
	Rank int
}

// rankNumRe вытаскивает из ячейки ранга ведущее число: за ним в ячейке стоит
// разбор слагаемыми («67 (50+8+3+0+5, M+1)»), и он очереди не нужен.
var rankNumRe = regexp.MustCompile(`^\s*(\d+)`)

// boardPrefixRe вытаскивает префикс ID из шапки доски («# devkit: задачи
// (префикс DK)»), тем же способом, что и taskctl. Нужен калитке DK-602: она
// ищет ID задачи в subject коммита и обязана знать, каким префиксом он
// начинается, а не гадать по любым заглавным буквам.
var boardPrefixRe = regexp.MustCompile(`\(префикс ([A-ZА-Я]+)\)`)

type board struct {
	sects  map[string][]row
	prefix string
	ref    string
}

// prefixOr возвращает префикс доски: из шапки, а без неё из первой попавшейся
// строки любой секции. def отдаётся только для пустой доски без единой
// строки, на голом дереве это не бывает в бою, но тесты его заводят.
func (b *board) prefixOr(def string) string {
	if b.prefix != "" {
		return b.prefix
	}
	for _, rows := range b.sects {
		if len(rows) == 0 {
			continue
		}
		if pref, _, ok := strings.Cut(rows[0].ID, "-"); ok && pref != "" {
			return pref
		}
	}
	return def
}

// findRoot перед подъёмом смотрит редирект корп-контура: в корп-клоне доска
// лежит в боковой директории, и её называет ключ devkit.local (corp.go).
func findRoot(start string) (string, error) {
	if local := corpLocal(start); local != "" {
		return local, nil
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "docs", "TASKS.md")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", corpRootErr(start)
		}
		dir = parent
	}
}

func loadBoard(root string) (*board, error) {
	data, err := os.ReadFile(filepath.Join(root, "docs", "TASKS.md"))
	if err != nil {
		return nil, err
	}
	return parseBoard(string(data)), nil
}

func loadBoardRef(root, ref string) (*board, error) {
	if ref == "" {
		return loadBoard(root)
	}
	data, err := git(root, "show", ref+":docs/TASKS.md")
	if err != nil {
		return nil, err
	}
	board := parseBoard(data)
	board.ref = ref
	return board, nil
}

func parseBoard(data string) *board {
	b := &board{sects: map[string][]row{}}
	sect, table := "", 0
	for _, ln := range strings.Split(data, "\n") {
		if strings.HasPrefix(ln, "## ") {
			sect, table = "", 0
			for _, sp := range sectByPrefix {
				if strings.HasPrefix(ln, sp.prefix) {
					sect = sp.key
				}
			}
			continue
		}
		if sect == "" && b.prefix == "" {
			if m := boardPrefixRe.FindStringSubmatch(ln); m != nil {
				b.prefix = m[1]
			}
		}
		t := strings.TrimSpace(ln)
		if sect == "" || !strings.HasPrefix(t, "|") {
			continue
		}
		table++
		if table <= 2 { // шапка таблицы и разделитель
			continue
		}
		cells := strings.Split(strings.Trim(t, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		r := row{
			ID:    strings.TrimSpace(cells[0]),
			Title: strings.TrimSpace(cells[1]),
		}
		if len(cells) > 2 {
			r.Type = strings.TrimSpace(cells[2])
		}
		// Колонка «Цена» есть только в семиколоночных досках, в старом
		// формате шестая ячейка это ссылка.
		// Колонка ранга пятая в обоих форматах, и очередь слияний читает её
		// там и там: шестиколоночные доски живут в проектах без цены.
		if len(cells) >= 5 {
			if m := rankNumRe.FindStringSubmatch(cells[4]); m != nil {
				r.Rank, _ = strconv.Atoi(m[1])
			}
		}
		if len(cells) >= 7 {
			r.Cost = strings.TrimSpace(cells[5])
			r.Link = strings.TrimSpace(cells[6])
		} else if len(cells) == 6 {
			r.Link = strings.TrimSpace(cells[5])
		}
		b.sects[sect] = append(b.sects[sect], r)
	}
	return b
}

// failSufRe вытаскивает причину из пометки провала проверки в заголовке
// строки. Ставит пометку taskctl fail, и по ней видно, что за задачей остался
// непогашенный провал, даже когда строка ушла из Check.
var failSufRe = regexp.MustCompile(`\[провал: ([^|\[\]]*)\]`)

type failure struct{ ID, Reason string }

// failedChecks собирает задачи с непогашенным провалом проверки. Секции
// перебираются фиксированным порядком, чтобы отказ merge и строка status не
// плясали от прогона к прогону.
func failedChecks(b *board) []failure {
	var out []failure
	for _, key := range []string{"in-progress", "blocked", "check", "backlog"} {
		for _, r := range b.sects[key] {
			if m := failSufRe.FindStringSubmatch(r.Title); m != nil {
				out = append(out, failure{r.ID, strings.TrimSpace(m[1])})
			}
		}
	}
	return out
}

// failedOf возвращает причину провала за задачей, пустую строку если провала
// за ней не числится.
func failedOf(b *board, id string) string {
	for _, f := range failedChecks(b) {
		if f.ID == id {
			return f.Reason
		}
	}
	return ""
}

// brokenProd описывает сломанный прод одинаково в отказах merge, ship и в
// строке status: чья это задача, чем сломано и чем чинится.
func brokenProd(f failure) string {
	return fmt.Sprintf("провал проверки за %s (%s): прод считается сломанным, чинить shipctl revert %s либо форвард-фиксом и shipctl merge %s",
		f.ID, f.Reason, f.ID, f.ID)
}

type failBlock struct {
	fail failure
	path string
}

// failureDeps обходит рёбра «после» один раз на строку. Свою пометку
// пропускаем, чтобы форвард-фикс проходил и при цикле зависимостей.
func failureDeps(b *board, id string) []failBlock {
	fails := map[string]failure{}
	for _, f := range failedChecks(b) {
		fails[f.ID] = f
	}
	if len(fails) == 0 {
		return nil
	}
	var out []failBlock
	seen := map[string]bool{id: true}
	var walk func(from string, chain []string)
	walk = func(from string, chain []string) {
		r := b.rowOf(from)
		if r == nil {
			return
		}
		for _, d := range merged.Deps(r.Title) {
			if seen[d] {
				continue
			}
			seen[d] = true
			next := append(slices.Clone(chain), d)
			if f, ok := fails[d]; ok {
				out = append(out, failBlock{f, strings.Join(next, " -> ")})
			}
			walk(d, next)
		}
	}
	walk(id, []string{id})
	return out
}

func failBlocksSaid(blocks []failBlock) string {
	var why []string
	for _, bl := range blocks {
		why = append(why, fmt.Sprintf("%s, путь зависимости %s", brokenProd(bl.fail), bl.path))
	}
	return strings.Join(why, "; ")
}

// sectOf возвращает секцию задачи, пустую строку если её нет на доске.
func (b *board) sectOf(id string) string {
	for sect, rows := range b.sects {
		for _, r := range rows {
			if r.ID == id {
				return sect
			}
		}
	}
	return ""
}

// archiveHas сообщает, стоит ли ID строкой в docs/TASKS-archive.md. Архив это
// нормальный источник легитимного ID код-коммита (DK-602): фикс уже
// закрытой и заархивированной задачи попадает в main тем же путём, что и
// код задачи из работы, а loadBoard архив не читает вовсе. Отсутствие файла
// архива (голая тестовая доска) не ошибка, значит id в нём просто нет.
func archiveHas(root, id string) (bool, error) {
	cells, err := archivedCells(root, id)
	return cells != nil, err
}

func archivedCells(root, id string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "docs", "TASKS-archive.md"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, ln := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(ln)
		if !strings.HasPrefix(t, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(t, "|"), "|")
		if len(cells) > 0 && strings.TrimSpace(cells[0]) == id {
			return cells, nil
		}
	}
	return nil, nil
}

// rowOf возвращает строку задачи, nil если её нет на доске.
func (b *board) rowOf(id string) *row {
	for _, rows := range b.sects {
		for i := range rows {
			if rows[i].ID == id {
				return &rows[i]
			}
		}
	}
	return nil
}

// openReviewNotes переехал в internal/trace: тот же перечень открытых
// замечаний спрашивает след слова «review» у этапа плана (LLD DK-972,
// решение 6), и копия разошлась бы с merge на первой же правке разбора.

func failureGate(b *board, id string) error {
	blocks := failureDeps(b, id)
	if len(blocks) == 0 {
		return nil
	}
	return &dependencyWait{fmt.Errorf("%s", failBlocksSaid(blocks))}
}
