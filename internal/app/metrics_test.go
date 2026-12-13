package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// freeAddr is a loopback address nothing listens on now.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// With -metrics-addr a server answers /metrics on that listener alone, in
// the Prometheus text format, with what the API listener was asked counted
// by route. The API listener serves no metrics.
func TestServeAnswersMetricsOnItsOwnListener(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	scrape := freeAddr(t)
	sigs := make(chan os.Signal, 2)
	addrs, done := make(chan string, 1), make(chan error, 1)
	o := Options{ctx: context.Background(), ready: func(a string) { addrs <- a }, signals: sigs}
	go func() {
		done <- serve(o, []string{"-auth=dev", "-addr=127.0.0.1:0", "-metrics-addr=" + scrape, "-drain-grace=5s", "-shutdown-timeout=2s"}, serveDefaults{})
	}()
	var addr string
	select {
	case addr = <-addrs:
	case err := <-done:
		t.Fatalf("serve returned before listening: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not listen")
	}
	read := func(url string) (int, string, http.Header) {
		t.Helper()
		var lastErr error
		for range 100 {
			resp, err := http.Get(url)
			if err != nil {
				lastErr = err
				time.Sleep(20 * time.Millisecond)
				continue
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(body), resp.Header
		}
		t.Fatalf("GET %s: %v", url, lastErr)
		return 0, "", nil
	}
	if code, _, h := read("http://" + addr + "/api/v1/me"); code != http.StatusOK || !strings.HasPrefix(h.Get("Server-Timing"), "app;dur=") {
		t.Fatalf("/api/v1/me = %d, Server-Timing %q", code, h.Get("Server-Timing"))
	}
	code, body, _ := read("http://" + scrape + "/metrics")
	if code != http.StatusOK || !strings.Contains(body, `humagen_http_requests_total{code="200",route="GET /api/v1/me"} 1`) {
		t.Fatalf("metrics = %d, lacking the request to /api/v1/me:\n%.600s", code, body)
	}
	if _, body, _ := read("http://" + addr + "/metrics"); strings.Contains(body, "humagen_http_requests_total") {
		t.Fatal("the API listener served metrics")
	}
	sigs <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve after SIGTERM: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop after SIGTERM")
	}
	if _, err := net.DialTimeout("tcp", scrape, time.Second); err == nil {
		t.Error("the metrics listener outlived the server")
	}
}
