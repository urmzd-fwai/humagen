package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// streamServer serves body as the session's event stream, then closes it,
// and reports the Last-Event-ID and Accept each request sent.
func streamServer(t *testing.T, body string) (*Client, chan http.Header) {
	t.Helper()
	headers := make(chan http.Header, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/s_1/stream" || r.Header.Get("Authorization") != "Bearer tok" {
			http.NotFound(w, r)
			return
		}
		headers <- r.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	return c, headers
}

func TestTheStreamReadsSessionAndRunEvents(t *testing.T) {
	body := ": keep-alive\n\n" +
		"id: c1\nevent: session\ndata: {\"id\":\"s_1\",\"status\":\"running\",\n" +
		"data: \"cursor\":\"k\"}\n\n" +
		": keep-alive\n\n" +
		"id: c2\r\nevent: run\r\ndata: {\"type\":\"run.message.delta.v1\",\"run\":\"r_1\"}\r\n\r\n" +
		"event: future-kind\ndata: {}\n\n" +
		"event: run\nretry: 100\n\n" +
		"event: run\ndata:{\"type\":\"run.completed.v1\"}\n\n" +
		"id: c3\nevent: session-reset\ndata: {\"id\":\"s_1\",\"status\":\"idle\"}\n\n" +
		"id: c4\nevent: run\ndata: {\"cut\":"
	c, headers := streamServer(t, body)
	s, err := c.Watch(t.Context(), "s_1", "c0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	h := <-headers
	if h.Get("Last-Event-ID") != "c0" || h.Get("Accept") != "text/event-stream" {
		t.Fatalf("headers = %v", h)
	}

	e, err := s.Next()
	if err != nil || e.Kind != "session" || e.ID != "c1" || e.View == nil || e.View.Status != "running" || e.View.Cursor != "k" || e.Run != nil {
		t.Fatalf("first = %+v, %v", e, err)
	}
	e, err = s.Next()
	if err != nil || e.Kind != "run" || e.ID != "c2" || e.View != nil || string(e.Run) != `{"type":"run.message.delta.v1","run":"r_1"}` {
		t.Fatalf("second = %+v %s, %v", e, e.Run, err)
	}
	// An unknown kind and a frame without data are skipped; an event
	// without an id keeps the last one; "data:" needs no space.
	e, err = s.Next()
	if err != nil || e.Kind != "run" || e.ID != "c2" || string(e.Run) != `{"type":"run.completed.v1"}` {
		t.Fatalf("third = %+v %s, %v", e, e.Run, err)
	}
	e, err = s.Next()
	if err != nil || e.Kind != "session-reset" || e.ID != "c3" || e.View.Status != "idle" {
		t.Fatalf("fourth = %+v, %v", e, err)
	}
	// The server closed the stream in the middle of an event: it is dropped.
	if e, err = s.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("after the close = %+v, %v", e, err)
	}
	if _, err = s.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("again = %v", err)
	}
}

func TestAStreamWithoutACursorSendsNone(t *testing.T) {
	c, headers := streamServer(t, "")
	s, err := c.Watch(t.Context(), "s_1", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := (<-headers)["Last-Event-Id"]; ok {
		t.Fatal("an empty Last-Event-ID was sent")
	}
	if _, err := s.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("an empty stream = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("a second close = %v", err)
	}
}

func TestAnEventThatIsNotItsKindFails(t *testing.T) {
	for _, body := range []string{
		"event: session\ndata: [1,2]\n\n",
		"event: run\ndata: {not json}\n\n",
	} {
		c, _ := streamServer(t, body)
		s, err := c.Watch(t.Context(), "s_1", "")
		if err != nil {
			t.Fatal(err)
		}
		if e, err := s.Next(); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%q = %+v, %v", body, e, err)
		}
		_ = s.Close()
	}
}

func TestAnEventPastTheBoundFails(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	var b strings.Builder
	b.WriteString("event: run\n")
	for b.Len() <= maxEvent {
		b.WriteString("data: \"" + big + "\"\n")
	}
	b.WriteString("\n")
	c, _ := streamServer(t, b.String())
	s, err := c.Watch(t.Context(), "s_1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := s.Next(); !errors.Is(err, errEventTooLarge) {
		t.Fatalf("a %d byte event = %v", b.Len(), err)
	}
}

// A stream lasts past the timeout of the client's other requests, and ends
// with its context.
func TestAStreamOutlivesTheRequestTimeoutAndEndsWithItsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: run\ndata: {\"n\":1}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, "event: run\ndata: {\"n\":2}\n\n")
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	c.api.Timeout = 50 * time.Millisecond
	s, err := c.Watch(t.Context(), "s_1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if e, err := s.Next(); err != nil || string(e.Run) != `{"n":1}` {
		t.Fatalf("first = %+v, %v", e, err)
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	if e, err := s.Next(); err != nil || string(e.Run) != `{"n":2}` {
		t.Fatalf("after the request timeout = %+v, %v", e, err)
	}
}

func TestClosingAStreamEndsAWaitingNext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	c, err := New(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Watch(t.Context(), "s_1", "")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.Next()
		done <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Next returned an event after Close")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Next still waits after Close")
	}
}

// The run event a stream carries keeps its bytes.
func TestARunEventKeepsItsBytes(t *testing.T) {
	c, _ := streamServer(t, "event: run\ndata: {\"b\":2,\"a\":[1, 2]}\n\n")
	s, err := c.Watch(t.Context(), "s_1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	e, err := s.Next()
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(e.Run, &v); err != nil || string(e.Run) != `{"b":2,"a":[1, 2]}` {
		t.Fatalf("run = %s, %v", e.Run, err)
	}
}
