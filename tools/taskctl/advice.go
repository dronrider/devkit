package main

import (
	"bufio"
	"github.com/dronrider/devkit/internal/plannext"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// deployConfigPath держит обвязку выката проекта, и taskctl читает оттуда один
// ключ: кому доверена кнопка слияния. Файл гитигнорнут, разбор формата и
// остальных ключей у shipctl (config.go), сюда переезжает только чтение флага.
const deployConfigPath = ".devkit/deploy.local"

// autonomousFlag отвечает, поднят ли autonomous в обвязке выката. Нет файла
// или нет ключа значит false: ровно то же умолчание, что у shipctl, и
// подсказка обеих утилит на одном проекте называет одну ветку.
func autonomousFlag(root string) bool {
	f, err := os.Open(filepath.Join(root, deployConfigPath))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "autonomous" {
			continue
		}
		on, err := strconv.ParseBool(unquote(strings.TrimSpace(val)))
		return err == nil && on
	}
	return false
}

// unquote снимает одну окружающую пару кавычек, если значение целиком в них
// завёрнуто. Разбор тот же, что у shipctl (config.go): независимая обрезка с
// обоих концов развела бы утилиты на значении вроде 'true" (одна читала бы
// true, вторая false), и на развилке слияния они назвали бы разные ветки.
func unquote(s string) string {
	if len(s) >= 2 {
		q := s[0]
		if (q == '"' || q == '\'') && s[len(s)-1] == q {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// nextAfterMove называет следующий шаг конвейера после смены статуса. Знание
// «что дальше» живёт в выводе команды перехода, а не в прозе скилла: подсказка
// приходит свежей строкой ровно в тот момент, когда решение принимается, и её
// читает любая модель, чем бы она ни была занята до этого (DK-180, DK-205).
func nextAfterMove(root, id, target string) string {
	if advice, ok := plannext.Advice(root, id); ok {
		return advice
	}
	switch target {
	case SectInProgress:
		return "следующий шаг: код в дереве задачи (shipctl start " + id +
			"), правка вместе с тестами, дальше ревью и слияние (shipctl merge " + id +
			"); сдача это Check, а не «код написан»" + mergeFork(root, id)
	case SectCheck:
		return "следующий шаг: прогнать сценарий проверки из docs/tasks/" + id +
			".md; агентский сценарий агент прогоняет сам и закрывает задачу (taskctl close " + id +
			"), пользовательский ждёт слова пользователя"
	case SectBlocked:
		return "следующий шаг: снять блокер снаружи доски, после чего вернуть задачу в работу (taskctl move " +
			id + " in-progress); пока строка на блокере, работа по ней не идёт"
	}
	return "следующий шаг: строка ждёт очереди в Backlog, ранг и метаданные правит taskctl set " + id
}

// mergeFork договаривает развилку «кто нажимает кнопку»: ветка autonomous
// называется явно и вместе со значением флага. В ядре правил автономный режим
// сказан исключением в хвосте, и на нём агент сходит с конвейера ровно на
// готовой задаче (DK-205, диспетчер остановился со словами «пуш за тобой» при
// autonomous = true).
func mergeFork(root, id string) string {
	if autonomousFlag(root) {
		return ". Слияние зовёт агент сам: в " + deployConfigPath +
			" стоит autonomous = true, merge пушит и катит выкат, отдельного слова пользователя тут не ждут"
	}
	return ". Слияние за пользователем: в " + deployConfigPath +
		" стоит autonomous = false, для дальнейшей работы прочитайте agentctl plan next " + id + " и уточните только требующее согласия действие"
}

// nextAfterClose называет следующий шаг после закрытия задачи: очередь выката
// освободилась, и конвейер идёт на второй круг.
func nextAfterClose() string {
	return "следующий шаг: очередь выката свободна, следующая задача берётся с доски (taskctl list, дальше taskctl move <ID> in-progress)"
}
