package main

// workAssignment describes the handoff independently of the work being delegated.
// Role-specific inputs and the durable identity of an attempt sit beside it.
type workAssignment struct {
	Objective    string            `json:"objective"`
	Owner        string            `json:"owner"`
	Assignee     string            `json:"assignee"`
	Inputs       []assignmentInput `json:"inputs"`
	Read         []string          `json:"read"`
	Write        []string          `json:"write"`
	Dependencies []assignmentInput `json:"dependencies"`
	Verification []string          `json:"verification"`
	Evidence     []string          `json:"evidence"`
	Remaining    []string          `json:"remaining"`
	ReturnIf     []string          `json:"return_if"`
}

type assignmentInput struct {
	Source       string `json:"source"`
	Version      string `json:"version"`
	Observation  string `json:"observation,omitempty"`
	RuleLineHash string `json:"rule_line_hash,omitempty"`
}
