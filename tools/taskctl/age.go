package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/taskform"
)

// taskFilePath собирает путь к файлу задачи так же, как это делает shipctl
// (tools/shipctl/record.go): общего пакета у утилит нет, а функция крохотная.
func taskFilePath(root, id string) string {
	return filepath.Join(root, "docs", "tasks", id+".md")
}

// mergedSection это заголовок раздела «Выкат», который дописывает shipctl
// после слияния кода задачи. Для пометки строки в Check довольно самого
// факта, что раздел есть: точный состав выката и его состояние остаются за
// `shipctl status`, здесь только один бит «код слит».
const mergedSection = "## Выкат"

// scenarioSection это заголовок сценария проверки, без которого задачу не
// пускают в Check (RULES.board.md, «Трекинг задач» п. 6). Проверка по
// префиксу, поэтому агентский вариант заголовка тоже считается сценарием.
const scenarioSection = "## Сценарий проверки"

// taskDocSections читает файл задачи и говорит, какие из перечисленных
// заголовков в нём стоят. Файла может не быть (в Check пускают и со
// ссылкой вместо файла), тогда разбирать нечего, и это не ошибка, а
// честное ok=false.
func taskDocSections(root, id string, want ...string) (found []bool, ok bool) {
	found = make([]bool, len(want))
	data, err := os.ReadFile(taskFilePath(root, id))
	if err != nil {
		return found, false
	}
	perfCountRead(len(data))
	// Заголовок внутри ограждённого блока это чужой вывод, а не раздел этого
	// файла: агентский сценарий по RULES.board.md вкладывает в файл реальный
	// вывод, а в нём сплошь и рядом попадается и «## Выкат», и заголовок
	// сценария соседней задачи. Построчный разбор принял бы цитату за свою
	// разметку и напечатал бы «код слит» задаче без выката. Тем же лечится
	// разбор в shipctl (tools/shipctl/taskdoc.go), общего пакета у утилит нет.
	fence := ""
	for _, ln := range strings.Split(string(data), "\n") {
		if m := fenceRe.FindStringSubmatch(ln); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(ln[len(m[0]):]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		for i, w := range want {
			if strings.HasPrefix(ln, w) {
				found[i] = true
			}
		}
	}
	return found, true
}

// checkQueue говорит, есть ли в файле задачи раздел «Выкат» (код слит).
// Третье значение ok=false значит, что файла нет.
func checkQueue(root, id string) (queue, ok bool) {
	f, ok := taskDocSections(root, id, mergedSection)
	if !ok {
		return false, false
	}
	return f[0], true
}

// hasScenario переехал в internal/trace: тот же признак спрашивает и след
// слова «сценарий» у этапа плана (LLD DK-972, решение 6).

// checkMarkLabel собирает признаки строки в Check в одну строку человеку:
// держит ли очередь выката и каков её вид приёмки. Вид читается из суффикса
// строки доски (LLD DK-292, решение 3), а не из заголовка сценария, как
// раньше: заголовок «## Сценарий проверки (агентский)» теперь наследие, и
// вида с него больше не читают. Очередь по-прежнему из раздела «Выкат».
func checkMarkLabel(root, id, title string) string {
	kind := acceptOf(title)
	queue, ok := checkQueue(root, id)
	if !ok {
		return "вид " + kind
	}
	if !queue {
		return "без выката, вид " + kind
	}
	// Отметка smoke называется словами с DK-947: по ней оболочка конвейера
	// (task-run.py) отличает строку, которую ждёт человек, от строки, которую
	// ждёт проверяющий. Строку без отметки конвейер не сдаёт человеку, а
	// передаёт подъёму проверяющего, и другого машинного ответа про отметку у
	// taskctl нет.
	return "код слит, вид " + kind + ", " + smokeMark(root, id)
}

// smokeMark это состояние отметки прогона словами: стоит или нет.
func smokeMark(root, id string) string {
	data, err := os.ReadFile(taskFilePath(root, id))
	if err != nil {
		return "без отметки smoke"
	}
	perfCountRead(len(data))
	if !taskform.SmokeCovers(string(data)) {
		return "без отметки smoke"
	}
	return "smoke прогнан"
}

// timeNow подменяется тестами, чтобы возраст строки считался от известного
// момента, а не от настоящих часов.
var timeNow = time.Now

// boardTimes возвращает время последней правки каждой строки docs/TASKS.md
// (ключ это номер строки с нуля, значение unix-секунды). Один `git blame` на
// всю доску, а не `git log -L` на строку: обход доски это самая частая
// команда, а запуск git на каждую строку стоил на живой доске секунды против
// сотых. Режим --incremental вчетверо дешевле построчного порцелана (0.13с
// против 0.53с на доске devkit), потому что не тащит с собой содержимое строк.
// Blame annotate рабочую копию, а не HEAD: незакоммиченная правка строки
// получает нулевой sha с временем «сейчас», нетронутые строки хранят даты
// своих коммитов. Правки доски без коммита живут минутами (ручные и
// дашбордные), и гасить из-за них возраст всей доске значит прятать даты у
// двух сотен строк из-за одной (DK-1337).
// Дата тут не про перевод в статус, а про последнюю правку строки:
// отдельного поля под дату перевода в доске нет.
func boardTimes(root string) map[int]int64 {
	times, _ := boardTimesFrom(root, nil)
	return times
}

func boardTimesFrom(root string, board []byte) (map[int]int64, error) {
	args := []string{"-C", root, "blame", "--incremental"}
	if board != nil {
		args = append(args, "--contents", "-")
	}
	cmd := exec.Command("git", append(args, "--", "docs/TASKS.md")...)
	if board != nil {
		cmd.Stdin = bytes.NewReader(board)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	type span struct {
		sha   string
		start int // номер первой строки порции, с единицы
		count int
	}
	var spans []span
	times := map[string]int64{}
	cur := ""
	for _, ln := range strings.Split(string(out), "\n") {
		// Заголовок порции: <sha> <строка в исходном файле> <строка в
		// текущем> <сколько строк>. Метаданные коммита идут следом и только
		// у первой его порции, поэтому время держим по sha.
		if f := strings.Fields(ln); len(f) == 4 && len(f[0]) >= 7 && isHex(f[0]) {
			start, err1 := strconv.Atoi(f[2])
			count, err2 := strconv.Atoi(f[3])
			if err1 == nil && err2 == nil {
				cur = f[0]
				spans = append(spans, span{cur, start, count})
			}
			continue
		}
		if !strings.HasPrefix(ln, "author-time ") || cur == "" {
			continue
		}
		if sec, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(ln, "author-time ")), 10, 64); err == nil {
			times[cur] = sec
		}
	}
	byLine := map[int]int64{}
	for _, sp := range spans {
		sec, ok := times[sp.sha]
		if !ok {
			continue
		}
		for i := 0; i < sp.count; i++ {
			byLine[sp.start-1+i] = sec
		}
	}
	return byLine, nil
}

func boardTimesChecked(root string) (map[int]int64, error) {
	var times map[int]int64
	err := cliReadOutside(root, func() error { times = boardTimes(root); return nil })
	return times, err
}

// isHex отличает заголовок порции blame от полей: у заголовка первым идёт sha.
func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return len(s) > 0
}

// lineAge переводит время правки строки в дни.
func lineAge(times map[int]int64, lineIdx int) (days int, ok bool) {
	sec, ok := times[lineIdx]
	if !ok {
		return 0, false
	}
	d := int(timeNow().Sub(time.Unix(sec, 0)) / (24 * time.Hour))
	if d < 0 {
		d = 0
	}
	return d, true
}

// ageLabel собирает возраст строки в человеческую подпись, либо пустую
// строку, когда возраст не посчитать (нет git, строка ещё не попадала
// в коммит).
func ageLabel(times map[int]int64, lineIdx int) string {
	days, ok := lineAge(times, lineIdx)
	if !ok {
		return ""
	}
	return fmt.Sprintf("строка не двигалась %d %s", days, pluralDays(days))
}

// lineDate отдаёт дату последней правки строки доски (2006-01-02) для
// машинного вывода: печать говорит о возрасте днями, а читателю --json
// удобнее сама дата, из неё возраст считается обратно. Пусто там же, где
// молчит ageLabel: нет git, строка ещё не попадала в коммит.
func lineDate(times map[int]int64, lineIdx int) string {
	sec, ok := times[lineIdx]
	if !ok {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01-02")
}

// pluralDays склоняет «день» по числу дней.
func pluralDays(n int) string {
	n = n % 100
	if n >= 11 && n <= 14 {
		return "дней"
	}
	switch n % 10 {
	case 1:
		return "день"
	case 2, 3, 4:
		return "дня"
	default:
		return "дней"
	}
}
