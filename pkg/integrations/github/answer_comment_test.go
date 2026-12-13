package github_test

import (
	"context"
	"strings"
	"testing"

	transport "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen/pkg/integrations/github"
)

// A comment on an issue or pull request is the answer alone: the tools the
// agent called and the helpers it started stay in the session, which an
// arrow at its end links to.
func TestTheCommentIsTheAnswerAndALinkToItsSession(t *testing.T) {
	fake := github.NewFake()
	c, err := github.New(github.Config{DeliveredReview: answerReview, API: fake, Owners: []string{"urmzd"}, Interval: -1,
		SessionLink: func(v transport.View) string { return "https://console.example/sessions/s_" + v.RunID },
		RepositoryGuidance: func(transport.View) *event.ContextLoaded {
			return &event.ContextLoaded{Repository: "github.com/urmzd/repo", Ref: strings.Repeat("a", 40),
				Files: []event.ContextFile{{Path: "AGENTS.md", Status: "given"}, {Path: "PRIVATE.md", Status: "skipped"}}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := []event.Envelope{
		runEvent(1, event.TypeAccepted, ""),
		runEvent(2, event.TypeStarted, ""),
		runEvent(3, event.TypeToolCall, `{"id":"t1","name":"get_context","arguments":{"request":"what changed?"}}`),
		runEvent(4, event.TypeAction, `{"name":"agent","summary":"Helper started","address":"run:run_2"}`),
	}
	for _, e := range events {
		if err := c.Deliver(context.Background(), target, e); err != nil {
			t.Fatal(err)
		}
	}
	if len(fake.Comments()) != 0 {
		t.Fatal("posted a progress comment")
	}
	for _, e := range []event.Envelope{textEvent(5, "It retries the sink twice."), runEvent(6, event.TypeCompleted, "")} {
		if err := c.Deliver(context.Background(), target, e); err != nil {
			t.Fatal(err)
		}
	}
	body := fake.Comments()[0].Body
	want := "It retries the sink twice. [↗](https://console.example/sessions/s_run_1)\n\n<sub>Followed AGENTS.md from urmzd/repo@aaaaaaa</sub>"
	if body != want {
		t.Fatalf("the finished comment is\n%s\nwant\n%s", body, want)
	}
}

// A run that fails says so, without its trace.
func TestAFailedRunSaysWhyWithoutItsTrace(t *testing.T) {
	fake := github.NewFake()
	c := sinkConnector(t, fake)
	for _, e := range []event.Envelope{
		runEvent(1, event.TypeAccepted, ""),
		runEvent(2, event.TypeToolCall, `{"id":"t1","name":"get_context"}`),
		runEvent(3, event.TypeFailed, `{"error":"provider timeout: private diagnostic"}`),
	} {
		if err := c.Deliver(context.Background(), target, e); err != nil {
			t.Fatal(err)
		}
	}
	body := fake.Comments()[0].Body
	if !strings.Contains(body, "timed out") || strings.Contains(body, "private diagnostic") || strings.Contains(body, "get_context") {
		t.Fatalf("a failed comment:\n%s", body)
	}
}

func TestQuestionInterruptsWithoutPublishingTheDraft(t *testing.T) {
	fake := github.NewFake()
	c := sinkConnector(t, fake)
	for _, e := range []event.Envelope{
		textEvent(1, "unfinished"),
		runEvent(2, event.TypeParked, `{"question":{"id":"q","kind":"input","prompt":"Which branch?"}}`),
		runEvent(3, event.TypeResumed, ""),
		runEvent(4, event.TypeCompleted, `{"text":"Updated main."}`),
	} {
		if err := c.Deliver(context.Background(), target, e); err != nil {
			t.Fatal(err)
		}
		if e.Seq == 1 {
			continue
		}
		want := "Which branch?"
		if e.Seq == 4 {
			want = "Updated main."
		}
		got := fake.Comments()
		if len(got) != 1 || !strings.Contains(got[0].Body, want) || strings.Contains(got[0].Body, "unfinished") {
			t.Fatalf("seq %d: %+v", e.Seq, got)
		}
	}
}
