package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dronrider/devkit/internal/stage"
)

// stageSection это раздел файла задачи, куда уезжает пакет этапов.
const stageSection = "## Ход работы"

// flushStages уносит накопленные этапы задачи в раздел «Ход работы» её файла
// одним пакетом. Инструменты, которые запускают работу, записывают этапы
// отдельно. При смене статуса и закрытии задачи переносим накопленные записи
// в карточку. Так событие в рабочей сессии не оставляет незакоммиченную правку
// общего файла задачи. Запись о работе появляется в карточке вместе с
// переходом строки или её закрытием (DK-120).
// Возврат: относительный путь файла задачи, если он изменился, и хвост для
// сообщения команды.
func flushStages(root, id string, now time.Time) (string, string) {
	return flushStagesWithUI(root, id, now, nil)
}

func flushStagesWithUI(root, id string, now time.Time, capture *uiCaptureCommit) (string, string) {
	stages, err := stage.Flush(stage.Home(), taskMainRoot(root), id)
	if err != nil || len(stages) == 0 {
		return "", ""
	}
	path := taskFilePath(root, id)
	data, err := os.ReadFile(path)
	if err != nil {
		// Файла задачи нет (или он уже уехал в архив): этапы пропали, и сказать
		// об этом надо вслух. Ронять из-за этого перевод статуса нельзя, доска
		// уже переписана.
		return "", fmt.Sprintf(", этапы (%d) записывать некуда: %v", len(stages), err)
	}
	lines := stage.Lines(stages, now)
	next := []byte(stage.InsertIntoSection(string(data), stageSection, lines...))
	if err := os.WriteFile(path, next, 0o644); err != nil {
		return "", fmt.Sprintf(", этапы (%d) не записаны: %v", len(stages), err)
	}
	rel := filepath.Join("docs", "tasks", id+".md")
	if capture != nil {
		for i := range capture.changes {
			change := &capture.changes[i]
			if change.Path == rel && bytes.Equal(change.After.Data, data) {
				change.After.Data = next
				break
			}
		}
	}
	return rel, fmt.Sprintf(", этапов в ход работы: %d", len(lines))
}

// openWait отмечает ожидание. Статусы Check и Blocked значат ровно это: работа
// ушла к человеку либо стоит на чужом блокере, живой сессии агента за ней нет и
// быть не должно. Check это приёмка глазами, ожидание человека. У Blocked
// ожидание выбирается по разряду причины парковки: слияние соседа и закрытие
// предпосылки (разряды taskctl wake) это машинное событие, остальные разряды
// зовут человека. Остальные переходы этапа не открывают: работу начинает
// инструмент, который её поднимает, и отмечать её здесь значило бы объявлять
// разработку раньше, чем за неё кто-то взялся.
func openWait(root, id, target, reason string, now time.Time) {
	kind, note := stage.WaitHuman, ""
	switch target {
	case SectCheck:
		note = "проверка после выката"
	case SectBlocked:
		note = "блок: " + reason
		if _, ok, _ := parseWaitCond(reason); ok {
			kind = stage.WaitEvent
		}
	default:
		return
	}
	stage.Open(stage.Home(), taskMainRoot(root), id, kind, note, now)
}
