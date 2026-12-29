package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dronrider/devkit/internal/drafttx"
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
	doc, tail, _ := flushMoveStages(root, id, now, nil, nil)
	return doc, tail
}

func flushMoveStages(root, id string, now time.Time, capture *uiCaptureCommit, snapshot *boardCommitSnapshot) (string, string, error) {
	rel := filepath.Join("docs", "tasks", id+".md")
	path := filepath.Join(root, rel)
	var data, next []byte
	var written int
	var retained stage.Record
	home, main := stage.Home(), taskMainRoot(root)
	_, err := stage.FlushTo(home, main, id, func(batch stage.Record) error {
		var before drafttx.Image
		if snapshot != nil {
			before = snapshot.files[rel].After
		} else {
			var err error
			before, err = drafttx.Read(path)
			if err != nil {
				return err
			}
		}
		if !before.Exists {
			return fmt.Errorf("файл задачи %s отсутствует", path)
		}
		data = before.Data
		lines := stage.Lines(batch.UntransferredStages(string(data)), now)
		if len(lines) != 0 {
			next = []byte(stage.InsertIntoSection(string(data), stageSection, append(lines, batch.BatchMarker())...))
			if snapshot != nil {
				after := before
				after.Data = next
				if err := snapshot.install(root, []drafttx.Change{{Path: rel, Before: before, After: after}}); err != nil {
					return err
				}
			} else if err := drafttx.ReplaceLocal(path, next, os.FileMode(before.Mode)); err != nil {
				return err
			}
			written = len(lines)
		}
		if snapshot != nil {
			retained = batch
			return stage.ErrKeepBatch
		}
		return nil
	})
	if err == nil && retained.Batch != "" {
		cliAfterUnlock = append(cliAfterUnlock, func() string {
			if err := stage.ConfirmBatch(home, main, id, retained); err != nil {
				return fmt.Sprintf("\n%s: пакет этапов сохранён в журнале: %v", id, err)
			}
			return ""
		})
	}
	tail := ""
	if err != nil {
		tail = fmt.Sprintf(", перенос этапов не завершён: %v", err)
	}
	if written == 0 {
		return "", tail, err
	}
	if capture != nil {
		for i := range capture.changes {
			change := &capture.changes[i]
			if change.Path == rel && bytes.Equal(change.After.Data, data) {
				change.After.Data = next
				break
			}
		}
	}
	return rel, fmt.Sprintf(", этапов в ход работы: %d", written) + tail, err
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
