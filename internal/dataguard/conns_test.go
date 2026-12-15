package dataguard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// workloadIdentity writes the TLS directory a workload's guard client
// reads: the guard's CA and a client certificate.
func workloadIdentity(t *testing.T, guard *httptest.Server) string {
	t.Helper()
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "workload"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		"ca.crt":  {Type: "CERTIFICATE", Bytes: guard.Certificate().Raw},
		"tls.crt": {Type: "CERTIFICATE", Bytes: der},
		"tls.key": {Type: "PRIVATE KEY", Bytes: pkcs8},
	} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A client holds at most its limit of connections to the guard at once,
// DefaultMaxConns unless the deployment sets data_guard.max_conns: racers
// past it wait for a connection, and a raised limit lets more through.
func TestTheGuardClientHoldsAtMostItsConnections(t *testing.T) {
	var inFlight, most atomic.Int32
	guard := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		w.Header().Set("Humagen-Guard-Decision", "allow-v2")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(guard.Close)
	dir := workloadIdentity(t, guard)
	for _, tc := range []struct {
		opts []ClientOption
		want int32
	}{
		{nil, DefaultMaxConns},
		{[]ClientOption{WithMaxConns(0)}, DefaultMaxConns},
		{[]ClientOption{WithMaxConns(2)}, 2},
		{[]ClientOption{WithMaxConns(10)}, 10},
	} {
		c, err := NewClient(guard.URL, dir, tc.opts...)
		if err != nil {
			t.Fatal(err)
		}
		most.Store(0)
		var wg sync.WaitGroup
		for range 3 * tc.want {
			wg.Go(func() {
				if err := c.decide(t.Context(), "/v2/check", "allow-v2", []byte(`{}`)); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if got := most.Load(); got != tc.want {
			t.Errorf("with %d options, %d requests reached the guard at once, want %d", len(tc.opts), got, tc.want)
		}
		tr := c.client.Transport.(*http.Transport)
		if tr.MaxConnsPerHost != int(tc.want) || tr.MaxIdleConnsPerHost != int(tc.want) {
			t.Errorf("transport keeps %d connections and %d idle, want %d", tr.MaxConnsPerHost, tr.MaxIdleConnsPerHost, tc.want)
		}
	}
	c, err := NewClient(guard.URL, dir, WithMaxConns(MaxConns+1))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.client.Transport.(*http.Transport).MaxConnsPerHost; got != MaxConns {
		t.Fatalf("a limit past MaxConns kept %d", got)
	}
}
