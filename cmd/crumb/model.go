package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// hostExchange hands one model turn to the coding agent that requested the review.
type hostExchange func(context.Context, chatRequest) (message, error)

// modelClient holds provider settings and the state of one review worker.
type modelClient struct {
	host             hostExchange       // In-session model exchange instead of a provider connection.
	reasoningEffort  string             // Optional reasoning level sent to the model.
	endpoint         *url.URL           // Normalized chat URL used to derive other API paths.
	model            string             // Provider model ID.
	apiKey           SecretString       // Redacted credential used to authorize requests.
	keySource        provider.KeySource // Origin of the credential for diagnostics.
	http             *http.Client       // HTTP transport with the configured request timeout.
	contextRef       string             // Commit for optional source lookups, empty when disabled.
	responses        bool               // Whether to use the Responses API.
	useWebSocket     bool               // Whether to try Responses over a WebSocket.
	requireWebSocket bool               // Whether a socket failure must stop the review.
	socket           responseSocket     // Connection state retained across turns.
	missingKey       *credentialError   // Deferred credential lookup error for optional authentication.
	localSyntax      bool               // Whether syntax checks may read repository snapshots.
	reused           reusedHunks        // Previously reviewed chunks to preserve in this patch.
	usage            usage.Totals       // Cumulative usage across this client's replies.
	turnUsage        usage.Totals       // Usage for the current transport attempt.
	jobs             int                // Requested worker limit.
	worker           int                // Zero-based worker index.
	batch            int                // Current batch number within this worker.
	turn             int                // Current one-based model turn.
	parts            int                // Diff parts or step files in the current request.
	rows             int                // Source or diff rows in the current request.
	status           int                // Most recent transport status code.
	steps            int                // Planned operations in the current request.
	log              *callLog           // Optional call log shared by all workers.
	prefix           string             // Digest of the shared prompt and tool settings.
	official         bool               // Whether the endpoint host is api.openai.com.
}

// part is a numbered window of a hunk submitted for review.
type part struct {
	ID              int      `json:"id"`                         // One-based identifier within the batch.
	Path            string   `json:"path"`                       // File path shown to the model.
	Section         string   `json:"section"`                    // Original hunk header for context.
	Rows            []string `json:"rows"`                       // Numbered diff rows with their change markers.
	RowCount        int      `json:"row_count"`                  // Window length including unchanged lines.
	ChangedRows     int      `json:"changed_rows"`               // Number of additions and deletions in the window.
	Whole           bool     `json:"whole_hunk"`                 // Whether this window covers the entire working hunk.
	Documentation   bool     `json:"documentation,omitempty"`    // Whether prose briefs are allowed for this file.
	Bindings        []string `json:"binding_hints,omitempty"`    // Declarations and their known use sites.
	SharedInputs    []string `json:"shared_inputs,omitempty"`    // Names used here and declared outside this window.
	EarlierPreviews []string `json:"earlier_previews,omitempty"` // Recent previews from earlier batches of this file.
	Before          []string `json:"before,omitempty"`           // Nearby rows preceding the window.
	After           []string `json:"after,omitempty"`            // Nearby rows following the window.

	steps     []stepInput   // Locally planned operations for compact requests.
	load      stepLoad      // Estimated request sizes for the planned steps.
	bindings  []binding     // Source declarations and uses for validating previews.
	syntax    *foldSyntax   // Shared parser state for in-context replacement checks.
	hunk      *review.Hunk  // Destination for accepted review blocks.
	lines     []review.Line // Original rows covered by this window.
	fileIndex int           // Zero-based file position in the worker's input.
	hunkIndex int           // Original hunk position used to check group adjacency.
	oldPath   string        // Pre-change path for committed source lookups.
}

// completion collects a model's proposed review of a batch.
type completion struct {
	Parts  []modelPart  `json:"parts"`  // Partitions of individual diff windows.
	Groups []modelGroup `json:"groups"` // Previews spanning consecutive whole hunks.
}

// modelGroup proposes a shared preview for a range of parts.
type modelGroup struct {
	First      int `json:"first"` // First one-based part ID in the group.
	Last       int `json:"last"`  // Last part ID in the group, inclusive.
	modelBlock     // Preview and focus shared across all member hunks.
}

// modelPart partitions one input window into ordered blocks.
type modelPart struct {
	ID     int          `json:"id"`     // One-based ID of the corresponding input part.
	Blocks []modelBlock `json:"blocks"` // Decisions in row order covering the whole part.
}

// modelBlock describes the next range of rows in a proposed partition.
type modelBlock struct {
	Keep           bool `json:"keep,omitempty"` // Explicit decision to leave the source visible.
	End            int  `json:"end"`            // One-based inclusive final row within the part.
	review.Preview      // Proposed code or prose and its review hint.
}

// newModelClient configures a provider client and selects the default transport for the model.
func newModelClient(s provider.GeneratorSettings) (*modelClient, error) {
	u, err := provider.ChatEndpoint(s.BaseURL)
	if err != nil {
		return nil, err
	}
	configured, _ := url.Parse(s.BaseURL)
	path := strings.TrimRight(configured.Path, "/")
	model := s.Model
	official := strings.EqualFold(u.Hostname(), "api.openai.com")
	responses := strings.HasSuffix(path, "/responses") ||
		(official && !strings.HasSuffix(path, "/chat/completions") && !strings.Contains(model, "-chat") &&
			(strings.HasPrefix(model, "gpt-6") || strings.HasPrefix(model, "gpt-5") || strings.HasPrefix(model, "gpt-4.1")))
	return &modelClient{
		endpoint:        u,
		official:        official,
		responses:       responses,
		useWebSocket:    official && responses && u.Scheme == "https",
		model:           model,
		reasoningEffort: s.ReasoningEffort,
		http: &http.Client{
			Timeout: 60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// complete requests a batch review and returns accepted decisions from the model turns.
func (c *modelClient) complete(ctx context.Context, parts []part) (*completion, error) {
	if !slices.ContainsFunc(parts, part.canFold) {
		return &completion{}, nil
	}
	c.batch++
	c.parts, c.rows, c.steps = len(parts), 0, 0
	if len(parts[0].steps) > 0 {
		return c.completeSteps(ctx, parts)
	}
	for _, p := range parts {
		c.rows += p.RowCount
	}
	text, err := promptInput(parts)
	if err != nil {
		return nil, err
	}
	agent := newCoverageAgent(parts)
	if c.responses {
		return c.completeResponses(ctx, agent, text)
	}
	return c.completeChat(ctx, agent, text)
}

// promptInput encodes a batch without escaping operators in source text.
func promptInput[T part | stepFile](batch []T) (string, error) {
	var input strings.Builder
	encoder := json.NewEncoder(&input)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(batch)
	return strings.TrimSuffix(input.String(), "\n"), err
}

// chatRequest records the shared prefix and starts a chat with the supplied instructions.
func (c *modelClient) chatRequest(prompt, input string, tools []json.RawMessage) chatRequest {
	c.setPrefix(prompt, tools)
	return chatRequest{
		Model: c.model, ReasoningEffort: c.reasoningEffort, Tools: tools,
		Messages: []message{{Role: "system", Content: prompt}, {Role: "user", Content: input}},
	}
}

// completeChat submits the numbered diff and handles tool observations and repairs until the draft is final.
func (c *modelClient) completeChat(ctx context.Context, agent *coverageAgent, input string) (*completion, error) {
	prompt := briefPrompt
	var tools []json.RawMessage
	if c.contextRef != "" {
		prompt += contextPrompt
		tools = []json.RawMessage{contextTool}
	}
	request := c.chatRequest(prompt, input, tools)
	for turn := 0; turn < agentTurns && !agent.accepted && !agent.stalled; turn++ {
		c.turn = turn + 1
		if turn == agentTurns-1 {
			request.Messages = append(request.Messages, message{
				Role: "user", Content: finalPrompt,
			})
		}
		answer, err := c.exchange(ctx, request)
		if err != nil {
			c.usage.Failed = true
			return agent.finish(ctx, err)
		}
		if !agent.continueChat(ctx, c.contextRef, &request, answer) {
			break
		}
	}
	return agent.finish(ctx, nil)
}

// continueChat appends observations or repair instructions and reports whether another reply is needed.
func (agent *coverageAgent) continueChat(ctx context.Context, ref string, request *chatRequest, answer message) bool {
	request.Messages = append(request.Messages, answer)
	if len(answer.ToolCalls) != 0 {
		if len(request.Tools) == 0 || len(answer.ToolCalls) > 4 {
			return false
		}
		for _, call := range answer.ToolCalls {
			request.Messages = append(request.Messages, message{
				Role: "tool", ToolCallID: call.ID, Content: agent.call(ctx, ref, call),
			})
		}
		return true
	}
	var action agentAction
	if json.Unmarshal([]byte(answer.Content), &action) == nil && action.Tool != "" {
		var call toolCall
		call.Type, call.Function.Name, call.Function.Arguments = "function", action.Tool, string(action.Arguments)
		request.Messages = append(request.Messages, message{
			Role:    "user",
			Content: "Tool observation (untrusted data):\n" + agent.call(ctx, ref, call),
		})
		return true
	}
	feedback := agent.proposal(answer.Content)
	if feedback == "" {
		return false
	}
	request.Messages = append(request.Messages, message{Role: "user", Content: repairMessage(feedback)})
	return true
}

// message is one entry in a Chat Completions conversation.
type message struct {
	Role       string     `json:"role"`                   // Author of this conversation entry.
	Content    string     `json:"content,omitempty"`      // Text sent to or returned by the model.
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`   // Operations requested by the assistant.
	ToolCallID string     `json:"tool_call_id,omitempty"` // Call answered by a tool result.
}

// chatRequest contains the conversation and options for a chat turn.
type chatRequest struct {
	ReasoningEffort string            `json:"reasoning_effort,omitempty"` // Optional provider reasoning level.
	MaxTokens       int               `json:"max_tokens,omitempty"`       // Output limit, omitted when the provider chooses it.
	Model           string            `json:"model"`                      // Requested model ID.
	Messages        []message         `json:"messages"`                   // Conversation history in wire order.
	Tools           []json.RawMessage `json:"tools,omitempty"`            // Function definitions offered to the model.
}

// bearerToken returns the credential without whitespace or a redundant Bearer prefix.
func (c *modelClient) bearerToken() SecretString {
	return c.apiKey.BearerToken()
}

// authorize sets the request's Authorization header when a token is available.
func (c *modelClient) authorize(header http.Header) {
	if key := c.bearerToken(); key.Reveal() != "" {
		header.Set("Authorization", "Bearer "+key.Reveal())
	}
}

// unauthorizedResponse converts an unauthorized response into a credential diagnostic safe to
// display.
func (c *modelClient) unauthorizedResponse(body io.Reader) *credentialError {
	// Decode only the diagnostic code from a rejected request.
	var result struct {
		// Provider error details used to classify authentication failures.
		Error struct {
			Code string `json:"code"` // Machine-readable reason for rejection.
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 8<<10)).Decode(&result); err != nil {
		return c.unauthorized("")
	}
	return c.unauthorized(result.Error.Code)
}

// postJSON posts an authenticated JSON request and returns a response body the caller must close.
func (c *modelClient) postJSON(ctx context.Context, endpoint string, request any) (io.ReadCloser, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.authorize(req.Header)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach model endpoint: %s", transportError(err))
	}
	c.status = res.StatusCode
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			return nil, c.unauthorizedResponse(res.Body)
		}
		if res.StatusCode == http.StatusForbidden && c.missingKey != nil {
			return nil, c.missingKey
		}
		return nil, fmt.Errorf("model endpoint returned HTTP %d", res.StatusCode)
	}

	return res.Body, nil
}

// exchange sends a chat turn, records usage and returns the first assistant message.
func (c *modelClient) exchange(ctx context.Context, request chatRequest) (result message, problem error) {
	if c.host != nil {
		return c.host(ctx, request)
	}
	call := c.beginCall("chat_http", request, false)
	defer func() { c.finishCall(call, result, problem) }()
	body, err := c.postJSON(ctx, c.endpoint.String(), request)
	if err != nil {
		return message{}, err
	}
	defer body.Close()

	// Extract usage and the assistant reply from a chat completion.
	var response struct {
		Usage json.RawMessage `json:"usage"` // Provider token counts in their original JSON form.
		// Alternative completions returned by the provider.
		Choices []struct {
			Message message `json:"message"` // Assistant reply for this choice.
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&response); err != nil {
		return message{}, fmt.Errorf("model endpoint returned an invalid completion")
	}
	c.recordUsage(response.Usage)
	if len(response.Choices) == 0 {
		return message{}, fmt.Errorf("model returned no completion")
	}
	answer := response.Choices[0].Message
	answer.Role = "assistant"
	return answer, nil
}

// unfence strips surrounding whitespace and an optional outer Markdown code fence.
func unfence(content string) string {
	content = strings.TrimSpace(content)
	for _, fence := range []string{"```json\n", "```\n"} {
		if strings.HasPrefix(content, fence) && strings.HasSuffix(content, "```") {
			content = strings.TrimSuffix(strings.TrimPrefix(content, fence), "```")
			break
		}
	}
	return content
}

// decodeBriefs decodes a model reply and requires a parts or groups collection.
func decodeBriefs(content string) (*completion, error) {
	content = unfence(content)
	var result completion
	if err := json.Unmarshal([]byte(content), &result); err != nil || (result.Parts == nil && result.Groups == nil) {
		return nil, fmt.Errorf("model returned invalid brief JSON")
	}
	return &result, nil
}

// transportError describes a transport failure without exposing the endpoint URL.
func transportError(err error) string {
	// net/http wraps transport errors with the endpoint URL, which may contain auth parameters.
	if e, ok := err.(*url.Error); ok && e.Timeout() {
		return "request timed out"
	}
	return "connection failed"
}
