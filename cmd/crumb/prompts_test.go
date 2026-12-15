package main

import "testing"

// TestHostPromptBatches checks that the host gets full guidance when the requested format changes.
func TestHostPromptBatches(t *testing.T) {
	var client modelClient
	var host hostReview
	check := func(id, prompt, input, guidance string) {
		t.Helper()
		host.id = id
		got := host.prompt(client.chatRequest(prompt, input, nil))
		want := guidance + "\n" + input + "\nCall answer with proposal and id " + id
		if got != want {
			t.Errorf("batch %s: got %q, want %q", id, got, want)
		}
	}
	check("a", namingPrompt, "first block", namingPrompt)
	check("b", namingPrompt, "second block", "Next batch, same format.")
	check("c", stepPrompt, "third block", stepPrompt)
}

// TestHostPromptRepair checks that a final repair includes only feedback since the last answer.
func TestHostPromptRepair(t *testing.T) {
	var client modelClient
	host := hostReview{id: "repair"}
	request := client.chatRequest(briefPrompt, "numbered rows", nil)
	feedback := repairMessage("part 2 needs a complete partition")
	request.Messages = append(request.Messages,
		message{Role: "assistant", Content: "first draft"},
		message{Role: "user", Content: repairMessage("parts 1 and 2 need repairs")},
		message{Role: "assistant", Content: "second draft"},
		message{Role: "user", Content: feedback},
		message{Role: "user", Content: finalPrompt},
	)
	got := host.prompt(request)
	want := feedback + "\n" + finalPrompt + "\nCall answer with proposal and id repair"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
