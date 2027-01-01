package main

import (
	"fmt"
	"strings"

	"github.com/dronrider/devkit/internal/draftmeta"
)

const missingMaterial = "файл материала отсутствует, запуск остановлен"

// guardRecord проверяет защиту записи перед репликой и запуском.
//
// Локальный чекаут может отставать от origin: доска общая, карточку задачи
// завели или убрали в архив с другой машины, а здешний main разошёлся и догон
// отказан (DK-1414). Тогда локальный файл записи отсутствует, хотя на origin
// он есть, и реплика в живой чат падала бы отказом «файл материала
// отсутствует» до тех пор, пока кто-нибудь не выровняет дерево руками. Для
// чтения защиты достаточно того, что уже принесло последнее fetch, ветки
// origin/<ветка>: запись ищется там же, где её ищет локальный GuardRecord, и
// защита «защита: locked» с origin так же останавливает запуск.
func guardRecord(root, id string) error {
	err := draftmeta.GuardRecord(root, id)
	if err == nil || !strings.Contains(err.Error(), missingMaterial) {
		return err
	}
	if fixed, ok := guardRecordFromOrigin(root, id); ok {
		return fixed
	}
	return err
}

// guardRecordFromOrigin ищет карточку в origin/<ветка> и возвращает вердикт
// защиты. Второй результат значит, что запись на origin нашлась и вопрос
// закрыт; ложь оставляет исходную ошибку локальной проверки.
func guardRecordFromOrigin(root, id string) (error, bool) {
	if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return nil, false
	}
	for _, ref := range guardRefs(root) {
		if _, err := gitLine(root, "rev-parse", "--verify", "--quiet", ref); err != nil {
			continue
		}
		rel := "docs/tasks/" + id + ".md"
		if data, ok := showRefFile(root, ref, rel); ok {
			return guardOriginData(id, data), true
		}
		matches := refRecordArchive(root, ref, id)
		if len(matches) > 1 {
			return fmt.Errorf("%s: несколько архивных записей", id), true
		}
		if len(matches) == 1 {
			if data, ok := showRefFile(root, ref, matches[0]); ok {
				return guardOriginData(id, data), true
			}
		}
	}
	return nil, false
}

// guardRefs перечисляет кандидатов origin по убыванию близости: своя ветка
// дерева, затем main и master (боковая ветка задачи может не нести карточку,
// а общая доска живёт в main).
func guardRefs(root string) []string {
	branch := gitHeadBranch(root)
	var refs []string
	seen := map[string]bool{}
	add := func(r string) {
		if r != "" && !seen[r] {
			seen[r] = true
			refs = append(refs, r)
		}
	}
	if branch != "" {
		add("origin/" + branch)
	}
	if branch != "main" {
		add("origin/main")
	}
	if branch != "master" {
		add("origin/master")
	}
	return refs
}

// showRefFile читает файл из ссылки origin через git show. Отсутствие файла
// это обычное «не нашли»: ошибка git здесь не отличается от пустого пути, а
// исходную причину отказа всё равно назовёт локальная проверка.
func showRefFile(root, ref, rel string) ([]byte, bool) {
	out, err := runProc("git", "-C", root, "show", ref+":"+rel)
	if err != nil {
		return nil, false
	}
	return out, true
}

// refRecordArchive ищет карточку в годовом архиве origin так же, как её ищет
// draftmeta.GuardRecordLocked на диске: docs/tasks/archive/<год>/<ID>.md.
func refRecordArchive(root, ref, id string) []string {
	out, err := runProc("git", "-C", root, "ls-tree", "-r", "-z", "--name-only",
		ref, "--", "docs/tasks/archive/")
	if err != nil {
		return nil
	}
	suffix := id + ".md"
	var matches []string
	for _, name := range strings.Split(string(out), "\x00") {
		if name == "" {
			continue
		}
		rest, ok := strings.CutPrefix(name, "docs/tasks/archive/")
		if !ok {
			continue
		}
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[1] == suffix {
			matches = append(matches, name)
		}
	}
	return matches
}

func guardOriginData(id string, data []byte) error {
	protected, err := draftmeta.RecordProtected(data)
	if err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	if protected {
		return fmt.Errorf("%s: ждёт локальную модель", id)
	}
	return nil
}
