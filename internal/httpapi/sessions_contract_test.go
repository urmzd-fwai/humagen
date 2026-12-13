package httpapi

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func exerciseSessionContract(t *testing.T, c *contract) map[string]string {
	t.Helper()
	f := c.f
	token := f.person(t, "session-contract", "ana", "Ana", "humagen-admins")
	f.person(t, "session-contract", "ben", "Ben", "humagen-admins")
	uninvited := f.person(t, "session-contract", "reader", "Reader", "humagen-viewers")
	c.call(token, "POST", "/api/v1/agents", "/api/v1/agents", helperSpec, 201)
	root := c.call(token, "POST", "/api/v1/sessions", "/api/v1/sessions", `{"agent":"helper","project":"~","text":"Check the service"}`, 201)
	id := root.str("id")
	path := "/api/v1/sessions/" + id
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?summary=true", "", 200)
	c.call(token, "GET", "/api/v1/sessions", "/api/v1/sessions?roots=true&mine=true", "", 200)
	c.call(token, "GET", "/api/v1/sessions", "/api/v1/sessions?limit=0", "", 400)
	c.call(token, "GET", "/api/v1/sessions", "/api/v1/sessions?parent=missing", "", 404)
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?since=broken", "", 400)
	c.call(token, "POST", "/api/v1/sessions", "/api/v1/sessions", `{"parent":"missing","agent":"helper","text":"Hello"}`, 404)
	if res, _ := f.do(t, nil, "GET", path+"/stream", token, "", "Last-Event-ID", "broken"); res.StatusCode != 400 {
		t.Fatalf("bad cursor: %d", res.StatusCode)
	}
	c.seen["GET /api/v1/sessions/{id}/stream 400"] = true

	child := c.call(token, "POST", "/api/v1/sessions", "/api/v1/sessions", fmt.Sprintf(`{"parent":%q,"agent":"helper","text":"Inspect the details"}`, id), 201)
	c.call(token, "POST", "/api/v1/sessions/{id}/messages", path+"/messages", `{"text":"Continue"}`, 201)
	c.call(token, "POST", "/api/v1/sessions/{id}/messages", path+"/messages", `{"text":"@helper independent check","agent":"helper","fresh":true}`, 201)
	c.call(token, "POST", "/api/v1/sessions/{id}/participants", path+"/participants", `{"person":"ben"}`, 200)
	c.call(token, "POST", "/api/v1/sessions/{id}/links", path+"/links", fmt.Sprintf(`{"target":%q,"kind":"evidence"}`, child.str("id")), 204)
	// Who answers the session's untagged messages, and a handoff to another agent.
	c.call(token, "PUT", "/api/v1/sessions/{id}/who-answers", "/api/v1/sessions/"+id+"/who-answers", `{"mode":"named"}`, 200)
	c.call(token, "PUT", "/api/v1/sessions/{id}/who-answers", "/api/v1/sessions/"+id+"/who-answers", `{"mode":"everyone"}`, 400)
	c.call(token, "PUT", "/api/v1/sessions/{id}/who-answers", "/api/v1/sessions/"+id+"/who-answers", `{"mode":""}`, 200)
	c.call(token, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"scribe","model":"offline","provider":"offline","system_prompt":"Write."}`, 201)
	handed := c.call(token, "POST", "/api/v1/sessions/{id}/handoff", path+"/handoff", `{"agent":"scribe"}`, 200)
	if handed.str("agent") != "scribe" {
		t.Fatalf("handed off: %s", handed.raw)
	}
	c.call(token, "POST", "/api/v1/sessions/{id}/handoff", path+"/handoff", `{"agent":"scribe"}`, 400)
	runID := ""
	for _, msg := range sliceOf(root.field("messages")) {
		if run := obj(obj(msg)["run"]); run != nil {
			runID, _ = run["id"].(string)
		}
	}
	if runID == "" {
		t.Fatal("session has no accepted run")
	}
	c.settled(token, runID)
	// A side thread, the caller's alone, from the session as it stands.
	side := c.call(token, "POST", "/api/v1/sessions/{id}/side", path+"/side", `{"text":"Between us, is it healthy?"}`, 201)
	if th := obj(side.field("thread")); obj(th["session"])["side"] != true || th["visibility"] != "private" {
		t.Fatalf("the side thread is %s", side.raw)
	}
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?around="+runID, "", 200)
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?around=missing", "", 404)
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?around="+runID+"&before=bad", "", 400)
	c.call(token, "GET", "/api/v1/sessions/{id}", path+"?since="+root.str("cursor"), "", 200)
	fpath := path + "/messages/" + runID + "/feedback"
	c.call(token, "PUT", "/api/v1/sessions/{id}/messages/{mid}/feedback", fpath, `{"rating":"up"}`, 200)
	c.call(token, "DELETE", "/api/v1/sessions/{id}/messages/{mid}/feedback", fpath, "", 204)
	c.call(token, "DELETE", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+runID+"/feedback", "", 204)
	c.call(token, "GET", "/api/v1/agents/{name}/health", "/api/v1/agents/helper/health", "", 200)
	c.call(token, "GET", "/api/v1/agents/{name}/changes", "/api/v1/agents/helper/changes", "", 200)
	alert := c.call(token, "POST", "/api/v1/sessions/{id}/alerts", path+"/alerts", `{"title":"Service needs review","priority":"normal"}`, 201)
	// Review opens one session under the alert's, and the same one again.
	review := c.call(token, "POST", "/api/v1/alerts/{id}/review", "/api/v1/alerts/"+alert.str("id")+"/review", "", 201)
	if again := c.call(token, "POST", "/api/v1/alerts/{id}/review", "/api/v1/alerts/"+alert.str("id")+"/review", "", 200); again.str("id") != review.str("id") || review.str("parent") != id {
		t.Fatalf("review opened %s then %s under %s, want one under %s", review.str("id"), again.str("id"), review.str("parent"), id)
	}
	// Its first message carries the alert's document, which a reader opens.
	attached := "/api/v1/sessions/" + review.str("id") + "/messages/m-1/attachments/"
	doc := c.call(token, "GET", "/api/v1/sessions/{id}/messages/{mid}/attachments/{n}", attached+"0", "", 200)
	if doc.str("name") != "Alert context.md" || !strings.Contains(doc.str("text"), "# Service needs review") {
		t.Fatalf("the review's document: %s", doc.raw)
	}
	c.call(token, "GET", "/api/v1/sessions/{id}/messages/{mid}/attachments/{n}", attached+"1", "", 404)
	c.call(token, "GET", "/api/v1/sessions/{id}/messages/{mid}/attachments/{n}", attached+"x", "", 400)
	const binary = "PK\x03\x04\x00\xff"
	saved := c.call(token, "POST", "/api/v1/sessions", "/api/v1/sessions", fmt.Sprintf(`{"agent":"helper","project":"~","fresh":true,"text":"Keep this project archive","uploads":[{"name":"project.zip","data":%q}]}`, base64.StdEncoding.EncodeToString([]byte(binary))), 201)
	const attachmentRoute = "/api/v1/sessions/{id}/messages/{mid}/attachments/{n}"
	const downloadRoute = attachmentRoute + "/content"
	rawPath := "/api/v1/sessions/" + saved.str("id") + "/messages/m-1/attachments/0"
	c.call(token, "GET", attachmentRoute, rawPath, "", 400)
	c.call(token, "GET", downloadRoute, strings.TrimSuffix(rawPath, "0")+"x/content", "", 400)
	c.call(uninvited, "GET", downloadRoute, rawPath+"/content", "", 404)
	download := c.call(token, "GET", downloadRoute, rawPath+"/content", "", 200)
	if string(download.raw) != binary || download.header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(download.header.Get("Content-Disposition"), "attachment;") ||
		!strings.Contains(download.header.Get("Content-Disposition"), "project.zip") ||
		download.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected retained archive download: %v, %q", download.header, download.raw)
	}
	c.call(token, "PATCH", "/api/v1/alerts/{id}", "/api/v1/alerts/"+alert.str("id"), `{"state":"resolved"}`, 200)
	// The session's own memory: kept, read, approved and removed.
	kept := c.call(token, "POST", "/api/v1/sessions/{id}/memory", path+"/memory", `{"text":"The service runs in two regions.","kind":"fact"}`, 201)
	c.call(token, "POST", "/api/v1/sessions/{id}/memory", path+"/memory", `{"text":""}`, 400)
	c.call(token, "GET", "/api/v1/sessions/{id}/memory", path+"/memory", "", 200)
	c.call(token, "POST", "/api/v1/sessions/{id}/memory/approve", path+"/memory/approve", fmt.Sprintf(`{"ids":[%q]}`, kept.str("id")), 200)
	c.call(token, "DELETE", "/api/v1/sessions/{id}/memory/{note}", path+"/memory/"+kept.str("id"), "", 204)
	c.call(token, "DELETE", "/api/v1/sessions/{id}/memory/{note}", path+"/memory/"+kept.str("id"), "", 404)
	c.call(token, "POST", "/api/v1/sessions/{id}/stop", path+"/stop", `{"children":true}`, 204)
	exerciseMessagesContract(t, c, token, f.person(t, "session-contract", "cy", "Cy", "humagen-operators"))
	// Streaming bodies have their own reconnect test. Validate the first real
	// session event here so success coverage still requires a live response.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+path+"/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 {
		t.Fatalf("session stream: %d", res.StatusCode)
	}
	scan := bufio.NewScanner(res.Body)
	scan.Buffer(make([]byte, 4096), 2<<20)
	for scan.Scan() {
		if data, ok := strings.CutPrefix(scan.Text(), "data: "); ok {
			var body any
			if err := json.Unmarshal([]byte(data), &body); err != nil {
				t.Fatal(err)
			}
			schema, err := c.spec.c.Compile("openapi.json#/components/schemas/AgentSession")
			if err != nil {
				t.Fatal(err)
			}
			if err = schema.Validate(body); err != nil {
				t.Fatal(err)
			}
			c.seen["GET /api/v1/sessions/{id}/stream 200"] = true
			break
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"token": token, "id": id, "run": runID, "alert": alert.str("id"), "review": review.str("id")}
}
