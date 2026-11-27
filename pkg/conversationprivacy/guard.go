package conversationprivacy

import (
	"context"
	"slices"

	"github.com/QuantumNous/new-api/pkg/astrlinkguard"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/types"
)

// Guard selects the protocol and the model labels for this inspection.
type Guard struct {
	Format     relaytypes.RelayFormat
	Categories []string
	Detect     func(context.Context, []string) ([]astrlinkguard.Span, error)
}

type guardSpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type guardRule struct {
	ID          string      `json:"id"`
	Category    string      `json:"category"`
	Replacement string      `json:"replacement"`
	Spans       []guardSpan `json:"spans"`
}

type guardField struct {
	Path  string      `json:"path"`
	Text  string      `json:"text,omitempty"`
	Role  string      `json:"role"`
	Rules []guardRule `json:"rules,omitempty"`
}

func (g Guard) match(ctx context.Context, body []byte, replacement string) ([]guardField, error) {
	if len(g.Categories) == 0 {
		return nil, nil
	}
	var fields []guardField
	if err := Processor.Engine.CallInto(ctx, &fields, "collectGuardTexts", jsplugin.RawJSON(body), string(g.Format)); err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, nil
	}
	texts := make([]string, len(fields))
	for i := range fields {
		texts[i], fields[i].Text = fields[i].Text, ""
	}
	detect := g.Detect
	if detect == nil {
		detect = astrlinkguard.Detect
	}
	spans, err := detect(ctx, texts)
	if err != nil {
		return fields, err
	}

	// The worker validates UTF-8 boundaries. Its spans are ordered by field
	// and starting byte, so advancing the cursor avoids rescanning long inputs.
	lastField, byteOffset, utf16Offset := -1, 0, 0
	for _, span := range spans {
		if !slices.Contains(g.Categories, span.Label) {
			continue
		}
		if span.TextID != lastField || span.Start < byteOffset {
			lastField, byteOffset, utf16Offset = span.TextID, 0, 0
		}
		text := texts[span.TextID]
		start := utf16Offset + jsplugin.UTF16Len(text[byteOffset:span.Start])
		end := start + jsplugin.UTF16Len(text[span.Start:span.End])
		byteOffset, utf16Offset = span.End, end

		field := &fields[span.TextID]
		id := "astrlink-guard:" + span.Label
		idx := slices.IndexFunc(field.Rules, func(rule guardRule) bool { return rule.ID == id })
		if idx == -1 {
			idx = len(field.Rules)
			field.Rules = append(field.Rules, guardRule{ID: id, Category: types.AstrLinkGuardAuditCategory(span.Label), Replacement: replacement})
		}
		field.Rules[idx].Spans = append(field.Rules[idx].Spans, guardSpan{Start: start, End: end})
	}
	return fields, nil
}
