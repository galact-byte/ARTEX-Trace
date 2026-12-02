package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/internal/assessment"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

// Only the initial, persisted connection action is deterministic. Returning it
// through the SDK's normal completion channel keeps schema validation, tool
// visibility, approval hooks, deadlines, transcripts and evidence unchanged.
// Later analysis still uses the configured model, with the real tool result.
type assessmentInitialProvider struct {
	llm.Provider
	call    assessment.Invocation
	id      string
	pending bool
}

func assessmentProvider(base llm.Provider, intent *db.Node, tools ...actool.CoreTool) llm.Provider {
	var payload struct {
		Check string                 `json:"assessment_check_id"`
		Call  *assessment.Invocation `json:"assessment_call"`
	}
	if intent == nil || json.Unmarshal(intent.Payload, &payload) != nil || payload.Check == "" || payload.Call == nil {
		return base
	}
	call := *payload.Call
	if call.Tool == "inspect_web_flow" {
		var names []string
		for _, t := range tools {
			if strings.HasPrefix(t.Name(), "mcp__") && strings.HasSuffix(t.Name(), "__inspect_web_flow") {
				names = append(names, t.Name())
			}
		}
		// An ambiguous or missing browser stays unresolved. The normal SDK gate
		// records an unknown-tool result instead of selecting another session.
		if len(names) == 1 {
			call.Tool = names[0]
		}
	}
	return &assessmentInitialProvider{Provider: base, call: call, id: fmt.Sprintf("assessment_init_%d", intent.ID), pending: true}
}

func (p *assessmentInitialProvider) initial(req llm.CompletionRequest) (llm.ContentBlock, bool) {
	if !p.pending || len(req.Tools) == 0 {
		return llm.ContentBlock{}, false
	}
	for _, m := range req.Messages {
		for _, b := range m.Content {
			if b.ID == p.id || b.ToolUseID == p.id {
				p.pending = false
				return llm.ContentBlock{}, false
			}
		}
	}
	name := p.call.Tool
	input, _ := json.Marshal(p.call.Arguments)
	present, deferred := false, false
	for _, t := range req.Tools {
		present = present || t.Name == name
		deferred = deferred || t.Name == actool.ExecuteExtraToolName
	}
	if !present && deferred {
		input, _ = json.Marshal(map[string]any{"tool_name": name, "params": p.call.Arguments})
		name = actool.ExecuteExtraToolName
	}
	p.pending = false
	return llm.ContentBlock{Type: llm.BlockToolUse, ID: p.id, Name: name, Input: input}, true
}

func (p *assessmentInitialProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if use, ok := p.initial(req); ok {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("【本机编排】执行此检查保存的接入步骤，结果交由模型复核。"), use}}, "tool_use", llm.Usage{}, nil
	}
	return p.Provider.Complete(ctx, req)
}
func (p *assessmentInitialProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		use, ok := p.initial(req)
		if !ok {
			for ev, err := range p.Provider.Stream(ctx, req) {
				if !yield(ev, err) {
					return
				}
			}
			return
		}
		for _, ev := range []llm.StreamEvent{
			{Type: llm.SEMessageStart},
			{Type: llm.SETextDelta, Text: "【本机编排】执行此检查保存的接入步骤，结果交由模型复核。"},
			{Type: llm.SEToolUseStart, ToolID: use.ID, ToolName: use.Name},
			{Type: llm.SEToolInputJSON, Text: string(use.Input)},
			{Type: llm.SEMessageDelta, StopReason: "tool_use"},
			{Type: llm.SEMessageStop},
		} {
			if !yield(ev, nil) {
				return
			}
		}
	}
}
