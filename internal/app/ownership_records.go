package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/urmzd/humagen/pkg/state"
)

type ownershipRow struct {
	namespace, key string
	value          []byte
	version        int64
}

func transferOwnershipRecords(ctx context.Context, tx pgx.Tx, move ownershipMove) (map[string]int, error) {
	counts := map[string]int{}
	oldHash := ownershipHash(move.Legacy)
	namespace, key := "", ""
	for {
		rows, err := tx.Query(ctx, `SELECT namespace, key, value, version FROM humagen_state
			WHERE tenant=$1 AND (namespace, key)>($2,$3)
			  AND namespace NOT IN ('connection_oauth','migrations.ownership','inbox','feedback')
			  AND (strpos(key,$4)>0 OR strpos(key,$5)>0 OR strpos(key,$6)>0 OR
			       position(convert_to($4,'UTF8') IN value)>0)
			ORDER BY namespace,key LIMIT 128`, move.Tenant, namespace, key, move.Legacy, oldHash, oldHash[:32])
		if err != nil {
			return nil, err
		}
		page, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ownershipRow, error) {
			var row ownershipRow
			err := r.Scan(&row.namespace, &row.key, &row.value, &row.version)
			return row, err
		})
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			return counts, nil
		}
		batches := map[string][]state.Op{}
		for _, row := range page {
			namespace, key = row.namespace, row.key
			nextKey, raw, changed, err := ownershipRecord(row, move)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", namespace, err)
			}
			if !changed {
				continue
			}
			var ops []state.Op
			if key == nextKey {
				ops = []state.Op{state.PutAt(move.Tenant, key, raw, row.version)}
			} else {
				ops = []state.Op{state.Create(move.Tenant, nextKey, raw), state.DeleteAt(move.Tenant, key, row.version)}
			}
			batches[namespace] = append(batches[namespace], ops...)
			counts[namespace]++
		}
		namespaces := make([]string, 0, len(batches))
		for namespace := range batches {
			namespaces = append(namespaces, namespace)
		}
		slices.Sort(namespaces)
		for _, namespace := range namespaces {
			if err := state.WriteTx(ctx, tx, namespace, batches[namespace]...); err != nil {
				return nil, fmt.Errorf("write transferred %s records: %w", namespace, err)
			}
		}
	}
}

func ownershipHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ownershipKey handles key layouts whose person is a primary key or index
// component. An unfamiliar key containing the exact old identity fails closed.
func ownershipKey(namespace, key string, move ownershipMove) (string, error) {
	switch namespace {
	case "people", "prefs", "prefs.photo", "marks", "personctx", "projects.personal":
		if key == move.Legacy {
			return move.Person, nil
		}
	case "credentials":
		if tail, ok := strings.CutPrefix(key, move.Legacy+"/"); ok {
			return move.Person + "/" + tail, nil
		}
	case "clients.secret":
		if tail, ok := strings.CutPrefix(key, "person/"+move.Legacy+"/"); ok {
			return "person/" + move.Person + "/" + tail, nil
		}
	case "linked_accounts":
		for _, surface := range []string{"slack", "github"} {
			prefix := "p/" + surface + "/"
			if tail, ok := strings.CutPrefix(key, prefix+ownershipHash(move.Legacy)+"/"); ok {
				return prefix + ownershipHash(move.Person) + "/" + tail, nil
			}
		}
	}
	if strings.Contains(key, move.Legacy) || strings.Contains(key, ownershipHash(move.Legacy)[:32]) {
		return "", errors.New("unsupported ownership index")
	}
	return key, nil
}

var runOwnerFields = []string{
	"actor.id", "actor.user", "requested_by", "people.*", "owners.*", "last_by",
	"trigger.actor.id", "trigger.actor.user", "trigger.envelope.actor.id", "trigger.envelope.actor.user",
	"trigger.tagged.actor.id", "trigger.tagged.actor.user", "trigger.requested_by",
	"trigger.data.actor.id", "trigger.data.actor.user", "trigger.data.requested_by",
}

func ownershipFields(namespace, key string) []string {
	switch namespace {
	case "threads":
		switch {
		case strings.HasPrefix(key, "t:"):
			return []string{"created_by", "participants.*.name", "listener.person", "approval.by",
				"archive.by", "posters.*", "private_for.*", "transcript_private_for.*",
				"fork.by", "import.by"}
		case strings.HasPrefix(key, "m:"), strings.HasPrefix(key, "p:"):
			return []string{"by", "mentions.*.subject", "command.by", "handoff.by"}
		}
	case "projects":
		switch {
		case strings.HasPrefix(key, "cm:"):
			return []string{"members.*"}
		case strings.HasPrefix(key, "p:"), strings.HasPrefix(key, "x:"):
			return []string{"members.*.who", "personal_owner", "created_by", "updated_by", "by", "channels.*.*", "fork.by"}
		case strings.HasPrefix(key, "c:"), strings.HasPrefix(key, "a:"):
			return []string{"members.*", "created_by", "updated_by", "by"}
		}
	case "runs", "runs.v2":
		return runOwnerFields
	case "linked_accounts", "people", "projects.personal":
		return []string{"subject"}
	case "session-audiences":
		return []string{"members.*"}
	case "clients":
		return []string{"slack.people.*", "github.people.*", "client.slack.people.*", "client.github.people.*"}
	case "alerts":
		return []string{"who.*", "notify.*", "created_by", "updated_by", "acked_by", "resolved_by", "triage.by"}
	case "background", "operations", "artifacts", "schedules":
		return []string{"owner", "created_by", "updated_by", "subject", "actor.id", "actor.user"}
	case "agent-sessions":
		return []string{"owner", "created_by", "actor.id", "actor.user", "person"}
	}
	return nil
}

func ownershipRecord(row ownershipRow, move ownershipMove) (string, []byte, bool, error) {
	key, err := ownershipKey(row.namespace, row.key, move)
	if err != nil {
		return "", nil, false, err
	}
	fields := ownershipFields(row.namespace, row.key)
	if len(fields) == 0 || !bytes.Contains(row.value, []byte(move.Legacy)) {
		return key, row.value, key != row.key, nil
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(row.value))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return "", nil, false, errors.New("invalid ownership record")
	}
	changed := replaceOwnershipFields(&doc, fields, move)
	if !changed {
		return key, row.value, key != row.key, nil
	}
	raw, err := json.Marshal(doc)
	return key, raw, true, err
}

func replaceOwnershipFields(value *any, paths []string, move ownershipMove) bool {
	changed := false
	for _, path := range paths {
		if replaceOwnershipPath(value, strings.Split(path, "."), move) {
			changed = true
		}
	}
	return changed
}

// A wildcard walks only a schema-declared collection. Arbitrary text,
// excerpts, credential values and model results never get scanned or rewritten.
func replaceOwnershipPath(value *any, path []string, move ownershipMove) bool {
	if len(path) == 0 {
		if text, ok := (*value).(string); ok && text == move.Legacy {
			*value = move.Person
			return true
		}
		return false
	}
	changed := false
	switch node := (*value).(type) {
	case []any:
		if path[0] == "*" {
			for i := range node {
				if replaceOwnershipPath(&node[i], path[1:], move) {
					changed = true
				}
			}
		}
	case map[string]any:
		if path[0] == "*" {
			for key, child := range node {
				if replaceOwnershipPath(&child, path[1:], move) {
					node[key], changed = child, true
				}
			}
		} else if child, ok := node[path[0]]; ok && replaceOwnershipPath(&child, path[1:], move) {
			node[path[0]], changed = child, true
		}
	}
	return changed
}
