package uigate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/dronrider/devkit/internal/taskform"
)

const heading = taskform.UI

// ReadRecord returns nil when the section or its contents are absent.
func ReadRecord(doc string) (*Record, error) {
	first, last, body, err := section(doc)
	if err != nil || first == last || strings.TrimSpace(body) == "" {
		return nil, err
	}
	rows := strings.Split(strings.TrimSpace(body), "\n")
	if len(rows) < 3 || strings.TrimSpace(rows[0]) != "```json" || strings.TrimSpace(rows[len(rows)-1]) != "```" {
		return nil, fmt.Errorf("в разделе «Проектирование UI» ожидается один блок JSON")
	}
	data := []byte(strings.Join(rows[1:len(rows)-1], "\n"))
	var schema struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf("раздел «Проектирование UI»: %w", err)
	}
	if schema.Version != 0 && schema.Version != Version {
		return &Record{Classification: Classification{Version: schema.Version}}, nil
	}
	record, err := decodeJSON[Record](data)
	if err != nil {
		return nil, err
	}
	return &record, nil
}

func DocumentWithRecord(doc string, record Record) (string, error) {
	first, last, _, err := section(doc)
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", err
	}
	body := "```json\n" + string(data) + "\n```"
	if first == last {
		return taskform.InsertSection(doc, heading, body), nil
	}
	return doc[:first] + heading + "\n\n" + body + "\n\n" + doc[last:], nil
}

func section(doc string) (first, last int, body string, err error) {
	original := strings.SplitAfter(doc, "\n")
	visible := strings.Split(taskform.VisibleText(doc), "\n")
	fenced, _ := taskform.FenceMask(visible)
	at, start, offset := -1, -1, 0
	for i, line := range visible {
		if !fenced[i] && strings.HasPrefix(line, "## ") {
			isUI := strings.TrimSpace(line) == heading
			if isUI && at >= 0 {
				return 0, 0, "", fmt.Errorf("раздел «Проектирование UI» встречается дважды")
			}
			if at >= 0 && last == 0 {
				last = offset
			}
			if isUI {
				at, start = offset, offset+len(original[i])
			}
		}
		offset += len(original[i])
	}
	if at < 0 {
		return 0, 0, "", nil
	}
	if last == 0 {
		last = len(doc)
	}
	return at, last, doc[start:last], nil
}

func ReadClassification(data []byte) (Classification, error) {
	c, err := decodeJSON[Classification](data)
	if err != nil {
		return c, err
	}
	return c.canonical(), nil
}

func decodeJSON[T any](data []byte) (T, error) {
	var value T
	// The standard decoder silently takes the last duplicate key. Reject the
	// ambiguity before decoding either the current subject or a human answer.
	tokens := json.NewDecoder(bytes.NewReader(data))
	if err := uniqueKeys(tokens); err != nil {
		return value, fmt.Errorf("раздел «Проектирование UI»: %w", err)
	}
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&value); err != nil {
		return value, fmt.Errorf("раздел «Проектирование UI»: %w", err)
	}
	if err := reader.Decode(new(any)); err != io.EOF {
		return value, fmt.Errorf("раздел «Проектирование UI» содержит данные после JSON")
	}
	return value, nil
}

func uniqueKeys(reader *json.Decoder) error {
	token, err := reader.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for reader.More() {
			key, err := reader.Token()
			if err != nil {
				return err
			}
			name := strings.ToLower(key.(string))
			if seen[name] {
				return fmt.Errorf("поле %q встречается дважды", key)
			}
			seen[name] = true
			if err := uniqueKeys(reader); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for reader.More() {
			if err := uniqueKeys(reader); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = reader.Token()
	return err
}
