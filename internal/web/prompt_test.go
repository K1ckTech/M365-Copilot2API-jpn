package web

import (
	"strings"
	"testing"
)

func TestFlattenPromptMessagesOmitsUserPrefixForPlainUserTurns(t *testing.T) {
	tests := []struct {
		name     string
		messages []oaiMsg
		wantSend string
		wantLog  string
	}{
		{
			name:     "single user message",
			messages: []oaiMsg{{Role: "user", Content: "こんにちは"}},
			wantSend: "こんにちは",
			wantLog:  "[user]\nこんにちは",
		},
		{
			name:     "empty role defaults to user",
			messages: []oaiMsg{{Role: "", Content: "hello"}},
			wantSend: "hello",
			wantLog:  "[user]\nhello",
		},
		{
			name: "multiple plain user messages",
			messages: []oaiMsg{
				{Role: "user", Content: "first line"},
				{Role: "user", Content: "second line"},
			},
			wantSend: "first line\n\nsecond line",
			wantLog:  "[user]\nfirst line\n\n[user]\nsecond line",
		},
		{
			name: "blank system with single user",
			messages: []oaiMsg{
				{Role: "system", Content: "   "},
				{Role: "user", Content: "only user"},
			},
			wantSend: "only user",
			wantLog:  "[user]\nonly user",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotSend, _ := flattenPromptMessages(tc.messages, nil)
			if gotSend != tc.wantSend {
				t.Fatalf("flattenPromptMessages() = %q, want %q", gotSend, tc.wantSend)
			}
			gotLog := formatPromptMessagesForLog(tc.messages)
			if gotLog != tc.wantLog {
				t.Fatalf("formatPromptMessagesForLog() = %q, want %q", gotLog, tc.wantLog)
			}
		})
	}
}

func TestFlattenPromptMessagesKeepsRoleTagsWhenMixedRolesOrHistory(t *testing.T) {
	tests := []struct {
		name     string
		messages []oaiMsg
		want     string
	}{
		{
			name: "system and user",
			messages: []oaiMsg{
				{Role: "system", Content: "Be concise."},
				{Role: "user", Content: "Hello"},
			},
			want: "[system]\nBe concise.\n\n[user]\nHello",
		},
		{
			name: "developer and user",
			messages: []oaiMsg{
				{Role: "developer", Content: "Use Japanese."},
				{Role: "user", Content: "Hi"},
			},
			want: "[system]\nUse Japanese.\n\n[user]\nHi",
		},
		{
			name: "multi-turn history replay",
			messages: []oaiMsg{
				{Role: "user", Content: "Q1"},
				{Role: "assistant", Content: "A1"},
				{Role: "user", Content: "Q2"},
			},
			want: "[user]\nQ1\n\n[assistant]\nA1\n\n[user]\nQ2",
		},
		{
			name: "tool call and tool result",
			messages: []oaiMsg{
				{
					Role: "assistant",
					ToolCalls: []map[string]any{{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      "lookup",
							"arguments": `{"q":"test"}`,
						},
					}},
				},
				{Role: "tool", ToolCallID: "call_1", Content: "result ok"},
			},
			want: "[assistant tool_calls]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := flattenPromptMessages(tc.messages, nil)
			if tc.name == "tool call and tool result" {
				if !strings.Contains(got, tc.want) || !strings.Contains(got, "[tool result id=call_1]\nresult ok") {
					t.Fatalf("flattenPromptMessages() = %q, missing expected tool markers", got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("flattenPromptMessages() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFlattenPromptMessagesIncrementalTurnAndMultimodal(t *testing.T) {
	history := []oaiMsg{
		{Role: "system", Content: "System instruction"},
		{Role: "user", Content: "Turn 1"},
		{Role: "assistant", Content: "Reply 1"},
		{Role: "user", Content: []any{
			map[string]any{"type": "text", "text": "Describe this image"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
		}},
	}
	incPrompt, incAtt := flattenPromptMessages(history[3:], nil)
	if incPrompt != "Describe this image" {
		t.Fatalf("incremental prompt = %q, want %q", incPrompt, "Describe this image")
	}
	if len(incAtt) != 1 || incAtt[0].Type != "image" {
		t.Fatalf("incremental attachments = %#v, want 1 image", incAtt)
	}
	if gotLog := formatPromptMessagesForLog(history[3:]); gotLog != "[user]\nDescribe this image" {
		t.Fatalf("incremental log = %q, want %q", gotLog, "[user]\nDescribe this image")
	}
}
