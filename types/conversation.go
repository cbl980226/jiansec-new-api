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
}
