package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/viewer"
)

// pullRequestFixture pairs a pinned patch with a draft, a correction, and its expected preview.
type pullRequestFixture struct {
	id     string // Pull request number used as the fixture filename.
	digest string // Expected SHA-256 of the original patch.
	draft  string // Initial model reply requiring correction.
	repair string // Follow-up reply addressing the review feedback.
	brief  string // Preview expected after repair.
	file   int    // Zero-based index of the file to inspect.
}

// TestPublicPullRequests replays synthetic replies through the real client against pinned patches.
func TestPublicPullRequests(t *testing.T) {
	dir := os.Getenv("CRUMB_PR_FIXTURES")
	if dir == "" {
		t.Skip("CRUMB_PR_FIXTURES is unset; see docs/testing.md for fixture downloads")
	}
	for _, tc := range []pullRequestFixture{
		{
			id:     "83918",
			digest: "b16fb10cdf82f6812f06709aefa019be1714641fac944bc4381f1d64d2f6c93a",
			file:   0,
			brief:  "var sigtabMu sync.Mutex\nvar sigtab = signalNumberMap()",
			draft: `{"groups":[{
    "first": 1, "last": 2,
    "replacement": "sigtabMu.Lock()\ndefer sigtabMu.Unlock()"
  }]}`,
			repair: `{"parts":[{"id":1,"blocks":[
    {"end": 4},
    {"end": 17,
     "replacement": "var sigtabMu sync.Mutex\nvar sigtab = signalNumberMap()"}
  ]}]}`,
		},
		{
			id:     "7015",
			digest: "51638d495fc485ec38e92b2321f83ad92f42556e4fe29e75c06ab2b9f5442935",
			file:   1,
			brief:  "response.headers = copy_headers_preserving_cookies(resp, email.policy.HTTP)",
			// The import fragments stay open locally, leaving one window per Python file.
			draft: `{"groups":[{
    "first": 2, "last": 3,
    "replacement": "response.headers = email.message.EmailMessage(policy=email.policy.HTTP)"
  }]}`,
			repair: `{"parts":[{"id":2,"blocks":[
    {"end": 19,
     "replacement": "response.headers = copy_headers_preserving_cookies(resp, email.policy.HTTP)"}
  ]}]}`,
		},
		{
			id:     "17161",
			digest: "4dfd4000a3d2183632b84a75dfa095998ef4f7f35de2f331d4cf576a3621a7bd",
			file:   0,
			brief:  "const ERROR = styleText.bgRed.black(\" ERROR \");\nawait checkAllPackageFiles(validatePackageJson);",
			draft: `{"parts":[{"id":1,"blocks":[
    {"end": %d,
     "replacement": "for (const directory of PACKAGE_DIRS) await validatePackageJson(directory);"}
  ]}]}`,
			repair: `{"parts":[{"id":1,"blocks":[
    {"end": %d,
     "replacement": "const ERROR = styleText.bgRed.black(\" ERROR \");\nawait checkAllPackageFiles(validatePackageJson);"}
  ]}]}`,
		},
	} {
		t.Run(tc.id, func(t *testing.T) {
			patch, err := os.ReadFile(filepath.Join(dir, tc.id+".diff"))
			if err != nil {
				t.Fatal(err)
			}
			if digest := fmt.Sprintf("%x", sha256.Sum256(patch)); digest != tc.digest {
				t.Fatalf("upstream patch changed: %s", digest)
			}
			files, err := review.ParseDiff(patch)
			if err != nil {
				t.Fatal(err)
			}
			server := tc.provider(t)
			defer server.Close()
			model := testClient(t, server.URL, "replay")
			result := review.Review{Title: tc.id, Files: files}
			result.Notice, err = summarize(context.Background(), model, files)
			if err != nil {
				t.Fatal(err)
			}
			decoded := roundTripFixture(t, result, patch, "")
			tc.checkPreview(t, decoded)
		})
	}
}

// provider replies with the fixture draft and its repair after the first turn.
func (tc pullRequestFixture) provider(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		var windows []part
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 ||
			json.Unmarshal([]byte(request.Messages[1].Content), &windows) != nil || len(windows) == 0 {
			t.Error("invalid fixture request")
			return
		}
		reply := tc.draft
		if len(request.Messages) > 2 {
			reply = tc.repair
		}
		if tc.id == "17161" {
			reply = dependencyCheckReply(t, windows, request, reply)
		}
		writeChatReply(w, reply)
	}))
}

// dependencyCheckReply checks window boundaries and the feedback about a hidden declaration.
func dependencyCheckReply(t *testing.T, windows []part, request chatRequest, reply string) string {
	if windows[0].Path != "scripts/check-deps.js" || !strings.HasPrefix(windows[0].Rows[0], "1  import ") {
		return `{"parts":[]}`
	}
	if len(request.Messages) == 4 && !strings.Contains(request.Messages[3].Content, "ERROR") {
		t.Error("missing feedback for the hidden ERROR declaration")
	}
	if len(windows) < 2 || !strings.HasPrefix(windows[1].Rows[0], "1 +async function validatePackageJson") {
		t.Error("the next window should begin with the complete function")
	}
	return fmt.Sprintf(reply, windows[0].RowCount)
}

// checkPreview verifies the accepted source preview and its collapsed HTML representation.
func (tc pullRequestFixture) checkPreview(t *testing.T, decoded review.Review) {
	t.Helper()
	found := false
	for _, section := range decoded.Files[tc.file].Sections() {
		if section.IsBrief {
			found = found || strings.TrimSpace(section.Label) == tc.brief
			if len(section.Segments) > 1 {
				t.Fatal("accepted a group that cannot fit in the available syntax context")
			}
		}
	}
	if !found {
		t.Fatalf("expected a context-valid preview: %q", tc.brief)
	}
	var page bytes.Buffer
	if err := viewer.WriteHTML(&page, decoded); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), "<details class=\"collapsible inline-fold\">") {
		t.Fatal("HTML is missing a collapsed review")
	}
}
