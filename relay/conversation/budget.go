package conversation

import (
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/types"
)

const (
	textBudget = 64 << 10
	toolBudget = 8 << 10
	maxParts   = 256
)

type retainedPart struct {
	types.ConversationPart
	key      string
	priority int
}
type direction struct {
	parts     []retainedPart
	next      int
	truncated bool
}

func clip(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return strings.Clone(text), false
	}
	end := max(0, limit)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return strings.Clone(text[:end]), true
}
func (d *direction) newUserMessage() {
	for i := range d.parts {
		if d.parts[i].priority == 0 {
			d.parts[i].priority = 3
		}
	}
}
func (d *direction) put(key string, part types.ConversationPart, priority int, appendText bool, tool bool) {
	limit := textBudget
	if tool {
		limit = toolBudget
	}
	part.Name, _ = clip(part.Name, 255)
	part.CallID, _ = clip(part.CallID, 255)
	at := -1
	if key != "" {
		for i := range d.parts {
			if d.parts[i].key == key {
				at = i
				break
			}
		}
	}
	if at >= 0 {
		previous := d.parts[at]
		if appendText {
			if previous.Truncated {
				part.Text = ""
				part.Truncated = true
			}
			part.Text = previous.Text + part.Text
			part.Truncated = part.Truncated || previous.Truncated
		}
		if part.Name == "" {
			part.Name = previous.Name
		}
		if part.CallID == "" {
			part.CallID = previous.CallID
		}
	}
	text, cut := clip(part.Text, limit)
	part.Text, part.Truncated = text, part.Truncated || cut
	if at < 0 {
		d.parts = append(d.parts, retainedPart{ConversationPart: part, key: key, priority: priority})
	} else {
		d.parts[at] = retainedPart{ConversationPart: part, key: key, priority: priority}
	}
	d.truncated = d.truncated || part.Truncated
	total := 0
	for _, p := range d.parts {
		total += len(p.Text)
	}
	for priority := 3; priority >= 0 && total > textBudget; priority-- {
		for i := range d.parts {
			p := &d.parts[i]
			if p.priority != priority || total <= textBudget {
				continue
			}
			old := len(p.Text)
			p.Text, _ = clip(p.Text, max(0, old-(total-textBudget)))
			if len(p.Text) < old {
				p.Truncated = true
				d.truncated = true
				total -= old - len(p.Text)
			}
		}
	}
	if len(d.parts) > maxParts {
		worst := 0
		for i := range d.parts {
			if d.parts[i].priority > d.parts[worst].priority {
				worst = i
			}
		}
		d.parts = append(d.parts[:worst], d.parts[worst+1:]...)
		d.truncated = true
	}
}
func (d *direction) content(inputRanges map[string]types.ConversationPartRanges) []types.ConversationPart {
	out := make([]types.ConversationPart, len(d.parts))
	for i, p := range d.parts {
		out[i] = p.ConversationPart
		out[i].ConversationPartRanges = inputRanges[p.key]
	}
	return out
}
