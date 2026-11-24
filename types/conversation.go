package types

// ConversationPart is a retained, read-only fragment of a model interaction.
type ConversationPart struct {
	Role      string `json:"role"`
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
	ConversationPartRanges
}

// ConversationPartRanges describes exact locations within the retained input text.
type ConversationPartRanges struct {
	Ranges          []ConversationRange `json:"ranges,omitempty"`
	RangesTruncated bool                `json:"ranges_truncated,omitempty"`
}

// ConversationRange identifies a match in the original decoded text of one
// input part. Start is inclusive and End exclusive, in UTF-16 code units.
type ConversationRange struct {
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Category string `json:"category"`
	Rule     string `json:"rule,omitempty"`
}

type ConversationContent struct {
	Purpose string             `json:"purpose,omitempty"`
	Input   []ConversationPart `json:"input"`
	Output  []ConversationPart `json:"output"`
	Audit   *ConversationAudit `json:"audit,omitempty"`
}

// ConversationAudit records the policy and structured findings for a single model request.
type ConversationAudit struct {
	Mode              string                     `json:"mode"`
	Group             string                     `json:"group"`
	Findings          []ConversationAuditFinding `json:"findings"`
	Attempts          []ConversationAuditAttempt `json:"attempts"`
	MatchedCategories []string                   `json:"matched_categories,omitempty"`
	OmittedFindings   int                        `json:"omitted_findings,omitempty"`
	InspectionFailed  bool                       `json:"inspection_failed,omitempty"`
	// InputRanges is requested only for ingress and transferred to retained
	// input parts. It is never serialized into the longer-lived audit evidence.
	InputRanges map[string]ConversationPartRanges `json:"-"`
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
	ChannelID         int                        `json:"channel_id,omitempty"`
	Destination       string                     `json:"destination,omitempty"`
	Outcome           string                     `json:"outcome"`
	ContentStatus     string                     `json:"content_status,omitempty"`
	Findings          []ConversationAuditFinding `json:"findings,omitempty"`
	MatchedCategories []string                   `json:"matched_categories,omitempty"`
	OmittedFindings   int                        `json:"omitted_findings,omitempty"`
}
