package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dronrider/devkit/internal/draftmeta"
	"github.com/dronrider/devkit/internal/taskform"
	"github.com/dronrider/devkit/internal/uigate"
)

func prepareTaskBody(root, id string, p AddParams, rank string) (string, bool, error) {
	if _, err := os.Stat(taskFileAbs(root, id)); err == nil && p.BodyFile != taskFileAbs(root, id) {
		return "", false, fmt.Errorf("файл задачи %s уже существует", id)
	} else if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	draft, err := os.ReadFile(draftPath(root, id))
	promoted := err == nil
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	if promoted && p.BodyFile != "" {
		return "", false, fmt.Errorf("--body-file несовместим с оформлением черновика --id: заполните сам черновик")
	}
	body := fmt.Sprintf("# %s: %s\n", id, p.Title)
	switch {
	case promoted:
		header, err := draftmeta.Parse(draft)
		if err != nil {
			return "", false, fmt.Errorf("%s: %w", draftPath(root, id), err)
		}
		body = renderTaskFromDraft(id, p.Title, rank, string(draft), time.Now().Format(draftDateLayout))
		if header.Lock == "locked" {
			protected, err := draftmeta.ProtectRecord([]byte(body))
			if err != nil {
				return "", false, err
			}
			body = string(protected)
		}
	case p.BodyFile != "":
		data := p.bodyData
		if !p.bodyRead {
			data, err = readAddBody(p.BodyFile)
			if err != nil {
				return "", false, err
			}
		}
		text := strings.TrimSpace(string(data))
		if strings.HasPrefix(text, "# ") {
			_, text, _ = strings.Cut(text, "\n")
		}
		body += "\n" + strings.TrimSpace(text) + "\n"
		if needsDoD(p.Type, p.Title) {
			body = taskform.WithRankFormula(body, rank)
		}
		if needsDoD(p.Type, p.Title) && !hasStageSection(body) {
			body = taskform.InsertSection(body, taskform.Stages, "")
		}
	}
	if needsDoD(p.Type, p.Title) {
		if err := taskform.ValidateTask(body); err != nil {
			return "", false, fmt.Errorf("%s: %w (прямое создание: --body-file <путь>)", id, err)
		}
	}
	if err := validateAddUI(root, id, p, body, promoted); err != nil {
		return "", false, err
	}
	return body, promoted, nil
}

func readAddBody(path string) ([]byte, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("--body-file: %w", err)
	}
	return data, nil
}

func validateAddUI(root, id string, p AddParams, body string, promoted bool) error {
	if isStagingBoard(root) || (!promoted && p.BodyFile == "") || !needsDoD(p.Type, p.Title) || !uigate.LoadProject(root).Enforced {
		return nil
	}
	if err := validateTaskUI(id, body, p.DeferUIClassification && !promoted); err != nil {
		if promoted {
			return fmt.Errorf("%s: %w; дополните раздел в черновике", id, err)
		}
		return fmt.Errorf("%w; дополните --body-file", err)
	}
	return nil
}

func validateTaskUI(id, body string, allowMissing bool) error {
	record, err := uigate.ReadRecord(body)
	if err == nil {
		switch {
		case record == nil:
			if !allowMissing {
				err = fmt.Errorf("раздел отсутствует или пуст")
			}
		case id != "" && record.Classification.ConsentTask == id:
			err = fmt.Errorf("ссылка на согласие ведёт на эту же задачу")
		default:
			err = record.Classification.Validate()
		}
	}
	if err != nil {
		return fmt.Errorf("Проектирование UI: %w; для задачи без UI укажите role: none, reason и verification", err)
	}
	return nil
}

func hasStageSection(doc string) bool {
	for _, section := range splitSections(doc, "## ") {
		if section.heading == taskform.Stages {
			return true
		}
	}
	return false
}

func taskReady(root string, row *Row) error {
	if !needsDoD(row.Type, row.Title) {
		return nil
	}
	data, err := os.ReadFile(taskFileAbs(root, row.ID))
	if err != nil {
		return fmt.Errorf("%s: постановка: %w", row.ID, err)
	}
	if err := taskform.ValidateTask(string(data)); err != nil {
		return fmt.Errorf("%s: %w", row.ID, err)
	}
	return nil
}
