package web

import (
	"fmt"
	"m365-copilot2api/internal/chathub"
	"strings"
)

type renderedPromptPart struct {
	role       string
	text       string
	toolCalls  []map[string]any
	toolCallID string
}

func flattenPromptMessagesBudgeted(messages []oaiMsg, attachments []chathub.Attachment, budget int) (string, []chathub.Attachment, bool, error) {
	truncatedMsgs, truncated, err := slidingWindow(messages, budget)
	if err != nil {
		return "", attachments, false, err
	}
	prompt, atts := flattenPromptMessages(truncatedMsgs, attachments)
	return prompt, atts, truncated, nil
}

func flattenAtomsAlias(atoms []contextAtom, attachments []chathub.Attachment) (string, []chathub.Attachment) {
	return flattenAtoms(atoms, attachments)
}

func flattenPromptMessages(messages []oaiMsg, attachments []chathub.Attachment) (string, []chathub.Attachment) {
	systemParts, parts, atts := collectPromptParts(messages, attachments)
	return renderPromptParts(systemParts, parts, false), atts
}

func formatPromptMessagesForLog(messages []oaiMsg) string {
	systemParts, parts, _ := collectPromptParts(messages, nil)
	return renderPromptParts(systemParts, parts, true)
}

func collectPromptParts(messages []oaiMsg, attachments []chathub.Attachment) ([]string, []renderedPromptPart, []chathub.Attachment) {
	var systemParts []string
	var rest []oaiMsg
	for _, m := range messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "system" || role == "developer" {
			txt, sysFiles := parseContent(m.Content)
			attachments = append(attachments, sysFiles...)
			txt = strings.TrimSpace(txt)
			if txt != "" {
				systemParts = append(systemParts, txt)
			}
		} else {
			rest = append(rest, m)
		}
	}
	parts := make([]renderedPromptPart, 0, len(rest))
	for _, m := range rest {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "" {
			role = "user"
		}
		content := m.Content
		if role == "tool" {
			switch v := content.(type) {
			case nil:
				content = ""
			case string:
			default:
				content = mustJSON(v)
			}
		}
		txt, files := parseContent(content)
		attachments = append(attachments, files...)
		txt = strings.TrimSpace(txt)
		if len(m.ToolCalls) > 0 {
			parts = append(parts, renderedPromptPart{role: role, text: txt, toolCalls: m.ToolCalls})
			continue
		}
		if role == "tool" {
			parts = append(parts, renderedPromptPart{role: role, text: compactToolResult(txt, 4000), toolCallID: m.ToolCallID})
			continue
		}
		if txt == "" {
			continue
		}
		parts = append(parts, renderedPromptPart{role: role, text: txt})
	}
	return systemParts, parts, attachments
}

func renderPromptParts(systemParts []string, parts []renderedPromptPart, alwaysTagRoles bool) string {
	if !alwaysTagRoles && len(systemParts) == 0 && len(parts) > 0 {
		plainUserOnly := true
		for _, p := range parts {
			if p.role != "user" || len(p.toolCalls) > 0 {
				plainUserOnly = false
				break
			}
		}
		if plainUserOnly {
			texts := make([]string, 0, len(parts))
			for _, p := range parts {
				texts = append(texts, p.text)
			}
			return strings.TrimSpace(strings.Join(texts, "\n\n"))
		}
	}
	var b strings.Builder
	if len(systemParts) > 0 {
		b.WriteString("\n[system]\n")
		b.WriteString(strings.Join(systemParts, "\n"))
		b.WriteString("\n")
	}
	for _, p := range parts {
		if len(p.toolCalls) > 0 {
			if p.text != "" {
				b.WriteString(fmt.Sprintf("\n[%s]\n%s\n", p.role, p.text))
			}
			b.WriteString(fmt.Sprintf("\n[%s tool_calls]\n%s\n", p.role, mustJSON(p.toolCalls)))
			continue
		}
		if p.role == "tool" {
			b.WriteString(fmt.Sprintf("\n[tool result id=%s]\n%s\n", p.toolCallID, p.text))
			continue
		}
		b.WriteString(fmt.Sprintf("\n[%s]\n%s\n", p.role, p.text))
	}
	return strings.TrimSpace(b.String())
}
