package continuation

type Source struct {
	Adapter   string `json:"adapter"`
	Mode      string `json:"mode"`
	SessionID string `json:"session_id"`
}

type Binding struct {
	ProjectID string `json:"project_id"`
	RunID     string `json:"run_id"`
}

type Event struct {
	Turn             *Turn  `json:"turn,omitempty"`
	Kind             string `json:"kind"`
	ID               string `json:"event_id"`
	ResultID         string `json:"result_id,omitempty"`
	TurnID           string `json:"turn_id,omitempty"`
	AssignmentID     string `json:"assignment_id,omitempty"`
	Attempt          int    `json:"attempt,omitempty"`
	WaitID           string `json:"wait_id,omitempty"`
	QuestionID       string `json:"question_id,omitempty"`
	MessageID        string `json:"message_id,omitempty"`
	Text             string `json:"text,omitempty"`
	DeliveryState    string `json:"delivery_state,omitempty"`
	Deferred         bool   `json:"deferred,omitempty"`
	BeginDelivery    bool   `json:"begin_delivery,omitempty"`
	EvidenceID       string `json:"evidence_id,omitempty"`
	EnvironmentState string `json:"environment_state,omitempty"`
	FinishReason     string `json:"finish_reason,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

type Turn struct {
	ID           string `json:"id"`
	AssignmentID string `json:"assignment_id,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	Completed    bool   `json:"completed"`
}

type Request struct {
	Version       int      `json:"version"`
	Op            string   `json:"op"`
	Source        Source   `json:"source"`
	Binding       *Binding `json:"binding,omitempty"`
	Event         *Event   `json:"event,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	ClaimDelivery bool     `json:"claim_delivery,omitempty"`
}

type Assignment struct {
	ID          string `json:"id"`
	Instruction string `json:"instruction"`
	Attempt     int    `json:"attempt"`
}

type Delivery struct {
	AssignmentID  string `json:"assignment_id"`
	State         string `json:"state"`
	Attempt       int    `json:"attempt"`
	EvidenceID    string `json:"evidence_id,omitempty"`
	ClaimRequired bool   `json:"claim_required,omitempty"`
	ClaimPending  bool   `json:"claim_pending,omitempty"`
}

type Question struct {
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Response struct {
	Retired    bool        `json:"retired,omitempty"`
	Turn       *Turn       `json:"turn,omitempty"`
	Version    int         `json:"version"`
	Outcome    string      `json:"outcome"`
	Reason     string      `json:"reason"`
	ReasonCode string      `json:"reason_code,omitempty"`
	Binding    *Binding    `json:"binding,omitempty"`
	Stage      string      `json:"stage,omitempty"`
	Resume     string      `json:"resume,omitempty"`
	WaitID     string      `json:"wait_id,omitempty"`
	Assignment *Assignment `json:"assignment,omitempty"`
	Delivery   *Delivery   `json:"delivery,omitempty"`
	Question   *Question   `json:"question,omitempty"`
}
