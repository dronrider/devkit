package uigate

import (
	"strings"
	"testing"

	"github.com/dronrider/devkit/internal/taskform"
)

func TestRecordRoundTripPreservesCard(t *testing.T) {
	doc := "# XR-17\n\n<!--\n" + taskform.UI + "\n-->\n\n" +
		"~~~markdown\n" + taskform.UI + "\n~~~\n\n## DoD\n\nГотово.\n\n## Ход работы\n\nСтрока работы.\n"
	in := testInput(testDesign())
	record := approve(t, in)
	saved, err := DocumentWithRecord(doc, *record)
	if err != nil {
		t.Fatal(err)
	}
	before, after, _, err := section(saved)
	if err != nil || !strings.HasPrefix(saved[after:], "## DoD\n") || !strings.HasPrefix(saved[before:], taskform.UI) {
		t.Fatalf("раздел стоит вне порядка: %v\n%s", err, saved)
	}
	decoded, err := ReadRecord(saved)
	if err != nil {
		t.Fatal(err)
	}
	in.Record = decoded
	checkCode(t, in, Ready, "design-approved")

	decoded.Verification = "Только новое поле"
	updated, err := DocumentWithRecord(saved, *decoded)
	if err != nil {
		t.Fatal(err)
	}
	newBefore, newAfter, _, err := section(updated)
	if err != nil || saved[:before] != updated[:newBefore] || saved[after:] != updated[newAfter:] {
		t.Fatalf("команда затронула посторонние разделы: %v\n%s", err, updated)
	}
}

func TestRecordRejectsAmbiguity(t *testing.T) {
	for _, doc := range []string{
		taskform.UI + "\n\n" + taskform.UI + "\n",
		taskform.UI + "\n\n```json\n{\"version\":1,\"version\":1}\n```\n",
		taskform.UI + "\n\n```json\n{\"version\":1,\"subject\":{\"elements\":{\"button\":\"one\",\"button\":\"two\"}}}\n```\n",
		taskform.UI + "\n\n```json\n{\"version\":1,\"unknown\":true}\n```\n",
	} {
		if _, err := ReadRecord(doc); err == nil {
			t.Fatalf("неоднозначный раздел прочитан: %s", doc)
		}
	}
	doc := taskform.UI + "\n\n```json\n{\"version\":3,\"unknown\":true}\n```\n"
	record, err := ReadRecord(doc)
	if err != nil || record == nil {
		t.Fatalf("версия не прочитана: %v", err)
	}
	checkCode(t, Input{Task: testTask, Record: record}, Error, "unknown-version")
}
