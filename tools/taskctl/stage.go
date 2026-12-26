package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
	"github.com/dronrider/devkit/internal/stage"
	"github.com/dronrider/devkit/internal/taskform"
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
	path := taskFilePath(root, id)
	var data, next []byte
	var written int
	_, err := stage.FlushTo(stage.Home(), taskMainRoot(root), id, func(stages []stage.Stage) error {
		before, err := drafttx.Read(path)
		if err != nil {
			return err
		}
		if !before.Exists {
			return fmt.Errorf("файл задачи %s отсутствует", path)
		}
		data = before.Data
		lines := unstoredStageLines(string(data), stages, now)
		if len(lines) == 0 {
			return nil
		}
		next = []byte(stage.InsertIntoSection(string(data), stageSection, lines...))
		if err := drafttx.ReplaceLocal(path, next, os.FileMode(before.Mode)); err != nil {
			return err
		}
		written = len(lines)
		return nil
	})
	tail := ""
	if err != nil {
		tail = fmt.Sprintf(", перенос этапов не завершён: %v", err)
	}
	if written == 0 {
		return "", tail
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
	return rel, fmt.Sprintf(", этапов в ход работы: %d", written) + tail
}

func unstoredStageLines(doc string, stages []stage.Stage, now time.Time) []string {
	history := taskform.SectionLines(doc, taskform.Stages)
	lines := stage.Lines(stages, now)
	var appendLines []string
	for i, line := range lines {
		item := stages[i]
		if item.Ended() && (item.Work != "" || strings.HasPrefix(item.Note, "поручение ")) &&
			slices.Contains(history, line) {
			continue
		}
		appendLines = append(appendLines, line)
	}
	return appendLines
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
