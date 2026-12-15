package app

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func testOwnershipMove() ownershipMove {
	return ownershipMove{
		Tenant: "acme", Legacy: "tailscale:fixture@github", Person: "person:ABCDEFGHIJKLMNOPQRSTUVWXYZ",
		Issuer: "https://issuer.example", External: "verified-provider-id",
	}
}

func TestOwnershipRecordMovesStructuredFieldsOnly(t *testing.T) {
	move := testOwnershipMove()
	tests := []struct {
		namespace, key, raw, field string
	}{
		{"threads", "t:private", `{"created_by":"tailscale:fixture@github","participants":[{"kind":"person","name":"tailscale:fixture@github"}],"posters":["tailscale:fixture@github"],"title":"tailscale:fixture@github"}`, `"created_by":"person:ABCDEFGHIJKLMNOPQRSTUVWXYZ"`},
		{"threads", "m:private:1", `{"by":"tailscale:fixture@github","text":"tailscale:fixture@github"}`, `"by":"person:ABCDEFGHIJKLMNOPQRSTUVWXYZ"`},
		{"projects", "p:project", `{"members":[{"who":"tailscale:fixture@github","role":"owner"}],"description":"tailscale:fixture@github"}`, `"who":"person:ABCDEFGHIJKLMNOPQRSTUVWXYZ"`},
		{"runs.v2", "o:1", `{"actor":{"user":"tailscale:fixture@github"},"text":"tailscale:fixture@github","n":9007199254740993}`, `"user":"person:ABCDEFGHIJKLMNOPQRSTUVWXYZ"`},
	}
	for _, tc := range tests {
		t.Run(tc.namespace+"/"+tc.key, func(t *testing.T) {
			_, raw, changed, err := ownershipRecord(ownershipRow{namespace: tc.namespace, key: tc.key, value: []byte(tc.raw)}, move)
			if err != nil || !changed || !strings.Contains(string(raw), tc.field) || !strings.Contains(string(raw), move.Legacy) {
				t.Fatalf("unexpected rewrite: %s changed=%t err=%v", raw, changed, err)
			}
			if strings.Contains(tc.raw, "9007199254740993") && !strings.Contains(string(raw), "9007199254740993") {
				t.Fatal("rewriting ownership rounded an unrelated number")
			}
		})
	}
}

func TestOwnershipRecordMovesAccountIndexAndRefusesUnknownIndex(t *testing.T) {
	move := testOwnershipMove()
	key := "p/slack/" + ownershipHash(move.Legacy) + "/t-team"
	want := "p/slack/" + ownershipHash(move.Person) + "/t-team"
	got, err := ownershipKey("linked_accounts", key, move)
	if err != nil || got != want {
		t.Fatalf("got %q: %v", got, err)
	}
	// The owner index of personal projects is keyed by the person, and
	// names them.
	row := ownershipRow{namespace: "projects.personal", key: move.Legacy, value: []byte(`{"project":"personal-0a","subject":"tailscale:fixture@github"}`)}
	if got, raw, changed, err := ownershipRecord(row, move); err != nil || !changed || got != move.Person || string(raw) != `{"project":"personal-0a","subject":"person:ABCDEFGHIJKLMNOPQRSTUVWXYZ"}` {
		t.Fatalf("personal project index: got %q %s changed=%t: %v", got, raw, changed, err)
	}
	if _, err := ownershipKey("unknown", "owner/"+move.Legacy, move); err == nil {
		t.Fatal("accepted an unknown owner index")
	}
}

func TestOwnershipLedgerKeepsOtherTenantsAndRequestText(t *testing.T) {
	move := testOwnershipMove()
	makeInput := func(tenant string) string {
		doc := map[string]any{"trigger": map[string]any{"tenant": tenant, "actor": map[string]string{"user": move.Legacy}}, "text": move.Legacy}
		raw, _ := json.Marshal(doc)
		return base64.StdEncoding.EncodeToString(raw)
	}
	if got, err := ownershipRunInput(makeInput("other"), move); err != nil || got != "" {
		t.Fatalf("modified another tenant's run: %v", err)
	}
	output, err := ownershipRunInput(makeInput(move.Tenant), move)
	raw, _ := base64.StdEncoding.DecodeString(output)
	if err != nil || !strings.Contains(string(raw), `"user":"`+move.Person+`"`) || !strings.Contains(string(raw), `"text":"`+move.Legacy+`"`) {
		t.Fatalf("unexpected accepted run rewrite: %s, %v", raw, err)
	}
}
