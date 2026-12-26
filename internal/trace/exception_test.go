package trace

import (
	"testing"

	"github.com/dronrider/devkit/internal/taskform"
)

func TestExceptionGrammar(t *testing.T) {
	for doc, want := range map[string]bool{
		"- Исключение: ревью (разбор).":             true,
		"- Исключение: Ревью (разбор)":              true,
		"- Исключение: ревью ( )":                   false,
		"- Исключение: ревью (нет конца":            false,
		"- Исключение: ревью (нет (конца)":          false,
		"- Исключение: ревью (текст)..":             false,
		"```md\n- Исключение: ревью (пример).\n```": false,
	} {
		if PlanException(doc, "ревью") != want || taskform.Exception(doc, "ревью") != want {
			t.Errorf("расхождение для %q, ожидается %t", doc, want)
		}
	}
}
