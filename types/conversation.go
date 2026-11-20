package types

// ConversationPart is a retained, read-only fragment of a model interaction.
type ConversationPart struct {
	Role      string `json:"role"`
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

type ConversationContent struct {
	Purpose string             `json:"purpose,omitempty"`
	Input   []ConversationPart `json:"input"`
	Output  []ConversationPart `json:"output"`
	Audit   *ConversationAudit `json:"audit,omitempty"`
}

// ConversationAudit is the policy and evidence for a single model request.
// Matched values remain in the access-controlled original transcript.
type ConversationAudit struct {
	Mode             string                     `json:"mode"`
	Group            string                     `json:"group"`
	Findings         []ConversationAuditFinding `json:"findings"`
	Attempts         []ConversationAuditAttempt `json:"attempts"`
	OmittedFindings  int                        `json:"omitted_findings,omitempty"`
	InspectionFailed bool                       `json:"inspection_failed,omitempty"`
}

type ConversationAuditFinding struct {
	Category string `json:"category"`
	Rule     string `json:"rule"`
	Path     string `json:"path"`
	Role     string `json:"role,omitempty"`
	Count    int    `json:"count"`
	Action   string `json:"action,omitempty"`
}

type ConversationAuditAttempt struct {
	ChannelID       int                        `json:"channel_id,omitempty"`
	Destination     string                     `json:"destination,omitempty"`
	Outcome         string                     `json:"outcome"`
	ContentStatus   string                     `json:"content_status,omitempty"`
	Findings        []ConversationAuditFinding `json:"findings,omitempty"`
	OmittedFindings int                        `json:"omitted_findings,omitempty"`
}
