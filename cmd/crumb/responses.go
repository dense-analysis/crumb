package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// responseRequest carries one turn of a Responses conversation.
// The Responses transport keeps the model's opaque reasoning items in the
// input history. Provider-side storage is disabled for source reviews.
type responseRequest struct {
	Model        string            `json:"model"`                          // Provider model ID.
	Instructions string            `json:"instructions,omitempty"`         // Top-level guidance when sent separately from input.
	CacheOptions map[string]string `json:"prompt_cache_options,omitempty"` // Optional prompt cache settings.
	CacheKey     string            `json:"prompt_cache_key,omitempty"`     // Stable key for requests sharing a prompt prefix.
	Input        []json.RawMessage `json:"input"`                          // Ordered conversation items for this turn.
	Tools        []json.RawMessage `json:"tools,omitempty"`                // Function schemas available to the model.
	Reasoning    map[string]string `json:"reasoning,omitempty"`            // Optional reasoning settings such as effort.
	Include      []string          `json:"include,omitempty"`              // Additional output fields requested from the provider.
	Store        bool              `json:"store"`                          // Whether the provider may retain this response.
	ToolChoice   string            `json:"tool_choice,omitempty"`          // Override controlling tool use on this turn.
}

// responseItem decodes a message or function call from Responses output.
type responseItem struct {
	Type      string `json:"type"`      // Output item kind used to select the decoder.
	CallID    string `json:"call_id"`   // Identifier linking a function call to its result.
	Name      string `json:"name"`      // Requested function name.
	Arguments string `json:"arguments"` // JSON arguments supplied as a string.
	// Ordered segments of an assistant message.
	Content []struct {
		Type string `json:"type"` // Segment kind used to select output text.
		Text string `json:"text"` // Text contributed by this segment.
	} `json:"content"`
}

// completeResponses runs Responses turns and tools until the agent returns a review or an error.
func (c *modelClient) completeResponses(ctx context.Context, agent *coverageAgent, input string) (*completion, error) {
	request, err := c.reviewRequest(input)
	if err != nil {
		return nil, err
	}
	var previousID string
	nextInput := 0
	for turn := 0; turn < agentTurns && !agent.accepted && !agent.stalled; turn++ {
		c.turn = turn + 1
		request.prepareTurn(turn)
		responseID, items, err := c.responsesTurn(ctx, request, previousID, nextInput)
		if err != nil {
			c.usage.Failed = true
			return agent.finish(ctx, err)
		}
		request.Input = append(request.Input, items...)
		previousID, nextInput = responseID, len(request.Input)
		more, err := agent.continueResponses(ctx, c.contextRef, &request, items)
		if err != nil {
			return agent.finish(ctx, err)
		}
		if !more {
			break
		}
	}
	return agent.finish(ctx, nil)
}

// reviewRequest initializes the Responses conversation with the model's supported review tools.
func (c *modelClient) reviewRequest(input string) (responseRequest, error) {
	request := responseRequest{
		Instructions: responsesPrompt,
		Include:      []string{"reasoning.encrypted_content"},
	}
	tools := []json.RawMessage{coverageTool}
	// Custom gateways can request another look at a range of the numbered diff.
	if !c.official {
		tools = []json.RawMessage{inspectTool, coverageTool}
	}
	if c.contextRef != "" {
		tools = append(tools, contextTool)
		request.Instructions += contextPrompt
	}
	for _, raw := range tools {
		// Read the chat function schema for conversion to Responses format.
		var chat struct {
			Function map[string]json.RawMessage `json:"function"` // Raw schema fields to preserve during conversion.
		}
		if err := json.Unmarshal(raw, &chat); err != nil {
			return responseRequest{}, err
		}
		chat.Function["type"] = json.RawMessage(`"function"`)
		function, err := json.Marshal(chat.Function)
		if err != nil {
			return responseRequest{}, err
		}
		request.Tools = append(request.Tools, function)
	}
	c.startResponses(&request, input)
	return request, nil
}

// addInput appends a tool observation or a user instruction to the response history.
func (request *responseRequest) addInput(item map[string]string) {
	raw, _ := json.Marshal(item) // A map containing only strings is always JSON-encodable.
	request.Input = append(request.Input, raw)
}

// prepareTurn sets the repair cache policy and requests a final draft on the last turn.
func (request *responseRequest) prepareTurn(turn int) {
	if turn > 0 && request.CacheOptions != nil {
		// Follow-up messages are likely to be reused during repairs.
		request.CacheOptions["mode"] = "implicit"
	}
	if turn == agentTurns-1 {
		request.ToolChoice = "none"
		request.addInput(map[string]string{"role": "user", "content": finalPrompt})
	}
}

// responseContent extracts ordered tool calls and concatenates the assistant's output text.
func responseContent(items []json.RawMessage) ([]toolCall, string, error) {
	var calls []toolCall
	var text strings.Builder
	for _, raw := range items {
		var item responseItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, "", fmt.Errorf("model returned an invalid Responses item")
		}
		switch item.Type {
		case "function_call":
			var call toolCall
			call.ID, call.Type = item.CallID, "function"
			call.Function.Name, call.Function.Arguments = item.Name, item.Arguments
			calls = append(calls, call)
		case "message":
			for _, content := range item.Content {
				if content.Type == "output_text" {
					text.WriteString(content.Text)
				}
			}
		}
	}
	return calls, text.String(), nil
}

// continueResponses appends tool results or repair feedback and reports whether another turn is needed.
func (agent *coverageAgent) continueResponses(
	ctx context.Context, ref string, request *responseRequest, items []json.RawMessage,
) (bool, error) {
	calls, text, err := responseContent(items)
	if err != nil {
		return false, err
	}
	if len(calls) > 4 {
		return false, nil
	}
	if len(calls) > 0 {
		for _, call := range calls {
			request.addInput(map[string]string{
				"type": "function_call_output", "call_id": call.ID,
				"output": agent.call(ctx, ref, call),
			})
		}
		return true, nil
	}
	feedback := agent.proposal(text)
	if feedback == "" {
		return false, nil
	}
	request.addInput(map[string]string{"role": "user", "content": repairMessage(feedback)})
	return true, nil
}

// exchangeResponses posts a Responses turn over HTTP, records usage and returns the output items.
func (c *modelClient) exchangeResponses(ctx context.Context, endpoint string, request responseRequest) (items []json.RawMessage, problem error) {
	call := c.beginCall("responses_http", request, false)
	defer func() { c.finishCall(call, items, problem) }()
	res, err := c.postJSON(ctx, endpoint, request)
	if err != nil {
		return nil, err
	}
	defer res.Close()
	// Keep complete output items for the next turn.
	var response struct {
		Output []json.RawMessage `json:"output"` // Ordered response items, including opaque reasoning data.
		Usage  json.RawMessage   `json:"usage"`  // Provider token counts for the completed turn.
	}
	if err := json.NewDecoder(io.LimitReader(res, 4<<20)).Decode(&response); err != nil || len(response.Output) == 0 {
		return nil, fmt.Errorf("model returned an invalid Responses result")
	}
	c.recordUsage(response.Usage)
	return response.Output, nil
}

// startResponses initializes the conversation and configures prompt caching for this turn.
// On recent OpenAI models top-level instructions can follow the cacheable
// history. Put persistent guidance before the patch instead. With store=false
// we keep the identical input locally to replay on a different connection.
func (c *modelClient) startResponses(r *responseRequest, input string) {
	r.Model = c.model
	if c.reasoningEffort != "" {
		r.Reasoning = map[string]string{"effort": c.reasoningEffort}
	}
	instructions := r.Instructions
	if c.official && (strings.HasPrefix(c.model, "gpt-6") || strings.HasPrefix(c.model, "gpt-5.6")) {
		block := map[string]any{"type": "input_text", "text": instructions}
		if c.steps == 0 {
			block["prompt_cache_breakpoint"] = map[string]string{"mode": "explicit"}
		}
		developer, _ := json.Marshal(map[string]any{
			"role": "developer", "content": []any{block},
		})
		r.Instructions = ""
		r.Input = append(r.Input, developer)
		mode := "implicit"
		if c.steps > 0 || c.batch > 1 && c.turn == 1 {
			// Planned blocks need one turn. Avoid writing a unique patch to
			// the cache when there's no follow-up to read it.
			mode = "explicit"
		}
		r.CacheOptions = map[string]string{"mode": mode}
	} else if c.official {
		r.CacheKey = "crumb-review-v1"
	}
	c.setPrefix(instructions, r.Tools)
	r.addInput(map[string]string{"role": "user", "content": input})
}
