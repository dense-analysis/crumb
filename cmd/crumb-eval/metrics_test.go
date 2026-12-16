package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/secret"
	"github.com/dense-analysis/crumb/internal/usage"
)

// TestZeroTargets checks the distinction between missing, disabled and zero measurements.
func TestZeroTargets(t *testing.T) {
	u := usage.Totals{Turns: 1}
	q := Quality{Similarity: 1}
	s := scoring{Weights: [5]float64{1}}
	if got := s.score(q, 0, u, nil); got == nil || *got != 1 {
		t.Fatal("zero targets affected a quality-only score")
	}
	s.Weights = [5]float64{3: 1}
	for _, invalid := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		s.TimeMS = invalid
		if s.score(q, 0, u, nil) != nil {
			t.Fatalf("scored invalid time target %g", invalid)
		}
	}
	s.Weights = [5]float64{4: 1}
	if s.score(q, 0, u, nil) != nil {
		t.Fatal("scored zero tokens against a zero target")
	}
	s.Tokens = 20
	if got := s.score(q, 0, u, nil); got == nil || *got != 1 {
		t.Fatal("a valid report of zero tokens should earn full cost credit")
	}
	s.USD = math.NaN()
	if s.score(q, 0, u, nil) != nil {
		t.Fatal("invalid USD target fell back to tokens")
	}
	if _, err := parseWeights("1e308,1e308,0,0,0"); err == nil {
		t.Fatal("accepted overflowing weight sum")
	}
}

// serveVerdict returns a synthetic Chat Completions response with its own token accounting.
func serveVerdict(w http.ResponseWriter, content string) {
	json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{
			"message":       map[string]string{"content": content},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 7},
	})
}

// checkPrivateHistory ensures no grader credential or endpoint is recorded.
func checkPrivateHistory(t *testing.T, p point, endpoint string) {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil || strings.Contains(string(data), endpoint) || strings.Contains(string(data), "synthetic-judge") {
		t.Fatal("history should serialize without the endpoint or secret")
	}
}

// calibrationExamples returns the approved, equivalent and reversed previews of one patch.
func calibrationExamples(t *testing.T) []reference {
	t.Helper()
	cases, err := loadCases([]string{
		"testdata/reference.crumb.diff",
		"testdata/equivalent.crumb.diff",
		"testdata/reversed.crumb.diff",
	})
	if err != nil || len(cases) != 1 || len(cases[0].references) != 3 {
		t.Fatalf("calibration patches must be identical: %v", err)
	}
	return cases[0].references
}

const useful = `{"reason":"matches the reference","verdict":1}`

// perfectJudge returns a positive judge and the temporary home containing the matching vector.
func perfectJudge(t *testing.T, path string) (*httptest.Server, string) {
	t.Helper()
	cases, err := loadCases([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	m, home := privateCacheWithRoot(t)
	seedVector(t, m, cases[0].references[0].want, 1, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-judge" {
			t.Error("wrong judge credential")
		}
		prompt, input := judgeContent(t, r)
		switch prompt {
		case precisionPrompt:
			serveVerdict(w, useful)
		case recallPrompt:
			data, err := json.Marshal(attribution{Classifications: []claim{
				{Statement: input.Answer, Reason: "same summary", Attributed: new(1)},
			}})
			if err != nil {
				t.Error(err)
				return
			}
			serveVerdict(w, string(data))
		default:
			t.Error("expected a precision or recall prompt")
		}
	}))
	t.Cleanup(server.Close)
	return server, home
}

// judgeContent validates blind grading requests and reads the evidence separately from the instructions.
func judgeContent(t *testing.T, r *http.Request) (string, judgeInput) {
	t.Helper()
	// Decode only the grading model and messages.
	var body struct {
		Model    string              // Independent judge name.
		Messages []map[string]string // System rubric and user data.
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "grader" || len(body.Messages) != 2 {
		t.Error("invalid judge request")
		return "", judgeInput{}
	}
	data := body.Messages[1]["content"]
	var input judgeInput
	if strings.Contains(data, "generator-id") || json.Unmarshal([]byte(data), &input) != nil {
		t.Error("invalid or unblinded evidence")
	}
	return body.Messages[0]["content"], input
}

// TestAveragePrecision checks how the positions of useful previews affect the score.
func TestAveragePrecision(t *testing.T) {
	for _, tc := range []struct {
		verdicts []bool  // Usefulness at each rank.
		want     float64 // Expected average precision including the 1e-10 denominator adjustment.
	}{
		{nil, 0},
		{[]bool{false, false}, 0},
		{[]bool{true, false}, 0.9999999999},
		{[]bool{false, true}, 0.49999999995},
		{[]bool{false, true, false, true, true}, (.5 + .5 + .6) / (3 + 1e-10)},
		{[]bool{true, false, true}, (1 + 2.0/3) / (2 + 1e-10)},
	} {
		if got := averagePrecision(tc.verdicts); math.Abs(got-tc.want) > 1e-15 {
			t.Errorf("precision for %v was %.16f, want %.16f", tc.verdicts, got, tc.want)
		}
	}
}

// TestCosine preserves signed and scale-independent similarities across the entire float32 range.
func TestCosine(t *testing.T) {
	x := []float32{1, 0}
	// The second vector determines the angle with the positive horizontal axis.
	for _, tc := range []struct {
		y    []float32 // Nonzero second embedding.
		want float64   // Expected signed similarity.
	}{
		{[]float32{0, 5}, 0},
		{[]float32{-3, 0}, -1},
		{[]float32{3, 4}, .6},
		{[]float32{math.MaxFloat32, 0}, 1},
		{[]float32{math.SmallestNonzeroFloat32, 0}, 1},
	} {
		got, err := cosine(x, tc.y)
		if err != nil || got != tc.want {
			t.Errorf("cosine %v was %v, want %v: %v", tc.y, got, tc.want, err)
		}
	}
	s := scoring{Weights: [5]float64{1}}
	got := s.score(Quality{Similarity: -.5}, 0, usage.Totals{Turns: 1}, nil)
	if got == nil || *got != -.5 {
		t.Fatal("discarded a valid negative cosine")
	}
}

// TestUndefinedMetrics checks missing evidence, zero norms and invalid numbers fail without a score.
func TestUndefinedMetrics(t *testing.T) {
	x := []float32{1, 0}
	for _, y := range [][]float32{nil, {0, 0}, {1}, {float32(math.Inf(1)), 1}, {float32(math.NaN()), 1}} {
		if _, err := cosine(x, y); err == nil {
			t.Fatalf("accepted invalid vector %v", y)
		}
	}
	if _, err := (attribution{}).recall(); err == nil {
		t.Fatal("empty reference claim list has no defined recall")
	}
	p := point{reference: reference{want: "valid"}}
	if err := (metrics{}).assess(t.Context(), &p, nil); err == nil || p.Quality != nil {
		t.Fatal("empty candidate scored")
	}
}

// TestSummaryMetrics checks rank order, independent prompts, whole-text similarity and partial fact coverage.
func TestSummaryMetrics(t *testing.T) {
	isolateSettings(t)
	const answer = "Retries failures. Stops at three attempts. Logs failures."
	const question = "What changed?"
	got := []string{"unrelated", "retries", "up to three"}
	server := sampleJudge(t, question, answer, got)
	defer server.Close()
	saveJudgeKey(t, secret.New(" Bearer synthetic-judge "), "-judge-url", server.URL+"/v1/responses")
	j, err := newJudge("grader", server.URL+"/v1/", provider.EvaluationSettings{}.WithEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	m := metrics{embed: privateCache(t), judge: j}
	seedVector(t, m.embed, answer, 1, 0)
	seedVector(t, m.embed, strings.Join(got, "\n"), 3, 4)
	p := point{
		reference: reference{want: answer, question: question},
		Scoring:   scoring{Weights: [5]float64{0, .5, .5}, Judge: "grader", Rubric: j.rubric()},
	}
	p.Model = "generator-id"
	p.Usage = usage.Totals{Turns: 1, Input: 3, Output: 2}
	if err := m.assess(t.Context(), &p, got); err != nil {
		t.Fatal(err)
	}
	p.measure(nil)
	want := Quality{Similarity: .6, Precision: (.5 + 2.0/3) / (2 + 1e-10), Recall: 2.0 / 3}
	if p.Similarity != want.Similarity || math.Abs(p.Precision-want.Precision) > 1e-15 || p.Recall != want.Recall {
		t.Fatalf("got %+v, want %+v", *p.Quality, want)
	}
	checkSampleAccounting(t, p)
	checkPrivateHistory(t, p, server.URL)
}

// checkSampleAccounting checks that a zero similarity weight still produces cosine measurements.
func checkSampleAccounting(t *testing.T, p point) {
	t.Helper()
	if p.Score == nil || *p.Score != (p.Precision+p.Recall)/2 || *p.Distance != .4 {
		t.Fatalf("incorrect score or distance: %v", p)
	}
	if *p.Tokens != 5 || *p.JudgeUsage != (usage.Totals{Turns: 4, Input: 400, Output: 28}) {
		t.Fatal("judge tokens lost or mixed into generation")
	}
}

// checkJudgeEndpoint verifies the judge's dedicated URL and credential.
func checkJudgeEndpoint(t *testing.T, r *http.Request) {
	t.Helper()
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-judge" {
		t.Error("incorrect judge endpoint or credential")
	}
}

// sampleJudge requires one prompt per ranked context followed by exactly one joint attribution.
func sampleJudge(t *testing.T, question, answer string, got []string) *httptest.Server {
	t.Helper()
	var calls atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkJudgeEndpoint(t, r)
		index := int(calls.Add(1)) - 1
		prompt, input := judgeContent(t, r)
		if input.Question != question || input.Answer != answer {
			t.Error("the question and reference must remain fixed")
		}
		if index < len(got) {
			if prompt != precisionPrompt || input.Context != got[index] {
				t.Error("precision must grade a single context in rank order")
			}
			if index == 0 {
				serveVerdict(w, `{"reason":"unrelated","verdict":0}`)
			} else {
				serveVerdict(w, useful)
			}
			return
		}
		if prompt != recallPrompt || input.Context != strings.Join(got, "\n") {
			t.Error("recall must grade all contexts together")
		}
		serveVerdict(w, `{
			"classifications": [
				{"statement":"Retries failures.","reason":"second preview","attributed":1},
				{"statement":"Stops at three attempts.","reason":"last preview","attributed":1},
				{"statement":"Logs failures.","reason":"absent","attributed":0}
			]
		}`)
	}))
}

// calibrationJudge accepts the equivalent integer guard and rejects the reversed comparison.
func calibrationJudge(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prompt, data := judgeContent(t, r)
		if data.Answer != "allow = attempts < 3" || !strings.Contains(data.Question, "+if attempts < 3") {
			t.Error("missing patch or reference operator")
		}
		decision := 0
		switch data.Context {
		case "allow = attempts <= 2":
			decision = 1
		case "allow = attempts > 3":
		default:
			t.Error("unexpected candidate")
		}
		if prompt == precisionPrompt {
			serveVerdict(w, fmt.Sprintf(`{"reason":"guard","verdict":%d}`, decision))
			return
		}
		serveVerdict(w, fmt.Sprintf(`{
			"classifications":[{"statement":"allow = attempts < 3","reason":"operator","attributed":%d}]
		}`, decision))
	}))
}

// TestCalibrationExamples checks that equivalent and reversed operators reach both grading prompts.
func TestCalibrationExamples(t *testing.T) {
	t.Setenv("CRUMB_JUDGE_API_KEY", "")
	t.Setenv("CRUMB_API_KEY", "")
	refs := calibrationExamples(t)
	server := calibrationJudge(t)
	defer server.Close()
	t.Setenv("CRUMB_BASE_URL", server.URL)
	j, err := newJudge("grader", server.URL+"/chat/completions", provider.EvaluationSettings{}.WithEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	for i, expected := range []float64{1, 0} {
		got := []string{refs[i+1].want}
		p, r, err := j.grade(t.Context(), refs[0], got, &usage.Totals{})
		if err != nil || p != expected/(1+1e-10) || r != expected {
			t.Errorf("%s: precision %v, recall %v, error %v", got, p, r, err)
		}
	}
}

// TestInvalidVerdicts rejects invalid precision and recall data without leaking the judge response.
func TestInvalidVerdicts(t *testing.T) {
	t.Setenv("CRUMB_JUDGE_API_KEY", "synthetic-judge")
	m := privateCache(t)
	seedVector(t, m, "summary", 1, 0)
	for _, verdict := range []string{
		"",
		"private response",
		`{"verdict":null,"reason":"private"}`,
		`{"verdict":1,"verdict":0,"reason":"private"}`,
		`{"verdict":-1,"reason":"private"}`,
		`{"verdict":true,"reason":"private"}`,
		`{"verdict":0,"reason":"private","extra":1}`,
		`{"verdict":1}`,
		`{"classifications":[]}`,
		`{"classifications":[null]}`,
		`{"classifications":[{"statement":"summary","reason":"b"}]}`,
		`{"classifications":[{"statement":"summary","reason":"b","attributed":2}]}`,
		`{"classifications":[{"statement":"","reason":"b","attributed":1}]}`,
	} {
		checkRejectedVerdict(t, m, verdict)
	}
}

// checkRejectedVerdict verifies partial failures leave the score unavailable.
func checkRejectedVerdict(t *testing.T, m *embeddings, verdict string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prompt, _ := judgeContent(t, r)
		switch {
		case verdict == "":
			http.Error(w, "private response", http.StatusTooManyRequests)
		case prompt == precisionPrompt && strings.Contains(verdict, "classifications"):
			serveVerdict(w, useful)
		default:
			serveVerdict(w, verdict)
		}
	}))
	defer server.Close()
	j, err := newJudge("grader", server.URL, provider.EvaluationSettings{}.WithEnvironment())
	if err != nil {
		t.Fatal(err)
	}
	p := point{reference: reference{want: "summary", question: "test"}}
	p.Usage = usage.Totals{Turns: 1}
	err = (metrics{embed: m, judge: j}).assess(t.Context(), &p, []string{"summary"})
	p.measure(nil)
	if err == nil || strings.Contains(err.Error(), "private") || p.Score != nil || p.Quality != nil {
		t.Fatalf("verdict accepted or leaked: %v", err)
	}
}

// TestRequiredJudge ensures both scoring modes require a judge model while charts stay offline.
func TestRequiredJudge(t *testing.T) {
	isolateSettings(t)
	for _, args := range [][]string{
		{"-candidate", "saved"},
		{"-models", "live"},
		{"-models", "live", "-judge", "model", "-judge-url", ""},
		{"-candidate", "saved", "-judge-url", "http://localhost"},
	} {
		var o evaluation
		if err := o.parse(args); err == nil || !strings.Contains(err.Error(), "-judge") {
			t.Errorf("missing judge accepted for %v", args)
		}
	}
	t.Setenv("CRUMB_JUDGE_MODEL", "grader")
	t.Setenv("CRUMB_JUDGE_BASE_URL", "https://judge.example/v1")
	t.Setenv("CRUMB_EVAL_ROUNDS", "invalid")
	var chart evaluation
	if err := chart.parse([]string{"-mermaid", "recall"}); err != nil {
		t.Fatal(err)
	}
	if chart.judge != "" || chart.judgeURL != "" {
		t.Fatal("chart settings inherited a judge")
	}
}

// TestVerdictEnvelope accepts plain and fenced JSON while rejecting partial or ambiguous replies.
func TestVerdictEnvelope(t *testing.T) {
	for _, content := range []string{useful, "```json\n" + useful + "\n```", "```\r\n" + useful + "\r\n```"} {
		var v relevance
		if err := json.Unmarshal(verdictJSON(content), &v); err != nil || !validDecision(v.Verdict, v.Reason) {
			t.Fatalf("invalid response for %q: %v", content, err)
		}
	}
	for _, broken := range []string{
		"```json\n" + useful, "```json\n" + useful + "\n```\nextra",
		"```json\n" + useful + "\n```\n```json\n" + useful + "\n```",
	} {
		if json.Valid(verdictJSON(broken)) {
			t.Fatal("accepted incomplete or multiple answers")
		}
	}
	var totals usage.Totals
	truncated := `{"choices":[{"finish_reason":"length","message":{"content":"{}"}}]}`
	if err := readVerdict(strings.NewReader(truncated), &totals, &relevance{}); err == nil {
		t.Fatal("accepted truncated judge response")
	}
}

// TestReferenceStatements rejects missing reference facts and claims copied from the candidate.
func TestReferenceStatements(t *testing.T) {
	const reference = "Sorts results.\nKeeps duplicates."
	const first = "Sorts results."
	const last = "Keeps duplicates."
	for _, statements := range [][]string{
		{first},
		{last, first},
		{first, last, "Drops duplicates."},
		{first, "Drops duplicates."},
		{first, first, last},
	} {
		var answer attribution
		for _, statement := range statements {
			answer.Classifications = append(answer.Classifications, claim{Statement: statement})
		}
		if err := answer.checkStatements(reference); err == nil {
			t.Errorf("accepted incorrect reference statements %q", statements)
		}
	}
	valid := attribution{Classifications: []claim{
		{Statement: first},
		{Statement: last},
	}}
	if err := valid.checkStatements(reference); err != nil {
		t.Fatal(err)
	}
}
