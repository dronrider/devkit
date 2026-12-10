// Package quotareport задаёт ответ agentctl на запрос части тика дашборда.
package quotareport

type Result struct {
	Failures []Failure `json:"failures"`
}

type Failure struct {
	Harness    string `json:"harness,omitempty"` // Пусто при отказе всей части тика.
	Reason     string `json:"reason"`
	Diagnostic string `json:"diagnostic,omitempty"` // Текст отдельного отказа для журнала.
}
