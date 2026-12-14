package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/secret"
	"github.com/dense-analysis/crumb/internal/usage"
)

// judgeClient sends blind comparisons to the configured chat endpoint.
type judgeClient struct {
	model    string              // Model independent of the generator being evaluated.
	endpoint string              // Chat Completions URL, never written to history.
	key      secret.SecretString // Optional bearer credential for this endpoint alone.
	http     *http.Client        // Bounded transport that refuses redirects.
}

// newJudge validates the destination before any source or credential can be sent.
func newJudge(model, base string, settings provider.EvaluationSettings) (*judgeClient, error) {
	u, err := judgeEndpoint(base)
	if err != nil {
		return nil, err
	}
	key, err := judgeKey(u, settings)
	if err != nil {
		return nil, err
	}
	return &judgeClient{
		model:    model,
		endpoint: u.String(),
		key:      key.BearerToken(),
		http: &http.Client{
			Timeout: 2 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// rubric distinguishes changes of provider, instructions or decision rules in history.
func (j *judgeClient) rubric() string {
	parts := []string{j.endpoint, summaryTask, precisionPrompt, recallPrompt}
	return fmt.Sprintf("v1-%x", sha256.Sum256([]byte(strings.Join(parts, "\n"))))
}

// judgeInput supplies the evidence for both context precision and context recall.
type judgeInput struct {
	Question string `json:"question"` // Summarization request including the unannotated patch.
	Answer   string `json:"answer"`   // Complete human reference summary.
	Context  string `json:"context"`  // One preview for precision or all previews for recall.
}

// relevance records the usefulness of one candidate preview for the reference answer.
type relevance struct {
	Reason  string `json:"reason"`  // Judge rationale, never written to history.
	Verdict *int   `json:"verdict"` // Binary decision, with nil denoting a missing value.
}

// claim records whether the combined previews support one reference statement.
type claim struct {
	Statement  string `json:"statement"`  // Fact extracted from the reference answer.
	Reason     string `json:"reason"`     // Evidence for the attribution decision.
	Attributed *int   `json:"attributed"` // Binary support decision, required even when zero.
}

// attribution holds all the judge's reference claims, including unsupported ones.
type attribution struct {
	Classifications []claim `json:"classifications"` // One decision per reference claim.
}

// validDecision requires an explicit binary judgment with a rationale.
func validDecision(n *int, reason string) bool {
	return n != nil && (*n == 0 || *n == 1) && strings.TrimSpace(reason) != ""
}

// checkStatements rejects extra, missing or rewritten reference text before calculating recall.
func (a attribution) checkStatements(answer string) error {
	for _, c := range a.Classifications {
		next, ok := strings.CutPrefix(strings.TrimSpace(answer), strings.TrimSpace(c.Statement))
		if !ok {
			return fmt.Errorf("judge statements do not match the reference answer")
		}
		answer = next
	}
	if strings.TrimSpace(answer) != "" {
		return fmt.Errorf("judge omitted reference statements")
	}
	return nil
}

// recall counts supported claims and rejects samples with an undefined denominator.
func (a attribution) recall() (float64, error) {
	if len(a.Classifications) == 0 {
		return 0, fmt.Errorf("judge extracted no reference claims")
	}
	supported := 0
	for _, c := range a.Classifications {
		if strings.TrimSpace(c.Statement) == "" || !validDecision(c.Attributed, c.Reason) {
			return 0, fmt.Errorf("invalid claim attribution")
		}
		supported += *c.Attributed
	}
	return float64(supported) / float64(len(a.Classifications)), nil
}

// grade judges each preview independently and attributes reference claims to their combined text.
func (j *judgeClient) grade(ctx context.Context, ref reference, previews []string, totals *usage.Totals) (float64, float64, error) {
	input := judgeInput{Question: ref.question, Answer: ref.want}
	relevant := make([]bool, len(previews))
	for i, preview := range previews {
		input.Context = preview
		var v relevance
		if err := j.decide(ctx, precisionPrompt, input, totals, &v); err != nil {
			return 0, 0, fmt.Errorf("context precision at rank %d: %w", i+1, err)
		}
		if !validDecision(v.Verdict, v.Reason) {
			return 0, 0, fmt.Errorf("invalid relevance verdict at rank %d", i+1)
		}
		relevant[i] = *v.Verdict == 1
	}

	input.Context = strings.Join(previews, "\n")
	var result attribution
	if err := j.decide(ctx, recallPrompt, input, totals, &result); err != nil {
		return 0, 0, fmt.Errorf("context recall: %w", err)
	}
	if err := result.checkStatements(ref.want); err != nil {
		return 0, 0, err
	}
	recall, err := result.recall()
	if err != nil {
		return 0, 0, err
	}
	return averagePrecision(relevant), recall, nil
}

// requestBody builds a blind grading request using the selected judge's sampling controls.
func (j *judgeClient) requestBody(prompt string, input judgeInput) ([]byte, error) {
	// Keep operators such as <, > and & legible in the text the model sees.
	data, err := jsonv2.Marshal(input)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"model": j.model,
		"messages": []map[string]string{
			{"role": "system", "content": prompt},
			{"role": "user", "content": string(data)},
		},
	}
	// GPT-6 rejects explicit temperatures, including zero, on Chat Completions.
	if !strings.HasPrefix(strings.ToLower(path.Base(j.model)), "gpt-6") {
		body["temperature"] = 0
	}
	return json.Marshal(body)
}

// decide requests a single verdict and records judge usage separately from generation.
func (j *judgeClient) decide(ctx context.Context, prompt string, input judgeInput, totals *usage.Totals, result any) error {
	payload, err := j.requestBody(prompt, input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := j.key.Reveal(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := j.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("judge request failed or timed out")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return judgeHTTPError(res.StatusCode, res.Body)
	}
	return readVerdict(res.Body, totals, result)
}

// judgeHTTPError reports recognized rejections without echoing provider text, credentials or source.
func judgeHTTPError(status int, body io.Reader) error {
	if status == http.StatusUnauthorized {
		return fmt.Errorf("judge returned HTTP 401. Check CRUMB_JUDGE_API_KEY or unlock the OS keyring and run crumb-eval credentials set")
	}
	if status != http.StatusBadRequest {
		return fmt.Errorf("judge returned HTTP %d", status)
	}
	// Only these fields can select a diagnostic, and their values are never printed.
	var reply struct {
		// Structured error from a Chat Completions endpoint.
		Error struct {
			Code  string `json:"code"`  // Provider category for the rejected request.
			Param string `json:"param"` // Name of the rejected parameter.
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(body, 16<<10)).Decode(&reply) == nil {
		switch reply.Error.Code {
		case "context_length_exceeded":
			return fmt.Errorf("judge returned HTTP 400 (the patch and summaries exceed the judge's context window)")
		case "model_not_found":
			return fmt.Errorf("judge returned HTTP 400 (model unavailable, check -judge and -judge-url)")
		}
		switch reply.Error.Param {
		case "temperature":
			return fmt.Errorf("judge returned HTTP 400 (the judge rejected the temperature setting)")
		case "model":
			return fmt.Errorf("judge returned HTTP 400 (the endpoint rejected the judge model)")
		}
	}
	return fmt.Errorf("judge returned HTTP 400 (check the judge model and Chat Completions endpoint)")
}

// readVerdict records judge usage and accepts only one complete, structured reply.
func readVerdict(r io.Reader, totals *usage.Totals, result any) error {
	var reply struct {
		Usage json.RawMessage `json:"usage"` // Judge token counters for this call.
		// The judge must return exactly one answer.
		Choices []struct {
			Finish string `json:"finish_reason"` // Reject truncated or filtered completions.
			// Only the structured verdict is used for scoring.
			Message struct {
				Content string `json:"content"` // JSON verdict, never logged verbatim.
			} `json:"message"`
		} `json:"choices"`
	}
	const maxReply = 1 << 20
	body, err := io.ReadAll(io.LimitReader(r, maxReply+1))
	if err != nil || len(body) > maxReply || jsonv2.Unmarshal(body, &reply) != nil {
		return fmt.Errorf("invalid judge response")
	}
	totals.Record(reply.Usage)
	if len(reply.Choices) != 1 || (reply.Choices[0].Finish != "" && reply.Choices[0].Finish != "stop") {
		return fmt.Errorf("expected one complete judge reply")
	}
	content := verdictJSON(reply.Choices[0].Message.Content)
	if jsonv2.Unmarshal(content, result, jsonv2.RejectUnknownMembers(true)) != nil {
		return fmt.Errorf("invalid judge verdict")
	}
	return nil
}

// verdictJSON unwraps a single Markdown code block while leaving all other content for strict JSON validation.
func verdictJSON(content string) []byte {
	content = strings.TrimSpace(content)
	tag, rest, _ := strings.Cut(content, "\n")
	if strings.TrimSpace(tag) == "```json" || strings.TrimSpace(tag) == "```" {
		if body, ok := strings.CutSuffix(rest, "\n```"); ok {
			return []byte(body)
		}
	}
	return []byte(content)
}
