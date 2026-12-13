package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestSavedFileAudienceAndVersions(t *testing.T) {
	f := newFixture(t)
	c := &contract{t: t, f: f, spec: loadSpec(t), seen: map[string]bool{}}
	exerciseSavedFiles(c)
}

func exerciseSavedFiles(c *contract) {
	t, f := c.t, c.f
	owner := f.person(t, "acme", "drive-owner", "Drive Owner", "humagen-admins")
	recipient := f.person(t, "acme", "drive-recipient", "Drive Recipient", "humagen-admins")
	outsider := f.person(t, "globex", "drive-recipient", "Other Recipient", "humagen-admins")
	const raw = "/api/v1/files/raw"
	const saved = raw + "?scope=my-files&file=evidence.md"
	const shares = "/api/v1/files/shares"
	const shareRaw = shares + "/{id}/raw"
	const copy = "/api/v1/files/copy"
	const memory = "/api/v1/memory/files"
	produce := func(base int, text string, status int) {
		c.call(owner, "PUT", raw, fmt.Sprintf("%s&base_version=%d", saved, base), text, status, "Content-Type", "application/octet-stream")
	}
	content := "verified source at revision one"
	produce(0, content, http.StatusOK)
	produce(1, "private new draft", http.StatusOK)
	produce(1, "stale edit", http.StatusConflict)
	c.call(owner, "PUT", raw, raw+"?scope=my-files&file=..%2Fevidence.md&base_version=2", "x", http.StatusBadRequest)
	c.call(recipient, "GET", raw, saved, "", http.StatusNotFound)
	if got := c.call(owner, "GET", raw, saved+"&version=1", "", http.StatusOK); string(got.raw) != content {
		t.Fatalf("downloaded %q, want %q", got.raw, content)
	}
	c.call(owner, "GET", raw, saved+"&version=wrong", "", http.StatusBadRequest)
	people := c.call(owner, "GET", shares, shares, "", http.StatusOK)
	if len(sliceOf(people.field("shares"))) != 0 {
		t.Fatal("a private file appeared in the share list")
	}
	c.call(owner, "POST", shares, shares, `{"recipient":"unknown","file":"evidence.md","version":1}`, http.StatusNotFound)
	c.call(owner, "POST", shares, shares, `{"recipient":"drive-recipient","file":"evidence.md","version":0}`, http.StatusBadRequest)
	grant := c.call(owner, "POST", shares, shares, `{"recipient":"drive-recipient","file":"evidence.md","version":1}`, http.StatusCreated)
	grantPath := shares + "/" + grant.str("id")
	incoming := c.call(recipient, "GET", shares, shares, "", http.StatusOK)
	if len(sliceOf(incoming.field("shares"))) != 1 {
		t.Fatalf("recipient shares = %v", incoming.body)
	}
	c.call(outsider, "GET", shareRaw, grantPath+"/raw", "", http.StatusNotFound)
	c.call(recipient, "DELETE", shares+"/{id}", grantPath, "", http.StatusNotFound)
	if got := c.call(recipient, "GET", shareRaw, grantPath+"/raw", "", http.StatusOK); string(got.raw) != content {
		t.Fatalf("shared %q, want %q", got.raw, content)
	}
	attached := fmt.Sprintf(`{"visibility":"private","text":"Verify the attached source.","post_only":true,"uploads":[{"name":"evidence.md","saved":{"share":%q}}]}`, grant.str("id"))
	posted := c.call(recipient, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", attached, http.StatusCreated)
	message := obj(posted.field("message"))
	refs := sliceOf(message["attachments"])
	if len(refs) != 1 || obj(refs[0])["name"] != "evidence.md" {
		t.Fatalf("saved reference posted as %v", refs)
	}
	c.call(owner, "DELETE", shares+"/{id}", grantPath, "", http.StatusNoContent)
	c.call(recipient, "GET", shareRaw, grantPath+"/raw", "", http.StatusNotFound)
	c.call(recipient, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", attached, http.StatusNotFound)

	c.call(owner, "POST", copy, copy, `{"scope":"my-files","file":"copy.md","base_version":2,"source":{"kind":"my-files","file":"evidence.md","version":1}}`, http.StatusOK)
	c.call(owner, "POST", copy, copy, `{"scope":"my-files","file":"copy.md","base_version":2,"source":{"kind":"my-files","file":"evidence.md","version":1}}`, http.StatusConflict)
	c.call(owner, "POST", copy, copy, `{"scope":"my-files","file":"copy.md","base_version":3,"source":{"kind":"my-files","file":"evidence.md"}}`, http.StatusBadRequest)
	c.call(recipient, "POST", copy, copy, `{"scope":"my-files","file":"copy.md","base_version":0,"source":{"kind":"my-files","file":"evidence.md","version":1}}`, http.StatusNotFound)
	res := c.call(owner, "GET", memory, memory+"?scope=my-files", "", http.StatusOK)
	if entries := sliceOf(res.field("entries")); len(entries) != 2 {
		t.Fatalf("owner's saved files = %v", entries)
	}
	large := strings.Repeat("x", 2<<20+1)
	c.call(owner, "PUT", raw, raw+"?scope=my-files&file=large.bin&base_version=3", large, http.StatusOK)
	if got := c.call(owner, "GET", raw, raw+"?scope=my-files&file=large.bin", "", http.StatusOK); len(got.raw) != len(large) {
		t.Fatalf("downloaded %d bytes, want %d", len(got.raw), len(large))
	}
}
