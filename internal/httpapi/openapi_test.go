package httpapi

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	gotypesconst "go/constant"
	"go/importer"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/urmzd/humagen-sdk/agent/agenttest"
	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/bus"
	"github.com/urmzd/humagen-sdk/orchestration/connectors/cron"
	sdkgithub "github.com/urmzd/humagen-sdk/orchestration/connectors/github"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"
	orchsession "github.com/urmzd/humagen-sdk/orchestration/session"
	"github.com/urmzd/humagen-sdk/orchestration/turn/native"
	"github.com/urmzd/humagen/internal/mcptools"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/toolprovider"
	"go.yaml.in/yaml/v4"

	"github.com/urmzd/humagen-sdk/orchestration/attachment"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/accounts"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/audit"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/catalog"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/connectionauth"
	"github.com/urmzd/humagen/pkg/corpora"
	"github.com/urmzd/humagen/pkg/credentials"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/evals"
	"github.com/urmzd/humagen/pkg/graph"
	"github.com/urmzd/humagen/pkg/inbox"
	"github.com/urmzd/humagen/pkg/integrations/github"
	"github.com/urmzd/humagen/pkg/join"
	"github.com/urmzd/humagen/pkg/journal"
	"github.com/urmzd/humagen/pkg/knowledge"
	"github.com/urmzd/humagen/pkg/library"
	"github.com/urmzd/humagen/pkg/memory"
	"github.com/urmzd/humagen/pkg/nativefiles"
	"github.com/urmzd/humagen/pkg/notifications"
	"github.com/urmzd/humagen/pkg/personctx"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/prefs"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/prompts"
	"github.com/urmzd/humagen/pkg/reposettings"
	"github.com/urmzd/humagen/pkg/rooms"
	"github.com/urmzd/humagen/pkg/runs"
	"github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/signals"
	"github.com/urmzd/humagen/pkg/sourcelinks"
	"github.com/urmzd/humagen/pkg/speech"
	"github.com/urmzd/humagen/pkg/threads"
	"github.com/urmzd/humagen/pkg/usage"
)

// The API contract is api/openapi.yaml. These tests are what keep it true:
// the routes it lists are the routes the server registers, each with the
// permission the server checks, its schemas have the fields the Go types
// marshal, and real responses validate against it.

const specPath = "../../api/openapi.yaml"

// Permission words the spec uses for routes that check no named permission.
const (
	permPublic        = "public"
	permAuthenticated = "authenticated"
)

type specOp struct {
	method, path string
	raw          map[string]any
	// schemas is the compiled body schema per documented status code. A
	// code with no JSON body maps to nil.
	schemas map[string]*jsonschema.Schema
	// media is the JSON media type each code with a schema is answered as:
	// application/json, or application/problem+json for an error.
	media map[string]string
}

func (o specOp) key() string { return o.method + " " + o.path }

type apiSpec struct {
	doc map[string]any
	c   *jsonschema.Compiler
	ops map[string]specOp
}

var httpMethods = []string{"get", "put", "post", "delete", "patch", "head", "options"}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

// loadSpec reads the contract and compiles every response body schema in it.
func loadSpec(t *testing.T) *apiSpec {
	t.Helper()
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal(err)
	}
	var viaYAML any
	if err := yaml.Unmarshal(raw, &viaYAML); err != nil {
		t.Fatalf("the spec is not YAML: %v", err)
	}
	if err := specJSONKeys(viaYAML, "openapi"); err != nil {
		t.Fatalf("the spec must use JSON mapping keys: %v", err)
	}
	// Through JSON, so every value is one the schema compiler expects.
	asJSON, err := json.Marshal(viaYAML)
	if err != nil {
		t.Fatalf("the spec does not survive JSON: %v", err)
	}
	parsed, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON))
	if err != nil {
		t.Fatal(err)
	}
	s := &apiSpec{doc: obj(parsed), ops: map[string]specOp{}}
	closeObjects(s.doc)

	// Response schemas are copied under one flat key each, so they compile
	// by a pointer with no path template in it. Their $refs still resolve:
	// they point into this same document.
	hoisted := map[string]any{}
	s.doc["x-compiled"] = hoisted
	type pending struct {
		op   string
		code string
		at   string
	}
	var todo []pending
	for path, item := range obj(s.doc["paths"]) {
		for _, m := range httpMethods {
			raw := obj(obj(item)[m])
			if raw == nil {
				continue
			}
			op := specOp{method: strings.ToUpper(m), path: path, raw: raw, schemas: map[string]*jsonschema.Schema{}, media: map[string]string{}}
			for code, res := range obj(raw["responses"]) {
				op.schemas[code] = nil
				if ref, isRef := obj(res)["$ref"].(string); isRef {
					res = obj(obj(obj(s.doc["components"])["responses"])[strings.TrimPrefix(ref, "#/components/responses/")])
				}
				var schema any
				for _, media := range []string{"application/json", problemMediaType} {
					if found, has := obj(obj(obj(res)["content"])[media])["schema"]; has {
						schema, op.media[code] = found, media
						break
					}
				}
				if schema == nil {
					continue
				}
				at := "s" + strconv.Itoa(len(hoisted))
				hoisted[at] = schema
				todo = append(todo, pending{op.key(), code, at})
			}
			s.ops[op.key()] = op
		}
	}
	s.c = jsonschema.NewCompiler()
	s.c.AssertFormat()
	s.c.AssertContent()
	if err := s.c.AddResource("openapi.json", s.doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range todo {
		compiled, err := s.c.Compile("openapi.json#/x-compiled/" + p.at)
		if err != nil {
			t.Fatalf("%s %s: the response schema does not compile: %v", p.op, p.code, err)
		}
		s.ops[p.op].schemas[p.code] = compiled
	}
	return s
}

// closeObjects makes every object schema in the test's copy of the spec
// refuse properties it does not name, so a key added to a handler's map or
// inline struct fails validation instead of reaching clients unnoticed. Only
// this copy changes: the published spec stays open, as JSON Schema is by
// default, so a client keeps accepting fields added later.
//
// A schema used as a member of an allOf is left open, because it sees only
// its own properties; the schema that composes it is closed instead, and
// unevaluatedProperties there counts what every member evaluated.
func closeObjects(doc map[string]any) {
	members := map[string]bool{}
	var collect func(v any)
	collect = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, part := range sliceOf(x["allOf"]) {
				if ref, isRef := obj(part)["$ref"].(string); isRef {
					members[ref] = true
				}
			}
			for _, child := range x {
				collect(child)
			}
		case []any:
			for _, child := range x {
				collect(child)
			}
		}
	}
	collect(doc)
	var walk func(v any, member bool)
	walk = func(v any, member bool) {
		switch x := v.(type) {
		case map[string]any:
			_, hasProps := x["properties"]
			_, hasExtra := x["additionalProperties"]
			_, composes := x["allOf"]
			if !member && !hasExtra && (hasProps || composes) {
				x["unevaluatedProperties"] = false
			}
			for key, child := range x {
				walk(child, key == "allOf")
			}
		case []any:
			for _, child := range x {
				// The elements of an allOf are its members.
				walk(child, member)
			}
		}
	}
	for name, schema := range obj(obj(doc["components"])["schemas"]) {
		walk(schema, members["#/components/schemas/"+name])
	}
	walk(doc["paths"], false)
}

func (s *apiSpec) component(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	compiled, err := s.c.Compile("openapi.json#/components/schemas/" + name)
	if err != nil {
		t.Fatalf("schema %s does not compile: %v", name, err)
	}
	return compiled
}

// route is one registration. or is the second permission of a route
// either of two opens (authedEither); legacy marks a legacy route that keeps
// a handler of its own (routes.Legacy).
type route struct {
	method, path, permission, or string
	legacy                       bool
}

// registeredRoutes reads the route table out of this package's source, with
// types: every call of (*http.ServeMux).Handle or HandleFunc, or of the
// server's routes (routes.go), whatever the receiver is called, with the
// permission its (*Server).authed or authedEither is given. It
// fails on anything it cannot resolve to a constant (a pattern or permission
// computed at run time, a method value taken from a mux, a route on
// http.DefaultServeMux, an authed handler not passed straight to a mux), so a
// route cannot slip past the contract by being written differently.
func registeredRoutes(t *testing.T) []route {
	t.Helper()
	fset, files, info, _ := checkedPackage(t)

	isFunc := func(obj types.Object, names ...string) bool {
		fn, ok := obj.(*types.Func)
		return ok && slices.Contains(names, fn.FullName())
	}
	legacyRegister := "(*github.com/urmzd/humagen/internal/httpapi.routes).Legacy"
	register := []string{"(*net/http.ServeMux).Handle", "(*net/http.ServeMux).HandleFunc", "net/http.Handle", "net/http.HandleFunc",
		"(*github.com/urmzd/humagen/internal/httpapi.routes).HandleFunc", legacyRegister}
	authed := "(*github.com/urmzd/humagen/internal/httpapi.Server).authed"
	authedEither := "(*github.com/urmzd/humagen/internal/httpapi.Server).authedEither"
	constant := func(e ast.Expr) (string, bool) {
		tv := info.Types[e]
		if tv.Value == nil || tv.Value.Kind() != gotypesconst.String {
			return "", false
		}
		return gotypesconst.StringVal(tv.Value), true
	}

	// Every place the registering functions or authed are named, and which
	// of those are the callee of a call this reader understood.
	named := map[*ast.Ident]string{}
	for id, obj := range info.Uses {
		switch {
		case isFunc(obj, register...):
			named[id] = "a route registration"
		case isFunc(obj, authed, authedEither):
			named[id] = "a use of authed"
		}
	}
	understood := map[*ast.Ident]bool{}
	callee := func(call *ast.CallExpr) *ast.Ident {
		switch fn := call.Fun.(type) {
		case *ast.SelectorExpr:
			return fn.Sel
		case *ast.Ident:
			return fn
		}
		return nil
	}

	var out []route
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			// The routes type's own methods register what they are given
			// (routes.go): the routes are their callers'.
			if fn, isFunc := n.(*ast.FuncDecl); isFunc && fn.Recv != nil && len(fn.Recv.List) == 1 {
				if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
					if recv, ok := star.X.(*ast.Ident); ok && recv.Name == "routes" {
						ast.Inspect(fn.Body, func(n ast.Node) bool {
							if call, ok := n.(*ast.CallExpr); ok {
								if id := callee(call); id != nil {
									understood[id] = true
								}
							}
							return true
						})
						return false
					}
				}
			}
			call, isCall := n.(*ast.CallExpr)
			if !isCall {
				return true
			}
			id := callee(call)
			if id == nil || !isFunc(info.Uses[id], register...) {
				return true
			}
			where := fset.Position(call.Pos()).String()
			if isFunc(info.Uses[id], "net/http.Handle", "net/http.HandleFunc") {
				t.Fatalf("%s: a route on http.DefaultServeMux is not served by Server.Handler", where)
			}
			understood[id] = true
			pattern, ok := constant(call.Args[0])
			if !ok {
				t.Fatalf("%s: a route whose pattern is not a constant cannot be checked against the spec", where)
			}
			method, path, hasMethod := strings.Cut(pattern, " ")
			if !hasMethod {
				// "/api/" and "/" are fallbacks, not operations.
				return true
			}
			r := route{method: method, path: path, permission: permPublic, legacy: isFunc(info.Uses[id], legacyRegister)}
			if inner, isCall := call.Args[1].(*ast.CallExpr); isCall {
				if aid := callee(inner); aid != nil && isFunc(info.Uses[aid], authed, authedEither) {
					understood[aid] = true
					perm, ok := constant(inner.Args[0])
					if !ok {
						t.Fatalf("%s: the permission this route checks is not a constant", where)
					}
					r.permission = permAuthenticated
					if perm != "" {
						r.permission = perm
					}
					if isFunc(info.Uses[aid], authedEither) {
						if r.or, ok = constant(inner.Args[1]); !ok {
							t.Fatalf("%s: the second permission this route checks is not a constant", where)
						}
					}
				}
			}
			out = append(out, r)
			return true
		})
	}
	for id, what := range named {
		if !understood[id] {
			t.Errorf("%s: %s the route reader cannot follow. Register routes as mux.HandleFunc(\"METHOD /path\", s.authed(perm, h))", fset.Position(id.Pos()), what)
		}
	}
	if len(out) < 50 {
		t.Fatalf("read only %d routes from the source, so the reader is broken", len(out))
	}
	return out
}

// checkedPackage parses this package's source, without its tests, and
// type-checks it, so a test can read constants and calls as the compiler does.
func checkedPackage(t *testing.T) (*gotoken.FileSet, []*ast.File, *types.Info, *types.Package) {
	t.Helper()
	fset := gotoken.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0) //nolint:staticcheck // one directory of syntax is all this needs
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			files = append(files, f)
		}
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	conf := types.Config{Importer: exportImporter(t, fset)}
	pkg, err := conf.Check("github.com/urmzd/humagen/internal/httpapi", fset, files, info)
	if err != nil {
		t.Fatalf("type-checking the package: %v", err)
	}
	return fset, files, info, pkg
}

// exportImporter imports packages from the compiler's export data, which
// `go list -export` builds or finds in the build cache. It is the standard
// library's own importer pointed at the module's dependencies, so reading the
// route table with types needs no dependency beyond the go command.
func exportImporter(t *testing.T, fset *gotoken.FileSet) types.Importer {
	t.Helper()
	cmd := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}={{.Export}}", ".")
	// What the go command said is the only account of why it failed.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -export: %v\n%s", err, stderr.Bytes())
	}
	exports := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if path, file, ok := strings.Cut(line, "="); ok && file != "" {
			exports[path] = file
		}
	}
	return importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
}

// isIngress reports a route that Slack and GitHub call, which the client
// contract leaves out on purpose.
func isIngress(path string) bool { return strings.HasPrefix(path, "/connectors/") }

// stableRoutes are the routes under /api that keep their URL, with no
// version and no deprecation (RFC 0022): each has a caller outside Humagen.
var stableRoutes = []string{
	"POST /api/a2a", "POST /api/mcp", "GET /api/discovery", "GET /api/health",
	"POST /api/connections/{provider}/callback",
}

// The contract lists the v1 routes and the stable ones, and no legacy
// route; each legacy route is an alias of a v1 operation the contract lists.
func TestSpecListsExactlyTheRegisteredRoutes(t *testing.T) {
	s := loadSpec(t)
	registered := map[string]route{}
	own := map[string]route{}
	for _, r := range registeredRoutes(t) {
		key := r.method + " " + r.path
		if r.legacy {
			own[key] = r
			continue
		}
		if strings.HasPrefix(r.path, "/api/") && !strings.HasPrefix(r.path, "/api/v1/") && !slices.Contains(stableRoutes, key) {
			t.Errorf("%s is under /api, and neither under /api/v1 nor a stable route (RFC 0022)", key)
		}
		if isIngress(r.path) {
			if _, documented := s.ops[r.method+" "+r.path]; documented {
				t.Errorf("%s %s is webhook ingress and does not belong in the client contract", r.method, r.path)
			}
			continue
		}
		registered[r.method+" "+r.path] = r
	}
	for key := range registered {
		if _, documented := s.ops[key]; !documented {
			t.Errorf("%s is registered and missing from %s", key, specPath)
		}
	}

	declared := map[string]bool{}
	for _, tag := range s.doc["tags"].([]any) {
		declared[obj(tag)["name"].(string)] = true
	}
	ids := map[string]string{}
	for key, op := range s.ops {
		r, exists := registered[key]
		if !exists {
			t.Errorf("%s is in the spec and the server registers no such route", key)
			continue
		}
		id, _ := op.raw["operationId"].(string)
		if id == "" {
			t.Errorf("%s has no operationId", key)
		}
		if other, taken := ids[id]; taken {
			t.Errorf("%s and %s share the operationId %q", key, other, id)
		}
		ids[id] = key
		tags, _ := op.raw["tags"].([]any)
		if len(tags) == 0 {
			t.Errorf("%s has no tag", key)
		}
		for _, tag := range tags {
			if !declared[tag.(string)] {
				t.Errorf("%s uses tag %q, which the spec does not declare", key, tag)
			}
		}
		if got, _ := op.raw["x-permission"].(string); got != r.permission {
			t.Errorf("%s: x-permission is %q, the route checks %q", key, got, r.permission)
		}
		if got, _ := op.raw["x-permission-or"].(string); got != r.or {
			t.Errorf("%s: x-permission-or is %q, the route also takes %q", key, got, r.or)
		}
		security, overrides := op.raw["security"].([]any)
		if open := overrides && len(security) == 0; open != (r.permission == permPublic) {
			t.Errorf("%s: `security: []` must be set on public routes and only on them", key)
		}
		// oag v0.20.6 reads a query parameter whose schema is a $ref as an
		// object and writes it one character at a time, so the client would
		// send nonsense. Query enums are written inline until that is fixed.
		for _, p := range sliceOf(op.raw["parameters"]) {
			if _, isRef := obj(obj(p)["schema"])["$ref"]; isRef && obj(p)["in"] == "query" {
				t.Errorf("%s: query parameter %q has a $ref schema, which the client generator mishandles", key, obj(p)["name"])
			}
		}
		for _, name := range pathParams(op.path) {
			if !declaresPathParam(s, op, name) {
				t.Errorf("%s does not declare its path parameter %q", key, name)
			}
		}
	}

	for _, l := range legacyRoutes {
		if _, documented := s.ops[l.pattern]; documented {
			t.Errorf("legacy route %s is in the contract, which lists v1 only", l.pattern)
		}
		succ, documented := s.ops[l.successor]
		if !documented {
			t.Errorf("legacy route %s: its successor %s is not in the contract", l.pattern, l.successor)
			continue
		}
		if !strings.HasPrefix(succ.path, "/api/v1/") {
			t.Errorf("legacy route %s: its successor %s is not under /api/v1", l.pattern, l.successor)
		}
		mine, keeps := own[l.pattern]
		if keeps != (l.as == ownHandler) {
			t.Errorf("legacy route %s: registered with a handler of its own %v, the table says %v", l.pattern, keeps, l.as == ownHandler)
		}
		if keeps {
			// The successor opens to the permission each route it merged checked.
			or, _ := succ.raw["x-permission-or"].(string)
			if perm, _ := succ.raw["x-permission"].(string); mine.permission != perm && mine.permission != or {
				t.Errorf("legacy route %s checks %q, which its successor %s does not take", l.pattern, mine.permission, l.successor)
			}
		}
	}
	for key := range own {
		if l, listed := legacyByPattern[key]; !listed || l.as != ownHandler {
			t.Errorf("%s is registered as a legacy route that the table does not list as one with a handler of its own", key)
		}
	}

	var enum []string
	for _, v := range obj(obj(obj(s.doc["components"])["schemas"])["Permission"])["enum"].([]any) {
		enum = append(enum, v.(string))
	}
	var real []string
	for _, p := range auth.Permissions() {
		real = append(real, string(p))
	}
	sort.Strings(enum)
	sort.Strings(real)
	if !slices.Equal(enum, real) {
		t.Errorf("the Permission enum is %v, the server's permissions are %v", enum, real)
	}
}

// refusesUnknownFields reports an operation that takes a body and documents
// 400, so a body with a field it does not know must be refused.
func refusesUnknownFields(op specOp) bool {
	_, documents := op.schemas["400"]
	return documents && obj(op.raw["requestBody"]) != nil && !strings.Contains(op.path, "photo")
}

func pathParams(path string) []string {
	var out []string
	for _, seg := range strings.Split(path, "/") {
		if strings.HasPrefix(seg, "{") {
			out = append(out, strings.Trim(seg, "{}"))
		}
	}
	return out
}

func declaresPathParam(s *apiSpec, op specOp, name string) bool {
	params, _ := op.raw["parameters"].([]any)
	for _, p := range params {
		param := obj(p)
		if ref, isRef := param["$ref"].(string); isRef {
			param = obj(obj(obj(s.doc["components"])["parameters"])[strings.TrimPrefix(ref, "#/components/parameters/")])
		}
		if param["in"] == "path" && param["name"] == name && param["required"] == true {
			return true
		}
	}
	return false
}

// The source says which permission a route names. This asks the running
// server, operation by operation, which permission it actually enforces.
func TestSpecPermissionsAreTheOnesTheServerEnforces(t *testing.T) {
	s := loadSpec(t)
	f := newFixture(t)
	nothing := f.machine(t, "acme")
	for key, op := range s.ops {
		perm, _ := op.raw["x-permission"].(string)
		if perm == permPublic {
			continue
		}
		path := op.path
		for _, name := range pathParams(path) {
			path = strings.ReplaceAll(path, "{"+name+"}", "x")
		}
		if res, _ := f.do(t, nil, op.method, path, "", ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a credential = %d, want 401", key, res.StatusCode)
		}
		res, out := f.do(t, nil, op.method, path, nothing, "{}")
		if perm == permAuthenticated {
			if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized {
				t.Errorf("%s is documented as open to any signed-in caller and answered %d", key, res.StatusCode)
			}
			continue
		}
		if want := "you need " + perm; res.StatusCode != http.StatusForbidden || out["error"] != want {
			t.Errorf("%s with no permissions = %d %q, want 403 %q", key, res.StatusCode, out["error"], want)
		}
	}
}

// jsonField is one field as encoding/json writes it.
type jsonField struct {
	name     string
	optional bool
}

// jsonFields lists a struct's JSON fields, flattening embedded structs the way
// encoding/json does.
func jsonFields(t reflect.Type) []jsonField {
	var out []jsonField
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if f.Anonymous && tag == "" {
			inner := f.Type
			if inner.Kind() == reflect.Pointer {
				inner = inner.Elem()
			}
			out = append(out, jsonFields(inner)...)
			continue
		}
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		out = append(out, jsonField{name: name, optional: strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero")})
	}
	return out
}

// schemaFields flattens a component schema's properties and required list,
// following allOf and local $refs.
func schemaFields(s *apiSpec, schema map[string]any, props map[string]bool, required map[string]bool) {
	if ref, isRef := schema["$ref"].(string); isRef {
		schemaFields(s, obj(obj(obj(s.doc["components"])["schemas"])[strings.TrimPrefix(ref, "#/components/schemas/")]), props, required)
	}
	for _, part := range sliceOf(schema["allOf"]) {
		schemaFields(s, obj(part), props, required)
	}
	for name := range obj(schema["properties"]) {
		props[name] = true
	}
	for _, name := range sliceOf(schema["required"]) {
		required[name.(string)] = true
	}
}

func sliceOf(v any) []any { s, _ := v.([]any); return s }

// A schema names the fields its Go type marshals, and requires exactly the
// ones the type always writes. This is what catches a field added to a struct
// and not to the contract.
func TestSpecSchemasHaveTheFieldsTheGoTypesMarshal(t *testing.T) {
	s := loadSpec(t)
	// written says the schema is something a caller sends: the server fills
	// in what is left out, so only the field names are compared.
	type shape struct {
		typ     any
		written bool
	}
	shapes := map[string]shape{
		"Computer":         {typ: platform.Computer{}},
		"ComputerClass":    {typ: platform.ComputerClass{}},
		"ComputerInput":    {typ: platform.ComputerInput{}, written: true},
		"SessionComputers": {typ: sessionComputers{}},
		"VaultCiphertext":  {typ: platform.VaultCiphertext{}},
		"ModelEfforts":     {typ: platform.ModelEfforts{}},
		"VaultWrite":       {typ: platform.VaultWrite{}, written: true},
		"VaultSelector":    {typ: platform.VaultSelector{}, written: true},
		"EvalTrace":        {typ: evals.Trace{}}, "EvalToolOutcome": {typ: evals.ToolResult{}},
		"EvalRetrieval": {typ: evals.Retrieval{}}, "EvalContextBlock": {typ: evals.ContextBlock{}}, "EvalProvenance": {typ: evals.Provenance{}},
		"Upload":          {typ: platform.Upload{}, written: true},
		"SessionIdentity": {typ: threads.SessionIdentity{}}, "SessionInput": {typ: platform.SessionInput{}, written: true}, "SessionPostInput": {typ: platform.SessionPostInput{}, written: true},
		"AgentSessionSummary": {typ: platform.SessionSummary{}}, "SessionAuthor": {typ: platform.SessionAuthor{}},
		"SessionPart": {typ: platform.SessionPart{}}, "SessionFeedback": {typ: platform.SessionFeedback{}},
		"SessionMessage": {typ: platform.SessionMessage{}}, "SessionLink": {typ: orchsession.Link{}},
		"AgentSession": {typ: platform.SessionView{}},
		"MessageNode":  {typ: platform.MessageNode{}}, "MessageAudience": {typ: platform.MessageAudience{}},
		"RootMessage": {typ: platform.RootMessage{}}, "RootMessagePage": {typ: platform.RootMessagePage{}},
		"MessageTrace": {typ: platform.MessageTrace{}}, "TraceNode": {typ: platform.TraceNode{}}, "TracePick": {typ: platform.TracePick{}},
		"TraceTool": {typ: platform.TraceTool{}}, "TraceContext": {typ: platform.TraceContext{}}, "TraceSource": {typ: platform.TraceSource{}}, "TraceApproval": {typ: platform.TraceApproval{}},
		"Principal": {typ: auth.Principal{}}, "AccessDecision": {typ: accessDecision{}}, "AccessHeldRole": {typ: heldRole{}}, "AgentSpec": {typ: wire.AgentSpec{}}, "AgentSource": {typ: wire.Source{}},
		"StorePackage": {typ: platform.StorePackage{}}, "StoreAgent": {typ: platform.StoreAgent{}}, "StoreInstall": {typ: platform.StoreInstall{}}, "StoreRemoval": {typ: platform.StoreRemoval{}},
		"PackageBase": {typ: wire.PackageBase{}}, "AgentPackage": {typ: wire.AgentPackage{}}, "AgentAccess": {typ: wire.Access{}}, "Revision": {typ: revisionView{}}, "JoinDecision": {typ: join.Decision{}},
		"Note": {typ: noteView{}}, "DriveTree": {typ: drive.Tree{}}, "DriveEntry": {typ: drive.Entry{}}, "DriveChange": {typ: drive.Change{}}, "DriveProposal": {typ: drive.Proposal{}}, "DriveVersion": {typ: drive.Version{}}, "DriveHit": {typ: drive.Hit{}}, "MemoryFiles": {typ: memoryTree{}}, "MemoryFile": {typ: memoryFile{}}, "MemoryRestoreInput": {typ: memoryRestore{}, written: true}, "MemoryWriteInput": {typ: memoryWrite{}, written: true}, "MemoryDecisionInput": {typ: memoryDecision{}, written: true}, "LibraryScope": {typ: library.Scope{}}, "MemoryFolder": {typ: platform.MemoryFolder{}}, "LibrarySkillFile": {typ: library.File{}}, "LibrarySkillDefinition": {typ: library.Definition{}}, "LibrarySkill": {typ: skillView{}}, "LibraryProvenance": {typ: library.Provenance{}}, "LibrarySkillUses": {typ: platform.SkillUses{}}, "SkillProjectUse": {typ: platform.SkillProjectUse{}}, "SkillFinding": {typ: library.Finding{}}, "SkillSession": {typ: platform.SkillSession{}}, "SkillEvidence": {typ: platform.SkillEvidence{}}, "SkillProposalCheck": {typ: platform.SkillProposalCheck{}}, "SkillProposal": {typ: platform.SkillProposalView{}}, "AuditRecord": {typ: audit.Record{}}, "PersonalPreferences": {typ: prefs.Personal{}}, "NativeNotification": {typ: platform.Notification{}}, "NativeNotificationItem": {typ: platform.NotificationItem{}}, "Actor": {typ: event.Actor{}}, "Run": {typ: runs.Run{}}, "ContextFile": {typ: event.ContextFile{}},

		"SourceDependency": {typ: platform.SourceDependency{}}, "SourceDependencies": {typ: platform.SourceDependencies{}},
		"ThreadSummary": {typ: platform.ThreadSummary{}},
		"WorkspaceFile": {typ: platform.WorkspaceFile{}}, "WorkspaceFileContent": {typ: platform.WorkspaceFileContent{}}, "WorkspaceFileList": {typ: platform.WorkspaceFileList{}}, "WorkspaceFileWrite": {typ: platform.WorkspaceFileWrite{}, written: true}, "WorkspaceFilePublish": {typ: platform.WorkspaceFilePublish{}, written: true},
		"WorkspaceFileRevision": {typ: drive.WorkingRevision{}}, "WorkspaceFileVersion": {typ: platform.WorkspaceFileVersion{}},
		"WorkspaceFileHistory": {typ: platform.WorkspaceFileHistory{}}, "WorkspaceFileRestore": {typ: drive.WorkingRestore{}, written: true},
		"WorkspaceConflictCopy": {typ: drive.ConflictCopy{}}, "RunSandbox": {typ: platform.RunSandbox{}},
		"Thread": {typ: threads.Thread{}}, "ThreadParticipant": {typ: threads.Participant{}}, "ThreadMention": {typ: threads.Mention{}},
		"ThreadImport": {typ: threads.Import{}}, "ThreadImportTurn": {typ: threads.ImportTurn{}}, "ThreadImportOmitted": {typ: threads.ImportOmitted{}}, "ThreadImportCut": {typ: threads.ImportCut{}},
		"ThreadAnswerRef": {typ: threads.AnswerRef{}}, "ThreadFollowup": {typ: threads.Followup{}}, "ThreadMessage": {typ: threads.Message{}}, "ThreadTurn": {typ: platform.ThreadTurn{}}, "ThreadAnnouncement": {typ: threads.Announcement{}}, "ThreadAsk": {typ: platform.Ask{}},
		"ThreadAnswers": {typ: answers{}}, "ThreadPosted": {typ: platform.Posted{}}, "ThreadNotice": {typ: threads.Notice{}}, "RoomPage": {typ: rooms.Page{}},
		"ThreadInput": {typ: platform.ThreadInput{}, written: true}, "ThreadMessageInput": {typ: platform.MessageInput{}, written: true},
		"ThreadUpdate": {typ: platform.ThreadUpdate{}, written: true}, "ThreadParticipantsUpdate": {typ: platform.ParticipantsUpdate{}, written: true},
		"ThreadShare": {typ: platform.ThreadShare{}, written: true}, "ThreadNotAdded": {typ: platform.NotAdded{}},
		"Channel": {typ: projects.Channel{}}, "ClientBinding": {typ: projects.Binding{}}, "ChannelView": {typ: channelView{}},
		"ChannelInput": {typ: platform.ChannelInput{}, written: true}, "ChannelUpdate": {typ: platform.ChannelUpdate{}, written: true},
		"ProjectExpert": {typ: projects.Expert{}}, "ProjectExperts": {typ: platform.Experts{}}, "Project": {typ: projects.Project{}}, "ProjectView": {typ: projectView{}},
		"ProjectAccount": {typ: projects.AccountInfo{}}, "ProjectStep": {typ: pathStep{}}, "ProjectLimit": {typ: projectLimit{}},
		"ProjectDetail": {typ: projectDetail{}}, "ProjectChange": {typ: projectChangeView{}},
		"ProjectContext": {typ: platform.ProjectContext{}}, "ContextLayer": {typ: platform.ContextLayer{}},
		"ProjectKnowledge": {typ: platform.ProjectKnowledge{}}, "ProjectKnowledgeSource": {typ: projects.KnowledgeSource{}}, "ProjectKnowledgeInput": {typ: platform.KnowledgeInput{}, written: true},
		"ProjectSkill": {typ: platform.SkillDetail{}}, "ProjectSkillRef": {typ: projects.SkillRef{}}, "ProjectSkills": {typ: platform.ProjectSkills{}}, "ProjectSkillsInput": {typ: platform.SkillsInput{}, written: true},
		"MentionKind": {typ: platform.MentionKind{}}, "MentionItem": {typ: platform.MentionItem{}},
		"ModelProvider": {typ: platform.ModelProvider{}},
		"VoiceSettings": {typ: platform.VoiceSettings{}}, "VoiceProvider": {typ: platform.VoiceProvider{}}, "VoiceKind": {typ: platform.VoiceKind{}},
		"VoiceProviderInput": {typ: platform.VoiceProviderInput{}, written: true}, "VoicePrice": {typ: speech.Price{}}, "VoiceCheck": {typ: platform.VoiceCheck{}},
		"VoiceUsage": {typ: platform.VoiceUsage{}}, "VoiceSpeech": {typ: platform.VoiceSpeech{}}, "VoiceSpeechInput": {typ: speakInput{}, written: true}, "SpokenCorrection": {typ: correction{}, written: true}, "SpokenAnswer": {typ: platform.SpokenAnswer{}}, "LiveVoiceMessage": {typ: platform.LiveOut{}}, "LiveVoiceControl": {typ: liveControl{}, written: true},
		"ProjectInput": {typ: platform.ProjectInput{}, written: true}, "ProjectUpdate": {typ: platform.ProjectUpdate{}, written: true},
		"ProjectAgents": {typ: projects.Agents{}}, "AgentAvailability": {typ: projects.Availability{}}, "AgentOffer": {typ: platform.Offer{}},
		"DefaultResolved": {typ: platform.Nearer{}}, "ProjectAgentsView": {typ: platform.ProjectAgents{}},
		"ProjectAgentsInput": {typ: platform.AgentsInput{}, written: true}, "AgentPlace": {typ: platform.AgentPlace{}}, "AgentHome": {typ: agentHome{}},
		"Person":        {typ: personView{}},
		"PersonProject": {typ: personProject{}},
		"ProjectEntry":  {typ: projects.Entry{}}, "ProjectKindSpec": {typ: projects.KindSpec{}}, "ProjectAccess": {typ: projects.Access{}},
		"ProjectInheritedOwner": {typ: inheritedOwner{}}, "ProjectMember": {typ: memberView{}}, "ProjectMembers": {typ: projectMembersView{}}, "ProjectOwner": {typ: ownerView{}},
		"ProjectLimitInput": {typ: projectLimitBody{}, written: true}, "InboxCounts": {typ: inbox.Counts{}},
		"AnnouncementInput": {typ: struct {
			Subject  string `json:"subject"`
			Text     string `json:"text"`
			Severity string `json:"severity,omitempty"`
		}{}, written: true},
		"Settings": {typ: platform.Settings{}}, "RouterSettings": {typ: platform.Router{}}, "Preferences": {typ: prefs.Preferences{}}, "SuggestionSettings": {typ: platform.Suggestions{}},
		"ConnectionHealth": {typ: platform.ConnectionHealth{}}, "ConnectionPreset": {typ: platform.ConnectionPreset{}}, "ConnectionAuthorization": {typ: connectionauth.Authorization{}},
		"ConnectionAuthorizationInput": {typ: platform.ConnectionAuthorizationInput{}, written: true},
		"ConnectionRegistration":       {typ: connectionauth.Registration{}, written: true},
		"ConnectionDetail":             {typ: platform.ConnectionDetail{}}, "ConnectionMapping": {typ: platform.ConnectionMapping{}},
		"ConnectionCallback": {typ: ConnectionCallback{}, written: true},
		"ToolCredentials":    {typ: platform.ToolCredentials{}}, "ToolCredential": {typ: platform.ToolCredential{}}, "ToolCredentialInput": {typ: credentials.Input{}, written: true}, "PersonContext": {typ: personctx.Context{}}, "PersonContextInput": {typ: personctx.Input{}, written: true}, "PersonToolServer": {typ: personctx.ToolServer{}}, "RunSettings": {typ: settings.Layer{}}, "RunCeilings": {typ: settings.Ceilings{}}, "RunPreferences": {typ: settings.Preferences{}},
		"RunFeedback": {typ: shownFeedback{}}, "Attachment": {typ: attachment.Attachment{}},
		"Schedule": {typ: schedule{}}, "ScheduleView": {typ: scheduleView{}}, "SchedulePreset": {typ: schedulePreset{}},
		"InboxNotice": {typ: inboxNotice{}}, "InboxNoticeReply": {typ: platform.SurfaceReply{}}, "InboxFrom": {typ: inbox.From{}}, "InboxSource": {typ: inbox.Source{}},
		"InboxOutcome": {typ: inbox.Outcome{}}, "InboxLimits": {typ: inbox.Limits{}}, "InboxAlertPart": {typ: inbox.AlertPart{}},
		"InboxFailurePart": {typ: inbox.FailurePart{}}, "InboxNoteRef": {typ: inbox.NoteRef{}}, "InboxMemoryPart": {typ: inbox.MemoryPart{}},
		"InboxBudgetPart": {typ: inbox.BudgetPart{}}, "InboxPart": {typ: inbox.Part{}}, "InboxQuestionPart": {typ: inbox.QuestionPart{}}, "InboxQuestionTool": {typ: inbox.QuestionTool{}}, "InboxMessage": {typ: inbox.Message{}}, "InboxMentionPart": {typ: inbox.MentionPart{}},
		"InboxChange": {typ: inbox.Change{}},
		"CallPolicy":  {typ: callPolicyView{}}, "CallPolicyInput": {typ: callPolicyBody{}, written: true}, "Reach": {typ: platform.Reach{}},
		"Artifact": {typ: artifacts.Artifact{}}, "StorageShare": {typ: artifacts.Share{}},
		"InboxDraftPart": {typ: inbox.DraftPart{}}, "InboxDelivery": {typ: inbox.Delivery{}}, "InboxDeliveryInput": {typ: deliveryBody{}, written: true}, "ClientHome": {typ: clients.Home{}},
		"AnalyticsGroup": {typ: runs.Group{}}, "AnalyticsBucket": {typ: runs.Bucket{}}, "Summary": {typ: runs.Summary{}},
		"JournalEntry": {typ: journal.Entry{}}, "Span": {typ: journal.Span{}},
		"AlertRule": {typ: ruleView{}}, "Alert": {typ: alertView{}},

		"AgentEvaluationHealth": {typ: platform.AgentEvaluationHealth{}}, "OnlineEvaluation": {typ: evals.Online{}}, "EvaluationSignals": {typ: signals.Record{}}, "EvaluationLimits": {typ: evals.Limits{}}, "AgentChangeScore": {typ: evals.ChangeScore{}}, "AgentChange": {typ: evals.Change{}}, "PromptLayers": {typ: prompts.Config{}},
		"EvalCheck": {typ: evals.Check{}}, "EvalCase": {typ: evals.Case{}}, "EvalSuite": {typ: evals.Suite{}, written: true},
		"EvalVerdict": {typ: evals.Verdict{}}, "EvalHit": {typ: evals.Hit{}}, "EvalResult": {typ: evals.Result{}},
		"EvalRun": {typ: evals.Run{}}, "EvalSuiteView": {typ: suiteView{}, written: true},
		"BigQuerySetupInput": {typ: platform.BigQuerySetupInput{}, written: true}, "BigQuerySetupCredential": {typ: platform.BigQuerySetupCredential{}, written: true},
		"BigQuerySetupView": {typ: platform.BigQuerySetupView{}}, "BigQueryADCScope": {typ: platform.BigQueryADCScope{}},
		"SnowflakeSetupInput": {typ: platform.SnowflakeSetupInput{}, written: true}, "CatalogLoginInput": {typ: platform.CatalogLoginInput{}, written: true},
		"CatalogColumn": {typ: catalog.Column{}}, "CatalogStats": {typ: catalog.Stats{}}, "CatalogEntry": {typ: catalog.Entry{}}, "CatalogMark": {typ: catalog.Mark{}},
		"CatalogConnector": {typ: catalog.Connector{}}, "CatalogConnectorView": {typ: platform.CatalogConnectorView{}}, "CatalogPage": {typ: platform.CatalogPage{}},
		"KnowledgeVariant": {typ: knowledge.Variant{}}, "KnowledgeSource": {typ: knowledge.Source{}},
		"Corpus": {typ: platform.CorpusView{}}, "CorpusMember": {typ: platform.CorpusMemberView{}}, "CorpusReader": {typ: corpora.Reader{}}, "CorpusReaderView": {typ: platform.CorpusReaderView{}},
		"GraphNode": {typ: graph.Node{}}, "GraphEdge": {typ: graph.Edge{}}, "GraphStaleness": {typ: graph.Staleness{}}, "GraphNodeView": {typ: platform.GraphNodeView{}}, "GraphHealth": {typ: platform.GraphHealth{}}, "GraphView": {typ: platform.GraphView{}}, "OwnerAction": {typ: platform.OwnerAction{}, written: true},
		"CorpusHit": {typ: platform.CorpusHit{}}, "CorpusSearchWarning": {typ: platform.CorpusSearchWarning{}}, "CorpusSearch": {typ: platform.CorpusSearch{}},
		"CorpusMemberRef": {typ: corpora.Member{}, written: true}, "CorpusCreate": {typ: platform.CorpusCreate{}, written: true}, "CorpusChange": {typ: platform.CorpusChange{}, written: true},
		"KnowledgeDocument": {typ: knowledge.Document{}}, "KnowledgeHit": {typ: knowledge.Hit{}}, "ImportedSession": {typ: knowledge.Imported{}, written: true}, "ImportedTurn": {typ: knowledge.ImportedTurn{}, written: true}, "ImportedOmitted": {typ: knowledge.ImportedOmitted{}, written: true},
		"PolicyScope": {typ: policy.Scope{}}, "Policy": {typ: policyView{}}, "PolicyChange": {typ: policyChangeView{}},
		"Measure": {typ: measure{}}, "ScopeUsage": {typ: scopeUsage{}}, "UsageEntry": {typ: usage.Entry{}},
		"SkillAgentUse": {typ: platform.SkillAgentUse{}}, "SkillUsage": {typ: platform.SkillUsage{}},
		"AgentSkillRef": {typ: platform.AgentSkillRef{}}, "AgentSkillDefaults": {typ: platform.AgentSkillDefaults{}}, "AgentSkillDefaultsUpdate": {typ: agentSkillDefaultsUpdate{}, written: true},
		"ClientCapabilityPolicy": {typ: clients.Capabilities{}},
		"InstallationEvent":      {typ: platform.InstallationEvent{}}, "InstallationAction": {typ: platform.InstallationAction{}}, "InstallationCapabilities": {typ: platform.InstallationCapabilities{}},
		"ClientIdentity": {typ: clients.Identity{}}, "SecretRef": {typ: clients.SecretRef{}}, "SecretInput": {typ: clients.SecretInput{}},
		"SlackCommand": {typ: clients.Command{}}, "SlackOptions": {typ: clients.SlackOptions{}}, "GitHubOptions": {typ: clients.GitHubOptions{}},
		"ClientView": {typ: clientView{}}, "ClientCaps": {typ: clients.Caps{}}, "ClientInput": {typ: clientBody{}, written: true},
		"GitHubRepoAutoReview": {typ: reposettings.AutoReview{}}, "GitHubRepoSettings": {typ: reposettings.Settings{}}, "GitHubRepoContext": {typ: reposettings.RepoContext{}},
		"GitHubRepository": {typ: platform.GitHubRepository{}}, "GitHubRepositories": {typ: platform.GitHubRepositories{}},
		"GitHubRepositoryDefaults": {typ: platform.GitHubRepositoryDefaults{}}, "GitHubRepositoryInput": {typ: githubRepoBody{}, written: true},
		"GitHubRepositoryContextPreview": {typ: platform.GitHubRepositoryContextPreview{}}, "GitHubRepositoryContextPreviewFile": {typ: platform.GitHubRepositoryContextPreviewFile{}},
		"RepositorySkillImport": {typ: repositorySkillImport{}, written: true}, "RoutingPreviewInput": {typ: routingPreview{}, written: true},
		"Provenance": {typ: event.Provenance{}}, "Question": {typ: event.Question{}}, "Answer": {typ: struct {
			event.Answer
			// What a route hands out beside the subject (shownEvent).
			ByName string `json:"by_name,omitempty"`
		}{}},
		"QuestionTool": {typ: event.QuestionTool{}}, "ActAs": {typ: platform.ActAs{}},
		"Cost": {typ: event.Cost{}}, "Usage": {typ: event.Usage{}},
		"ContextUsage": {typ: event.ContextUsage{}}, "RunUsage": {typ: event.RunUsage{}},
		"PolicyCost": {typ: policy.Cost{}}, "UsageSpend": {typ: usage.Spend{}}, "SpendMeasure": {typ: spendMeasure{}},
		"AnalyticsUsage": {typ: runs.GroupUsage{}},
		// The envelope every variant of the event union shares, and the
		// parts ingress bodies are made of. The bodies themselves are
		// checked against the catalog below.
		"UnknownEvent": {typ: platform.APIEvent{}}, "EventRequest": {typ: event.Request{}},
		"SlackRef": {typ: event.SlackRef{}}, "GitHubRef": {typ: event.GitHubRef{}}, "JiraRef": {typ: event.JiraRef{}},
	}
	for name, sh := range shapes {
		for _, problem := range shapeProblems(s, name, sh.typ, sh.written) {
			t.Error(problem)
		}
	}
	for _, problem := range eventUnionProblems(s, event.Types()) {
		t.Error(problem)
	}
}

// shownBodies are the bodies the API sends in place of the catalog's: a
// citation carries the evidence the platform recorded for it.
var shownBodies = map[string]any{event.TypeCitation: runs.CitationPayload{}}

// shapeProblems compares a component schema with the fields a Go type
// marshals. written says the schema is something a caller sends: the server
// fills in what is left out, so only the field names are compared.
func shapeProblems(s *apiSpec, name string, value any, written bool) []string {
	schema := obj(obj(obj(s.doc["components"])["schemas"])[name])
	if schema == nil {
		return []string{"the spec has no schema " + name}
	}
	var out []string
	props, required := map[string]bool{}, map[string]bool{}
	schemaFields(s, schema, props, required)
	typ := reflect.TypeOf(value)
	seen := map[string]bool{}
	for _, f := range jsonFields(typ) {
		// EvalTrace's retained tool catalog is internal store evidence:
		// EvalSuiteView omits it and MergeEvalSuiteReplay rejects client
		// submissions. It is not part of the public wire contract.
		if name == "EvalTrace" && f.name == "tool_catalog" {
			continue
		}
		seen[f.name] = true
		if !props[f.name] {
			out = append(out, fmt.Sprintf("%s: %s marshals %q and the schema has no such property", name, typ, f.name))
			continue
		}
		if !written && required[f.name] == f.optional {
			out = append(out, fmt.Sprintf("%s.%s: required is %v in the schema, and the Go field's omitempty is %v", name, f.name, required[f.name], f.optional))
		}
	}
	for prop := range props {
		if !seen[prop] {
			out = append(out, fmt.Sprintf("%s: the schema has %q and %s has no such field", name, prop, typ))
		}
	}
	slices.Sort(out)
	return out
}

// eventUnionProblems checks that the event union is the catalog: EventType
// lists exactly the registered types, RunEvent maps each to one variant whose
// type is that constant and whose data is the body the type decodes to, and
// has no other variant.
func eventUnionProblems(s *apiSpec, types []string) []string {
	schemas := obj(obj(s.doc["components"])["schemas"])
	var out []string
	var listed []string
	for _, v := range sliceOf(obj(schemas["EventType"])["enum"]) {
		listed = append(listed, v.(string))
	}
	if !slices.Equal(listed, types) {
		out = append(out, fmt.Sprintf("EventType is %v, the catalog registers %v", listed, types))
	}
	union := obj(schemas["RunEvent"])
	if obj(union["discriminator"])["propertyName"] != "type" {
		out = append(out, "RunEvent is not told apart by type")
	}
	mapping := obj(obj(union["discriminator"])["mapping"])
	variants := map[string]bool{}
	for _, v := range sliceOf(union["oneOf"]) {
		variants[obj(v)["$ref"].(string)] = true
	}
	if len(mapping) != len(types) || len(variants) != len(types) {
		out = append(out, fmt.Sprintf("RunEvent has %d mapped and %d variants, the catalog registers %d types", len(mapping), len(variants), len(types)))
	}
	for _, typ := range types {
		ref, mapped := mapping[typ].(string)
		if !mapped {
			out = append(out, "RunEvent has no variant for "+typ)
			continue
		}
		if !variants[ref] {
			out = append(out, fmt.Sprintf("RunEvent maps %s to %s, which is not one of its variants", typ, ref))
		}
		variant := obj(schemas[strings.TrimPrefix(ref, "#/components/schemas/")])
		var constant any
		var data string
		for _, part := range sliceOf(variant["allOf"]) {
			props := obj(obj(part)["properties"])
			if c, ok := obj(props["type"])["const"]; ok {
				constant = c
			}
			if d, ok := obj(props["data"])["$ref"].(string); ok {
				data = strings.TrimPrefix(d, "#/components/schemas/")
			}
		}
		if constant != typ {
			out = append(out, fmt.Sprintf("%s: type is %v, the mapping says %s", ref, constant, typ))
		}
		entry, _ := event.Lookup(typ)
		body := shownBodies[typ]
		if body == nil {
			body = reflect.ValueOf(entry.New()).Elem().Interface()
		}
		if data == "" {
			out = append(out, ref+" has no data schema")
			continue
		}
		out = append(out, shapeProblems(s, data, body, false)...)
	}
	return out
}

// Taking one type out of RunEvent's mapping is caught.
func TestEventUnionParityCatchesAMissingVariant(t *testing.T) {
	s := loadSpec(t)
	if problems := eventUnionProblems(s, event.Types()); len(problems) != 0 {
		t.Fatalf("the spec's union is not the catalog: %v", problems)
	}
	mapping := obj(obj(obj(obj(obj(s.doc["components"])["schemas"])["RunEvent"])["discriminator"])["mapping"])
	delete(mapping, event.TypeText)
	if problems := eventUnionProblems(s, event.Types()); len(problems) == 0 {
		t.Error("a union missing run.delta.text.v1 passes")
	}
}

// contract checks real responses against the spec.
type contract struct {
	t    *testing.T
	f    *fixture
	spec *apiSpec
	seen map[string]bool
}

type reply struct {
	status int
	header http.Header
	raw    []byte
	body   any
}

func (r reply) field(name string) any { return obj(r.body)[name] }
func (r reply) str(name string) string {
	s, _ := r.field(name).(string)
	return s
}

// call sends a request to the operation named by its path template, and fails
// unless the answer has the wanted status, that status is documented for the
// operation, and the body validates against its schema.
func (c *contract) call(tok, method, template, path, body string, want int, hdr ...string) reply {
	c.t.Helper()
	out, _ := c.attempt(tok, method, template, path, body, want, true, hdr...)
	return out
}

// attempt is call that, when strict is false, reports a status other than the
// wanted one instead of failing, for a request that can lose a race.
func (c *contract) attempt(tok, method, template, path, body string, want int, strict bool, hdr ...string) (reply, bool) {
	c.t.Helper()
	op, known := c.spec.ops[method+" "+template]
	if l, legacy := legacyByPattern[method+" "+template]; !known && legacy {
		// A legacy route answers as its successor, which the spec lists.
		op, known = c.spec.ops[l.successor]
	}
	if !known {
		c.t.Fatalf("%s %s is not an operation in the spec", method, template)
	}
	// A path of a legacy route the template's operation succeeds is served
	// by the same handler, through its alias, with the legacy route's method.
	sent := method
	if !matches(template, path) {
		i := slices.IndexFunc(legacyBySuccessor[method+" "+template], func(l legacyRoute) bool {
			_, legacy, _ := strings.Cut(l.pattern, " ")
			return matches(legacy, path)
		})
		if i < 0 {
			c.t.Fatalf("%s is not an instance of %s", path, template)
		}
		sent, _, _ = strings.Cut(legacyBySuccessor[method+" "+template][i].pattern, " ")
	}
	req, err := http.NewRequest(sent, c.f.srv.URL+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := reply{status: res.StatusCode, header: res.Header, raw: raw}
	if res.StatusCode != want {
		if !strict {
			return out, false
		}
		c.t.Fatalf("%s %s = %d %s, want %d", method, path, res.StatusCode, raw, want)
	}
	schema, documented := op.schemas[strconv.Itoa(res.StatusCode)]
	if !documented {
		c.t.Errorf("%s %s answered %d, which the spec does not document for it", method, template, res.StatusCode)
		return out, true
	}
	c.seen[op.key()+" "+strconv.Itoa(res.StatusCode)] = true
	if schema == nil {
		if res.StatusCode == http.StatusNoContent && len(raw) != 0 {
			c.t.Errorf("%s %s answered 204 with a body", method, path)
		}
		return out, true
	}
	if ct, media := res.Header.Get("Content-Type"), op.media[strconv.Itoa(res.StatusCode)]; ct != media {
		c.t.Errorf("%s %s: content type is %q, the spec says %s", method, path, ct, media)
	}
	out.body, err = jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		c.t.Fatalf("%s %s: the body is not JSON: %s", method, path, raw)
	}
	if err := schema.Validate(out.body); err != nil {
		c.t.Errorf("%s %s (%d) does not match the spec:\n%v\nbody: %s", method, path, res.StatusCode, err, raw)
	}
	return out, true
}

// callFromLiveRun makes a call from a run of lead that is still going. A
// run on the offline provider ends quickly, so a call can find its caller
// already over; a fresh caller is started until one is caught alive.
func (c *contract) callFromLiveRun(tok, body string, want int) (caller, called reply) {
	c.t.Helper()
	for range 20 {
		lead := c.call(tok, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"lead","text":"Plan it"}`, http.StatusAccepted)
		if out, ok := c.attempt(tok, "POST", "/api/v1/runs/{id}/calls", "/api/v1/runs/"+lead.str("id")+"/calls", body, want, false); ok {
			return lead, out
		}
	}
	c.t.Fatalf("no call from a live run answered %d", want)
	return reply{}, reply{}
}

func matches(template, path string) bool {
	path, _, _ = strings.Cut(path, "?")
	want, got := strings.Split(template, "/"), strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if !strings.HasPrefix(want[i], "{") && want[i] != got[i] {
			return false
		}
	}
	return true
}

func needsQuery(op specOp) bool {
	for _, p := range sliceOf(op.raw["parameters"]) {
		if obj(p)["in"] == "query" && obj(p)["required"] == true {
			return true
		}
	}
	return false
}

// sweep reads every operation that is a GET with no parameters in its path and
// a JSON answer. Run on an empty workspace and on a busy one, it is what finds
// a list that is null when the spec says array.
func (c *contract) sweep(tok string) {
	c.t.Helper()
	for _, op := range c.spec.ops {
		if op.method != http.MethodGet || len(pathParams(op.path)) > 0 || op.schemas["200"] == nil || !strings.HasPrefix(op.path, "/api/") {
			continue
		}
		if op.path == "/api/v1/events" || needsQuery(op) {
			continue
		}
		if op.path == "/api/v1/files/shares" {
			c.call(tok, "GET", op.path, op.path, "", http.StatusNotFound)
			continue
		}
		if op.path == "/api/v1/read-audit" || op.path == "/api/v1/audit" || op.path == "/api/v1/me/memory" || op.path == "/api/v1/me/notifications" || op.path == "/api/v1/me/context" || op.path == "/api/v1/catalog/connectors/bigquery/setup" {
			c.call(tok, "GET", op.path, op.path, "", http.StatusForbidden)
			continue
		}
		c.call(tok, "GET", op.path, op.path, "", http.StatusOK)
	}
}

func (c *contract) settled(tok, id string) reply {
	c.t.Helper()
	for range 400 {
		run := c.call(tok, "GET", "/api/v1/runs/{id}", "/api/v1/runs/"+id, "", http.StatusOK)
		if s := run.str("status"); s == "completed" || s == "failed" || s == "stopped" {
			return run
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.t.Fatalf("run %s never ended", id)
	return reply{}
}

func TestResponsesMatchTheSpec(t *testing.T) {
	// An agent on the "anthropic" provider asks a person, so a run can park on
	// a question here. Every other agent is offline.
	sourceFake := github.NewFake()
	// A person's own tool server, reviewed before it is approved.
	notes := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
	notes.AddTool(&mcp.Tool{Name: "lookup", Description: "Read notes", InputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	notesServer := httptest.NewTLSServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return notes }, nil))
	t.Cleanup(notesServer.Close)
	var quotaClock atomic.Pointer[time.Time]
	now := func() time.Time {
		if at := quotaClock.Load(); at != nil {
			return *at
		}
		return time.Now()
	}
	contractBrowser := newBrowserFake(t)
	// Slack's Web API as linking an agent's own app asks it who a bot token is.
	slackWeb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth.test":
			_, _ = w.Write([]byte(`{"ok":true,"team_id":"T0CONTRACT","user_id":"U0HELPER","bot_id":"B0HELPER"}`))
		case "/bots.info":
			_, _ = w.Write([]byte(`{"ok":true,"bot":{"app_id":"A0HELPER"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(slackWeb.Close)
	// The bus is the test's, so it can set aside the events a system
	// event's group gave up on (POST /api/housekeeping/events/{id}/retry).
	events := bus.NewMemory()
	f := newFixtureWith(t, platform.Config{Bus: events, SlackWebAPI: slackWeb.URL, Now: now, TestBuiltinProvider: "offline", TestBuiltinModel: "offline", PersonalHTTP: notesServer.Client(), AgentOptions: []native.Option{
		native.WithProvider(native.ProviderOpenAI, func(native.Spec) (sdktypes.Provider, error) {
			return &agenttest.ScriptedProvider{Responses: [][]sdktypes.Delta{agenttest.TextResponse("Completed the configured setup check.")}}, nil
		}),
		native.WithProvider(native.ProviderAnthropic, func(native.Spec) (sdktypes.Provider, error) {
			return &agenttest.ScriptedProvider{Responses: [][]sdktypes.Delta{
				agenttest.ToolCallResponse("call-ask", "ask_person", map[string]any{"question": "Which colour?", "options": []any{"red", "blue"}}),
				agenttest.TextResponse("Red."),
			}}, nil
		}),
	},
		// A tool that acts as each person, and one the workspace reaches as
		// itself. Neither is reached here.
		Ext: platform.Extensions{SourceProviders: map[string]knowledge.Provider{"contract-source": contractSourceBoundary{}}, Resolver: mcptools.ResolverFunc(func(context.Context, string) (mcptools.Secret, error) {
			return mcptools.NewSecret("contract-only-source-token"), nil
		}), ToolProviders: []platform.ToolProviderSeed{
			{Provider: toolprovider.Provider{Tenant: "acme", Name: "issues", Transport: toolprovider.TransportHTTP, Endpoint: "https://issues.example.com/mcp", CredentialScope: toolprovider.ScopePerson}},
			{Provider: toolprovider.Provider{Tenant: "acme", Name: "wiki", Transport: toolprovider.TransportHTTP, Endpoint: "https://wiki.example.com/mcp", CredentialRef: "env:WIKI_TOKEN"}},
			contractBrowser.seed("session-contract", "browser"),
		}},
		CredentialRefs:   map[string][]string{"acme": {"op://People/{subject}/"}},
		CredentialValues: map[string]bool{"acme": true},
		Connectors: []platform.CatalogConnector{
			bigQueryContractSeed(t),
			{Tenant: "acme", Connector: catalog.Connector{Name: "warehouse", System: "bigquery", Owner: "catalog-owner"}, Crawler: contractWarehouse{}},
			{Tenant: "acme", Connector: catalog.Connector{Name: "broken", System: "bigquery", Owner: "catalog-owner"}, Crawler: contractWarehouse{fail: true}},
			{Tenant: "acme", Connector: catalog.Connector{Name: "live-only", System: "bigquery", Owner: "catalog-owner"}, Querier: contractWarehouse{}},
		},
		GitHubAPI: func(string) github.API { return sourceFake },
		Speech:    contractSpeech{},
		VoiceBuild: func(kind string, _ speech.Config) (platform.Voice, error) {
			if kind == speech.KindOpenAI {
				return &speech.Fake{Err: speech.ErrUnavailable}, nil
			}
			return &speech.Fake{Text: "Voice is set up.", Language: "english", Duration: 3 * time.Second}, nil
		},
	})
	c := &contract{t: t, f: f, spec: loadSpec(t), seen: map[string]bool{}}
	checkPrimarySlackDM(t, c.spec, c.seen)
	exerciseVault(c)
	exerciseSavedFiles(c)
	exerciseA2AContract(t, c)
	exerciseEvaluationPolicyContract(t, c)
	exerciseConnectionContract(t, c)
	exerciseNamedCredentialContract(t, c, notesServer)
	exerciseConnectionHealthContract(t, c)
	exerciseBackgroundContract(t, c)
	exerciseBigQueryContract(t, c)
	exerciseImagesContract(t, c)
	exerciseMemoryAskContract(t, c)
	exerciseReadinessContract(t, c)
	sessionContract := exerciseSessionContract(t, c)
	exerciseBrowserContract(t, c, sessionContract["token"])
	contractSource(t, f, c, sourceFake)
	contractGitHubItems(t, f, c, sourceFake)
	pullToken := f.machine(t, "pull-contract", "humagen:runs:read")
	c.call(pullToken, "GET", "/api/v1/pull-requests", "/api/v1/pull-requests", "", http.StatusOK)
	c.call(pullToken, "GET", "/api/v1/pull-requests", "/api/v1/pull-requests?status=bad", "", http.StatusBadRequest)
	acme, globex := f.machine(t, "acme", everything...), f.machine(t, "globex", everything...)
	foreignPerson := f.person(t, "globex", "oauth-reader", "OAuth reader", "humagen-admins")
	auditAdmin := f.person(t, "acme", "audit-admin", "Audit admin", "humagen-admins")
	// The catalog: its owner crawls, publishes and withdraws a connector.
	cataloger := f.person(t, "acme", "catalog-owner", "Catalog owner", "humagen-admins")
	// The crawl at start may still hold a connector: that answers 409.
	crawl := func(name string, want int) {
		for i := 0; ; i++ {
			if _, ok := c.attempt(cataloger, "POST", "/api/v1/catalog/connectors/{name}/crawl", "/api/v1/catalog/connectors/"+name+"/crawl", "", want, i == 20); ok || i == 20 {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	crawl("warehouse", http.StatusOK)
	crawl("broken", http.StatusBadGateway)
	c.call(cataloger, "POST", "/api/v1/catalog/connectors/{name}/crawl", "/api/v1/catalog/connectors/live-only/crawl", "", http.StatusBadRequest)
	c.call(cataloger, "POST", "/api/v1/catalog/connectors/{name}/publish", "/api/v1/catalog/connectors/warehouse/publish", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/catalog/connectors/{name}/publish", "/api/v1/catalog/connectors/warehouse/publish", "", http.StatusForbidden)
	if page := c.call(auditAdmin, "GET", "/api/v1/catalog", "/api/v1/catalog?q=churn", "", http.StatusOK); !strings.Contains(string(page.raw), "churn_monthly") {
		t.Errorf("a published entry is not found by a member: %s", page.raw)
	}
	c.call(cataloger, "DELETE", "/api/v1/catalog/connectors/{name}/publish", "/api/v1/catalog/connectors/warehouse/publish", "", http.StatusOK)
	if page := c.call(auditAdmin, "GET", "/api/v1/catalog", "/api/v1/catalog", "", http.StatusOK); strings.Contains(string(page.raw), "churn_monthly") {
		t.Errorf("a withdrawn entry is still shown: %s", page.raw)
	}
	c.call(cataloger, "GET", "/api/v1/catalog", "/api/v1/catalog?limit=99", "", http.StatusBadRequest)
	c.call(globex, "POST", "/api/v1/catalog/connectors/{name}/publish", "/api/v1/catalog/connectors/warehouse/publish", "", http.StatusNotFound)
	c.call(auditAdmin, "GET", "/api/v1/read-audit", "/api/v1/read-audit", "", http.StatusOK)
	// Archive, bring back, then ask to delete and approve; a second is rejected.
	archiving := func() string {
		started := c.call(auditAdmin, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"visibility":"private","text":"Archive me.","post_only":true}`, http.StatusCreated)
		return fmt.Sprint(obj(started.field("thread"))["id"])
	}
	gone := archiving()
	c.call(auditAdmin, "POST", "/api/v1/sessions/{id}/archive", "/api/v1/sessions/"+gone+"/archive", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/deletions/{id}/approve", "/api/v1/deletions/"+gone+"/approve", "", http.StatusBadRequest)
	c.call(auditAdmin, "DELETE", "/api/v1/sessions/{id}/archive", "/api/v1/sessions/"+gone+"/archive", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/sessions/{id}/archive", "/api/v1/sessions/"+gone+"/archive", `{"delete_now":true}`, http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/deletions", "/api/v1/deletions", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/deletions/{id}/approve", "/api/v1/deletions/"+gone+"/approve", "", http.StatusNoContent)
	kept := archiving()
	c.call(auditAdmin, "POST", "/api/v1/sessions/{id}/archive", "/api/v1/sessions/"+kept+"/archive", `{"delete_now":true}`, http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/deletions/{id}/reject", "/api/v1/deletions/"+kept+"/reject", "", http.StatusNoContent)
	c.call(auditAdmin, "GET", "/api/v1/library/memory", "/api/v1/library/memory", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/library/memory", "/api/v1/library/memory?limit=0", "", http.StatusBadRequest)
	libraryDraft := c.call(auditAdmin, "POST", "/api/v1/library/skills", "/api/v1/library/skills", `{"scope":{"kind":"workspace"},"version":0,"definition":{"name":"library-brief","description":"Briefing","instructions":"Be concise","tools":[]}}`, http.StatusCreated)
	libraryID := libraryDraft.str("id")
	c.call(auditAdmin, "POST", "/api/v1/library/skills", "/api/v1/library/skills", `{"scope":{"kind":"workspace"},"version":0,"definition":{"name":"library-brief","description":"Briefing","instructions":"Be concise","tools":[]}}`, http.StatusConflict)
	c.call(auditAdmin, "POST", "/api/v1/library/skills", "/api/v1/library/skills", `{"scope":{"kind":"project","project":"Missing"},"version":0,"definition":{"name":"missing","description":"Missing","instructions":"Be concise","tools":[]}}`, http.StatusNotFound)
	c.call(auditAdmin, "GET", "/api/v1/library/skills", "/api/v1/library/skills?scope=invalid", "", http.StatusBadRequest)
	c.call(auditAdmin, "GET", "/api/v1/library/skills", "/api/v1/library/skills?scope=project&project=Missing", "", http.StatusNotFound)

	c.call(auditAdmin, "GET", "/api/v1/library/skills/{id}", "/api/v1/library/skills/"+libraryID, "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/publish", "/api/v1/library/skills/"+libraryID+"/versions/1/publish", "", http.StatusConflict)

	c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/me/notifications", "/api/v1/me/notifications", "", http.StatusOK)
	notificationPolicy := prefs.DefaultPersonal()
	notificationPolicy.Notifications["alert"] = prefs.Off
	notificationAt := time.Now()
	for start := 0; start < notifications.MaxEntries; start += 500 {
		candidates := []notifications.Candidate{}
		for n := start; n < start+500; n++ {
			candidates = append(candidates, notifications.Candidate{Message: fmt.Sprintf("capacity-%d", n), Kind: "alert", Stamp: notificationAt})
		}
		if _, err := f.p.Notifications.Reconcile("acme", "audit-admin", "", candidates, notificationPolicy, notificationAt, notificationAt.Add(-time.Hour), func(string) (notifications.Candidate, bool) { return notifications.Candidate{}, false }); err != nil {
			t.Fatal(err)
		}
	}
	notificationPolicy.Notifications["alert"] = prefs.Immediate
	if _, err := f.p.Prefs.SetPersonal("acme", "audit-admin", notificationPolicy); err != nil {
		t.Fatal(err)
	}
	notice, _, err := f.p.Inbox.Raise("acme", "notification-contract", inbox.Message{Kind: inbox.KindAlert, To: "audit-admin", Subject: "Native console notification", Parts: []inbox.Part{{Type: inbox.PartAlert, Alert: &inbox.AlertPart{ID: "notice", Rule: "rule", Kind: "run_failed", Title: "Notice", Severity: "warning"}}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.call(auditAdmin, "GET", "/api/v1/me/notifications", "/api/v1/me/notifications", "", http.StatusTooManyRequests)
	if err := f.p.Notifications.Retain("acme", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	delivered := c.call(auditAdmin, "GET", "/api/v1/me/notifications", "/api/v1/me/notifications", "", http.StatusOK)
	nativeDeliveries := sliceOf(delivered.field("notifications"))
	if len(nativeDeliveries) != 1 {
		t.Fatalf("notification delivery: %s", delivered.raw)
	}
	c.call(auditAdmin, "POST", "/api/v1/me/notifications/{id}/ack", "/api/v1/me/notifications/"+obj(nativeDeliveries[0])["id"].(string)+"/ack", "", http.StatusNoContent)
	if got, err := f.p.Inbox.Get("acme", notice.ID, "audit-admin"); err != nil || !got.Unread {
		t.Fatalf("delivery changed inbox: %+v %v", got, err)
	}

	// Voice notes: a recording's words, and each way one is refused.
	c.call(acme, "GET", "/api/v1/voice", "/api/v1/voice", "", http.StatusOK)
	const transcribe = "/api/voice/transcriptions"
	octets := []string{"Content-Type", "application/octet-stream"}
	c.call(acme, "POST", transcribe, transcribe, webmVoice, http.StatusOK, octets...)
	c.call(acme, "POST", transcribe, transcribe, "not audio", http.StatusBadRequest, octets...)
	c.call(acme, "POST", transcribe, transcribe, webmVoice+"silence", http.StatusUnprocessableEntity, octets...)
	c.call(acme, "POST", transcribe, transcribe, webmVoice+"offline", http.StatusServiceUnavailable, octets...)

	// The workspace's voice provider: none, set up, checked, broken, off.
	const provider = "/api/voice/provider"
	c.call(auditAdmin, "GET", provider, provider, "", http.StatusOK)
	c.call(auditAdmin, "POST", provider+"/check", provider+"/check", "", http.StatusNotFound)
	c.call(auditAdmin, "PUT", provider, provider, `{"kind":"elevenlabs","key":"k"}`, http.StatusBadRequest)
	c.call(auditAdmin, "PUT", provider, provider, `{"kind":"groq","key":"gsk_contract"}`, http.StatusOK)
	c.call(auditAdmin, "GET", provider, provider, "", http.StatusOK)
	c.call(auditAdmin, "POST", provider+"/check", provider+"/check", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/voice", "/api/v1/voice", "", http.StatusOK)
	c.call(auditAdmin, "PUT", provider, provider, `{"kind":"openai","key":"sk_contract"}`, http.StatusOK)
	c.call(auditAdmin, "POST", provider+"/check", provider+"/check", "", http.StatusBadGateway)
	c.call(auditAdmin, "DELETE", provider, provider, "", http.StatusNoContent)
	exerciseSessionVoiceContract(t, c)

	c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit?limit=501", "", http.StatusBadRequest)
	c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit?before=not-a-cursor", "", http.StatusBadRequest)
	c.call(auditAdmin, "GET", "/api/v1/read-audit", "/api/v1/read-audit?limit=501", "", http.StatusBadRequest)

	// A workspace with nothing in it, then every refusal that needs no setup.
	c.call(auditAdmin, "GET", "/api/v1/me/memory", "/api/v1/me/memory", "", http.StatusOK)
	personalNote := c.call(auditAdmin, "POST", "/api/v1/me/memory", "/api/v1/me/memory", `{"text":"Prefer concise answers","kind":"preference"}`, http.StatusCreated)
	c.call(auditAdmin, "POST", "/api/v1/me/memory/approve", "/api/v1/me/memory/approve", `{"ids":[]}`, http.StatusOK)
	c.call(auditAdmin, "PUT", "/api/v1/me/memory/{id}", "/api/v1/me/memory/"+personalNote.str("id"), `{"text":"Prefer concise paragraphs","kind":"preference"}`, http.StatusOK)
	c.call(auditAdmin, "PUT", "/api/v1/me/memory/{id}", "/api/v1/me/memory/"+personalNote.str("id"), `{"text":""}`, http.StatusBadRequest)

	c.call(auditAdmin, "DELETE", "/api/v1/me/memory/{id}", "/api/v1/me/memory/"+personalNote.str("id"), "", http.StatusNoContent)
	c.call(auditAdmin, "DELETE", "/api/v1/me/memory/{id}", "/api/v1/me/memory/missing", "", http.StatusNotFound)
	// The note was a file: written, corrected and removed, three versions.
	const files, content, history = "/api/memory/files", "/api/memory/files/content", "/api/memory/files/history"
	c.call(auditAdmin, "GET", files, files+"?scope=me", "", http.StatusOK)
	c.call(auditAdmin, "GET", files, files+"?scope=me&version=1", "", http.StatusOK)
	c.call(auditAdmin, "GET", files, files+"?scope=nowhere", "", http.StatusBadRequest)
	c.call(acme, "GET", files, files+"?scope=me", "", http.StatusNotFound)
	c.call(auditAdmin, "GET", content, content+"?scope=me&version=1&file=notes/"+personalNote.str("id")+".md", "", http.StatusOK)
	c.call(auditAdmin, "GET", content, content+"?scope=me&file=../x", "", http.StatusBadRequest)
	c.call(auditAdmin, "GET", content, content+"?scope=me&file=notes/missing.md", "", http.StatusNotFound)
	c.call(auditAdmin, "GET", history, history+"?scope=me&limit=2", "", http.StatusOK)
	c.call(auditAdmin, "GET", history, history+"?scope=me&limit=101", "", http.StatusBadRequest)
	c.call(acme, "GET", history, history+"?scope=me", "", http.StatusNotFound)
	restored := c.call(auditAdmin, "POST", "/api/v1/memory/files/restore", "/api/v1/memory/files/restore", `{"scope":"me","version":2}`, http.StatusOK)
	if len(sliceOf(restored.field("entries"))) != 1 {
		t.Errorf("the restored tree holds %v", restored.field("entries"))
	}
	c.call(auditAdmin, "POST", "/api/v1/memory/files/restore", "/api/v1/memory/files/restore", `{"scope":"me","version":0}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/memory/files/restore", "/api/v1/memory/files/restore", `{"scope":"me","version":1}`, http.StatusNotFound)
	const decide = "/api/memory/files/proposals/{id}"
	proposal, err := f.p.Drive.Propose(t.Context(), "acme", drive.System, drive.Person("audit-admin"), drive.ProposeInput{Changes: []drive.Change{{Path: "plan.md", Data: []byte("Draft plan")}}, By: "run-1"})
	if err != nil {
		t.Fatal(err)
	}
	c.call(auditAdmin, "POST", decide, "/api/memory/files/proposals/"+proposal.ID, `{"scope":"me","decision":"maybe"}`, http.StatusBadRequest)
	c.call(auditAdmin, "POST", decide, "/api/memory/files/proposals/"+proposal.ID, `{"scope":"me","decision":"approve"}`, http.StatusOK)
	c.call(auditAdmin, "POST", decide, "/api/memory/files/proposals/"+proposal.ID, `{"scope":"me","decision":"discard"}`, http.StatusNotFound)
	// A file is written against the version it was read at. A stale base is a
	// conflict that writes nothing.
	number := func(r reply) int { n, _ := strconv.Atoi(string(r.field("version").(json.Number))); return n }
	head := number(c.call(auditAdmin, "GET", files, files+"?scope=me", "", http.StatusOK))
	written := c.call(auditAdmin, "PUT", content, content, fmt.Sprintf(`{"scope":"me","file":"plan.md","content":"Final plan","base_version":%d}`, head), http.StatusOK)
	if written.field("can_write") != true || number(written) != head+1 {
		t.Errorf("the written tree = %s", written.raw)
	}
	c.call(auditAdmin, "PUT", content, content, fmt.Sprintf(`{"scope":"me","file":"plan.md","content":"Stale plan","base_version":%d}`, head), http.StatusConflict)
	c.call(auditAdmin, "PUT", content, content, `{"scope":"me","file":"../x","content":"x","base_version":0}`, http.StatusBadRequest)
	c.call(acme, "PUT", content, content, `{"scope":"me","file":"plan.md","content":"x","base_version":0}`, http.StatusNotFound)
	// One file's history, and a delete against the version read.
	c.call(auditAdmin, "GET", history, history+"?scope=me&file=plan.md&limit=2", "", http.StatusOK)
	c.call(auditAdmin, "GET", history, history+"?scope=me&file=../x", "", http.StatusBadRequest)
	c.call(auditAdmin, "DELETE", content, content+fmt.Sprintf("?scope=me&file=plan.md&base_version=%d", head), "", http.StatusConflict)
	c.call(auditAdmin, "DELETE", content, content+"?scope=me&file=../x&base_version=0", "", http.StatusBadRequest)
	c.call(auditAdmin, "DELETE", content, content+fmt.Sprintf("?scope=me&file=missing.md&base_version=%d", head+1), "", http.StatusNotFound)
	c.call(acme, "DELETE", content, content+"?scope=me&file=plan.md&base_version=0", "", http.StatusNotFound)
	c.call(auditAdmin, "DELETE", content, content+fmt.Sprintf("?scope=me&file=plan.md&base_version=%d", head+1), "", http.StatusOK)
	found := c.call(auditAdmin, "GET", "/api/v1/memory/search", "/api/v1/memory/search?q=concise", "", http.StatusOK)
	if len(sliceOf(found.field("hits"))) != 1 {
		t.Errorf("search found %v", found.field("hits"))
	}
	c.call(auditAdmin, "GET", "/api/v1/memory/search", "/api/v1/memory/search?q=x&limit=500", "", http.StatusBadRequest)
	c.sweep(globex)
	c.call("", "GET", "/api/v1/me", "/api/v1/me", "", http.StatusUnauthorized)
	c.call(f.machine(t, "acme"), "GET", "/api/v1/agents", "/api/v1/agents", "", http.StatusForbidden)
	c.call(f.machine(t, "acme"), "GET", "/api/v1/me", "/api/v1/me", "", http.StatusOK)
	c.call(f.machine(t, "acme"), "GET", "/api/v1/me/access", "/api/v1/me/access?permission=runs:read", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/me/access", "/api/v1/me/access?permission=runs:read", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/me/access", "/api/v1/me/access?permission=everything", "", http.StatusBadRequest)

	// A person's own credentials for the tools that act as them. A value
	// goes in and never comes back out.
	ana := f.iss.Sign(t, "ana", audience, map[string]any{"org": "acme", "groups": []any{"humagen-admins"}})
	const mine = "/api/me/credentials/{provider}"
	if list := c.call(ana, "GET", "/api/v1/me/credentials", "/api/v1/me/credentials", "", http.StatusOK); len(sliceOf(list.field("providers"))) != 1 || list.field("values") != true {
		t.Errorf("the tools that act as ana = %s", list.raw)
	}
	c.call(ana, "PUT", mine, "/api/me/credentials/issues", `{"ref":"op://People/ana/issues"}`, http.StatusOK)
	if stored := c.call(ana, "PUT", mine, "/api/me/credentials/issues", `{"value":"tok-ana-contract"}`, http.StatusOK); strings.Contains(string(stored.raw), "tok-ana-contract") || stored.str("kind") != "value" {
		t.Errorf("a stored value = %s", stored.raw)
	}
	if listed := c.call(ana, "GET", "/api/v1/me/credentials", "/api/v1/me/credentials", "", http.StatusOK); strings.Contains(string(listed.raw), "tok-ana-contract") {
		t.Errorf("a stored value was listed: %s", listed.raw)
	}
	c.call(ana, "PUT", mine, "/api/me/credentials/issues", `{"ref":"op://Infra/db/password"}`, http.StatusBadRequest)
	c.call(ana, "PUT", mine, "/api/me/credentials/issues", `{"ref":"op://People/ben/issues"}`, http.StatusBadRequest)
	c.call(ana, "PUT", mine, "/api/me/credentials/issues", `{"ref":"op://People/a/b","value":"v"}`, http.StatusBadRequest)
	c.call(ana, "PUT", mine, "/api/me/credentials/wiki", `{"ref":"op://People/ana/wiki"}`, http.StatusBadRequest)
	c.call(ana, "PUT", mine, "/api/me/credentials/ghost", `{"ref":"op://People/ana/ghost"}`, http.StatusNotFound)
	c.call(acme, "PUT", mine, "/api/me/credentials/issues", `{"ref":"op://People/svc/issues"}`, http.StatusForbidden)
	c.call(acme, "GET", "/api/v1/me/credentials", "/api/v1/me/credentials", "", http.StatusOK)
	c.call(ana, "DELETE", mine, "/api/me/credentials/issues", "", http.StatusNoContent)
	c.call(ana, "DELETE", mine, "/api/me/credentials/issues", "", http.StatusNotFound)

	// A program keeps what it needs to recover on another server; a person
	// keeps none.
	const appState = "/api/v1/me/app-state"
	c.call(acme, "PUT", appState, appState, `{"scope":"T0CONTRACT","kind":"streams","key":"C1:1.1","value":{"channel":"C1","ts":"1.1"}}`, http.StatusOK)
	if listed := c.call(acme, "GET", appState, appState+"?scope=T0CONTRACT&kind=streams", "", http.StatusOK); len(sliceOf(listed.field("records"))) != 1 {
		t.Errorf("the app's streams = %s", listed.raw)
	}
	c.call(acme, "GET", appState, appState+"?scope=T0CONTRACT&kind=Streams", "", http.StatusBadRequest)
	c.call(acme, "PUT", appState, appState, `{"scope":"T0CONTRACT","kind":"streams","key":"C1:1.1","value":{"open":`, http.StatusBadRequest)
	c.call(acme, "DELETE", appState, appState+"?scope=T0CONTRACT&kind=streams&key=C1:1.1", "", http.StatusNoContent)
	c.call(acme, "DELETE", appState, appState+"?scope=T0CONTRACT&kind=streams&key=C1:1.1", "", http.StatusNoContent)
	c.call(acme, "DELETE", appState, appState+"?scope=T0CONTRACT&kind=streams&key=a%20b", "", http.StatusBadRequest)
	c.call(ana, "GET", appState, appState+"?scope=T0CONTRACT&kind=streams", "", http.StatusForbidden)

	// A Snowflake warehouse holds no credential: each person keeps their own
	// login to it, and a value never comes back out.
	const login = "/api/catalog/connectors/{name}/login"
	c.call(ana, "POST", "/api/v1/catalog/connectors/snowflake", "/api/v1/catalog/connectors/snowflake", `{"name":"finance","account":"acme-test","database":"ANALYTICS","warehouse":"READ_WH"}`, http.StatusCreated)
	c.call(ana, "POST", "/api/v1/catalog/connectors/snowflake", "/api/v1/catalog/connectors/snowflake", `{"name":"finance","account":"acme-test","database":"ANALYTICS","warehouse":"READ_WH"}`, http.StatusConflict)
	c.call(ana, "POST", "/api/v1/catalog/connectors/snowflake", "/api/v1/catalog/connectors/snowflake", `{"name":"bad","account":"acme-test","database":"ANALYTICS; DROP","warehouse":"READ_WH"}`, http.StatusBadRequest)
	c.call(ana, "PUT", login, "/api/catalog/connectors/finance/login", `{"ref":"op://People/ana/snowflake"}`, http.StatusNoContent)
	c.call(ana, "PUT", login, "/api/catalog/connectors/finance/login", `{"value":"pat-ana-contract"}`, http.StatusNoContent)
	c.call(ana, "PUT", login, "/api/catalog/connectors/finance/login", `{"ref":"op://People/ben/snowflake"}`, http.StatusBadRequest)
	c.call(ana, "PUT", login, "/api/catalog/connectors/finance/login", `{}`, http.StatusBadRequest)
	if catalogView := c.call(ana, "GET", "/api/v1/catalog", "/api/v1/catalog", "", http.StatusOK); strings.Contains(string(catalogView.raw), "pat-ana-contract") || !strings.Contains(string(catalogView.raw), `"login":"connected"`) {
		t.Errorf("the catalog after ana's login = %s", catalogView.raw)
	}
	c.call(ana, "DELETE", login, "/api/catalog/connectors/finance/login", "", http.StatusNoContent)

	// A person's own context: theirs to read and narrow, a reference under
	// their own start, the version they read.
	if got := c.call(ana, "GET", "/api/v1/me/context", "/api/v1/me/context", "", http.StatusOK); fmt.Sprint(got.field("version")) != "0" {
		t.Fatalf("an unwritten context = %s", got.raw)
	}
	context := `{"version":0,"run":{"ceilings":{"tools":["file_read"],"call_depth":1},"preferences":{"model":"anthropic/claude","compaction_tokens":40000}},"tool_servers":[{"name":"notes","url":"https://mcp.example.com","credential":"op://People/ana/notes"}]}`
	if set := c.call(ana, "PUT", "/api/v1/me/context", "/api/v1/me/context", context, http.StatusOK); fmt.Sprint(set.field("version")) != "1" || set.str("memory") == "" {
		t.Fatalf("set context = %s", set.raw)
	}
	c.call(ana, "PUT", "/api/v1/me/context", "/api/v1/me/context", context, http.StatusConflict)
	c.call(ana, "PUT", "/api/v1/me/context", "/api/v1/me/context", `{"version":1,"tool_servers":[{"name":"notes","url":"https://mcp.example.com","credential":"op://People/ben/notes"}]}`, http.StatusBadRequest)
	c.call(ana, "PUT", "/api/v1/me/context", "/api/v1/me/context", `{"version":1,"tool_servers":[{"name":"notes","url":"https://mcp.example.com","credential":"tok-raw-secret"}]}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/me/context", "/api/v1/me/context", `{"version":0}`, http.StatusForbidden)
	// A tool server on a host the workspace allows lists its tools for review.
	notesHost := personctx.ToolServer{Name: "notes", URL: notesServer.URL}.Host()
	if err := f.p.SetRunSettings("acme", settings.Layer{Ceilings: settings.Ceilings{ToolServers: []string{notesHost}}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := c.call(ana, "POST", "/api/v1/me/tool-servers/review", "/api/v1/me/tool-servers/review", `{"name":"notes","url":"`+notesServer.URL+`"}`, http.StatusOK); !strings.Contains(string(got.raw), `"lookup"`) {
		t.Errorf("reviewed tools = %s", got.raw)
	}
	if err := f.p.SetRunSettings("acme", settings.Layer{}, nil); err != nil {
		t.Fatal(err)
	}

	// Explicit copies never activate learning without destination review.
	promotionNote, err := f.p.Memory.Add("acme", memory.PersonalOwner("ana"), "Review product outcomes", memory.Person, memory.Approved, "ana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	promotionBody := `{"scope":"personal","id":"` + promotionNote.ID + `","destination":"~"}`
	c.call(ana, "POST", "/api/v1/memory/promote", "/api/v1/memory/promote", promotionBody, http.StatusCreated)
	c.call(ana, "POST", "/api/v1/memory/promote", "/api/v1/memory/promote", promotionBody, http.StatusBadRequest)
	c.call(ana, "POST", "/api/v1/memory/promote", "/api/v1/memory/promote", `{"scope":"personal","id":"missing","destination":"~"}`, http.StatusNotFound)
	// Agents, revisions and what they remember.
	if err := f.p.EnsureBuiltins(t.Context(), "acme"); err != nil {
		t.Fatal(err)
	}
	// The agent store: Core and Review, installed, removed and refused.
	install, remove := "/api/store/packages/{name}/install", "/api/store/packages/{name}"
	if store := c.call(acme, "GET", "/api/v1/store/packages", "/api/v1/store/packages", "", http.StatusOK); !strings.Contains(string(store.raw), `"missing":["humagen-writer","humagen-analyst"]`) {
		t.Errorf("a new workspace's store = %s", store.raw)
	}
	if added := c.call(acme, "POST", install, "/api/store/packages/humagen%2Fcore/install", "", http.StatusOK); !strings.Contains(string(added.raw), `"added":["humagen-writer","humagen-analyst"]`) {
		t.Errorf("install core = %s", added.raw)
	}
	c.call(acme, "POST", install, "/api/store/packages/review/install", "", http.StatusOK)
	c.call(acme, "POST", install, "/api/store/packages/system/install", "", http.StatusNotFound)
	if reviewer, err := f.p.Agents.Get(t.Context(), "acme", platform.BuiltinQAReviewer, 0); err != nil {
		t.Fatal(err)
	} else {
		mine := reviewer.Spec.Clone()
		mine.SystemPrompt = "Our test checklist."
		if _, err := f.p.Agents.Revise(t.Context(), "acme", mine, reviewer.Rev, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	c.call(acme, "DELETE", remove, "/api/store/packages/review", "", http.StatusConflict)
	c.call(acme, "DELETE", remove, "/api/store/packages/review?force=maybe", "", http.StatusBadRequest)
	c.call(acme, "DELETE", remove, "/api/store/packages/nope", "", http.StatusNotFound)
	if removed := c.call(acme, "DELETE", remove, "/api/store/packages/review?force=true", "", http.StatusOK); !strings.Contains(string(removed.raw), `"customized":["qa-reviewer"]`) {
		t.Errorf("forced removal = %s", removed.raw)
	}
	c.call(globex, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"code-reviewer","provider":"offline","model":"offline","system_prompt":"Ours."}`, http.StatusCreated)
	c.call(globex, "POST", install, "/api/store/packages/review/install", "", http.StatusConflict)
	c.call(acme, "POST", "/api/v1/agents/{name}/reset", "/api/v1/agents/humagen-writer/reset", `{"expected_rev":0}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/agents/{name}/reset", "/api/v1/agents/humagen-writer/reset", `{"expected_rev":999}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/agents/{name}/reset", "/api/v1/agents/humagen-writer/reset", `{"expected_rev":"bad"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/agents/{name}/reset", "/api/v1/agents/ghost/reset", `{"expected_rev":0}`, http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/agent-templates", "/api/v1/agent-templates", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"retiree","model":"offline","provider":"offline","system_prompt":"Leave."}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/schedules", "/api/v1/schedules", `{"name":"retiree-nightly","expression":"0 3 * * *","agent":"retiree","text":"Nightly."}`, http.StatusCreated)
	c.call(acme, "DELETE", "/api/v1/agents/{name}", "/api/v1/agents/retiree?rev=x", "", http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/agents/{name}", "/api/v1/agents/retiree?rev=9", "", http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/agents/{name}", "/api/v1/agents/retiree?rev=1", "", http.StatusNoContent)
	// Its schedule waits until it asks another agent, and its name stays taken.
	c.call(acme, "POST", "/api/v1/schedules/{name}/run", "/api/v1/schedules/retiree-nightly/run", "", http.StatusConflict)
	c.call(acme, "POST", "/api/v1/schedules/{name}/resume", "/api/v1/schedules/retiree-nightly/resume", "", http.StatusConflict)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"retiree","model":"offline","provider":"offline","system_prompt":"Again."}`, http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/schedules/{name}", "/api/v1/schedules/retiree-nightly", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/agents/{name}", "/api/v1/agents/ghost", "", http.StatusNotFound)

	c.call(acme, "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names=missing", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names=missing", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names="+strings.Repeat("x,", 100)+"x", "", http.StatusBadRequest)
	c.call(f.machine(t, "acme"), "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names=missing", "", http.StatusForbidden)
	c.call(acme, "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names="+strings.Repeat("x,", 100)+"x", "", http.StatusBadRequest)
	c.call(f.machine(t, "acme"), "GET", "/api/v1/agent-hues", "/api/v1/agent-hues?names=missing", "", http.StatusForbidden)

	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", helperSpec, http.StatusCreated)
	libraryTest := c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/test", "/api/v1/library/skills/"+libraryID+"/versions/1/test", `{"agent":"helper","project":"~","text":"Try the skill"}`, http.StatusAccepted)
	c.settled(auditAdmin, libraryTest.str("id"))
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/publish", "/api/v1/library/skills/"+libraryID+"/versions/1/publish", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/library/skills/{id}/versions/{version}/agents", "/api/v1/library/skills/"+libraryID+"/versions/1/agents", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/library/skills/{id}/versions/{version}/agents", "/api/v1/library/skills/"+libraryID+"/versions/1/agents?limit=0", "", http.StatusBadRequest)
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/promote", "/api/v1/library/skills/"+libraryID+"/versions/1/promote", `{"scope":{"kind":"personal"},"version":0}`, http.StatusCreated)
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/promote", "/api/v1/library/skills/"+libraryID+"/versions/1/promote", `{"scope":{"kind":"personal"},"version":0}`, http.StatusConflict)

	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", helperSpec, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"helper","metadata":{}}`, http.StatusBadRequest)
	revised := `{"expected_rev":1,"spec":{"name":"helper","description":"Helps.","model":"offline","provider":"offline","system_prompt":"Help well."}}`
	c.call(acme, "PUT", "/api/v1/agents/{name}", "/api/v1/agents/helper", revised, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}", "/api/v1/agents/helper", revised, http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/agents/{name}", "/api/v1/agents/ghost", strings.ReplaceAll(revised, "helper", "ghost"), http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/agents/{name}/history", "/api/v1/agents/helper/history", "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/agents/{name}/history", "/api/v1/agents/helper/history", "", http.StatusNotFound)
	// Who may call it, and whom it may call.
	c.call(acme, "GET", "/api/v1/agents/{name}/call-policy", "/api/v1/agents/helper/call-policy", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}/call-policy", "/api/v1/agents/helper/call-policy",
		`{"callers":"listed","allow":["helper"],"approval":"unlisted","trusted":["helper"],"approvers":["role:manager"],"expires_seconds":3600}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}/call-policy", "/api/v1/agents/helper/call-policy", `{"callers":"listed","allow":["ghost"],"approval":"never"}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/agents/{name}/call-policy", "/api/v1/agents/helper/call-policy", `{"callers":"anyone","approval":"never"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/agents/{name}/reachable", "/api/v1/agents/helper/reachable", "", http.StatusOK)
	note := c.call(acme, "POST", "/api/v1/agents/{name}/memory", "/api/v1/agents/helper/memory", `{"text":"Answer briefly."}`, http.StatusCreated)
	c.call(acme, "GET", "/api/v1/agents/{name}/memory", "/api/v1/agents/helper/memory", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/agents/{name}/memory/approve", "/api/v1/agents/helper/memory/approve", `{"ids":[]}`, http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/agents/{name}/memory/{id}", "/api/v1/agents/helper/memory/"+note.str("id"), "", http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"help me"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"help me","project":"~"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"`+strings.Repeat("x", maxRoutingPreview+1)+`"}`, http.StatusBadRequest)
	// The legacy GET still reads the query.
	c.call(acme, "GET", "/api/join", "/api/join?q=help+me", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"help me","project":"Ghost"}`, http.StatusNotFound)
	// A tag names an agent or a person, so an agent cannot take a reserved
	// name or a person's handle.
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"auto","model":"offline","provider":"offline","system_prompt":"x"}`, http.StatusConflict)
	f.p.SeePerson(auth.Principal{Subject: "okta|dana", Tenant: "acme", Kind: auth.User, Name: "Dana Scully", Roles: []auth.Role{auth.Viewer}})
	if taken := c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"dana-scully","model":"offline","provider":"offline","system_prompt":"x"}`, http.StatusConflict); !strings.Contains(taken.str("error"), "a person goes by @dana-scully") {
		t.Errorf("an agent named like a person's handle = %s", taken.raw)
	}

	// What a Slack surface does: start a turn under its own idempotency key,
	// continue the conversation, read the run and its tree, and stop it.
	first := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"Say hello"}`, http.StatusAccepted, "Idempotency-Key", "slack-evt-1")
	again := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"Say hello"}`, http.StatusAccepted, "Idempotency-Key", "slack-evt-1")
	id := first.str("id")
	if id != again.str("id") || id != runtime.RunID("acme", "api-8-svc-acme-slack-evt-1") {
		t.Errorf("the same key gave runs %q and %q", id, again.str("id"))
	}
	if actor := obj(first.field("actor")); actor["bot"] != true {
		t.Errorf("a machine's run is not marked as a bot's: %v", actor)
	}
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"  "}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"hi","metadata":{"channel":"C1"}}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"ghost","text":"hi"}`, http.StatusNotFound)
	// A surface asks for a person only through a client that maps them.
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"hi","act_as":{"client":"nope","user":"U0X"}}`, http.StatusForbidden)
	if done := c.settled(acme, id); done.str("status") != "completed" || done.str("answer") == "" {
		t.Fatalf("the first turn = %s", done.raw)
	}
	c.call(acme, "PUT", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+id+"/feedback", `{"rating":"down","reason":"incomplete","comment":"Please add sources"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+id+"/feedback", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+id+"/feedback?after=ada@example.com", "", http.StatusBadRequest)
	// The down rating opened an eval candidate, which waits for a reviewer.
	candidate, _ := obj(sliceOf(c.call(acme, "GET", "/api/v1/eval-candidates", "/api/v1/eval-candidates?agent=helper&limit=1", "", http.StatusOK).field("candidates"))[0])["id"].(string)
	c.call(acme, "GET", "/api/v1/eval-candidates", "/api/v1/eval-candidates?limit=0", "", http.StatusBadRequest)
	next := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"And again","after":"`+id+`"}`, http.StatusAccepted)
	if next.str("thread") != first.str("thread") || next.str("prev") != id {
		t.Errorf("the follow-up is not in the first turn's conversation: %s", next.raw)
	}
	c.settled(acme, next.str("id"))
	c.call(acme, "GET", "/api/v1/runs/{id}/tree", "/api/v1/runs/"+id+"/tree", "", http.StatusOK)
	// A console reads again only the records an event named.
	if named := c.call(acme, "GET", "/api/v1/runs", "/api/v1/runs?id="+id+"&id=missing", "", http.StatusOK); len(sliceOf(named.field("runs"))) != 1 {
		t.Errorf("the runs named = %s", named.raw)
	}
	c.call(acme, "GET", "/api/v1/runs", "/api/v1/runs?id=", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&id="+first.str("thread"), "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?id="+first.str("thread"), "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?id="+first.str("thread")+"&after=x", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/runs/{id}/trace", "/api/v1/runs/"+id+"/trace", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/runs/{id}/events", "/api/v1/runs/"+id+"/events", "", http.StatusOK)
	if result := c.call(acme, "GET", "/api/v1/runs/{id}/ag-ui", "/api/v1/runs/"+id+"/ag-ui", "", http.StatusOK); result.header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("AG-UI observation did not return an event stream: %v", result.header)
	}
	c.call(acme, "GET", "/api/v1/runs/{id}/manifest", "/api/v1/runs/"+id+"/manifest", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+first.str("thread")+"?view=thread", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/sessions/{id}/approval", "/api/v1/sessions/"+first.str("thread")+"/approval", `{"mode":"maybe"}`, http.StatusBadRequest)
	c.call(auditAdmin, "PUT", "/api/v1/sessions/{id}/approval", "/api/v1/sessions/"+first.str("thread")+"/approval", `{"mode":"auto"}`, http.StatusOK)
	c.call(auditAdmin, "PUT", "/api/v1/sessions/{id}/approval", "/api/v1/sessions/"+first.str("thread")+"/approval", `{"mode":"ask"}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/sessions/{id}/marks", "/api/v1/sessions/"+first.str("thread")+"/marks", `{"archived":true,"read":true}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/marks/tips", "/api/v1/marks/tips", `{"name":"search"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/marks/tips", "/api/v1/marks/tips", `{"name":"a b"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/marks/steps", "/api/v1/marks/steps", `{"run":"run-1"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/marks/steps", "/api/v1/marks/steps", `{"run":""}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/vitals", "/api/v1/vitals", `{"page":"sessions","lcp_ms":812,"screen_change_ms":340,"interactions":3,"slow_interactions_ms":[120],"api_requests":30,"api_ms":900,"api_server_ms":400}`, http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/vitals", "/api/v1/vitals", `{"page":"sessions","person":"ana"}`, http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&limit=1", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&limit=0", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&before=nonsense", "", http.StatusBadRequest)
	stopped := c.call(acme, "POST", "/api/v1/runs/{id}/stop", "/api/v1/runs/"+id+"/stop", "", http.StatusOK)
	if stopped.str("status") != "completed" {
		t.Errorf("stopping a run that had ended changed it: %s", stopped.raw)
	}
	// A run still working is asked and answered 202 while it stops. The
	// offline model can finish first, so a run that has already ended (200)
	// is tried again with a new one.
	asked := false
	for range 20 {
		live := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"Stop me"}`, http.StatusAccepted)
		out, ok := c.attempt(acme, "POST", "/api/v1/runs/{id}/stop", "/api/v1/runs/"+live.str("id")+"/stop", "", http.StatusAccepted, false)
		end := c.settled(acme, live.str("id"))
		if !ok {
			continue
		}
		asked = true
		if out.field("stopping") != true {
			t.Errorf("a run asked to stop is not stopping: %s", out.raw)
		}
		if s := end.str("status"); s != "stopped" && s != "completed" {
			t.Errorf("a run asked to stop ended %s", end.raw)
		}
		break
	}
	if !asked {
		t.Error("no stop found a run still working")
	}
	// A run that asks a person: its question on the run and in the inbox,
	// and answered in place.
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"asker","model":"x","provider":"anthropic","system_prompt":"Ask.","tools":["ask_person"],"answerers":["svc-acme"]}`, http.StatusCreated)
	parked := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"asker","text":"Pick"}`, http.StatusAccepted)
	var question string
	for deadline := time.Now().Add(10 * time.Second); question == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		now := c.call(acme, "GET", "/api/v1/runs/{id}", "/api/v1/runs/"+parked.str("id"), "", http.StatusOK)
		question, _ = obj(now.field("question"))["id"].(string)
	}
	if question == "" {
		t.Fatal("the asking run never parked on its question")
	}
	// Its thread says, to someone it asks, that the question is theirs.
	room := c.call(acme, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+parked.str("thread")+"?view=thread", "", http.StatusOK)
	var ask map[string]any
	for _, turn := range sliceOf(room.field("turns")) {
		if a := obj(obj(turn)["ask"]); a != nil {
			ask = a
		}
	}
	if ask["question"] != question || ask["yours"] != true || ask["for"] != "answerers" {
		t.Errorf("the parked run's ask = %v in %s", ask, room.raw)
	}
	c.call(acme, "PUT", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+parked.str("id")+"/feedback", `{"rating":"up"}`, http.StatusConflict)
	answer := "/api/runs/{id}/questions/{question}/answer"
	at := "/api/runs/" + parked.str("id") + "/questions/" + question + "/answer"
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?kind=clarification", "", http.StatusOK)
	c.call(acme, "POST", answer, at, `{"action":"choose","choice":"green"}`, http.StatusBadRequest)
	c.call(acme, "POST", answer, at, `{"action":"choose","choice":"red","act_as":{"client":"nope","user":"U0X"}}`, http.StatusForbidden)
	c.call(globex, "POST", answer, at, `{"action":"choose","choice":"red"}`, http.StatusNotFound)
	c.call(acme, "POST", answer, "/api/runs/"+parked.str("id")+"/questions/q-404/answer", `{"action":"choose","choice":"red"}`, http.StatusNotFound)
	// A batch approves or denies only: the question is a choice, so it is
	// refused and stays open.
	batch, batchAt := "/api/runs/{id}/answers", "/api/runs/"+parked.str("id")+"/answers"
	c.call(acme, "POST", batch, batchAt, `{"action":"choose","questions":["`+question+`"]}`, http.StatusBadRequest)
	c.call(globex, "POST", batch, batchAt, `{"action":"approve","questions":["`+question+`"]}`, http.StatusNotFound)
	refusedQ := c.call(acme, "POST", batch, batchAt, `{"action":"approve","questions":["`+question+`","q-404"]}`, http.StatusOK)
	if got := sliceOf(refusedQ.field("answers")); len(got) != 2 || obj(got[0])["status"] != "refused" || obj(got[1])["status"] != "not_found" {
		t.Errorf("the batch = %s", refusedQ.raw)
	}
	settledQ := c.call(acme, "POST", answer, at, `{"action":"choose","choice":"red"}`, http.StatusOK)
	if o := obj(obj(sliceOf(settledQ.field("parts"))[0])["outcome"]); o["action"] != "choose" || o["note"] != "red" {
		t.Errorf("the answered question = %s", settledQ.raw)
	}
	c.settled(acme, parked.str("id"))
	// The run's events say who answered, by subject and by name, and the
	// answer validates against the spec's body for it.
	answeredBy := ""
	for _, e := range sliceOf(c.call(acme, "GET", "/api/v1/runs/{id}/events", "/api/v1/runs/"+parked.str("id")+"/events", "", http.StatusOK).field("events")) {
		if obj(e)["type"] != event.TypeResumed {
			continue
		}
		answer := obj(obj(obj(e)["data"])["answer"])
		answeredBy = fmt.Sprint(answer["by"], " ", answer["by_name"])
	}
	if answeredBy != "svc-acme svc-acme" {
		t.Errorf("the run's events say it was answered by %q", answeredBy)
	}
	c.call(acme, "POST", "/api/v1/runs/{id}/calls", "/api/v1/runs/"+id+"/calls", `{"key":"k1","agent":"helper","text":"hi","mode":"subagent"}`, http.StatusForbidden)
	c.call(acme, "POST", "/api/v1/runs/{id}/calls", "/api/v1/runs/"+id+"/calls", `{"mode":7}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"lead","model":"offline","provider":"offline","system_prompt":"Lead.","access":{"spawn":["helper"]}}`, http.StatusCreated)
	lead, called := c.callFromLiveRun(acme, `{"key":"k1","agent":"helper","text":"Do it","mode":"delegate"}`, http.StatusAccepted)
	if called.str("parent") != lead.str("id") || called.str("lifecycle") != "delegated" {
		t.Errorf("the called run is not under its caller: %s", called.raw)
	}
	c.settled(acme, called.str("id"))
	c.settled(acme, lead.str("id"))
	handoff := c.call(acme, "GET", "/api/v1/handoffs/{id}", "/api/v1/handoffs/"+called.str("id"), "", http.StatusOK)
	handoffBody := fmt.Sprintf(`{"version":%v,"state":"result","owner":"svc-acme","blocker":"","due_at":"2999-01-01T00:00:00Z"}`, handoff.field("version"))
	c.call(acme, "PUT", "/api/v1/handoffs/{id}", "/api/v1/handoffs/"+called.str("id"), handoffBody, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/handoffs/{id}", "/api/v1/handoffs/"+called.str("id"), handoffBody, http.StatusConflict)
	c.call(acme, "GET", "/api/v1/agent-roster", "/api/v1/agent-roster?names=helper,missing", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/agent-roster", "/api/v1/agent-roster", "", http.StatusBadRequest)

	// Another workspace's run is not there, whatever is asked of it.
	for _, op := range []struct{ method, template, suffix string }{
		{"GET", "/api/runs/{id}", ""}, {"GET", "/api/runs/{id}/tree", "/tree"}, {"GET", "/api/runs/{id}/trace", "/trace"},
		{"GET", "/api/runs/{id}/events", "/events"}, {"GET", "/api/runs/{id}/manifest", "/manifest"}, {"POST", "/api/runs/{id}/stop", "/stop"},
	} {
		c.call(globex, op.method, op.template, "/api/runs/"+id+op.suffix, "", http.StatusNotFound)
	}
	c.call(globex, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+first.str("thread")+"?view=thread", "", http.StatusNotFound)
	c.call(globex, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"hi","after":"`+id+`"}`, http.StatusNotFound)

	defaultSkills := c.call(acme, "GET", "/api/v1/agents/{name}/skills", "/api/v1/agents/helper/skills", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}/skills", "/api/v1/agents/helper/skills", fmt.Sprintf(`{"agent_revision":%v,"version":0,"skills":[]}`, defaultSkills.field("agent_revision")), http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}/skills", "/api/v1/agents/helper/skills", fmt.Sprintf(`{"agent_revision":%v,"version":0,"skills":[]}`, defaultSkills.field("agent_revision")), http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/agents/{name}/skills", "/api/v1/agents/helper/skills", fmt.Sprintf(`{"agent_revision":%v,"version":1,"skills":null}`, defaultSkills.field("agent_revision")), http.StatusBadRequest)
	// Limits: a refusal, the inbox message it raises, and resolving it.
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Launch","description":"The launch."}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Launch"}`, http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_runs":100,"max_concurrent":50}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"project","name":"Launch"},"period":"day","max_runs":1}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"project","name":"Ghost"},"period":"day","max_runs":1}`, http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day"}`, http.StatusBadRequest)
	inProject := `{"agent":"helper","text":"go","project":"Launch"}`
	inLaunch := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", inProject, http.StatusAccepted).str("id")
	c.settled(acme, inLaunch)
	refused := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", inProject, http.StatusTooManyRequests)
	if refused.str("limit") != "runs" || refused.field("resets_at") == nil || refused.field("policy") == nil {
		t.Errorf("the refusal does not say what refused it: %s", refused.raw)
	}
	c.call(acme, "GET", "/api/v1/usage", "/api/v1/usage", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/usage/notices", "/api/v1/usage/notices", "", http.StatusOK)

	budget := c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?kind=budget&state=open&limit=10", "", http.StatusOK)
	list := sliceOf(budget.field("messages"))
	if len(list) == 0 {
		t.Fatalf("the refusal raised no message: %s", budget.raw)
	}
	msg := obj(list[0])
	mid := msg["id"].(string)
	parts := map[string]string{}
	for _, p := range sliceOf(msg["parts"]) {
		parts[obj(p)["type"].(string)] = obj(p)["id"].(string)
	}
	inboxPath := "/api/inbox/" + mid
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?state=nonsense", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?kind=approval&agent=helper&state=open", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?alert="+obj(msg["source"])["alert"].(string), "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox/count", "/api/v1/inbox/count", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox/{id}", inboxPath, "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/inbox/{id}", inboxPath, "", http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/inbox/{id}/read", inboxPath+"/read", `{}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/inbox/{id}/read", inboxPath+"/read", ``, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/inbox/{id}/snooze", inboxPath+"/snooze", `{"until":"2999-01-01T00:00:00Z"}`, http.StatusOK)
	resolve := "/api/inbox/{id}/parts/{part}/resolve"
	reader := f.machine(t, "acme", "humagen:runs:read", "humagen:alerts:read")
	c.call(reader, "POST", resolve, inboxPath+"/parts/"+parts["alert"]+"/resolve", `{"action":"acknowledge"}`, http.StatusForbidden)
	c.call(acme, "POST", resolve, inboxPath+"/parts/"+parts["budget"]+"/resolve", `{"action":"approve"}`, http.StatusBadRequest)
	c.call(acme, "POST", resolve, inboxPath+"/parts/p99/resolve", `{"action":"acknowledge"}`, http.StatusNotFound)
	c.call(globex, "POST", resolve, inboxPath+"/parts/"+parts["alert"]+"/resolve", `{"action":"acknowledge"}`, http.StatusNotFound)
	c.call(acme, "POST", resolve, inboxPath+"/parts/"+parts["budget"]+"/resolve", `{"action":"raise_limit","limits":{"max_runs":5},"note":"Launch week."}`, http.StatusOK)
	c.call(acme, "POST", resolve, inboxPath+"/parts/"+parts["alert"]+"/resolve", `{"action":"acknowledge"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox/{id}", inboxPath, "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?state=all", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", inProject, http.StatusAccepted)
	// A second refusal, to set aside rather than resolve.
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"agent","name":"helper"},"period":"day","max_concurrent":1,"max_runs":1}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"over"}`, http.StatusTooManyRequests)
	open := c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox", "", http.StatusOK)
	if left := sliceOf(open.field("messages")); len(left) > 0 {
		c.call(acme, "POST", "/api/v1/inbox/{id}/dismiss", "/api/v1/inbox/"+obj(left[0])["id"].(string)+"/dismiss", "", http.StatusOK)
	}
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=agent&name=helper", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=agent&name=helper", "", http.StatusNotFound)

	// Projects and their memory.
	shared := c.call(acme, "POST", "/api/v1/projects/{name}/memory", "/api/v1/projects/Launch/memory", `{"text":"We ship on Friday."}`, http.StatusCreated)
	c.call(acme, "GET", "/api/v1/projects/{name}/memory", "/api/v1/projects/Launch/memory", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}/memory", "/api/v1/projects/Ghost/memory", "", http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/projects/{name}/memory/approve", "/api/v1/projects/Launch/memory/approve", `{"ids":[]}`, http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/memory/{id}", "/api/v1/projects/Launch/memory/"+shared.str("id"), "", http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/projects/{name}/memory", "/api/v1/projects/~/memory", `{"text":"We sell warehouse robots."}`, http.StatusCreated)
	c.call(acme, "GET", "/api/v1/projects/{name}/memory", "/api/v1/projects/~/memory", "", http.StatusOK)

	// The tree: a team, an account under it, the workspace itself, and what
	// changed on each.
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Field","title":"Field engineering","kind":"team","instructions":"Never promise dates."}`, http.StatusCreated)
	account := c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects",
		`{"name":"Globex","parent":"Field","kind":"account","account":{"customer":"Globex Inc","external_id":"sf:0015g","url":"https://crm.example.com/globex"}}`, http.StatusCreated)
	if account.field("depth") != json.Number("2") || len(sliceOf(account.field("path"))) != 2 {
		t.Errorf("an account under Field is not two levels down: %s", account.raw)
	}
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Initech","parent":"Globex","kind":"account"}`, http.StatusBadRequest)
	// Share a skill (RFC 0020): the published workspace skill, copied into
	// Field, tested and published there, is proposed back to the workspace,
	// approved once, proposed again and declined.
	const propose, approve, decline = "/api/library/skills/{id}/versions/{version}/propose", "/api/library/proposals/{id}/approve", "/api/library/proposals/{id}/decline"
	inField := c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/promote", "/api/v1/library/skills/"+libraryID+"/versions/1/promote", `{"scope":{"kind":"project","project":"Field"},"version":0}`, http.StatusCreated).str("id")
	fieldTest := c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/test", "/api/v1/library/skills/"+inField+"/versions/1/test", `{"agent":"helper","project":"Field","text":"Try the skill"}`, http.StatusAccepted)
	c.settled(auditAdmin, fieldTest.str("id"))
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/publish", "/api/v1/library/skills/"+inField+"/versions/1/publish", "", http.StatusOK)
	proposeAt := "/api/library/skills/" + inField + "/versions/1/propose"
	c.call(auditAdmin, "POST", propose, "/api/library/skills/"+libraryID+"/versions/1/propose", `{}`, http.StatusBadRequest)
	if check := c.call(auditAdmin, "POST", propose, proposeAt, `{"preview":true}`, http.StatusOK); check.field("blocked") != false {
		t.Errorf("a clean skill's check is blocked: %s", check.raw)
	}
	proposalID := c.call(auditAdmin, "POST", propose, proposeAt, `{}`, http.StatusCreated).str("id")
	c.call(auditAdmin, "POST", propose, proposeAt, `{}`, http.StatusConflict)
	c.call(auditAdmin, "GET", "/api/v1/library/proposals", "/api/v1/library/proposals", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/library/proposals/{id}", "/api/v1/library/proposals/"+proposalID, "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/library/proposals/{id}", "/api/v1/library/proposals/sp-missing", "", http.StatusNotFound)
	c.call(auditAdmin, "POST", approve, "/api/library/proposals/"+proposalID+"/approve", `{"allow":[`+strings.TrimSuffix(strings.Repeat(`"x",`, 33), ",")+`]}`, http.StatusBadRequest)
	if approved := c.call(auditAdmin, "POST", approve, "/api/library/proposals/"+proposalID+"/approve", `{}`, http.StatusOK); approved.str("state") != "approved" || approved.field("draft") == nil {
		t.Errorf("approving did not draft: %s", approved.raw)
	}
	c.call(auditAdmin, "POST", approve, "/api/library/proposals/"+proposalID+"/approve", `{}`, http.StatusConflict)
	declinedID := c.call(auditAdmin, "POST", propose, proposeAt, `{}`, http.StatusCreated).str("id")
	c.call(auditAdmin, "POST", decline, "/api/library/proposals/"+declinedID+"/decline", `{"reason":" "}`, http.StatusBadRequest)
	c.call(auditAdmin, "POST", decline, "/api/library/proposals/"+declinedID+"/decline", `{"reason":"Too close to one customer"}`, http.StatusOK)
	c.call(auditAdmin, "POST", decline, "/api/library/proposals/"+declinedID+"/decline", `{"reason":"Again"}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Nowhere","parent":"Ghost"}`, http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?parent=~", "", http.StatusOK)
	if within := c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?within=Field", "", http.StatusOK); len(sliceOf(within.field("projects"))) != 2 {
		t.Errorf("within Field = %s, want Field and Globex", within.raw)
	}
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?parent=Ghost", "", http.StatusNotFound)
	detail := c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/Globex", "", http.StatusOK)
	if ancestors := sliceOf(detail.field("ancestors")); len(ancestors) != 2 || obj(ancestors[0])["name"] != "" || obj(ancestors[1])["name"] != "Field" {
		t.Errorf("Globex's ancestors are not the workspace then Field: %s", detail.raw)
	}
	c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/Launch", "", http.StatusOK)
	root := c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/~", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/Ghost", "", http.StatusNotFound)
	if updated := c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/Field",
		`{"version":1,"title":"Field","description":"Customer work.","instructions":"Never promise dates.","agent_posts":"review"}`, http.StatusOK); updated.str("agent_posts") != "review" {
		t.Errorf("Field reviews its agents' posts: %s", updated.raw)
	}
	c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/Field", `{"version":1,"title":"Stale"}`, http.StatusConflict)
	c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/Field", `{"version":2,"parent":"Launch"}`, http.StatusBadRequest)
	c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/Field", `{"version":2,"agent_posts":"sometimes"}`, http.StatusBadRequest)
	c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/~",
		`{"version":`+string(obj(root.field("project"))["version"].(json.Number))+`,"instructions":"Answer plainly."}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/projects/{name}", "/api/v1/projects/Ghost", `{"version":1}`, http.StatusNotFound)
	page := c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/Field/history?limit=1", "", http.StatusOK)
	if cursor := page.str("next"); cursor == "" {
		t.Errorf("a project changed twice has one page of one: %s", page.raw)
	} else if last := c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/Field/history?limit=1&before="+cursor, "", http.StatusOK); last.field("next") != nil {
		t.Errorf("the second page of two is not the last: %s", last.raw)
	}
	c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/~/history", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/Field/history?limit=0", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/Field/history?before=nonsense", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/projects/{name}/history", "/api/v1/projects/Ghost/history", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&within=~&project=Launch", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&project=Ghost", "", http.StatusNotFound)
	c.call(globex, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&project=Launch", "", http.StatusNotFound)
	// Which agents a project turns on, and where an agent lives.
	c.call(acme, "GET", "/api/v1/projects/{name}/agents", "/api/v1/projects/~/agents", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}/agents", "/api/v1/projects/Ghost/agents", "", http.StatusNotFound)
	agentsAt := "/api/projects/{name}/agents"
	fieldAgents := c.call(acme, "GET", agentsAt, "/api/projects/Field/agents", "", http.StatusOK)
	v, _ := strconv.Atoi(fmt.Sprint(fieldAgents.field("version")))
	// A project's own default is kept as written and not read: the
	// workspace's decides.
	set := c.call(acme, "PUT", agentsAt, "/api/projects/Field/agents", fmt.Sprintf(`{"version":%d,"enable":["helper"],"default":"helper"}`, v), http.StatusOK)
	if d := obj(set.field("default_resolved")); d["agent"] != "*" || d["from"] != "project:~" {
		t.Errorf("Field's default = %s", set.raw)
	}
	c.call(acme, "PUT", agentsAt, "/api/projects/Field/agents", fmt.Sprintf(`{"version":%d,"enable":[]}`, v), http.StatusConflict)
	c.call(acme, "PUT", agentsAt, "/api/projects/Field/agents", fmt.Sprintf(`{"version":%d,"enable":["ghost"]}`, v+1), http.StatusBadRequest)
	c.call(acme, "PUT", agentsAt, "/api/projects/Ghost/agents", `{"version":1}`, http.StatusNotFound)
	// The workspace's own lists hold the workspace default: projects:govern.
	c.call(f.machine(t, "acme", "humagen:projects:write"), "PUT", agentsAt, "/api/projects/~/agents", `{"version":1,"enable":["*"]}`, http.StatusForbidden)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"fieldbot","model":"offline","provider":"offline","system_prompt":"Field work."}`, http.StatusCreated)
	home := "/api/agents/{name}/home"
	if lives := c.call(acme, "PUT", home, "/api/agents/fieldbot/home", `{"project":"Field"}`, http.StatusOK); lives.str("home") != "Field" {
		t.Errorf("fieldbot's home = %s", lives.raw)
	}
	// What uses an agent holds no change of its home back.
	c.call(acme, "PUT", home, "/api/agents/helper/home", `{"project":"Launch"}`, http.StatusOK)
	c.call(acme, "PUT", home, "/api/agents/helper/home", `{"project":"~"}`, http.StatusOK)
	c.call(acme, "PUT", home, "/api/agents/humagen-writer/home", `{"project":"Field"}`, http.StatusBadRequest)
	c.call(acme, "PUT", home, "/api/agents/ghost/home", `{"project":"Field"}`, http.StatusNotFound)
	look := "/api/agents/{name}/look"
	c.call(acme, "GET", look, "/api/agents/helper/look", "", http.StatusOK)
	c.call(acme, "PUT", look, "/api/agents/helper/look", `{"look":{"display_name":"Helpy","shape":"ghost","hat":"crown"}}`, http.StatusOK)
	c.call(acme, "PUT", look, "/api/agents/fieldbot/look", `{"look":{"display_name":"helpy"}}`, http.StatusConflict)
	c.call(acme, "PUT", look, "/api/agents/helper/look", `{"look":{"shape":"dragon"}}`, http.StatusBadRequest)
	c.call(acme, "PUT", look, "/api/agents/ghost/look", `{"look":{}}`, http.StatusNotFound)
	c.call(acme, "PUT", look, "/api/agents/helper/look", `{"look":{"greeting":"Hi.","starters":[{"title":"Help","prompt":"Help me."}]}}`, http.StatusOK)
	c.call(acme, "PUT", look, "/api/agents/helper/look", `{"look":{}}`, http.StatusOK)
	slackApp := "/api/agents/{name}/slack-app"
	c.call(acme, "GET", slackApp, "/api/agents/helper/slack-app", "", http.StatusOK)
	c.call(acme, "GET", slackApp, "/api/agents/ghost/slack-app", "", http.StatusNotFound)
	c.call(acme, "POST", slackApp, "/api/agents/helper/slack-app", `{"token":{"ref":"env:SLACK_BOT"}}`, http.StatusBadRequest)
	c.call(acme, "POST", slackApp, "/api/agents/helper/slack-app", `{"token":{"value":"xoxb-helper"},"signing_secret":{"value":"s"}}`, http.StatusCreated)
	c.call(acme, "POST", slackApp, "/api/agents/helper/slack-app", `{"token":{"value":"xoxb-helper"},"signing_secret":{"value":"s"}}`, http.StatusConflict)
	mark := "/api/agents/{name}/mark"
	pngType := []string{"Content-Type", "image/png"}
	c.call(acme, "PUT", mark, "/api/agents/helper/mark", "\x89PNG\r\n\x1a\nIHDR", http.StatusOK, pngType...)
	c.call(acme, "PUT", mark, "/api/agents/helper/mark", "GIF89a", http.StatusBadRequest, pngType...)
	c.call(acme, "PUT", mark, "/api/agents/ghost/mark", "\x89PNG\r\n\x1a\n", http.StatusNotFound, pngType...)
	c.call(acme, "PUT", mark, "/api/agents/helper/mark", "\x89PNG\r\n\x1a\n"+strings.Repeat("x", MaxMarkBytes), http.StatusRequestEntityTooLarge, pngType...)

	// The directory.
	if _, err := f.p.Prefs.SetPhoto("acme", "okta|dana", []byte("\x89PNG\r\n\x1a\n"+strings.Repeat("\x00", 32))); err != nil {
		t.Fatal(err)
	}
	f.p.SeePerson(auth.Principal{Subject: "okta|fox", Tenant: "acme", Kind: auth.User, Name: "Fox"})
	page1 := c.call(acme, "GET", "/api/v1/people", "/api/v1/people?limit=1", "", http.StatusOK)
	if people := sliceOf(page1.field("people")); len(people) != 1 || page1.field("next") == nil {
		t.Errorf("the first page of people = %s", page1.raw)
	}
	// Whoever else has signed in by now, such as ana above, Dana is found by
	// her name, with her picture.
	dana := c.call(acme, "GET", "/api/v1/people", "/api/v1/people?q=dana&limit=1", "", http.StatusOK)
	if people := sliceOf(dana.field("people")); len(people) != 1 || obj(people[0])["handle"] != "dana-scully" || obj(people[0])["picture"] == nil {
		t.Errorf("Dana in the directory = %s", dana.raw)
	}
	c.call(acme, "GET", "/api/v1/people", "/api/v1/people?q=fox", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/people", "/api/v1/people?limit=51", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/people", "/api/v1/people?before=Not+A+Handle", "", http.StatusBadRequest)
	if photo := c.call(acme, "GET", "/api/v1/people/{handle}/photo", "/api/v1/people/dana-scully/photo", "", http.StatusOK); photo.header.Get("Content-Type") != "image/png" {
		t.Errorf("a person's picture is served as %q", photo.header.Get("Content-Type"))
	}
	c.call(acme, "GET", "/api/v1/people/{handle}/photo", "/api/v1/people/fox/photo", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/people/{handle}/photo", "/api/v1/people/ghost/photo", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?q=globex%20inc&kind=account&limit=1", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?before=nonsense", "", http.StatusBadRequest)

	// Who holds a role, a move, and an owner's tighten-only limit.
	members := c.call(acme, "GET", "/api/v1/projects/{name}/members", "/api/v1/projects/Globex/members", "", http.StatusOK)
	version := func(r reply) int { n, _ := strconv.Atoi(string(r.field("version").(json.Number))); return n }
	mv := version(members)
	c.call(acme, "GET", "/api/v1/projects/{name}/members", "/api/v1/projects/Ghost/members", "", http.StatusNotFound)
	mset := c.call(acme, "PUT", "/api/v1/projects/{name}/members", "/api/v1/projects/Globex/members",
		fmt.Sprintf(`{"version":%d,"members":[{"who":"*","role":"viewer"},{"who":"okta|ana","role":"owner"},{"who":"okta|dana","role":"member"}]}`, mv), http.StatusOK)
	// A person's own projects are listed in the directory, as the schema says.
	if dir := c.call(acme, "GET", "/api/v1/people", "/api/v1/people", "", http.StatusOK); !strings.Contains(string(dir.raw), `"projects":[{"name":"Globex"`) {
		t.Errorf("the directory does not list Dana's projects: %s", dir.raw)
	}
	c.call(acme, "PUT", "/api/v1/projects/{name}/members", "/api/v1/projects/Globex/members", fmt.Sprintf(`{"version":%d,"members":[{"who":"*","role":"viewer"}]}`, mv), http.StatusConflict)
	// Members only: read by its members, and by projects:govern.
	closed := c.call(acme, "PUT", "/api/v1/projects/{name}/members", "/api/v1/projects/Globex/members", fmt.Sprintf(`{"version":%d,"members":[{"who":"okta|ana","role":"owner"}]}`, version(mset)), http.StatusOK)
	c.call(acme, "PUT", "/api/v1/projects/{name}/members", "/api/v1/projects/Globex/members", fmt.Sprintf(`{"version":%d,"members":[{"who":"*","role":"ruler"}]}`, version(closed)), http.StatusBadRequest)
	ops := c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Ops"}`, http.StatusCreated)
	moved := c.call(acme, "POST", "/api/v1/projects/{name}/move", "/api/v1/projects/Ops/move", fmt.Sprintf(`{"version":%d,"parent":"Field"}`, version(ops)), http.StatusOK)
	if moved.str("parent") != "Field" || moved.field("depth") != json.Number("2") {
		t.Errorf("Ops moved under Field = %s", moved.raw)
	}
	c.call(acme, "POST", "/api/v1/projects/{name}/move", "/api/v1/projects/Ops/move", fmt.Sprintf(`{"version":%d,"parent":""}`, version(ops)), http.StatusConflict)
	field := c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/Field", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/projects/{name}/move", "/api/v1/projects/Field/move",
		fmt.Sprintf(`{"version":%s,"parent":"Ops"}`, obj(field.field("project"))["version"].(json.Number)), http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/projects/{name}/move", "/api/v1/projects/Ops/move", fmt.Sprintf(`{"version":%d,"parent":"Ghost"}`, version(moved)), http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/projects/{name}/limits", "/api/v1/projects/Field/limits", `{"period":"day","max_runs":50}`, http.StatusOK)
	if limit := c.call(acme, "PUT", "/api/v1/projects/{name}/limits", "/api/v1/projects/Globex/limits", `{"period":"day","max_runs":5}`, http.StatusOK); limit.str("authority") != "owner" {
		t.Errorf("an owner's limit = %s", limit.raw)
	}
	c.call(acme, "PUT", "/api/v1/projects/{name}/limits", "/api/v1/projects/Globex/limits", `{"period":"day","max_runs":60}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/projects/{name}/limits", "/api/v1/projects/~/limits", `{"period":"day","max_runs":5}`, http.StatusForbidden)
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Vault"}`, http.StatusCreated)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"project","name":"Vault"},"period":"day","max_runs":9}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/projects/{name}/limits", "/api/v1/projects/Vault/limits", `{"period":"day","max_runs":5}`, http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/limits", "/api/v1/projects/Vault/limits", "", http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=project&name=Vault", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/limits", "/api/v1/projects/Vault/limits", "", http.StatusNotFound)
	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Vault", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/limits", "/api/v1/projects/Globex/limits", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/limits", "/api/v1/projects/Field/limits", "", http.StatusNoContent)

	// A project's inbox and its announcements.
	news := c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Field/announcements",
		`{"subject":"Field offsite","text":"We meet in Lisbon in May.","severity":"info"}`, http.StatusCreated)
	if news.str("kind") != "announcement" || news.field("unread") != false {
		t.Errorf("an announcement, as its author has it = %s", news.raw)
	}
	c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Field/announcements", `{"subject":"","text":"Nothing to say."}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Ghost/announcements", `{"subject":"Hi","text":"Hi."}`, http.StatusNotFound)
	for range 19 {
		c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Ops/announcements", `{"subject":"Again","text":"Once more."}`, http.StatusCreated)
	}
	c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Ops/announcements", `{"subject":"Again","text":"Once more."}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/projects/{name}/announcements", "/api/v1/projects/Ops/announcements", `{"subject":"Again","text":"Once more."}`, http.StatusTooManyRequests)
	if page := c.call(acme, "GET", "/api/v1/projects/{name}/inbox", "/api/v1/projects/Field/inbox?kind=announcement&children=true&limit=5", "", http.StatusOK); len(sliceOf(page.field("messages"))) != 5 || page.str("next") == "" {
		t.Errorf("Field's inbox with its sub-projects = %s", page.raw)
	}
	c.call(acme, "GET", "/api/v1/projects/{name}/inbox", "/api/v1/projects/~/inbox?state=all", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}/inbox", "/api/v1/projects/Field/inbox?kind=gossip", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/projects/{name}/inbox", "/api/v1/projects/Field/inbox?before=nonsense", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/projects/{name}/inbox", "/api/v1/projects/Ghost/inbox", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?project=Field&kind=announcement", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?project=Ghost", "", http.StatusNotFound)
	// Hidden for the caller alone, and brought back. A message that is not
	// an announcement is set aside for everyone, so it is not.
	newsPath := "/api/inbox/" + news.str("id")
	if hid := c.call(acme, "POST", "/api/v1/inbox/{id}/dismiss", newsPath+"/dismiss", "", http.StatusOK); hid.str("state") != "dismissed" || hid.field("hidden") != true {
		t.Errorf("an announcement hidden for the caller = %s", hid.raw)
	}
	if back := c.call(acme, "POST", "/api/v1/inbox/{id}/unhide", newsPath+"/unhide", "", http.StatusOK); back.str("state") != "open" || back.field("hidden") != nil {
		t.Errorf("an announcement brought back = %s", back.raw)
	}
	c.call(acme, "POST", "/api/v1/inbox/{id}/unhide", newsPath+"/unhide", "", http.StatusOK)
	// Any message the caller hid comes back the same way; one never hidden is answered as it is.
	c.call(acme, "POST", "/api/v1/inbox/{id}/unhide", inboxPath+"/unhide", "", http.StatusOK)
	marked := c.call(acme, "POST", "/api/v1/inbox/marks", "/api/v1/inbox/marks", `{"ids":["`+mid+`","m-99999"],"mark":"hide"}`, http.StatusOK)
	if ms, sk := marked.field("messages").([]any), marked.field("skipped").([]any); len(ms) != 1 || len(sk) != 1 {
		t.Fatalf("marks = %+v", marked)
	}
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?view=hidden", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/inbox", "/api/v1/inbox?view=nonsense", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/inbox/marks", "/api/v1/inbox/marks", `{"ids":["`+mid+`"],"mark":"unhide"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/inbox/marks", "/api/v1/inbox/marks", `{"ids":[],"mark":"hide"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/inbox/marks", "/api/v1/inbox/marks", `{"ids":["`+mid+`"],"mark":"burn"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/inbox/read-all", "/api/v1/inbox/read-all", `{"view":"inbox"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/inbox/read-all", "/api/v1/inbox/read-all", `{"view":"everything"}`, http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/announcements/{id}", "/api/v1/projects/Ops/announcements/"+news.str("id"), "", http.StatusNotFound)
	c.call(acme, "DELETE", "/api/v1/projects/{name}/announcements/{id}", "/api/v1/projects/Field/announcements/"+news.str("id"), "", http.StatusNoContent)

	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Field", "", http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/~", "", http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Globex", "", http.StatusNoContent)
	// A workspace holds at most 10 company projects.
	initech := f.machine(t, "initech", everything...)
	for i := range 10 {
		c.call(initech, "POST", "/api/v1/projects", "/api/v1/projects", fmt.Sprintf(`{"name":"Company %d","kind":"company"}`, i), http.StatusCreated)
	}
	c.call(initech, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"One too many","kind":"company"}`, http.StatusTooManyRequests)
	// A conversation in the workspace that names no agent, where nothing
	// answers untagged messages, lands on the entry agent.
	initechRoot := c.call(initech, "GET", agentsAt, "/api/projects/~/agents", "", http.StatusOK)
	c.call(initech, "PUT", agentsAt, "/api/projects/~/agents", fmt.Sprintf(`{"version":%v,"enable":["*"]}`, initechRoot.field("version")), http.StatusOK)
	if landed := c.call(initech, "POST", "/api/v1/runs", "/api/v1/runs", `{"text":"hi"}`, http.StatusAccepted); landed.str("agent") != platform.BuiltinEntry {
		t.Fatalf("an untagged message landed on %q, want the entry agent", landed.str("agent"))
	}
	c.call(initech, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"anything"}`, http.StatusOK)

	// Schedules.
	c.call(acme, "POST", "/api/v1/schedules", "/api/v1/schedules", `{"name":"nightly","expression":"0 3 * * *","agent":"helper","text":"Report.","project":"Launch","deliver":"inbox"}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/schedules", "/api/v1/schedules", `{"name":"nightly","expression":"0 3 * * *","agent":"helper","text":"Report."}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/schedules", "/api/v1/schedules", `{"name":"bad","expression":"whenever","agent":"helper","text":"Report."}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/schedules", "/api/v1/schedules", `{"name":"lost","expression":"0 3 * * *","agent":"ghost","text":"Report."}`, http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/schedules/{name}/pause", "/api/v1/schedules/nightly/pause", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/schedules/{name}/resume", "/api/v1/schedules/nightly/resume", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/schedules/{name}/run", "/api/v1/schedules/nightly/run", "", http.StatusAccepted)
	c.call(globex, "POST", "/api/v1/schedules/{name}/run", "/api/v1/schedules/nightly/run", "", http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/schedules/{name}", "/api/v1/schedules/nightly", `{"expression":"0 4 * * 1-5","agent":"helper","text":"Report again.","project":"Launch","description":"Weekday report"}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/schedules/{name}", "/api/v1/schedules/nightly", `{"expression":"whenever","agent":"helper","text":"Report."}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/schedules/{name}", "/api/v1/schedules/ghost", `{"expression":"0 3 * * *","agent":"helper","text":"Report."}`, http.StatusNotFound)
	// One the platform file declares is changed and deleted in the file.
	if _, err := f.p.Schedules.Declare(cron.Schedule{Name: "from-file", Expression: "41 8 * * 1", Agent: "helper", Text: "Recap.", Tenant: "acme",
		Context: map[string]string{runs.MetaProject: "Launch", platform.MetaDeliver: platform.DeliverProject}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if listed := c.call(acme, "GET", "/api/v1/schedules", "/api/v1/schedules", "", http.StatusOK); !strings.Contains(string(listed.raw), `"managed":"file"`) {
		t.Errorf("the file's schedule does not say so: %s", listed.raw)
	}
	// A project's page lists the schedules filed there.
	if launch := c.call(acme, "GET", "/api/v1/schedules", "/api/v1/schedules?project=Launch", "", http.StatusOK); !strings.Contains(string(launch.raw), `"from-file"`) {
		t.Errorf("Launch's schedules leave out the one filed there: %s", launch.raw)
	}
	if ws := c.call(acme, "GET", "/api/v1/schedules", "/api/v1/schedules?project=~", "", http.StatusOK); strings.Contains(string(ws.raw), `"from-file"`) {
		t.Errorf("the workspace's own schedules hold Launch's: %s", ws.raw)
	}
	c.call(acme, "GET", "/api/v1/schedules", "/api/v1/schedules?project=", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/schedules", "/api/v1/schedules?project=Ghost", "", http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/schedules/{name}", "/api/v1/schedules/from-file", `{"expression":"0 3 * * *","agent":"helper","text":"Mine."}`, http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/schedules/{name}", "/api/v1/schedules/from-file", "", http.StatusConflict)
	if err := f.p.Schedules.Release("acme", "from-file"); err != nil {
		t.Fatal(err)
	}
	c.call(acme, "DELETE", "/api/v1/schedules/{name}", "/api/v1/schedules/from-file", "", http.StatusNoContent)

	// Alerts, knowledge and evals.
	c.call(acme, "POST", "/api/v1/alert-rules", "/api/v1/alert-rules", `{"name":"any","kind":"run_failed","severity":"critical"}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/alert-rules", "/api/v1/alert-rules", `{"name":"any","kind":"run_failed","severity":"critical"}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/alert-rules", "/api/v1/alert-rules", `{"name":"odd","kind":"nonsense","severity":"critical"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/alert-rules", "/api/v1/alert-rules", `{"name":"spend","kind":"spend","project":"Launch","threshold_micros":5000000,"window_seconds":86400,"severity":"warning","notify":["role:admin"],"cooldown_seconds":3600,"description":"Launch spend"}`, http.StatusCreated)
	c.call(acme, "PUT", "/api/v1/alert-rules/{name}", "/api/v1/alert-rules/spend", `{"kind":"spend","threshold_micros":9000000,"window_seconds":86400,"severity":"critical","paused":true}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/alert-rules/{name}", "/api/v1/alert-rules/spend", `{"kind":"spend","window_seconds":86400,"severity":"critical"}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/alert-rules/{name}", "/api/v1/alert-rules/ghost", `{"kind":"run_failed","severity":"critical"}`, http.StatusNotFound)
	alertList := c.call(acme, "GET", "/api/v1/alerts", "/api/v1/alerts", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/alerts", "/api/v1/alerts?source=budget", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/alerts", "/api/v1/alerts?source="+strings.Repeat("x", 65), "", http.StatusBadRequest)
	if fired := sliceOf(alertList.field("alerts")); len(fired) > 0 {
		id := obj(fired[0])["id"].(string)
		c.call(acme, "POST", "/api/v1/alerts/{id}/triage", "/api/v1/alerts/"+id+"/triage", `{"verdict":"applied"}`, http.StatusOK)
		c.call(acme, "POST", "/api/v1/alerts/{id}/triage", "/api/v1/alerts/"+id+"/triage", `{"verdict":"maybe"}`, http.StatusBadRequest)
		c.call(acme, "POST", "/api/v1/alerts/{id}/ack", "/api/v1/alerts/"+id+"/ack", "", http.StatusOK)
	}
	c.call(acme, "POST", "/api/v1/alerts/{id}/triage", "/api/v1/alerts/nope/triage", `{"verdict":"wrong"}`, http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/alerts/{id}/ack", "/api/v1/alerts/nope/ack", "", http.StatusNotFound)

	link := c.call(acme, "POST", "/api/v1/source-link-rules", "/api/v1/source-link-rules", `{"provider":"github","attribute":"repository","pattern":"urmzd/humagen","project":"~","mode":"auto_link"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/source-link-rules", "/api/v1/source-link-rules", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/source-link-rules/preview", "/api/v1/source-link-rules/preview", `{"provider":"github","id":"resource","attributes":{"repository":["urmzd/humagen"]}}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/source-link-rules/preview", "/api/v1/source-link-rules/preview", `{"provider":"github","id":"","attributes":{}}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/source-link-rules", "/api/v1/source-link-rules", `{"provider":"github","attribute":"repository","pattern":"x","project":"missing"}`, http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/source-link-rules", "/api/v1/source-link-rules", `{"provider":"github","attribute":"unsupported","pattern":"x","project":"~"}`, http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/source-link-rules/{id}", "/api/v1/source-link-rules/"+link.str("id"), `{"provider":"github","attribute":"repository","pattern":"urmzd/humagen","project":"~","mode":"off"}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/source-link-rules/{id}", "/api/v1/source-link-rules/"+link.str("id"), `{"provider":"github","attribute":"unsupported","pattern":"x","project":"~"}`, http.StatusBadRequest)
	for i := 0; i < sourcelinks.MaxRules-1; i++ {
		if _, err := f.p.SourceLinks.Put("acme", sourcelinks.Rule{ID: fmt.Sprintf("contract-rule-%d", i), Provider: "github", Attribute: "repository", Pattern: "other", Project: "~", Mode: sourcelinks.Off}); err != nil {
			t.Fatal(err)
		}
	}
	c.call(acme, "POST", "/api/v1/source-link-rules", "/api/v1/source-link-rules", `{"provider":"github","attribute":"repository","pattern":"x","project":"~"}`, http.StatusTooManyRequests)
	c.call(acme, "DELETE", "/api/v1/source-link-rules/{id}", "/api/v1/source-link-rules/contract-rule-0", "", http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"remote"}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/sync", "/api/v1/knowledge/remote/sync", "", http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/configuration", "/api/v1/knowledge/remote/configuration", `{"mode":"indexed","provider":"drive","origin":"folder1","project":"~"}`, http.StatusOK)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/remote/credential", `{"ref":"op://People/ana/drive"}`, http.StatusOK)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/remote/credential", `{"oauth":"drive"}`, http.StatusServiceUnavailable)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/remote/credential", `{"oauth":"onedrive"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"remote-onedrive","configuration":{"mode":"indexed","provider":"onedrive","origin":"D4648F06C91D9D3D!54927","project":"~"}}`, http.StatusCreated)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/remote-onedrive/credential", `{"oauth":"onedrive"}`, http.StatusServiceUnavailable)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}", "/api/v1/knowledge/remote-onedrive", "", http.StatusNoContent)
	capReader := f.person(t, "acme", "source-cap", "Source capacity reader", "humagen-admins")
	for i := 0; i < credentials.MaxPerPerson; i++ {
		if _, err := f.p.Credentials.Put("acme", "source-cap", fmt.Sprintf("cap-%d", i), credentials.Input{Ref: fmt.Sprintf("op://People/source-cap/cap-%d", i)}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	c.call(capReader, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/remote/credential", `{"ref":"op://People/source-cap/drive"}`, http.StatusTooManyRequests)

	pending, err := f.p.Knowledge.BeginSync("acme", "remote", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/configuration", "/api/v1/knowledge/remote/configuration", `{"mode":"indexed","provider":"drive","origin":"folder1","project":"~"}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/sync", "/api/v1/knowledge/remote/sync", "", http.StatusConflict)
	if _, err := f.p.Knowledge.FailSync("acme", "remote", pending, knowledge.Interrupted, time.Now()); err != nil {
		t.Fatal(err)
	}
	// A machine has no person's credential: this records a real failed attempt,
	// without calling Drive or representing a fake boundary as a live connection.
	c.call(acme, "POST", "/api/v1/knowledge/{name}/sync", "/api/v1/knowledge/remote/sync", "", http.StatusOK)

	c.call(acme, "GET", "/api/v1/knowledge/{name}/resources", "/api/v1/knowledge/remote/resources", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/snapshot", "/api/v1/knowledge/remote/snapshot", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/replace", "/api/v1/knowledge/remote/replace", "", http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/sync-settings", "/api/v1/knowledge/remote/sync-settings", `{"every_seconds":0,"stop_after_seconds":600}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/sync-settings", "/api/v1/knowledge/remote/sync-settings", `{"every_seconds":1,"stop_after_seconds":600}`, http.StatusForbidden)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/sync-settings", "/api/v1/knowledge/remote/sync-settings", `{"every_seconds":0,"stop_after_seconds":1}`, http.StatusBadRequest)
	pendingSettings, err := f.p.Knowledge.BeginSync("acme", "remote", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/sync-settings", "/api/v1/knowledge/remote/sync-settings", `{"every_seconds":0,"stop_after_seconds":600}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/snapshot", "/api/v1/knowledge/remote/snapshot", "", http.StatusConflict)
	if _, err := f.p.Knowledge.FailSync("acme", "remote", pendingSettings, knowledge.Interrupted, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.call(ana, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"contract-copy"}`, http.StatusCreated)
	c.call(ana, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"not-created","configuration":{"mode":"indexed","provider":"contract-source","origin":"folder1","project":"missing"}}`, http.StatusNotFound)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/configuration", "/api/v1/knowledge/contract-copy/configuration", `{"mode":"indexed","provider":"contract-source","origin":"folder1","project":"~","resources":["doc"]}`, http.StatusOK)
	c.call(ana, "PUT", "/api/v1/knowledge/{name}/credential", "/api/v1/knowledge/contract-copy/credential", `{"ref":"op://People/ana/contract-source"}`, http.StatusOK)
	c.call(ana, "GET", "/api/v1/knowledge/{name}/resources", "/api/v1/knowledge/contract-copy/resources", "", http.StatusOK)
	c.call(ana, "POST", "/api/v1/knowledge/{name}/sync", "/api/v1/knowledge/contract-copy/sync", "", http.StatusOK)
	c.call(ana, "GET", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/contract-copy/documents", "", http.StatusBadRequest)
	c.call(ana, "POST", "/api/v1/knowledge/{name}/snapshot", "/api/v1/knowledge/contract-copy/snapshot", "", http.StatusOK)
	c.call(ana, "POST", "/api/v1/knowledge/{name}/replace", "/api/v1/knowledge/contract-copy/replace", "", http.StatusOK)
	frozenAttempt, err := f.p.Knowledge.BeginSync("acme", "contract-copy", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.call(ana, "POST", "/api/v1/knowledge/{name}/replace", "/api/v1/knowledge/contract-copy/replace", "", http.StatusConflict)
	if _, err := f.p.Knowledge.FailSync("acme", "contract-copy", frozenAttempt, knowledge.Interrupted, time.Now()); err != nil {
		t.Fatal(err)
	}

	c.call(acme, "DELETE", "/api/v1/knowledge/{name}", "/api/v1/knowledge/remote", "", http.StatusNoContent)

	c.call(acme, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"handbook","description":"How we work."}`, http.StatusCreated)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/attachment", "/api/v1/knowledge/handbook/attachment", `{"project":"Launch","channel":"general"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/knowledge/{name}/attachments", "/api/v1/knowledge/handbook/attachments", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/attachment", "/api/v1/knowledge/handbook/attachment", `{"project":""}`, http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}/attachment", "/api/v1/knowledge/handbook/attachment", "", http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}/attachment", "/api/v1/knowledge/handbook/attachment?project=Launch&channel=general", "", http.StatusNoContent)
	seededSuggestions, err := f.p.SourceSuggestions.Observe("acme", "", "handbook", sourcelinks.Resource{Provider: "manual", ID: "handbook", Attributes: map[string][]string{"source": {"handbook"}}}, []sourcelinks.Match{{Project: "~", Mode: sourcelinks.Suggest, Rules: []string{}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	suggestionID := seededSuggestions[0].ID
	c.call(acme, "GET", "/api/v1/source-link-suggestions", "/api/v1/source-link-suggestions", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/source-link-suggestions", "/api/v1/source-link-suggestions?limit=201", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/source-link-suggestions/{id}/decision", "/api/v1/source-link-suggestions/"+suggestionID+"/decision", `{"action":"unsupported","version":1}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/source-link-suggestions/{id}/decision", "/api/v1/source-link-suggestions/"+suggestionID+"/decision", `{"action":"link","version":1}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/source-link-suggestions/{id}/decision", "/api/v1/source-link-suggestions/"+suggestionID+"/decision", `{"action":"ignore","version":1}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/source-link-suggestions/{id}/decision", "/api/v1/source-link-suggestions/"+suggestionID+"/decision", `{"action":"ignore","version":2}`, http.StatusOK)

	c.call(acme, "POST", "/api/v1/knowledge", "/api/v1/knowledge", `{"name":"handbook"}`, http.StatusConflict)
	c.call(acme, "GET", "/api/v1/knowledge/{name}/dependencies", "/api/v1/knowledge/handbook/dependencies", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/knowledge/search", "/api/v1/knowledge/search?q=zebra", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/knowledge/search", "/api/v1/knowledge/search?q=", "", http.StatusBadRequest)
	doc := c.call(acme, "POST", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", `{"title":"Refunds","uri":"https://example.com/refunds","text":"Refunds are issued within five days of a request."}`, http.StatusCreated)
	c.call(acme, "GET", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/knowledge/search", "/api/v1/knowledge/search?q=refunds&source=handbook", "", http.StatusOK)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/variants", "/api/v1/knowledge/handbook/variants", `{"name":"lean"}`, http.StatusCreated)
	docPath := "/api/knowledge/handbook/documents/" + doc.str("id")
	c.call(acme, "PATCH", "/api/v1/knowledge/{name}/documents/{id}", docPath, `{"excluded":true}`, http.StatusOK)
	// A document's text is replaced in place, only from the digest it was
	// read with: a stale one is refused, and another tenant's is not found.
	replaced := c.call(acme, "PUT", "/api/v1/knowledge/{name}/documents/{id}/text", docPath+"/text", `{"title":"Refunds","text":"Refunds are issued within seven days of a request.","digest":"`+doc.str("digest")+`"}`, http.StatusOK)
	if replaced.str("id") != doc.str("id") || replaced.str("digest") == doc.str("digest") || replaced.str("digest") == "" {
		t.Fatalf("replaced = %v, was %v", replaced, doc)
	}
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/documents/{id}/text", docPath+"/text", `{"title":"Refunds","text":"Stale.","digest":"`+doc.str("digest")+`"}`, http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/documents/{id}/text", docPath+"/text", `{"title":"Refunds","text":"No digest."}`, http.StatusBadRequest)
	// An imported session's document and its structure, on the import
	// routes; the ordinary routes take no structure. The session is made up.
	session := `{"tool":"codex","id":"generated-contract","turns":[{"speaker":"user","text":"generated question"}],"branches":0,"omitted":{"turns":0,"results":0,"cut_turns":0,"attachments":0}}`
	c.call(acme, "POST", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", `{"title":"A chat","uri":"codex:generated-contract","text":"generated","session":`+session+`}`, http.StatusBadRequest)
	imported := c.call(acme, "POST", "/api/v1/knowledge/{name}/imports", "/api/v1/knowledge/handbook/imports", `{"title":"A chat","uri":"codex:generated-contract","text":"generated","session":`+session+`}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/knowledge/{name}/imports", "/api/v1/knowledge/handbook/imports", `{"title":"A chat","uri":"codex:generated-contract","text":"generated"}`, http.StatusBadRequest)
	importPath := "/api/knowledge/handbook/imports/" + imported.str("id")
	grown := c.call(acme, "PUT", "/api/v1/knowledge/{name}/imports/{id}", importPath, `{"title":"A chat","text":"generated, grown","digest":"`+imported.str("digest")+`","session":`+session+`}`, http.StatusOK)
	// A conversation continued from it, through its route, is read through
	// the threads route with its imported origin as the contract says, and
	// another workspace does not find it. The source is filed nowhere, so
	// the project is the workspace itself.
	// The digests are the ones the import answered with, as a client reads
	// them.
	if grown.str("structure_digest") == "" {
		t.Fatalf("the import answered no structure digest: %s", grown.raw)
	}
	continuePath := "/api/knowledge/handbook/documents/" + grown.str("id") + "/continue"
	pins := `"document_digest":"` + grown.str("digest") + `","structure_digest":"` + grown.str("structure_digest") + `"`
	continued := c.call(ana, "POST", "/api/v1/knowledge/{name}/documents/{id}/continue", continuePath, `{`+pins+`,"project":"~"}`, http.StatusCreated)
	if origin := obj(continued.field("import")); origin["document_digest"] != grown.str("digest") || origin["tool"] != "codex" || origin["by"] != "ana" || continued.str("visibility") != "private" {
		t.Fatalf("the continuation answers %s", continued.raw)
	}
	c.call(ana, "POST", "/api/v1/knowledge/{name}/documents/{id}/continue", continuePath, `{`+pins+`}`, http.StatusBadRequest)
	c.call(ana, "POST", "/api/v1/knowledge/{name}/documents/{id}/continue", continuePath, `{"document_digest":"`+imported.str("digest")+`","project":"~"}`, http.StatusConflict)
	room = c.call(ana, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+continued.str("id")+"?view=thread", "", http.StatusOK)
	if origin := obj(obj(room.field("thread"))["import"]); origin["document_digest"] != grown.str("digest") || origin["tool"] != "codex" || origin["by"] != "ana" {
		t.Fatalf("the continuation reads %s", room.raw)
	}
	c.call(globex, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+continued.str("id")+"?view=thread", "", http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/knowledge/{name}/imports/{id}", importPath, `{"title":"A chat","text":"stale","digest":"`+imported.str("digest")+`","session":`+session+`}`, http.StatusConflict)
	c.call(globex, "POST", "/api/v1/knowledge/{name}/imports", "/api/v1/knowledge/handbook/imports", `{"title":"A chat","uri":"codex:generated-contract","text":"generated","session":`+session+`}`, http.StatusNotFound)
	c.call(globex, "PUT", "/api/v1/knowledge/{name}/documents/{id}/text", docPath+"/text", `{"title":"Refunds","text":"Theirs.","digest":"`+replaced.str("digest")+`"}`, http.StatusNotFound)

	// Corpora hold sources; another tenant never sees one.
	c.call(acme, "POST", "/api/v1/corpora", "/api/v1/corpora", `{"name":"policies","description":"How we work.","members":[{"kind":"source","name":"handbook"}],"readers":[{"kind":"workspace"}]}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/corpora", "/api/v1/corpora", `{"name":"policies"}`, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/corpora", "/api/v1/corpora", `{"name":"ghosts","members":[{"kind":"source","name":"ghost"}]}`, http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/corpora", "/api/v1/corpora", "", http.StatusOK)
	policies := c.call(acme, "GET", "/api/v1/corpora/{name}", "/api/v1/corpora/policies", "", http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/corpora/{name}", "/api/v1/corpora/policies", `{"links":"shared","version":999999}`, http.StatusConflict)
	c.call(acme, "PATCH", "/api/v1/corpora/{name}", "/api/v1/corpora/policies", fmt.Sprintf(`{"links":"shared","version":%v}`, policies.field("version")), http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}/members/{kind}/{member}", "/api/v1/corpora/policies/members/source/handbook", "", http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}/members/{kind}/{member}", "/api/v1/corpora/policies/members/source/handbook", "", http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/corpora/{name}/members", "/api/v1/corpora/policies/members", `{"kind":"source","name":"handbook"}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/corpora/{name}/search", "/api/v1/corpora/policies/search?q=refunds", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/corpora/{name}/search", "/api/v1/corpora/policies/search?q=", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/corpora/{name}/graph", "/api/v1/corpora/policies/graph", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/corpora/{name}/graph", "/api/v1/corpora/policies/graph?limit=0", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/corpora/{name}/graph/build", "/api/v1/corpora/policies/graph/build", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/graph", "/api/v1/graph?q=refunds", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/graph", "/api/v1/graph?limit=x", "", http.StatusBadRequest)
	// A person confirms owning a document the graph suggests is theirs.
	c.call(ana, "POST", "/api/v1/knowledge/{name}/documents", "/api/v1/knowledge/handbook/documents", `{"title":"Leave","text":"Parental leave is sixteen weeks."}`, http.StatusCreated)
	c.call(ana, "POST", "/api/v1/corpora", "/api/v1/corpora", `{"name":"ana-docs","members":[{"kind":"source","name":"handbook"}]}`, http.StatusCreated)
	leave := ""
	for _, n := range sliceOf(c.call(ana, "GET", "/api/v1/corpora/{name}/graph", "/api/v1/corpora/ana-docs/graph", "", http.StatusOK).field("nodes")) {
		if node := obj(n); node["name"] == "Leave" {
			leave, _ = node["id"].(string)
		}
	}
	if leave == "" {
		t.Fatal("the graph has no node for ana's document")
	}
	c.call(ana, "POST", "/api/v1/graph/nodes/{id}/owner", "/api/v1/graph/nodes/"+leave+"/owner", `{"action":"confirm"}`, http.StatusOK)
	c.call(ana, "POST", "/api/v1/graph/nodes/{id}/owner", "/api/v1/graph/nodes/"+leave+"/owner", `{"action":"hand_off","to":"nobody"}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/graph/nodes/{id}/owner", "/api/v1/graph/nodes/"+leave+"/owner", `{"action":"confirm"}`, http.StatusNotFound)
	// An ontology is declared, inferred from a warehouse, accepted or discarded.
	const infer, accept, discard = "/api/corpora/{name}/ontology/infer", "/api/corpora/{name}/ontology/accept", "/api/corpora/{name}/ontology/discard"
	c.call(ana, "POST", "/api/v1/corpora", "/api/v1/corpora", `{"name":"ledger","members":[{"kind":"catalog","name":"finance"}],"ontology":{"$defs":{"Invoice":{"type":"object"}}}}`, http.StatusCreated)
	c.call(ana, "POST", accept, "/api/corpora/ledger/ontology/accept", "", http.StatusBadRequest)
	c.call(ana, "POST", infer, "/api/corpora/ledger/ontology/infer", "", http.StatusOK)
	c.call(ana, "POST", accept, "/api/corpora/ledger/ontology/accept", `{"types":["Invoice"]}`, http.StatusOK)
	c.call(ana, "POST", infer, "/api/corpora/ana-docs/ontology/infer", "", http.StatusBadRequest)
	c.call(ana, "POST", discard, "/api/corpora/ledger/ontology/discard", "", http.StatusOK)
	c.call(ana, "PATCH", "/api/v1/corpora/{name}", "/api/v1/corpora/ledger", `{"ontology":{"$defs":{"Person":{"type":"object"}}}}`, http.StatusBadRequest)
	c.call(ana, "PATCH", "/api/v1/corpora/{name}", "/api/v1/corpora/ledger", `{"ontology":{}}`, http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}", "/api/v1/corpora/policies?version=x", "", http.StatusBadRequest)

	c.call(acme, "POST", "/api/v1/evals", "/api/v1/evals", `{"name":"smoke","target":"agent","subject":"helper","cases":[{"id":"says-offline","input":"hello","checks":[{"kind":"contains","value":"offline provider"}]}]}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/evals", "/api/v1/evals", `{"name":"lost","target":"agent","subject":"ghost","cases":[{"id":"a","input":"hello","checks":[{"kind":"contains","value":"x"}]}]}`, http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/evals/{name}", "/api/v1/evals/smoke", `{"name":"smoke","description":"The basics.","target":"agent","subject":"helper","cases":[{"id":"says-offline","input":"hello","checks":[{"kind":"contains","value":"offline provider"}]}]}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/evals/{name}/run", "/api/v1/evals/smoke/run", "", http.StatusAccepted)
	for range 400 {
		runs := c.call(acme, "GET", "/api/v1/evals/{name}/runs", "/api/v1/evals/smoke/runs", "", http.StatusOK)
		if latest := sliceOf(runs.field("runs")); len(latest) > 0 && obj(latest[0])["status"] != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.call(acme, "POST", "/api/v1/evals/{name}/run", "/api/v1/evals/nope/run", "", http.StatusNotFound)

	// Clients. No answer carries a secret, which clients_test.go checks.
	c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", slackBody("support", "A01CONTRACT", "helper"), http.StatusCreated)
	c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", slackBody("support", "A01CONTRACT", "helper"), http.StatusConflict)
	c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", `{"id":"odd","surface":"fax"}`, http.StatusBadRequest)
	// A GitHub installation names the login its app is mentioned by.
	gh := `{"id":"gh","name":"GitHub","surface":"github","identity":{"owners":["acme"]},"default_agent":"helper","github":{"login":"humagen[bot]","read_repositories":["acme/site"]},` +
		`"credentials":{"token":{"value":"` + botToken + `"},"signing_secret":{"value":"` + signingSecret + `"}}}`
	if got := c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", gh, http.StatusCreated); obj(got.field("github"))["login"] != "humagen[bot]" {
		t.Errorf("the GitHub client's login is %s", got.raw)
	}
	c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", strings.Replace(strings.Replace(gh, `"id":"gh"`, `"id":"gh-two"`, 1), "humagen[bot]", "@humagen", 1), http.StatusBadRequest)
	// A GitHub client's repositories follow it until one is given settings
	// of its own; a write names the version it read.
	const repoRoute = "/api/clients/{id}/repositories/{owner}/{repo}"
	const previewRoute = repoRoute + "/context"
	const previewPath = "/api/clients/gh/repositories/acme/site/context"
	const repoImportRoute = previewRoute + "/skills/{name}/import"
	const repoImportPath = previewPath + "/skills/contract-guidance/import"
	if got := c.call(acme, "GET", "/api/v1/clients/{id}/repositories", "/api/v1/clients/gh/repositories", "", http.StatusOK); obj(got.field("defaults"))["agent"] != "helper" {
		t.Errorf("the GitHub client's repository defaults are %s", got.raw)
	}
	c.call(acme, "GET", "/api/v1/clients/{id}/repositories", "/api/v1/clients/support/repositories", "", http.StatusNotFound)
	if got := c.call(acme, "GET", repoRoute, "/api/clients/gh/repositories/acme/site", "", http.StatusOK); len(obj(got.field("repo_context"))) != 0 {
		t.Errorf("repository guidance defaults to off: %s", got.raw)
	}
	c.call(globex, "GET", repoRoute, "/api/clients/gh/repositories/acme/site", "", http.StatusNotFound)
	c.call(globex, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":0,"repo_context":{"instructions":true}}`, http.StatusNotFound)
	beforeTreeReads := sourceFake.TreeReads()
	if got := c.call(acme, "GET", previewRoute, previewPath, "", http.StatusOK); got.field("enabled") != false || len(sliceOf(got.field("files"))) != 0 || sourceFake.TreeReads() != beforeTreeReads {
		t.Errorf("an off guidance preview read files or enabled guidance: %s", got.raw)
	}
	c.call(globex, "GET", previewRoute, previewPath, "", http.StatusNotFound)
	c.call(acme, "GET", repoRoute, "/api/clients/gh/repositories/globex/site", "", http.StatusNotFound)
	setRepo := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":0,"auto_review":{"opened":true,"pushes":false},"agent":"helper","instructions":"Run make check.","reads":["pull_diff"]}`, http.StatusOK)
	c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":0,"agent":"helper"}`, http.StatusConflict)
	c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":1,"reads":["everything"]}`, http.StatusBadRequest)
	c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":1,"agent":"nobody-here"}`, http.StatusBadRequest)
	c.call(acme, "DELETE", repoRoute, "/api/clients/gh/repositories/acme/site", "", http.StatusBadRequest)
	c.call(acme, "DELETE", repoRoute, fmt.Sprintf("/api/clients/gh/repositories/acme/site?version=%v", setRepo.field("version")), "", http.StatusOK)
	c.call(acme, "DELETE", repoRoute, "/api/clients/gh/repositories/acme/site?version=1", "", http.StatusNotFound)
	keptRepo := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", `{"version":0,"instructions":"Kept for the contract."}`, http.StatusOK)
	// A save that leaves approve out keeps it; an empty approve removes it.
	never := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"instructions":"Kept for the contract.","approve":"never"}`, keptRepo.field("version")), http.StatusOK)
	keptNever := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"instructions":"Saved without approve."}`, never.field("version")), http.StatusOK)
	if obj(keptNever.field("settings"))["approve"] != "never" {
		t.Errorf("a save without approve: %s", keptNever.raw)
	}
	cleared := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"instructions":"Kept for the contract.","approve":""}`, keptNever.field("version")), http.StatusOK)
	if _, has := obj(cleared.field("settings"))["approve"]; has {
		t.Errorf("an empty approve: %s", cleared.raw)
	}
	clientGuidance := strings.Replace(gh, `"read_repositories"`, `"repo_context":{"instructions":true,"skills":"offer"},"read_repositories"`, 1)
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/gh", clientGuidance, http.StatusOK)
	if got := c.call(acme, "GET", repoRoute, "/api/clients/gh/repositories/acme/site", "", http.StatusOK); obj(got.field("repo_context"))["skills"] != "offer" {
		t.Errorf("repository did not inherit guidance: %s", got.raw)
	}
	disabled := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"repo_context":{"instructions":false,"skills":"off"}}`, cleared.field("version")), http.StatusOK)
	if got := obj(disabled.field("repo_context")); got["instructions"] == true || got["skills"] != "off" {
		t.Errorf("repository guidance did not turn off: %s", disabled.raw)
	}
	c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"repo_context":{"formats":["unknown"]}}`, disabled.field("version")), http.StatusBadRequest)
	inherited := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"repo_context":null,"instructions":"Kept for the contract."}`, disabled.field("version")), http.StatusOK)
	if got := obj(inherited.field("repo_context")); got["instructions"] != true || got["skills"] != "offer" {
		t.Errorf("repository guidance did not return to app defaults: %s", inherited.raw)
	}
	c.call(acme, "GET", previewRoute, previewPath, "", http.StatusServiceUnavailable)
	const defaultHead = "abcdef0123456789abcdef0123456789abcdef01"
	const guidanceText = "Use this text only inside a run."
	const repoSkillFile = "---\nname: contract-guidance\ndescription: Evaluate guidance.\n---\nKeep the related reference.\n"
	const repoSkillPath = ".agents/skills/contract-guidance/SKILL.md"
	importBody := func(sha, hash string) string { return fmt.Sprintf(`{"project":"~","sha":%q,"hash":%q}`, sha, hash) }
	c.call(acme, "POST", repoImportRoute, repoImportPath, `{}`, http.StatusBadRequest)
	c.call(acme, "POST", repoImportRoute, repoImportPath, importBody(defaultHead, "sha256:"+strings.Repeat("a", 64)), http.StatusServiceUnavailable)
	ref := github.Ref{Owner: "acme", Repo: "site"}
	sourceFake.SeedDefaultBranch(ref, sdkgithub.RepositoryBase{Name: "trunk", SHA: defaultHead})
	if err := sourceFake.SeedTree(ref, defaultHead, sdkgithub.FakeTree{Files: map[string]string{
		"AGENTS.md":             guidanceText,
		".claude/settings.json": "{}",
		repoSkillPath:           repoSkillFile,
		".agents/skills/contract-guidance/references/details.md": "Original supporting file.",
	}}); err != nil {
		t.Fatal(err)
	}
	preview := c.call(acme, "GET", previewRoute, previewPath, "", http.StatusOK)
	if preview.str("sha") != defaultHead || !bytes.Contains(preview.raw, []byte("AGENTS.md")) || !bytes.Contains(preview.raw, []byte(`"reason":"refused"`)) || bytes.Contains(preview.raw, []byte(guidanceText)) {
		t.Errorf("the preview must give metadata from the default branch only: %s", preview.raw)
	}
	var skillHash string
	for _, entry := range sliceOf(preview.field("files")) {
		if item := obj(entry); item["name"] == "contract-guidance" {
			skillHash, _ = item["hash"].(string)
		}
	}
	if skillHash == "" {
		t.Fatal("the preview did not identify the importable package")
	}
	c.call(globex, "POST", repoImportRoute, repoImportPath, importBody(defaultHead, skillHash), http.StatusNotFound)
	beforeTreeReads = sourceFake.TreeReads()
	c.call(acme, "POST", repoImportRoute, repoImportPath, importBody(strings.Repeat("a", 40), skillHash), http.StatusConflict)
	if sourceFake.TreeReads() != beforeTreeReads {
		t.Error("a stale preview read the replacement tree")
	}
	importedSkill := c.call(acme, "POST", repoImportRoute, repoImportPath, importBody(defaultHead, skillHash), http.StatusCreated)
	if importedSkill.str("repository_source") != "github.com/acme/site/"+repoSkillPath+"@"+defaultHead || importedSkill.field("published_at") != nil || importedSkill.field("files") != nil || importedSkill.str("package_hash") != skillHash {
		t.Errorf("the import must create one pinned, unpublished draft: %s", importedSkill.raw)
	}
	draftRow, draftErr := f.p.SkillLibrary.Find("acme", importedSkill.str("id"))
	if draftErr != nil || len(draftRow.Files) != 2 || string(draftRow.Files[0].Data) != repoSkillFile {
		t.Fatalf("the draft did not preserve the package bytes: %+v, %v", draftRow.Files, draftErr)
	}
	c.call(acme, "POST", repoImportRoute, repoImportPath, importBody(defaultHead, skillHash), http.StatusConflict)
	noFormats := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"repo_context":{"instructions":true,"formats":[]}}`, inherited.field("version")), http.StatusOK)
	beforeTreeReads = sourceFake.TreeReads()
	if got := c.call(acme, "GET", previewRoute, previewPath, "", http.StatusOK); len(sliceOf(got.field("files"))) != 0 || sourceFake.TreeReads() != beforeTreeReads {
		t.Errorf("an empty allowlist must read no files: %s", got.raw)
	}
	confined := c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"cross_surface_reads":false}`, noFormats.field("version")), http.StatusOK)
	c.call(acme, "GET", previewRoute, previewPath, "", http.StatusNotFound)
	c.call(acme, "PUT", repoRoute, "/api/clients/gh/repositories/acme/site", fmt.Sprintf(`{"version":%v,"repo_context":null,"instructions":"Kept for the contract."}`, confined.field("version")), http.StatusOK)
	c.call(acme, "DELETE", repoRoute, "/api/clients/gh/repositories/acme/site?version=1", "", http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"client","name":"support"},"period":"day","max_runs":3}`, http.StatusOK)
	c.call(acme, "GET", "/api/v1/clients/{id}", "/api/v1/clients/support", "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/clients/{id}", "/api/v1/clients/support", "", http.StatusNotFound)
	// Asked before the client below names acme's credential as a Slack
	// app's machine, which starts no run as itself.
	bridgeDeliveryRunFixture := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"Delivery check","project":"Launch"}`, http.StatusAccepted)
	// A Slack app's machine records where it posted a message; nobody else
	// can. It is a credential of its own: a Slack app's starts no run as
	// itself, and acme's starts many below.
	appMachine := f.machineAs(t, "svc-acme-app", "acme", everything...)
	app := `{"id":"app","name":"App","surface":"slack","identity":{"app_id":"A01APP","team":"T01ABCDEF"},"default_agent":"helper","slack":{"machine":"svc-acme-app"},` +
		`"credentials":{"token":{"value":"` + botToken + `"},"signing_secret":{"value":"` + signingSecret + `"}}}`
	c.call(acme, "POST", "/api/v1/clients", "/api/v1/clients", app, http.StatusCreated)
	installationCapsFixture := c.call(acme, "GET", "/api/v1/clients/{id}/capabilities", "/api/v1/clients/support/capabilities", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/clients/{id}/capabilities", "/api/v1/clients/support/capabilities", fmt.Sprintf(`{"version":%v,"events":["app_mention","message","slash_command"],"actions":["slack_post_message","slack_add_reaction"],"deliver_outcomes":true}`, installationCapsFixture.field("version")), http.StatusOK)
	c.call(acme, "PUT", "/api/v1/clients/{id}/capabilities", "/api/v1/clients/support/capabilities", `{"version":0,"events":[],"actions":[],"deliver_outcomes":false}`, http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/clients/{id}/capabilities", "/api/v1/clients/support/capabilities", `{"version":2,"events":["not_an_event"],"actions":[],"deliver_outcomes":false}`, http.StatusBadRequest)
	c.call(appMachine, "GET", "/api/v1/clients/{id}/delivery", "/api/v1/clients/app/delivery?run="+bridgeDeliveryRunFixture.str("id")+"&channel=C01DELIVERY", "", http.StatusOK)
	c.call(appMachine, "GET", "/api/v1/clients/{id}/delivery", "/api/v1/clients/app/delivery", "", http.StatusBadRequest)
	c.call(appMachine, "GET", "/api/v1/clients/{id}/delivery", "/api/v1/clients/app/delivery?run=missing&channel=C01DELIVERY", "", http.StatusNotFound)

	deliveries := "/api/inbox/{id}/deliveries/{client}"
	c.call(appMachine, "PUT", deliveries, inboxPath+"/deliveries/app", `{"channel":"C0123ABC","ts":"1700000000.000100"}`, http.StatusNoContent)
	c.call(appMachine, "PUT", deliveries, inboxPath+"/deliveries/app", `{"channel":"","ts":"1700000000.000100"}`, http.StatusBadRequest)
	c.call(acme, "PUT", deliveries, inboxPath+"/deliveries/support", `{"channel":"C0123ABC","ts":"1700000000.000100"}`, http.StatusNotFound)
	if got := c.call(appMachine, "GET", "/api/v1/inbox/{id}", inboxPath, "", http.StatusOK); obj(obj(obj(got.field("message"))["deliveries"])["app"])["ts"] != "1700000000.000100" {
		t.Errorf("the machine does not see its own receipt: %s", got.raw)
	}
	// Where the app files the threads it starts outside a bound channel.
	homed := strings.Replace(strings.Replace(app, `"slack":`, `"home":{"project":"Launch"},"slack":`, 1), `"machine":"svc-acme-app"`, `"machine":"svc-acme-app","people":{"U01ANA":"00u-ana"}`, 1)
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/app", homed, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/app", strings.Replace(homed, "Launch", "Ghost", 1), http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/app", strings.Replace(homed, `"project":"Launch"`, `"project":"Launch","channel":"nowhere"`, 1), http.StatusBadRequest)
	// The machine reads a mapped person's inbox for them, and nobody else's.
	// Here the policy grants ana nothing by subject, so she reads nothing
	// through Slack; platform tests cover a person who may.
	c.call(appMachine, "GET", "/api/v1/inbox/count", "/api/v1/inbox/count?act_as_client=app&act_as_user=U01ANA", "", http.StatusForbidden)
	c.call(appMachine, "GET", "/api/v1/inbox", "/api/v1/inbox?act_as_client=app&act_as_user=U01NOBODY", "", http.StatusForbidden)
	c.call(appMachine, "GET", "/api/v1/inbox/count", "/api/v1/inbox/count?act_as_client=app", "", http.StatusBadRequest)
	c.call(appMachine, "GET", "/api/v1/inbox/{id}", inboxPath+"?act_as_client=app", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/inbox/count", "/api/v1/inbox/count?act_as_client=support&act_as_user=U01ANA", "", http.StatusNotFound)
	// And lists her projects the same way: acting_projects_test.go covers a
	// person who may.
	c.call(appMachine, "GET", "/api/v1/projects", "/api/v1/projects?act_as_client=app&act_as_user=U01ANA", "", http.StatusForbidden)
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?act_as_user=U01ANA", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/projects", "/api/v1/projects?act_as_client=support&act_as_user=U01ANA", "", http.StatusNotFound)
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/support", `{"name":"Support","surface":"slack","identity":{"app_id":"A01CONTRACT","team":"T01ABCDEF"},"default_agent":"helper","agents":["*"],"slack":{"sessions":true},"enabled":false}`, http.StatusOK)

	// Channels, experts and shared threads. A person posts; a credential
	// posts only for a person it acts for. From here Ana signs in as a
	// person the directory knows by her handle.
	ana = f.person(t, "acme", "00u-ana", "Ana", "humagen-admins")
	vic := f.person(t, "acme", "00u-vic", "Vic", "humagen-viewers")
	bo := f.person(t, "acme", "00u-bo", "Bo", "humagen-admins")
	channels := "/api/projects/{name}/channels"
	c.call(acme, "GET", channels, "/api/projects/Field/channels", "", http.StatusOK)
	c.call(acme, "GET", channels, "/api/projects/~/channels", "", http.StatusOK)
	c.call(acme, "POST", channels, "/api/projects/Field/channels", `{"name":"renewals","title":"Renewals","purpose":"Renewal work","default":"helper"}`, http.StatusCreated)
	c.call(acme, "POST", channels, "/api/projects/Field/channels", `{"name":"renewals"}`, http.StatusConflict)
	c.call(acme, "POST", channels, "/api/projects/Field/channels", `{"name":"Not A Slug"}`, http.StatusBadRequest)
	c.call(acme, "POST", channels, "/api/projects/Field/channels", `{"name":"ghosts","default":"ghost"}`, http.StatusBadRequest)
	channel := "/api/projects/{name}/channels/{channel}"
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/renewals", `{"version":1,"title":"Renewals","purpose":"Renewals and pricing","default":"helper"}`, http.StatusOK)
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/renewals", `{"version":1,"purpose":"stale"}`, http.StatusConflict)
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/renewals", `{"version":2,"default":"ghost"}`, http.StatusBadRequest)
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/nowhere", `{"version":1}`, http.StatusNotFound)
	c.call(acme, "DELETE", channel, "/api/projects/Field/channels/general", "", http.StatusConflict)
	// A channel bound to a Slack channel of the app: one Slack channel, one channel.
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/renewals", `{"version":2,"title":"Renewals","purpose":"Renewals and pricing","default":"helper","slack":{"client":"app","channel":"C01RENEW"}}`, http.StatusOK)
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/general", `{"version":0,"slack":{"client":"app","channel":"C01RENEW"}}`, http.StatusConflict)
	c.call(acme, "PUT", channel, "/api/projects/Field/channels/general", `{"version":0,"slack":{"client":"ghost","channel":"C01GEN"}}`, http.StatusBadRequest)
	bindings := c.call(acme, "GET", "/api/v1/clients/{id}/bindings", "/api/v1/clients/app/bindings", "", http.StatusOK)
	if b := sliceOf(bindings.field("bindings")); len(b) != 1 || obj(b[0])["channel"] != "renewals" || obj(b[0])["bound_at"] == "" || obj(b[0])["bound_at"] == nil {
		t.Errorf("the app's bindings are %s, each saying when it was bound", bindings.raw)
	}
	c.call(globex, "GET", "/api/v1/clients/{id}/bindings", "/api/v1/clients/app/bindings", "", http.StatusNotFound)
	// Who linked a Slack account in the app's team, for its administrators.
	if _, err := f.p.Accounts.Link("acme", accounts.Account{Surface: accounts.Slack, ID: "U01ANA", Team: "T01ABCDEF", Login: "Ana", Subject: "00u-ana", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Accounts.Link("acme", accounts.Account{Surface: accounts.Slack, ID: "U01ELSE", Team: "T09OTHER", Login: "Else", Subject: "00u-bo", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	// A tab that began no link ends a consent by its state; the answer is
	// the same whether one was ended.
	c.call(acme, "POST", "/api/v1/connections/consents/end", "/api/v1/connections/consents/end", `{"state":"unknown"}`, http.StatusNoContent)
	linked := c.call(acme, "GET", "/api/v1/clients/{id}/accounts", "/api/v1/clients/app/accounts", "", http.StatusOK)
	if a := sliceOf(linked.field("accounts")); len(a) != 1 || obj(a[0])["id"] != "U01ANA" || obj(a[0])["subject"] != "00u-ana" {
		t.Errorf("the app's linked accounts are %s, only its own team's", linked.raw)
	}
	c.call(globex, "GET", "/api/v1/clients/{id}/accounts", "/api/v1/clients/app/accounts", "", http.StatusNotFound)
	// An administrator unlinks one; a viewer may not, and another tenant
	// finds no such client.
	unlink := "/api/clients/{id}/accounts/{account}"
	// One sender's link is read on its own, in the client's team only.
	if one := c.call(acme, "GET", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusOK); one.field("subject") != "00u-ana" {
		t.Errorf("one linked account is %s", one.raw)
	}
	c.call(acme, "GET", unlink, "/api/clients/app/accounts/U01ELSE", "", http.StatusNotFound)
	c.call(globex, "GET", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusNotFound)
	c.call(vic, "DELETE", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusForbidden)
	c.call(globex, "DELETE", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusNotFound)
	c.call(acme, "DELETE", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusNoContent)
	c.call(acme, "DELETE", unlink, "/api/clients/app/accounts/U01ANA", "", http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Crowded"}`, http.StatusCreated)
	for i := range projects.MaxChannels - 1 {
		c.call(acme, "POST", channels, "/api/projects/Crowded/channels", fmt.Sprintf(`{"name":"c%d"}`, i), http.StatusCreated)
	}
	c.call(acme, "POST", channels, "/api/projects/Crowded/channels", `{"name":"one-more"}`, http.StatusTooManyRequests)
	c.call(acme, "DELETE", channel, "/api/projects/Crowded/channels/c0", "", http.StatusNoContent)
	experts := "/api/projects/{name}/experts"
	got := c.call(acme, "GET", experts, "/api/projects/Field/experts", "", http.StatusOK)
	expertsAt := version(got)
	c.call(acme, "PUT", experts, "/api/projects/Field/experts", fmt.Sprintf(`{"version":%d,"experts":[{"who":"00u-vic","topics":["billing"]}]}`, expertsAt), http.StatusOK)
	c.call(acme, "PUT", experts, "/api/projects/Field/experts", fmt.Sprintf(`{"version":%d,"experts":[]}`, expertsAt), http.StatusConflict)
	c.call(acme, "PUT", experts, "/api/projects/Field/experts", fmt.Sprintf(`{"version":%d,"experts":[{"who":"00u-vic","topics":["Not a topic"]}]}`, expertsAt+1), http.StatusBadRequest)
	// The knowledge sources a project names ground every run filed there
	// and below; each must be one the workspace has.
	c.call(acme, "GET", "/api/v1/projects/{name}/context", "/api/v1/projects/Field/context?agent=helper", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/projects/{name}/context", "/api/v1/projects/Field/context", "", http.StatusBadRequest)
	know := "/api/projects/{name}/knowledge"
	got = c.call(acme, "GET", know, "/api/projects/Field/knowledge", "", http.StatusOK)
	knownAt := version(got)
	got = c.call(acme, "PUT", know, "/api/projects/Field/knowledge", fmt.Sprintf(`{"version":%d,"knowledge":["handbook"]}`, knownAt), http.StatusOK)
	if g := sliceOf(got.field("given")); len(g) != 1 || obj(g[0])["name"] != "handbook" || obj(g[0])["from"] != "Field" {
		t.Errorf("Field's knowledge is %s", got.raw)
	}
	c.call(acme, "PUT", know, "/api/projects/Field/knowledge", fmt.Sprintf(`{"version":%d,"knowledge":[]}`, knownAt), http.StatusConflict)
	c.call(acme, "PUT", know, "/api/projects/Field/knowledge", fmt.Sprintf(`{"version":%d,"knowledge":["ghost"]}`, knownAt+1), http.StatusBadRequest)
	c.call(acme, "PUT", know, "/api/projects/Field/knowledge", fmt.Sprintf(`{"version":%d}`, knownAt+1), http.StatusBadRequest)
	// A project's context is the corpora it attaches; a session filed there
	// searches them.
	cor := "/api/projects/{name}/corpora"
	got = c.call(acme, "GET", cor, "/api/projects/Field/corpora", "", http.StatusOK)
	corporaAt := version(got)
	got = c.call(acme, "PUT", cor, "/api/projects/Field/corpora", fmt.Sprintf(`{"version":%d,"corpora":["policies"]}`, corporaAt), http.StatusOK)
	if g := sliceOf(got.field("given")); len(g) != 1 || obj(g[0])["name"] != "policies" || obj(g[0])["from"] != "Field" {
		t.Errorf("Field's corpora are %s", got.raw)
	}
	c.call(acme, "PUT", cor, "/api/projects/Field/corpora", fmt.Sprintf(`{"version":%d,"corpora":[]}`, corporaAt), http.StatusConflict)
	c.call(acme, "PUT", cor, "/api/projects/Field/corpora", fmt.Sprintf(`{"version":%d,"corpora":["ghost"]}`, corporaAt+1), http.StatusBadRequest)
	c.call(acme, "PUT", cor, "/api/projects/Field/corpora", fmt.Sprintf(`{"version":%d}`, corporaAt+1), http.StatusBadRequest)
	c.call(acme, "GET", cor, "/api/projects/Ghost/corpora", "", http.StatusNotFound)
	if pv := c.call(acme, "GET", "/api/v1/projects/{name}", "/api/v1/projects/Field", "", http.StatusOK); !strings.Contains(string(pv.raw), `"context":{"corpora":["policies"]}`) {
		t.Errorf("Field's view does not carry its context: %s", pv.raw)
	}
	// The skills a project declares are what a message posted there and
	// below can name; GET /api/skills lists them without instructions, and
	// GET /api/mentions lists the mention kinds and completes one.
	sk := "/api/projects/{name}/skills"
	got = c.call(acme, "GET", sk, "/api/projects/Field/skills", "", http.StatusOK)
	skillsAt := version(got)
	review := `{"name":"review","description":"Review a renewal.","argument_hint":"[account]","instructions":"Check the terms."}`
	got = c.call(acme, "PUT", sk, "/api/projects/Field/skills", fmt.Sprintf(`{"version":%d,"skills":[%s]}`, skillsAt, review), http.StatusOK)
	if o := sliceOf(got.field("offered")); len(o) != 1 || obj(o[0])["name"] != "review" || obj(o[0])["from"] != "Field" {
		t.Errorf("Field's skills are %s", got.raw)
	}
	c.call(acme, "PUT", sk, "/api/projects/Field/skills", fmt.Sprintf(`{"version":%d,"skills":[]}`, skillsAt), http.StatusConflict)
	c.call(acme, "PUT", sk, "/api/projects/Field/skills", fmt.Sprintf(`{"version":%d,"skills":[%s,%s]}`, skillsAt+1, review, review), http.StatusBadRequest)
	c.call(acme, "PUT", sk, "/api/projects/Field/skills", fmt.Sprintf(`{"version":%d}`, skillsAt+1), http.StatusBadRequest)
	got = c.call(acme, "GET", "/api/v1/skills", "/api/v1/skills?project=Field", "", http.StatusOK)
	if l := sliceOf(got.field("skills")); len(l) != 2 || obj(l[0])["instructions"] != nil || obj(l[1])["name"] != "library-brief" {
		t.Errorf("the skills in Field are %s", got.raw)
	}
	c.call(acme, "GET", "/api/v1/skills", "/api/v1/skills", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/skills", "/api/v1/skills?project=Nowhere", "", http.StatusNotFound)
	// Skill suggestions are a person's opt-in: off, a draft gets none. The
	// draft is in the body.
	sug := "/api/skills/suggestions"
	got = c.call(acme, "POST", sug, sug, `{"project":"Field","text":"review the renewal"}`, http.StatusOK)
	if got.field("enabled") != false || len(sliceOf(got.field("skills"))) != 0 {
		t.Errorf("suggestions for someone who did not turn them on are %s", got.raw)
	}
	c.call(acme, "POST", sug, sug, fmt.Sprintf(`{"project":"Field","text":%q}`, strings.Repeat("a", 4001)), http.StatusBadRequest)
	c.call(acme, "POST", sug, sug, `{"project":"Nowhere","text":"review"}`, http.StatusNotFound)
	c.call(acme, "POST", sug, sug, `{"project":"Field","thread":"th-0000000000000404","text":"review"}`, http.StatusNotFound)
	got = c.call(acme, "GET", "/api/v1/mentions", "/api/v1/mentions?project=Field", "", http.StatusOK)
	if k := sliceOf(got.field("kinds")); len(k) != 1 || obj(k[0])["kind"] != "skill" {
		t.Errorf("the mention kinds are %s", got.raw)
	}
	got = c.call(acme, "GET", "/api/v1/mentions", "/api/v1/mentions?project=Field&kind=skill&q=rev", "", http.StatusOK)
	if i := sliceOf(got.field("items")); len(i) != 1 || obj(i[0])["name"] != "review" {
		t.Errorf("completing skill:rev is %s", got.raw)
	}
	c.call(acme, "GET", "/api/v1/mentions", "/api/v1/mentions?project=Field&kind=team", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/mentions", "/api/v1/mentions?project=Field&q=rev", "", http.StatusBadRequest)
	// A message that names a skill nobody declares is refused.
	c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","visibility":"private","text":"$ghost please"}`, http.StatusBadRequest)

	c.call(acme, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","visibility":"shared","text":"hi"}`, http.StatusForbidden)
	// A conversation the console starts is private, and an untagged
	// message in it starts nothing.
	draft := c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","text":"hi"}`, http.StatusCreated)
	if th := obj(draft.field("thread")); th["visibility"] != "private" || draft.str("rule") != "untagged" || len(sliceOf(draft.field("runs"))) != 0 {
		t.Errorf("a conversation started with no visibility is %s", draft.raw)
	}
	c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","visibility":"private","text":"hi"}`, http.StatusCreated)
	c.call(auditAdmin, "GET", "/api/v1/sessions/{id}", "/api/v1/sessions/"+obj(draft.field("thread"))["id"].(string)+"?view=thread", "", http.StatusOK)
	auditRows := c.call(auditAdmin, "GET", "/api/v1/read-audit", "/api/v1/read-audit", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit", "", http.StatusOK)
	// A page of one is followed by the page after it.
	if next := c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit?limit=1", "", http.StatusOK).str("next"); next != "" {
		c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit?limit=1&before="+next, "", http.StatusOK)
	} else {
		t.Error("a page of one audit record of several had no next")
	}
	c.call(auditAdmin, "GET", "/api/v1/me/notifications", "/api/v1/me/notifications", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/audit", "/api/v1/audit?limit=501", "", http.StatusBadRequest)
	if len(sliceOf(auditRows.field("records"))) == 0 {
		t.Fatal("governance-only private read was not in the audit")
	}

	c.call(ana, "GET", "/api/v1/help-suggestions", "/api/v1/help-suggestions?q=renewal", "", http.StatusOK)
	c.call(ana, "GET", "/api/v1/help-suggestions", "/api/v1/help-suggestions", "", http.StatusBadRequest)
	placementRoute := "/api/threads/{id}/placement"
	draftID := obj(draft.field("thread"))["id"].(string)
	previewed := c.call(ana, "GET", placementRoute, "/api/threads/"+draftID+"/placement?project=Field&channel=renewals", "", http.StatusOK)
	publicationRoute := "/api/threads/{id}/publication"
	publicationPath := "/api/threads/" + draftID + "/publication"
	summaryPublished := c.call(ana, "POST", publicationRoute, publicationPath, fmt.Sprintf(`{"project":"Field","channel":"renewals","summary":"Reviewed summary for the project","placement_token":%q}`, previewed.str("token")), http.StatusCreated)
	if summaryPublished.str("id") == draftID || strings.Contains(string(summaryPublished.raw), draftID) {
		t.Fatal("summary publication copied private source linkage")
	}
	c.call(ana, "POST", publicationRoute, publicationPath, `{"project":"Field","summary":"reviewed","placement_token":"stale"}`, http.StatusConflict)
	c.call(ana, "POST", publicationRoute, publicationPath, `{"project":"Field","summary":"","placement_token":"stale"}`, http.StatusConflict)
	c.call(ana, "POST", publicationRoute, publicationPath, fmt.Sprintf(`{"project":"Field","channel":"renewals","summary":"","placement_token":%q}`, previewed.str("token")), http.StatusBadRequest)
	c.call(ana, "GET", placementRoute, "/api/threads/"+draftID+"/placement", "", http.StatusBadRequest)
	activeDraft := c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","text":"preview only"}`, http.StatusCreated)
	activeID := obj(activeDraft.field("thread"))["id"].(string)
	activeTag := wire.NewEvent(wire.Raise{ID: "placement-active", Tenant: "acme", Agent: "helper", Origin: runs.OriginAPI, Text: "active", Context: map[string]string{runs.MetaProject: "Field", runs.MetaThread: activeID}, At: time.Now()})
	if err := c.f.p.Runs.Record(runtime.RunID("acme", activeTag.ID), activeTag, 1); err != nil {
		t.Fatal(err)
	}
	c.call(ana, "GET", placementRoute, "/api/threads/"+activeID+"/placement?project=Field&channel=renewals", "", http.StatusConflict)

	c.call(ana, "GET", "/api/discovery", "/api/discovery?q=Field&limit=5", "", http.StatusOK)
	c.call(ana, "GET", "/api/discovery", "/api/discovery?q=release&content=true&kinds=message,file,source&limit=20", "", http.StatusOK)
	c.call(ana, "GET", "/api/discovery", "/api/discovery?limit=51", "", http.StatusBadRequest)
	c.call(ana, "GET", "/api/discovery", "/api/discovery?kinds=unknown", "", http.StatusBadRequest)
	c.call(ana, "GET", "/api/discovery", "/api/discovery?project=UnknownProject", "", http.StatusNotFound)
	c.call(ana, "GET", "/api/v1/projects/{name}/rollup", "/api/v1/projects/Field/rollup", "", http.StatusOK)
	templates := c.call(ana, "GET", "/api/v1/project-templates", "/api/v1/project-templates", "", http.StatusOK)
	if len(sliceOf(templates.field("templates"))) != 3 {
		t.Fatalf("template catalog: %s", templates.raw)
	}
	createdInitiative := c.call(ana, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"Strategy","template":"initiative"}`, http.StatusCreated)
	if createdInitiative.field("initiative") != true || createdInitiative.str("template") != "initiative" {
		t.Fatalf("initiative marker missing: %s", createdInitiative.raw)
	}
	c.call(ana, "POST", "/api/v1/projects", "/api/v1/projects", `{"name":"UnknownTemplate","template":"ghost"}`, http.StatusBadRequest)
	copiedProject := c.call(ana, "POST", "/api/v1/projects/{name}/fork", "/api/v1/projects/Field/fork", `{"name":"Forked"}`, http.StatusAccepted)
	if copiedProject.str("state") != "ready" {
		t.Fatalf("project fork did not publish: %s", copiedProject.raw)
	}
	c.call(ana, "GET", "/api/v1/projects/{name}/fork", "/api/v1/projects/Forked/fork", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/projects/{name}/fork", "/api/v1/projects/Forked/fork", "", http.StatusNotFound)
	c.call(ana, "POST", "/api/v1/projects/{name}/fork", "/api/v1/projects/Field/fork", `{"name":"Launch"}`, http.StatusConflict)
	c.call(ana, "POST", "/api/v1/projects/{name}/fork", "/api/v1/projects/Field/fork", `{"name":""}`, http.StatusBadRequest)
	forkPath := "/api/threads/" + obj(draft.field("thread"))["id"].(string) + "/fork"
	forked := c.call(ana, "POST", "/api/v1/sessions/{id}/forks", forkPath, `{"through":"m-1","title":"Alternative"}`, http.StatusCreated)
	c.call(ana, "POST", "/api/v1/sessions/{id}/forks", forkPath, `{"through":"m-999"}`, http.StatusNotFound)
	listed := c.call(ana, "GET", "/api/v1/sessions/{id}/forks", forkPath+"s", "", http.StatusOK)
	if forks := sliceOf(listed.field("forks")); len(forks) != 1 || obj(forks[0])["id"] != forked.str("id") || obj(forks[0])["title"] != "Alternative" {
		t.Fatalf("forks of the draft: %s", listed.raw)
	}
	c.call(ana, "GET", "/api/v1/sessions/{id}/forks", "/api/v1/sessions/th-0000000000000000/forks", "", http.StatusNotFound)
	c.call(ana, "POST", "/api/v1/sessions/{id}/bring-back", "/api/v1/sessions/"+forked.str("id")+"/bring-back", `{"run":"r00000000000000000000000000000000"}`, http.StatusNotFound)
	forkAnswer := c.call(ana, "POST", "/api/v1/sessions/{id}/messages", "/api/v1/sessions/"+forked.str("id")+"/messages"+"?view=thread", `{"text":"@helper alternative"}`, http.StatusCreated)
	forkRun := obj(sliceOf(forkAnswer.field("runs"))[0])["id"].(string)
	c.settled(ana, forkRun)
	c.call(ana, "POST", "/api/v1/sessions/{id}/bring-back", "/api/v1/sessions/"+forked.str("id")+"/bring-back", `{"run":"`+forkRun+`","text":"Alternative result"}`, http.StatusCreated)

	share, draftPath := "/api/threads/{id}/share", "/api/threads/"+obj(draft.field("thread"))["id"].(string)+"/share"
	c.call(ana, "POST", share, draftPath, `{"add":["nobody"]}`, http.StatusBadRequest)
	sharedDraft := c.call(ana, "POST", share, draftPath, `{"channel":"renewals"}`, http.StatusOK)
	if th := obj(sharedDraft.field("thread")); th["visibility"] != "shared" || th["channel"] != "renewals" || th["project"] != "Field" {
		t.Errorf("shared, the conversation is %s", sharedDraft.raw)
	}
	c.call(acme, "POST", share, draftPath, `{}`, http.StatusForbidden)
	c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Ghost","visibility":"shared","text":"hi"}`, http.StatusNotFound)
	// The app's machine posts a Slack person's message from a bound channel,
	// as that person, who must hold runs:write themselves: here the policy
	// grants ana nothing by subject (platform tests post as one who may).
	surface := `{"text":"<@UAPP> who has the PO?","act_as":{"client":"app","user":"U01ANA"},"surface":{"client":"app","channel":"C01RENEW","ts":"1700000000.000200","app_user":"UAPP"}}`
	c.call(appMachine, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", surface, http.StatusForbidden)
	c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", surface, http.StatusNotFound)
	c.call(appMachine, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", strings.Replace(surface, `"surface"`, `"project":"Field","surface"`, 1), http.StatusBadRequest)
	// A message that addressed nobody, sent where no thread is listening,
	// starts nothing and is not kept.
	c.call(appMachine, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"text":"anyone around?","listen":true,"act_as":{"client":"app","user":"U01ANA"},"surface":{"client":"app","channel":"C01RENEW","ts":"1700000000.000900","message":"1700000000.000950","app_user":"UAPP"}}`, http.StatusConflict)
	// A reply under the post of an announcement since withdrawn starts
	// nothing, in a Slack channel bound to the announcement's project.
	c.call(appMachine, "PUT", deliveries, "/api/inbox/"+news.str("id")+"/deliveries/app", `{"channel":"C01RENEW","ts":"1700000000.000300"}`, http.StatusNoContent)
	c.call(appMachine, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"text":"<@UAPP> still on?","act_as":{"client":"app","user":"U01ANA"},"surface":{"client":"app","channel":"C01RENEW","ts":"1700000000.000300","message":"1700000000.000400","app_user":"UAPP"}}`, http.StatusGone)
	started := c.call(ana, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","channel":"renewals","visibility":"shared","title":"Globex renewal","text":"@helper when does Globex renew? @vic @sme:billing"}`, http.StatusCreated)
	tid, _ := obj(started.field("thread"))["id"].(string)
	if started.str("rule") != "tagged" || len(sliceOf(started.field("runs"))) != 1 || len(sliceOf(started.field("notified"))) != 1 {
		t.Errorf("the first message did %s", started.raw)
	}
	if rs := sliceOf(started.field("runs")); len(rs) > 0 {
		c.settled(acme, obj(rs[0])["id"].(string))
	}
	threadPath := "/api/threads/" + tid
	reactPath := "/api/threads/{id}/reactions"
	reactions := threadPath + "/reactions"
	c.call(ana, "PUT", reactPath, reactions, `{"turn":"m-1","emoji":"🚩","present":true}`, http.StatusNoContent)
	c.call(ana, "PUT", reactPath, reactions, `{"turn":"m-1","emoji":"🚩","present":true}`, http.StatusNoContent)
	if got := c.call(ana, "GET", reactPath, reactions+"?turn=m-1", "", http.StatusOK).field("m-1"); len(sliceOf(got)) != 1 || obj(sliceOf(got)[0])["mine"] != true {
		t.Errorf("reaction duplicate or attribution: %v", got)
	}
	c.call(ana, "PUT", reactPath, reactions, `{"turn":"m-1","emoji":"🚩","present":false}`, http.StatusNoContent)
	c.call(ana, "PUT", reactPath, reactions, `{"turn":"m-1","emoji":"🚩"}`, http.StatusBadRequest)
	c.call(ana, "PUT", reactPath, reactions, `{"turn":"m-999","emoji":"🚩","present":true}`, http.StatusNotFound)
	c.call(ana, "GET", reactPath, reactions+"?turn=", "", http.StatusBadRequest)
	c.call(ana, "GET", reactPath, "/api/threads/th-0000000000000000/reactions?turn=m-1", "", http.StatusNotFound)

	actionList := "/api/projects/{name}/action-items"
	actionAssign := actionList + "/{run}/assign"
	seedProjectAction(t, f, "Field", "00u-ana", "contract-action", threads.Shared, "Confirm the launch date.")
	actionRoot := "/api/projects/Field/action-items"
	c.call(ana, "GET", actionList, actionRoot, "", http.StatusOK)
	c.call(ana, "GET", actionList, actionRoot+"?before=nonsense", "", http.StatusBadRequest)
	c.call(ana, "GET", actionList, "/api/projects/NoSuchProject/action-items", "", http.StatusNotFound)
	c.call(ana, "POST", actionAssign, actionRoot+"/contract-action/assign", `{"agent":"helper"}`, http.StatusOK)
	c.call(ana, "POST", actionAssign, actionRoot+"/contract-action/assign", `{"agent":"unused"}`, http.StatusConflict)
	c.call(ana, "POST", actionAssign, actionRoot+"/contract-action/assign", `{"agent":18}`, http.StatusBadRequest)
	c.call(ana, "POST", actionAssign, actionRoot+"/missing/assign", `{"agent":"helper"}`, http.StatusNotFound)
	// A conversation that has runs stays in its project.
	c.call(ana, "POST", share, threadPath+"/share", `{"project":"~"}`, http.StatusConflict)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&project=Field&channel=renewals", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/sessions", "/api/v1/sessions?view=thread&channel=Not+A+Slug", "", http.StatusBadRequest)
	turnPage := c.call(acme, "GET", "/api/v1/sessions/{id}", threadPath+"?view=thread&limit=1", "", http.StatusOK)
	if cur, _ := turnPage.field("next").(string); cur == "" {
		t.Errorf("a page of one turn of two has no cursor: %s", turnPage.raw)
	} else {
		c.call(acme, "GET", "/api/v1/sessions/{id}", threadPath+"?view=thread&before="+cur, "", http.StatusOK)
	}
	c.call(acme, "GET", "/api/v1/sessions/{id}", threadPath+"?view=thread&before=nonsense", "", http.StatusBadRequest)
	messages := "/api/threads/{id}/messages"
	c.call(acme, "POST", messages, threadPath+"/messages", `{"text":"as myself"}`, http.StatusForbidden)
	c.call(ana, "POST", messages, threadPath+"/messages", `{"text":"noted","post_only":true}`, http.StatusCreated)
	c.call(ana, "POST", messages, threadPath+"/messages", `{"text":"x","after":"m-99"}`, http.StatusBadRequest)
	c.call(ana, "POST", messages, "/api/threads/th-0000000000000000/messages", `{"text":"x"}`, http.StatusNotFound)
	c.call(ana, "PATCH", "/api/v1/sessions/{id}", threadPath, `{"version":1,"title":"Globex renewal","visibility":"shared","default":"helper"}`, http.StatusOK)
	c.call(ana, "PATCH", "/api/v1/sessions/{id}", threadPath, `{"version":1,"title":"stale"}`, http.StatusConflict)
	c.call(ana, "PATCH", "/api/v1/sessions/{id}", threadPath, `{"version":2,"default":"ghost"}`, http.StatusBadRequest)
	participants := "/api/threads/{id}/participants"
	c.call(ana, "PUT", participants, threadPath+"/participants", `{"version":2,"add":[{"kind":"person","name":"vic","at":"2026-01-01T00:00:00Z"}]}`, http.StatusOK)
	c.call(ana, "PUT", participants, threadPath+"/participants", `{"version":2,"remove":["vic"]}`, http.StatusConflict)
	c.call(ana, "PUT", participants, threadPath+"/participants", `{"version":3,"add":[{"kind":"person","name":"nobody","at":"2026-01-01T00:00:00Z"}]}`, http.StatusBadRequest)
	// A person's messages start no run, so a rate holds them: at most
	// PostsPerPerson a minute, in any thread, a new one included.
	quick := f.person(t, "acme", "00u-quick", "Quick", "humagen-admins")
	for range platform.PostsPerPerson {
		c.call(quick, "POST", messages, threadPath+"/messages", `{"text":"again","post_only":true}`, http.StatusCreated)
	}
	c.call(quick, "POST", messages, threadPath+"/messages", `{"text":"once more","post_only":true}`, http.StatusTooManyRequests)
	c.call(quick, "POST", "/api/v1/sessions", "/api/v1/sessions"+"?view=thread", `{"project":"Field","visibility":"shared","text":"a new one"}`, http.StatusTooManyRequests)
	// A mention, read by the person it tags: replied to, set aside, and
	// refused to a viewer, who may read it but not act on it.
	c.call(ana, "POST", messages, threadPath+"/messages", `{"text":"@bo one for you"}`, http.StatusCreated)
	c.call(ana, "POST", messages, threadPath+"/messages", `{"text":"@bo and another"}`, http.StatusCreated)
	partPath := func(m any) string {
		msg := obj(m)
		return "/api/inbox/" + fmt.Sprint(msg["id"]) + "/parts/" + fmt.Sprint(obj(sliceOf(msg["parts"])[0])["id"]) + "/resolve"
	}
	if ms := sliceOf(c.call(bo, "GET", "/api/v1/inbox", "/api/v1/inbox?kind=mention", "", http.StatusOK).field("messages")); len(ms) != 2 {
		t.Errorf("bo holds %d mentions, want 2", len(ms))
	} else {
		c.call(bo, "POST", resolve, partPath(ms[0]), `{"action":"reply","text":"On it."}`, http.StatusOK)
		c.call(bo, "POST", resolve, partPath(ms[1]), `{"action":"done"}`, http.StatusOK)
		c.call(bo, "POST", resolve, partPath(ms[1]), `{"action":"approve"}`, http.StatusBadRequest)
	}
	if ms := sliceOf(c.call(vic, "GET", "/api/v1/inbox", "/api/v1/inbox?kind=mention", "", http.StatusOK).field("messages")); len(ms) != 1 {
		t.Errorf("vic holds %d mentions, want 1", len(ms))
	} else {
		c.call(vic, "POST", resolve, partPath(ms[0]), `{"action":"done"}`, http.StatusForbidden)
	}
	// A thread holds 5,000 messages, and then is full.
	for {
		_, _, err := f.p.Threads.Post("acme", tid, threads.Message{By: "00u-ana", Text: "filler"}, time.Now())
		if errors.Is(err, threads.ErrFull) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if full := c.call(ana, "POST", messages, threadPath+"/messages", `{"text":"one more"}`, http.StatusConflict); !strings.Contains(full.str("error"), "start a new thread") {
		t.Errorf("a full thread says %s", full.raw)
	}

	// Settings and the caller's own preferences.
	settings := c.call(acme, "GET", "/api/v1/settings", "/api/v1/settings", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/settings", "/api/v1/settings", string(settings.raw), http.StatusOK)
	c.call(acme, "PUT", "/api/v1/settings", "/api/v1/settings", `{"baseline":"ghost","history":"recent","history_limit":10}`, http.StatusBadRequest)
	// Projects left settings for their own routes.
	c.call(acme, "PUT", "/api/v1/settings", "/api/v1/settings", `{"history":"recent","history_limit":10,"projects":[]}`, http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/settings/events", "/api/v1/settings/events", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/housekeeping/events", "/api/v1/housekeeping/events", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/housekeeping/runs", "/api/v1/housekeeping/runs?job=naming", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/housekeeping/runs", "/api/v1/housekeeping/runs?job=nothing", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/housekeeping/events/{id}/retry", "/api/v1/housekeeping/events/event:call-held~9/retry", "", http.StatusNotFound)
	// A held call with no question is handled at once; one about a run the
	// index has never seen fails again and stays set aside.
	for pos, e := range map[uint64]event.Envelope{
		1: {ID: "parked-1", Type: event.TypeParked, Channel: "humagen://acme", Tenant: "acme", Run: "r-none", Seq: 1, Data: event.Parked{Attempt: 1}},
		2: {ID: "parked-2", Type: event.TypeParked, Channel: "humagen://acme", Tenant: "acme", Run: "r-missing", Seq: 1, Data: event.Parked{Attempt: 1, Question: &event.Question{ID: "q1", Kind: event.QuestionApproval}, Questions: []event.Question{{ID: "q1", Kind: event.QuestionApproval}}}},
	} {
		if err := events.Bury(t.Context(), bus.Dead{Group: "event:call-held", Tenant: "acme", Pos: pos, Event: e, Err: "set aside", Tries: 5}); err != nil {
			t.Fatal(err)
		}
	}
	c.call(acme, "POST", "/api/v1/housekeeping/events/{id}/retry", "/api/v1/housekeeping/events/event:call-held~1/retry", "", http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/housekeeping/events/{id}/retry", "/api/v1/housekeeping/events/event:call-held~2/retry", "", http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/settings/router", "/api/v1/settings/router", `{"enabled":false,"provider":"","model":"tiny-1"}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/settings/router", "/api/v1/settings/router", `{"enabled":true,"provider":"nowhere","model":"tiny-1"}`, http.StatusBadRequest)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","onboarded":true}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"theme":"neon"}`, http.StatusBadRequest)
	// A restored consent record can outlive an operator's relay configuration.
	// A stale form cannot undo that person's newer email choice.
	emailPref := f.p.PreferencesOf("acme", "audit-admin").Personal
	emailPref.Email = true
	emailPref.EmailVersion = 1
	if _, err := f.p.Prefs.SetPersonal("acme", "audit-admin", emailPref); err != nil {
		t.Fatal(err)
	}
	emailPref.Email = false
	emailPref.EmailVersion = 0
	emailBody, _ := json.Marshal(map[string]any{"display_name": "Audit admin", "theme": "system", "accent": "purple", "personal": emailPref})
	c.call(auditAdmin, "PATCH", "/api/v1/preferences", "/api/v1/preferences", string(emailBody), http.StatusConflict)

	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","muted":["Launch"]}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","muted":["~"]}`, http.StatusBadRequest)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","muted":["Ghost"]}`, http.StatusNotFound)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","muted":[]}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"display_name":"Service","theme":"dark","accent":"teal","pinned_projects":["Launch","~"]}`, http.StatusOK)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"theme":"dark","accent":"teal","pinned_projects":["bad/path"]}`, http.StatusBadRequest)
	c.call(acme, "PATCH", "/api/v1/preferences", "/api/v1/preferences", `{"theme":"dark","accent":"teal","pinned_projects":["Ghost"]}`, http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/branding", "/api/v1/branding", "", http.StatusOK)
	if logo := c.call(acme, "GET", "/api/v1/branding/logo", "/api/v1/branding/logo", "", http.StatusOK); logo.header.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("logo type = %q", logo.header.Get("Content-Type"))
	}
	c.call(globex, "GET", "/api/v1/branding/logo", "/api/v1/branding/logo", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/branding/logo/dark", "/api/v1/branding/logo/dark", "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/branding/logo/dark", "/api/v1/branding/logo/dark", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/branding/style.css", "/api/v1/branding/style.css", "", http.StatusOK)
	if font := c.call(acme, "GET", "/api/v1/branding/fonts/{name}", "/api/v1/branding/fonts/0.woff2", "", http.StatusOK); font.header.Get("Content-Type") != "font/woff2" {
		t.Fatalf("font type = %q", font.header.Get("Content-Type"))
	}
	c.call(acme, "GET", "/api/v1/branding/fonts/{name}", "/api/v1/branding/fonts/1.woff2", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/preferences/photo", "/api/v1/preferences/photo", "", http.StatusNotFound)
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32)
	c.call(acme, "PUT", "/api/v1/preferences/photo", "/api/v1/preferences/photo", png, http.StatusOK)
	if photo := c.call(acme, "GET", "/api/v1/preferences/photo", "/api/v1/preferences/photo", "", http.StatusOK); photo.header.Get("Content-Type") != "image/png" {
		t.Errorf("the picture is served as %q", photo.header.Get("Content-Type"))
	}
	c.call(acme, "PUT", "/api/v1/preferences/photo", "/api/v1/preferences/photo", "not a picture", http.StatusBadRequest)
	c.call(acme, "DELETE", "/api/v1/preferences/photo", "/api/v1/preferences/photo", "", http.StatusOK)

	// Authored outcomes become learning only after a current human review.
	learningMe := c.call(auditAdmin, "GET", "/api/v1/me", "/api/v1/me", "", http.StatusOK)
	learningThread, _, err := f.p.Threads.Start("acme", threads.Thread{Channel: "general", Visibility: threads.Private}, threads.Message{By: learningMe.str("handle"), Text: "Review this decision"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	learningID := runtime.RunID("acme", "contract-learning")
	if err := f.p.Runs.Record(learningID, wire.NewEvent(wire.Raise{ID: "contract-learning", Tenant: "acme", Agent: "helper", Origin: runs.OriginAPI, Text: "Review the plan", Context: map[string]string{runs.MetaThread: learningThread.ID}, At: time.Now()}), 1); err != nil {
		t.Fatal(err)
	}
	learningAction, _ := json.Marshal(event.Action{Name: platform.ToolOutcome, Data: json.RawMessage(`{"kind":"decision","summary":"Use the reviewed plan","decisions":["Keep the Tuesday launch"]}`)})
	f.p.Runs.Observe(event.Envelope{Tenant: "acme", Run: learningID, Type: event.TypeAction, Data: wire.BodyOf(event.TypeAction, learningAction), Time: time.Now()})
	learningEnd, _ := json.Marshal(wire.Lifecycle{Text: "The decision is ready."})
	f.p.Runs.Observe(event.Envelope{Tenant: "acme", Run: learningID, Type: event.TypeCompleted, Data: wire.BodyOf(event.TypeCompleted, learningEnd), Time: time.Now()})
	learningAt := "/api/runs/" + learningID
	previewLearning := c.call(auditAdmin, "GET", "/api/v1/runs/{id}/learning", learningAt+"/learning", "", http.StatusOK)
	c.call(auditAdmin, "GET", "/api/v1/runs/{id}/learning", learningAt+"/learning?scope=invalid", "", http.StatusBadRequest)
	c.call(auditAdmin, "GET", "/api/v1/runs/{id}/learning", "/api/v1/runs/"+id+"/learning", "", http.StatusConflict)
	c.call(acme, "GET", "/api/v1/runs/{id}/learning", learningAt+"/learning", "", http.StatusNotFound)
	learningSkillBody := `{"snapshot":"` + previewLearning.str("snapshot") + `","definition":{"name":"learned-contract","description":"Review the facts","instructions":"State the decision and owner","tools":[]}}`
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/skill-draft", learningAt+"/skill-draft", learningSkillBody, http.StatusCreated)
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/skill-draft", learningAt+"/skill-draft", strings.Replace(learningSkillBody, previewLearning.str("snapshot"), "stale", 1), http.StatusConflict)
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/skill-draft", learningAt+"/skill-draft", strings.Replace(learningSkillBody, `"tools":[]`, `"tools":["file_write"]`, 1), http.StatusBadRequest)
	learningMemoryBody := `{"snapshot":"` + previewLearning.str("snapshot") + `","decision":0,"text":"Keep the Tuesday launch"}`
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/decision-memory", learningAt+"/decision-memory", strings.Replace(learningMemoryBody, previewLearning.str("snapshot"), "stale", 1), http.StatusConflict)
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/decision-memory", learningAt+"/decision-memory", strings.Replace(learningMemoryBody, `"decision":0`, `"decision":99`, 1), http.StatusBadRequest)
	c.call(auditAdmin, "POST", "/api/v1/runs/{id}/decision-memory", learningAt+"/decision-memory", learningMemoryBody, http.StatusCreated)

	// Published files.
	if err := f.p.PutFile("acme", first.str("thread"), "notes.txt", "Refunds fell by a third."); err != nil {
		t.Fatal(err)
	}
	published, err := f.p.Publish(t.Context(), platform.Publication{
		Tenant: "acme", Thread: first.str("thread"), Run: id, Agent: "helper", Project: "Launch", By: "agent:helper", Path: "notes.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	artifactPath := "/api/artifacts/" + published.ID
	c.call(acme, "GET", "/api/v1/artifacts", "/api/v1/artifacts?thread="+first.str("thread")+"&limit=5", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/artifacts", "/api/v1/artifacts?kind=nonsense", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/artifacts/{id}", artifactPath, "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/artifacts/{id}", artifactPath, "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/artifacts/{id}/versions", artifactPath+"/versions", "", http.StatusOK)
	if file := c.call(acme, "GET", "/api/v1/artifacts/{id}/content", artifactPath+"/content", "", http.StatusOK); file.header.Get("Content-Type") != "application/octet-stream" || string(file.raw) != "Refunds fell by a third." {
		t.Errorf("the download is %q as %q", file.raw, file.header.Get("Content-Type"))
	}
	c.call(globex, "GET", "/api/v1/artifacts/{id}/content", artifactPath+"/content", "", http.StatusNotFound)
	native, err := nativefiles.Encode("brief.docx", `{"paragraphs":["An actual native brief."]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.p.PutFile("acme", first.str("thread"), "brief.docx", string(native)); err != nil {
		t.Fatal(err)
	}
	nativeArtifact, err := f.p.Publish(t.Context(), platform.Publication{Tenant: "acme", Thread: first.str("thread"), Run: first.str("id"), Agent: "helper", Project: "Launch", Path: "brief.docx"})
	if err != nil {
		t.Fatal(err)
	}
	c.call(acme, "GET", "/api/v1/artifacts/{id}/pdf", "/api/v1/artifacts/"+nativeArtifact.ID+"/pdf", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/artifacts/{id}/pdf", artifactPath+"/pdf", "", http.StatusBadRequest)
	c.call(globex, "GET", "/api/v1/artifacts/{id}/pdf", artifactPath+"/pdf", "", http.StatusNotFound)
	promoter := auth.Principal{Subject: "accepted-reviewer", Tenant: "acme", Kind: auth.User, Roles: []auth.Role{auth.Admin}}
	acceptedThread, err := f.p.StartThread(t.Context(), promoter, platform.ThreadInput{Project: "Launch", Visibility: threads.Shared, Text: "Accepted brief"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.p.PutFile("acme", acceptedThread.Thread.ID, "accepted.md", "The reviewed accepted result."); err != nil {
		t.Fatal(err)
	}
	acceptedFile, err := f.p.Publish(t.Context(), platform.Publication{Tenant: "acme", Thread: acceptedThread.Thread.ID, Project: "Launch", Agent: "helper", Path: "accepted.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Knowledge.Create("acme", "accepted-native", "Accepted project results", "accepted-reviewer", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Knowledge.Configure("acme", "accepted-native", knowledge.SourceConfig{Mode: knowledge.Indexed, Provider: "manual", Owner: "accepted-reviewer", Project: "Launch"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	promotionPath := "/api/artifacts/" + acceptedFile.ID + "/promote-knowledge"
	c.call(acme, "POST", "/api/v1/artifacts/{id}/promote-knowledge", promotionPath, `{"version":1,"source":"accepted-native","accepted":true}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/artifacts/{id}/promote-knowledge", promotionPath, `{"version":2,"source":"accepted-native","accepted":true}`, http.StatusBadRequest)
	c.call(globex, "POST", "/api/v1/artifacts/{id}/promote-knowledge", promotionPath, `{"version":1,"source":"accepted-native","accepted":true}`, http.StatusNotFound)

	memoryPath := "/api/artifacts/" + acceptedFile.ID + "/promote-memory"
	c.call(acme, "POST", "/api/v1/artifacts/{id}/promote-memory", memoryPath, `{"version":1,"accepted":true}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/artifacts/{id}/promote-memory", memoryPath, `{"version":2,"accepted":true}`, http.StatusBadRequest)
	c.call(globex, "POST", "/api/v1/artifacts/{id}/promote-memory", memoryPath, `{"version":1,"accepted":true}`, http.StatusNotFound)

	c.call(auditAdmin, "GET", "/api/health", "/api/health", "", http.StatusOK)

	setupPlanJSON := `{"spec":{"name":"reviewed-setup","provider":"openai","model":"gpt-4o-mini","system_prompt":"Help with reviewed company work."},"project":"Launch"}`
	setupPlanJSON = strings.Replace(setupPlanJSON, `"project":"Launch"`, `"project":"Launch","skills":[{"id":"`+libraryID+`","version":1}]`, 1)
	setupReply := c.call(auditAdmin, "POST", "/api/v1/agent-setups", "/api/v1/agent-setups", setupPlanJSON, http.StatusOK)
	if setupReply.str("phase") != "configured" {
		t.Fatalf("setup phase=%s", setupReply.raw)
	}
	setupPath := "/api/agent-setups/reviewed-setup"
	c.call(auditAdmin, "GET", "/api/v1/agent-setups/{name}", setupPath, "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/agent-setups/{name}", setupPath, "", http.StatusNotFound)
	c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/resume", setupPath+"/resume", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/activate", setupPath+"/activate", "", http.StatusBadRequest)
	testedSetup := c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/test", setupPath+"/test", `{"text":"Answer a setup check."}`, http.StatusOK)
	setupRunID := testedSetup.str("test_run")
	c.settled(auditAdmin, setupRunID)

	c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/activate", setupPath+"/activate", "", http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/agent-setups", "/api/v1/agent-setups", strings.Replace(setupPlanJSON, "Help with reviewed company work.", "Another definition.", 1), http.StatusConflict)
	c.call(auditAdmin, "PUT", "/api/v1/agents/{name}/home", "/api/v1/agents/reviewed-setup/home", `{"project":"~"}`, http.StatusOK)

	c.call(auditAdmin, "POST", "/api/v1/agent-setups", "/api/v1/agent-setups", strings.Replace(setupPlanJSON, "Launch", "no-such-project", 1), http.StatusNotFound)
	changedPlan := strings.Replace(strings.Replace(setupPlanJSON, "reviewed-setup", "changed-setup", 1), "Launch", "~", 1)
	c.call(auditAdmin, "POST", "/api/v1/agent-setups", "/api/v1/agent-setups", changedPlan, http.StatusOK)
	changedTest := c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/test", "/api/v1/agent-setups/changed-setup/test", `{"text":"Check this draft."}`, http.StatusOK)
	changedID := changedTest.str("test_run")
	c.settled(auditAdmin, changedID)

	changedRev, err := f.p.Agents.Get(t.Context(), "acme", "changed-setup", 0)
	if err != nil {
		t.Fatal(err)
	}
	changedSpec := changedRev.Spec
	changedSpec.Description = "Changed after testing"
	if _, err := f.p.Agents.Revise(t.Context(), "acme", changedSpec, changedRev.Rev, setupReply.str("owner")); err != nil {
		t.Fatal(err)
	}
	c.call(auditAdmin, "POST", "/api/v1/agent-setups/{name}/activate", "/api/v1/agent-setups/changed-setup/activate", "", http.StatusConflict)

	amendmentPlan := strings.Replace(strings.Replace(setupPlanJSON, "reviewed-setup", "amended-setup", 1), "Launch", "~", 1)
	beforeAmend := c.call(auditAdmin, "POST", "/api/v1/agent-setups", "/api/v1/agent-setups", amendmentPlan, http.StatusOK)
	correctedPlan := strings.Replace(amendmentPlan, "gpt-4o-mini", "gpt-4o", 1)
	amendBody := fmt.Sprintf(`{"version":%v,"plan":%s}`, beforeAmend.field("version"), correctedPlan)
	c.call(auditAdmin, "PUT", "/api/v1/agent-setups/{name}", "/api/v1/agent-setups/amended-setup", amendBody, http.StatusOK)
	c.call(auditAdmin, "PUT", "/api/v1/agent-setups/{name}", "/api/v1/agent-setups/amended-setup", amendBody, http.StatusConflict)

	c.call(acme, "GET", "/api/v1/model-providers", "/api/v1/model-providers", "", http.StatusOK)
	// The busy workspace, read end to end, then taken apart.
	c.call(acme, "GET", "/api/v1/analytics", "/api/v1/analytics?window=24h&bucket=1h", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/analytics", "/api/v1/analytics?since=2026-10-01T00:00:00Z&until=2026-10-02T00:00:00Z&bucket=24h", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/analytics", "/api/v1/analytics?since=2026-10-01T00:00:00Z", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/analytics", "/api/v1/analytics?window=9999h", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/journal", "/api/v1/journal?run="+id+"&type=run.delta&limit=5", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/journal", "/api/v1/journal?run="+id+"&kind=lifecycle&limit=5", "", http.StatusOK)
	c.sweep(acme)

	for _, op := range c.spec.ops {
		// The vault checks the body after primary sign-in in exerciseVault.
		if strings.HasPrefix(op.path, "/api/v1/me/vault/") {
			continue
		}
		// One that names an object is asked below, of an object made here.
		// The MCP's body is a JSON-RPC envelope, asked below.
		if !refusesUnknownFields(op) || len(pathParams(op.path)) > 0 || op.path == "/api/mcp" {
			continue
		}
		caller := acme
		if strings.HasPrefix(op.path, "/api/v1/sessions/") {
			caller = sessionContract["token"]
		}
		if strings.HasPrefix(op.path, "/api/v1/me/memory") || strings.HasPrefix(op.path, "/api/v1/agent-setups/") || strings.HasSuffix(op.path, "/skill-draft") || strings.HasSuffix(op.path, "/decision-memory") {
			caller = auditAdmin
		}
		c.call(caller, op.method, op.path, op.path, `{"unknown_field":1}`, http.StatusBadRequest)
	}

	// The humagen MCP: a JSON-RPC request in, its response out (a protocol
	// error is a JSON-RPC error in a 200), and what is not JSON-RPC over JSON
	// refused before it.
	mcpList := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	c.call(acme, "POST", "/api/mcp", "/api/mcp", mcpList, http.StatusOK, "Content-Type", "application/json", "Accept", "application/json, text/event-stream")
	c.call(acme, "POST", "/api/mcp", "/api/mcp", mcpList, http.StatusUnsupportedMediaType, "Content-Type", "text/plain", "Accept", "application/json, text/event-stream")
	c.call("", "POST", "/api/mcp", "/api/mcp", mcpList, http.StatusUnauthorized, "Content-Type", "application/json")
	c.call(acme, "POST", "/api/mcp", "/api/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, http.StatusAccepted, "Content-Type", "application/json", "Accept", "application/json, text/event-stream")

	// The rest, one by one.
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=nonsense", "", http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/journal", "/api/v1/journal?window=forever", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/knowledge/search", "/api/v1/knowledge/search?q=refunds&source=ghost", "", http.StatusNotFound)
	c.call(globex, "POST", "/api/v1/routing-previews", "/api/v1/routing-previews", `{"q":"anything"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/alert-rules", "/api/v1/alert-rules", `{"name":"lost","kind":"run_failed","agent":"ghost","severity":"critical"}`, http.StatusNotFound)
	c.call(acme, "POST", "/api/v1/evals", "/api/v1/evals", `{"name":"smoke","target":"agent","subject":"helper","cases":[{"id":"a","input":"hi","checks":[{"kind":"contains","value":"x"}]}]}`, http.StatusConflict)
	c.call(globex, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_clients":1}`, http.StatusOK)
	c.call(globex, "POST", "/api/v1/clients", "/api/v1/clients", slackBody("one", "A01ONE", ""), http.StatusCreated)
	c.call(globex, "POST", "/api/v1/clients", "/api/v1/clients", slackBody("two", "A01TWO", ""), http.StatusTooManyRequests)
	// A lease over the limit is a money limit, so it is refused with 402.
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_runs":100,"max_concurrent":50,"max_lease":10}`, http.StatusOK)
	c.callFromLiveRun(acme, `{"key":"k402","agent":"helper","text":"hi","mode":"delegate","lease":1000}`, http.StatusPaymentRequired)
	// A workspace that has spent its spend limit refuses a new run with 402.
	// The offline provider prices nothing, so the spend is written to the
	// ledger as a priced call would be.
	// Hold this fixture's quota window steady even across UTC midnight.
	quotaAt := time.Now()
	quotaClock.Store(&quotaAt)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_runs":100,"max_concurrent":50,"spend_limit":5000}`, http.StatusOK)
	if _, err := c.f.p.Usage.Append(usage.Entry{Kind: usage.Spent, Tenant: "acme", Agent: "helper", RunID: "r-spent", Key: "r-spent/a1/1",
		At: quotaAt, Spend: &usage.Spend{Micros: 5000, ModelCalls: 1, Tokens: 1000}}); err != nil {
		t.Fatal(err)
	}
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"hi"}`, http.StatusPaymentRequired)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_runs":100,"max_concurrent":50,"spend_limit":1000000}`, http.StatusOK)
	// With the agent at its day's limit, everything that would start it is
	// told so. Seed a completed admission in this window: earlier contract
	// requests may have run on the previous UTC day.
	for _, kind := range []usage.Kind{usage.Admitted, usage.Ended} {
		if _, err := c.f.p.Usage.Append(usage.Entry{Kind: kind, Tenant: "acme", Agent: "helper", RunID: "r-quota", At: quotaAt}); err != nil {
			t.Fatal(err)
		}
	}
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"agent","name":"helper"},"period":"day","max_runs":1}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/schedules/{name}/run", "/api/v1/schedules/nightly/run", "", http.StatusTooManyRequests)
	c.callFromLiveRun(acme, `{"key":"k429","agent":"helper","text":"hi","mode":"delegate"}`, http.StatusTooManyRequests)
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=agent&name=helper", "", http.StatusNoContent)
	quotaClock.Store(nil)

	// Durable agent operations use the same contract and admission path.
	for _, path := range []string{"/api/agent-controls", "/api/agents/helper/control"} {
		template := path
		if path != "/api/agent-controls" {
			template = "/api/agents/{name}/control"
		}
		c.call(acme, "GET", template, path, "", http.StatusOK)
		c.call(acme, "PUT", template, path, `{"paused":false,"version":0}`, http.StatusOK)
		c.call(acme, "PUT", template, path, `{"paused":false,"version":0}`, http.StatusConflict)
	}
	for _, pair := range [][2]string{{"/api/action-policy", "/api/action-policy"}, {"/api/agents/{name}/action-policy", "/api/agents/helper/action-policy"}, {"/api/projects/{name}/action-policy", "/api/projects/Launch/action-policy"}, {"/api/me/action-policy", "/api/me/action-policy"}} {
		c.call(acme, "GET", pair[0], pair[1], "", http.StatusOK)
		c.call(acme, "PUT", pair[0], pair[1], `{"rules":{},"version":0}`, http.StatusOK)
		c.call(acme, "PUT", pair[0], pair[1], `{"rules":{},"version":0}`, http.StatusConflict)
	}
	assignmentBody := `{"id":"contract-assignment","agent":"helper","project":"","owner":"svc-acme","goal":"Inspect queue","done_when":"Report items","state":"requested","version":0}`
	c.call(acme, "POST", "/api/v1/assignments", "/api/v1/assignments", assignmentBody, http.StatusOK)
	c.call(acme, "POST", "/api/v1/assignments", "/api/v1/assignments", assignmentBody, http.StatusConflict)
	c.call(acme, "POST", "/api/v1/assignments", "/api/v1/assignments", strings.Replace(assignmentBody, `"helper"`, `"ghost"`, 1), http.StatusNotFound)
	c.call(acme, "GET", "/api/v1/assignments", "/api/v1/assignments?limit=201", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/handoffs", "/api/v1/handoffs?limit=201", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/assignments/{id}", "/api/v1/assignments/contract-assignment", "", http.StatusOK)
	c.call(acme, "PUT", "/api/v1/assignments/{id}", "/api/v1/assignments/contract-assignment", strings.Replace(assignmentBody, `"version":0`, `"version":1`, 1), http.StatusOK)
	c.call(acme, "PUT", "/api/v1/assignments/{id}", "/api/v1/assignments/contract-assignment", assignmentBody, http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/agents/{name}/control", "/api/v1/agents/helper/control", `{"paused":true,"version":1}`, http.StatusOK)
	c.call(auditAdmin, "POST", "/api/v1/library/skills/{id}/versions/{version}/test", "/api/v1/library/skills/"+libraryID+"/versions/1/test", `{"agent":"helper","project":"~","text":"Paused test"}`, http.StatusConflict)

	c.call(acme, "POST", "/api/v1/assignments/{id}/run", "/api/v1/assignments/contract-assignment/run", "", http.StatusConflict)
	c.call(acme, "PUT", "/api/v1/agents/{name}/control", "/api/v1/agents/helper/control", `{"paused":false,"version":2}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"agent","name":"helper"},"period":"day","max_runs":1}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/assignments/{id}/run", "/api/v1/assignments/contract-assignment/run", "", http.StatusTooManyRequests)
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=agent&name=helper", "", http.StatusNoContent)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","spend_limit":1}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/assignments/{id}/run", "/api/v1/assignments/contract-assignment/run", "", http.StatusPaymentRequired)
	c.call(acme, "PUT", "/api/v1/policies", "/api/v1/policies", `{"scope":{"kind":"tenant"},"period":"day","max_runs":100,"max_concurrent":50,"spend_limit":1000000}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/assignments/{id}/run", "/api/v1/assignments/contract-assignment/run", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/handoffs", "/api/v1/handoffs", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/agent-network", "/api/v1/agent-network", "", http.StatusOK)

	workspaceID := exerciseWorkspaceFileContract(t, c, auditAdmin, globex)
	exerciseWorkspaceFileHistory(t, c.spec, c.seen, false)
	exerciseWorkspaceRefusedCopy(t, c.spec, c.seen)
	exerciseSandboxCommandContract(t, c)
	exerciseComputerContract(t, c)
	exerciseBangCommandContract(t, c)
	padID := exerciseScratchpadContract(t, c, auditAdmin, globex, workspaceID)
	exerciseSaveContract(t, c, auditAdmin, globex, workspaceID, padID)
	c.call(auditAdmin, "GET", "/api/v1/sessions/{id}/usage", "/api/v1/sessions/"+workspaceID+"/usage", "", http.StatusOK)
	c.call(globex, "GET", "/api/v1/sessions/{id}/usage", "/api/v1/sessions/"+workspaceID+"/usage", "", http.StatusNotFound)
	// Two rules hold for every route that takes something: another
	// workspace's object is not found, and a body with a field the route
	// does not know is refused. Both are asked of every operation the spec
	// says can answer them, against the objects made above.
	ids := map[string]string{
		"name": "helper", "id": "x", "part": parts["alert"], "variant": "lean", "handle": "dana-scully", "channel": "general",
	}
	freshAgentNote := c.call(acme, "POST", "/api/v1/agents/{name}/memory", "/api/v1/agents/helper/memory", `{"text":"Agent correction source"}`, http.StatusCreated)
	c.call(acme, "PUT", "/api/v1/agents/{name}/memory/{id}", "/api/v1/agents/helper/memory/"+freshAgentNote.str("id"), `{"text":"Corrected agent note"}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/agents/{name}/memory/{id}", "/api/v1/agents/helper/memory/"+freshAgentNote.str("id"), `{"text":""}`, http.StatusBadRequest)
	freshProjectNote := c.call(acme, "POST", "/api/v1/projects/{name}/memory", "/api/v1/projects/Launch/memory", `{"text":"Project correction source"}`, http.StatusCreated)
	c.call(acme, "PUT", "/api/v1/projects/{name}/memory/{id}", "/api/v1/projects/Launch/memory/"+freshProjectNote.str("id"), `{"text":"Corrected project note"}`, http.StatusOK)
	c.call(acme, "PUT", "/api/v1/projects/{name}/memory/{id}", "/api/v1/projects/Launch/memory/"+freshProjectNote.str("id"), `{"text":""}`, http.StatusBadRequest)
	freshPersonalNote := c.call(auditAdmin, "POST", "/api/v1/me/memory", "/api/v1/me/memory", `{"text":"Personal correction source"}`, http.StatusCreated)
	// A failed turn that acted for nobody: reported as a bug once, and asked again in its conversation.
	failedThread, _, err := f.p.Threads.Start("acme", threads.Thread{Project: "Launch", Channel: "general", Visibility: threads.Shared}, threads.Message{By: "acme", Text: "Draft the note"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	failedID := runtime.RunID("acme", "contract-failed")
	if err := f.p.Runs.Record(failedID, wire.NewEvent(wire.Raise{ID: "contract-failed", Tenant: "acme", Agent: "helper", Origin: runs.OriginAPI, Actor: event.Actor{ID: "svc", Bot: true}, Text: "Draft the note", Context: map[string]string{runs.MetaThread: failedThread.ID}, At: time.Now()}), 1); err != nil {
		t.Fatal(err)
	}
	f.p.Runs.End("acme", failedID, runs.Failed, "", "durable: max attempts exhausted: provider anthropic (model m, status 404): not found", time.Now())
	failedAt := "/api/runs/" + failedID
	c.call(acme, "POST", "/api/v1/runs/{id}/report", failedAt+"/report", `{"summary":"Anthropic has no model named m.","note":"Every time."}`, http.StatusCreated)
	c.call(acme, "POST", "/api/v1/runs/{id}/report", failedAt+"/report", `{"summary":"Again."}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/projects/{name}/action-items/{run}/close", "/api/v1/projects/Launch/action-items/"+failedID+"/close", "", http.StatusNoContent)
	c.call(acme, "POST", "/api/v1/runs/{id}/retry", "/api/v1/runs/"+id+"/retry", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/runs/{id}/retry", failedAt+"/retry", "", http.StatusCreated)

	real := map[string]map[string]string{
		"/api/sessions/{id}":                                        {"id": sessionContract["id"]},
		"/api/messages/{id}":                                        {"id": sessionContract["id"]},
		"/api/messages/{id}/trace":                                  {"id": sessionContract["id"]},
		"/api/messages/{id}/answer":                                 {"id": sessionContract["id"]},
		"/api/messages/{id}/feedback":                               {"id": sessionContract["id"]},
		"/api/messages/{id}/stop":                                   {"id": sessionContract["id"]},
		"/api/messages/{id}/context":                                {"id": sessionContract["id"]},
		"/api/sessions/{id}/messages":                               {"id": sessionContract["id"]},
		"/api/sessions/{id}/side":                                   {"id": sessionContract["id"]},
		"/api/sessions/{id}/stream":                                 {"id": sessionContract["id"]},
		"/api/sessions/{id}/voice/transcriptions":                   {"id": sessionContract["id"]},
		"/api/sessions/{id}/voice/speech":                           {"id": sessionContract["id"]},
		"/api/sessions/{id}/messages/{mid}":                         {"id": sessionContract["id"], "mid": "m-1"},
		"/api/sessions/{id}/stop":                                   {"id": sessionContract["id"]},
		"/api/v1/sessions/{id}/computers":                           {"id": sessionContract["id"]},
		"/api/sessions/{id}/browser":                                {"id": sessionContract["id"]},
		"/api/sessions/{id}/people":                                 {"id": sessionContract["id"]},
		"/api/sessions/{id}/handoff":                                {"id": sessionContract["id"]},
		"/api/sessions/{id}/links":                                  {"id": sessionContract["id"]},
		"/api/sessions/{id}/alerts":                                 {"id": sessionContract["id"]},
		"/api/sessions/{id}/memory":                                 {"id": sessionContract["id"]},
		"/api/sessions/{id}/memory/approve":                         {"id": sessionContract["id"]},
		"/api/sessions/{id}/memory/{note}":                          {"id": sessionContract["id"]},
		"/api/alerts/{id}":                                          {"id": sessionContract["alert"]},
		"/api/alerts/{id}/review":                                   {"id": sessionContract["alert"]},
		"/api/alerts/{id}/triage":                                   {"id": sessionContract["alert"]},
		"/api/sessions/{id}/messages/{mid}/attachments/{n}":         {"id": sessionContract["review"], "mid": "m-1", "n": "0"},
		"/api/sessions/{id}/messages/{mid}/attachments/{n}/content": {"id": sessionContract["review"], "mid": "m-1", "n": "0"},
		"/api/sessions/{id}/messages/{mid}/feedback":                {"id": sessionContract["id"], "mid": sessionContract["run"]},

		"/api/threads/{id}/files":                             {"id": workspaceID},
		"/api/threads/{id}/files/content":                     {"id": workspaceID},
		"/api/threads/{id}/files/history":                     {"id": workspaceID},
		"/api/threads/{id}/files/restore":                     {"id": workspaceID},
		"/api/threads/{id}/files/publish":                     {"id": workspaceID},
		"/api/threads/{id}/files/raw":                         {"id": workspaceID},
		"/api/threads/{id}/files/conflict":                    {"id": workspaceID},
		"/api/threads/{id}/sandboxes":                         {"id": workspaceID},
		"/api/threads/{id}/sandboxes/commands":                {"id": workspaceID},
		"/api/threads/{id}/memory":                            {"id": workspaceID},
		"/api/threads/{id}/artifacts":                         {"id": workspaceID},
		"/api/threads/{id}/usage":                             {"id": workspaceID},
		"/api/threads/{id}/scratchpads":                       {"id": workspaceID},
		"/api/threads/{id}/scratchpads/{pad}":                 {"id": workspaceID, "pad": padID},
		"/api/runs/{id}/questions/{question}/answer":          {"id": id, "question": "x"},
		"/api/runs/{id}/answers":                              {"id": id},
		"/api/runs/{id}/feedback":                             {"id": id},
		"/api/runs/{id}/report":                               {"id": id},
		"/api/runs/{id}/learning":                             {"id": learningID},
		"/api/runs/{id}/skill-draft":                          {"id": learningID},
		"/api/runs/{id}/decision-memory":                      {"id": learningID},
		"/api/agent-setups/{name}":                            {"name": "amended-setup"},
		"/api/agent-setups/{name}/test":                       {"name": "amended-setup"},
		"/api/clients/{id}/capabilities":                      {"id": "support"},
		"/api/clients/{id}/repositories":                      {"id": "gh"},
		"/api/clients/{id}/repositories/{owner}/{repo}":       {"id": "gh", "owner": "acme", "repo": "site"},
		"/api/projects/{name}/memory/{id}":                    {"name": "Launch", "id": freshProjectNote.str("id")},
		"/api/me/memory/{id}":                                 {"id": freshPersonalNote.str("id")},
		"/api/library/skills/{id}":                            {"id": libraryID},
		"/api/library/skills/{id}/versions/{version}/test":    {"id": libraryID, "version": "1"},
		"/api/library/skills/{id}/versions/{version}/publish": {"id": libraryID, "version": "1"},
		"/api/library/skills/{id}/versions/{version}/promote": {"id": libraryID, "version": "1"},
		"/api/library/skills/{id}/versions/{version}/propose": {"id": libraryID, "version": "1"},
		"/api/library/proposals/{id}":                         {"id": proposalID},
		"/api/library/proposals/{id}/approve":                 {"id": proposalID},
		"/api/library/proposals/{id}/decline":                 {"id": proposalID},

		"/api/projects/{name}/action-policy": {"name": "Launch"},
		"/api/source-link-rules/{id}":        {"id": link.str("id")},
		"/api/handoffs/{id}":                 {"id": called.str("id")},
		"/api/assignments/{id}":              {"id": "contract-assignment"},
		"/api/assignments/{id}/run":          {"id": "contract-assignment"},
		"/api/agents/{name}/memory/{id}":     {"id": freshAgentNote.str("id")}, "/api/alert-rules/{name}": {"name": "any"},

		"/api/source-link-suggestions/{id}/decision": {"id": suggestionID},
		"/api/knowledge/{name}/attachment":           {"name": "handbook"},
		"/api/knowledge/{name}/attachments":          {"name": "handbook"},
		"/api/clients/{id}":                          {"id": "support"}, "/api/clients/{id}/bindings": {"id": "app"}, "/api/evals/{name}": {"name": "smoke"}, "/api/evals/{name}/runs": {"name": "smoke"},
		"/api/eval-candidates/{id}/accept": {"id": candidate},
		"/api/evals/{name}/run":            {"name": "smoke"}, "/api/knowledge/{name}": {"name": "handbook"},
		"/api/knowledge/{name}/resources": {"name": "handbook"}, "/api/knowledge/{name}/snapshot": {"name": "handbook"}, "/api/knowledge/{name}/replace": {"name": "handbook"}, "/api/knowledge/{name}/sync-settings": {"name": "handbook"},
		"/api/knowledge/{name}/dependencies": {"name": "handbook"},
		"/api/corpora/{name}":                {"name": "policies"}, "/api/corpora/{name}/members": {"name": "policies"}, "/api/corpora/{name}/search": {"name": "policies"}, "/api/corpora/{name}/graph": {"name": "policies"}, "/api/corpora/{name}/graph/build": {"name": "policies"}, "/api/corpora/{name}/ontology/infer": {"name": "policies"}, "/api/corpora/{name}/ontology/accept": {"name": "policies"}, "/api/corpora/{name}/ontology/discard": {"name": "policies"},
		"/api/corpora/{name}/members/{kind}/{member}": {"name": "policies", "kind": "source", "member": "handbook"},
		"/api/knowledge/{name}/configuration":         {"name": "handbook"}, "/api/knowledge/{name}/credential": {"name": "handbook"}, "/api/knowledge/{name}/sync": {"name": "handbook"},
		"/api/knowledge/{name}/documents": {"name": "handbook"}, "/api/knowledge/{name}/documents/{id}": {"name": "handbook", "id": doc.str("id")},
		"/api/knowledge/{name}/documents/{id}/text": {"name": "handbook", "id": doc.str("id")},
		"/api/knowledge/{name}/imports":             {"name": "handbook"}, "/api/knowledge/{name}/imports/{id}": {"name": "handbook", "id": imported.str("id")},
		"/api/knowledge/{name}/documents/{id}/continue": {"name": "handbook", "id": grown.str("id")},
		"/api/knowledge/{name}/variants":                {"name": "handbook"}, "/api/knowledge/{name}/variants/{variant}": {"name": "handbook"},
		"/api/project-forks/{name}": {"name": "Forked"}, "/api/projects/{name}/fork": {"name": "Field"},
		"/api/projects/{name}": {"name": "Launch"}, "/api/projects/{name}/memory": {"name": "Launch"}, "/api/projects/{name}/history": {"name": "Launch"},
		"/api/projects/{name}/agents":         {"name": "Launch"},
		"/api/projects/{name}/memory/approve": {"name": "Launch"},
		"/api/projects/{name}/members":        {"name": "Launch"}, "/api/projects/{name}/move": {"name": "Launch"}, "/api/projects/{name}/limits": {"name": "Launch"},
		"/api/projects/{name}/rollup": {"name": "Launch"},
		"/api/projects/{name}/inbox":  {"name": "Launch"}, "/api/projects/{name}/announcements": {"name": "Launch"},
		"/api/projects/{name}/announcements/{id}": {"name": "Launch", "id": mid},
		"/api/schedules/{name}":                   {"name": "nightly"}, "/api/schedules/{name}/pause": {"name": "nightly"},
		"/api/schedules/{name}/resume": {"name": "nightly"}, "/api/schedules/{name}/run": {"name": "nightly"},
		"/api/inbox/{id}": {"id": mid}, "/api/inbox/{id}/read": {"id": mid}, "/api/inbox/{id}/dismiss": {"id": mid},
		"/api/inbox/{id}/snooze": {"id": mid}, "/api/inbox/{id}/parts/{part}/resolve": {"id": mid}, "/api/inbox/{id}/unhide": {"id": mid},
		"/api/artifacts/{id}": {"id": published.ID}, "/api/artifacts/{id}/versions": {"id": published.ID},
		"/api/artifacts/{id}/content": {"id": published.ID}, "/api/artifacts/{id}/pdf": {"id": published.ID}, "/api/artifacts/{id}/promote-knowledge": {"id": published.ID}, "/api/artifacts/{id}/promote-memory": {"id": published.ID}, "/api/runs/{id}/calls": {"id": lead.str("id")},
		"/api/me/credentials/{provider}":      {"provider": "issues"},
		"/api/inbox/{id}/deliveries/{client}": {"id": mid, "client": "app"},
		"/api/projects/{name}/channels":       {"name": "Field"}, "/api/projects/{name}/channels/{channel}": {"name": "Field", "channel": "renewals"},
		"/api/projects/{name}/experts": {"name": "Field"}, "/api/projects/{name}/knowledge": {"name": "Field"}, "/api/projects/{name}/corpora": {"name": "Field"}, "/api/projects/{name}/skills": {"name": "Field"}, "/api/threads/{id}": {"id": tid},
		"/api/threads/{id}/reactions":                    {"id": tid},
		"/api/projects/{name}/action-items":              {"name": "Field"},
		"/api/projects/{name}/action-items/{run}/assign": {"name": "Field", "run": "contract-action"},
		"/api/projects/{name}/action-items/{run}/close":  {"name": "Launch", "run": failedID},
		"/api/threads/{id}/messages":                     {"id": tid}, "/api/threads/{id}/participants": {"id": tid},
		"/api/threads/{id}/share":       {"id": tid},
		"/api/threads/{id}/publication": {"id": draftID},
		"/api/threads/{id}/fork":        {"id": tid}, "/api/threads/{id}/bring-back": {"id": tid},
		"/api/threads/{id}/forks": {"id": tid},
	}
	valid := map[string]string{
		"/api/connections/{provider}/callback":  `{"state":"unknown","code":"code"}`,
		"/api/agent-setups/{name}":              `{"version":1,"plan":{"spec":{"name":"helper","provider":"openai","model":"gpt-4o-mini","system_prompt":"Help"},"project":"~"}}`,
		"/api/agent-setups/{name}/test":         `{"text":"Setup check"}`,
		"/api/artifacts/{id}/promote-memory":    `{"version":1,"accepted":true}`,
		"/api/artifacts/{id}/promote-knowledge": `{"version":1,"source":"accepted-native","accepted":true}`,
		"/api/runs/{id}/feedback":               `{"rating":"up"}`,
		"/api/agents/{name}":                    revised, "/api/agents/{name}/memory": `{"text":"x"}`, "/api/agents/{name}/call-policy": `{"callers":"anyone","approval":"never"}`, "/api/agents/{name}/memory/approve": `{"ids":[]}`,
		"/api/projects/{name}/fork":                     `{"name":"ForkedGhost"}`,
		"/api/clients/{id}/repositories/{owner}/{repo}": `{"version":1,"agent":"helper"}`,
		repoImportRoute:                                 importBody(defaultHead, skillHash),
		"/api/clients/{id}":                             `{"name":"Support","surface":"slack","identity":{"team":"T01ABCDEF"}}`, "/api/evals/{name}": `{"name":"smoke","target":"agent","subject":"helper","cases":[]}`,
		"/api/inbox/{id}/read": `{}`, "/api/inbox/{id}/snooze": `{"until":"2999-01-01T00:00:00Z"}`,
		"/api/inbox/{id}/parts/{part}/resolve": `{"action":"acknowledge"}`, "/api/knowledge/{name}/documents": `{"title":"t","text":"words here"}`,
		"/api/knowledge/{name}/documents/{id}": `{"excluded":false}`, "/api/knowledge/{name}/variants": `{"name":"other"}`,
		"/api/knowledge/{name}/documents/{id}/text":     `{"title":"t","text":"words here","digest":""}`,
		"/api/knowledge/{name}/imports":                 `{"title":"t","uri":"codex:generated-contract","text":"words here","session":` + session + `}`,
		"/api/knowledge/{name}/imports/{id}":            `{"title":"t","text":"words here","digest":"","session":` + session + `}`,
		"/api/knowledge/{name}/documents/{id}/continue": `{"document_digest":"` + grown.str("digest") + `","structure_digest":"` + grown.str("structure_digest") + `","project":"~"}`,
		"/api/projects/{name}":                          `{"version":1}`, "/api/projects/{name}/memory": `{"text":"x"}`, "/api/projects/{name}/memory/approve": `{"ids":[]}`,
		"/api/inbox/{id}/deliveries/{client}": `{"channel":"C0123ABC","ts":"1700000000.000100"}`, "/api/inbox/{id}/dismiss": ``, "/api/inbox/{id}/unhide": ``,
		"/api/inbox/marks": `{"ids":["m-1"],"mark":"read"}`, "/api/inbox/read-all": `{"view":"inbox"}`,
		"/api/agents/{name}/memory/settings": `{"on":true}`, "/api/agents/{name}/memory/ask": `{"text":"x"}`,
		"/api/projects/{name}/agents": `{"version":1}`, "/api/agents/{name}/home": `{"project":""}`, "/api/agents/{name}/look": `{"look":{}}`, "/api/agents/{name}/slack-app": `{"token":{"value":"xoxb-x"}}`, "/api/agents/{name}/mark": "\x89PNG\r\n\x1a\n",
		"/api/runs/{id}/calls":                       `{"key":"k9","agent":"helper","text":"hi","mode":"delegate"}`,
		"/api/runs/{id}/questions/{question}/answer": `{"action":"choose","choice":"red"}`,
		"/api/runs/{id}/answers":                     `{"action":"approve","questions":["x"]}`,
		"/api/alert-rules/{name}":                    `{"kind":"run_failed","severity":"critical"}`,
		"/api/model-providers/{name}":                `{"kind":"openai","base_url":"http://127.0.0.1:9/v1"}`,
		"/api/schedules/{name}":                      `{"expression":"0 3 * * *","agent":"helper","text":"Report."}`,
		"/api/me/credentials/{provider}":             `{"ref":"op://People/svc/issues"}`,
		"/api/projects/{name}/channels":              `{"name":"x"}`, "/api/projects/{name}/channels/{channel}": `{"version":1}`,
		"/api/projects/{name}/experts": `{"version":1,"experts":[]}`, "/api/projects/{name}/knowledge": `{"version":1,"knowledge":[]}`, "/api/projects/{name}/corpora": `{"version":1,"corpora":[]}`, "/api/projects/{name}/skills": `{"version":1,"skills":[]}`, "/api/threads/{id}": `{"version":1}`,
		"/api/threads/{id}/reactions":                    `{"turn":"m-1","emoji":"🚩","present":true}`,
		"/api/projects/{name}/action-items/{run}/assign": `{"agent":"helper"}`,
		"/api/threads/{id}/messages":                     `{"text":"x"}`, "/api/threads/{id}/participants": `{"version":1}`,
		"/api/threads/{id}/fork": `{"through":"m-1"}`, "/api/threads/{id}/bring-back": `{"run":"r00000000000000000000000000000000"}`,
		"/api/threads/{id}/share": `{}`, "/api/threads/{id}/marks": `{"read":true}`, "/api/threads/{id}/approval": `{"mode":"ask"}`, "/api/threads/{id}/who-answers": `{"mode":"agent"}`, "/api/sessions/{id}/handoff": `{"agent":"helper"}`,
		"/api/projects/{name}/members": `{"version":1,"members":[{"who":"*","role":"member"}]}`, "/api/projects/{name}/move": `{"version":1,"parent":""}`,
		"/api/projects/{name}/limits": `{"period":"day","max_runs":1}`, "/api/projects/{name}/announcements": `{"subject":"Hi","text":"Hi."}`,
		"/api/memory/files/proposals/{id}": `{"scope":"project","decision":"discard"}`,
		"/api/eval-candidates/{id}/accept": `{"suite":"smoke","checks":[{"kind":"contains","value":"x"}]}`,
		"/api/corpora/{name}":              `{}`, "/api/corpora/{name}/members": `{"kind":"source","name":"handbook"}`,
		"/api/catalog/connectors/{name}/login": `{"ref":"op://People/svc-globex/x"}`,
		"/api/graph/nodes/{id}/owner":          `{"action":"confirm"}`,
		"/api/images/{id}":                     `{"warm":true}`,
		"/api/library/proposals/{id}/approve":  `{}`, "/api/library/proposals/{id}/decline": `{"reason":"No"}`,
		"/api/library/skills/{id}/versions/{version}/propose": `{}`,
	}
	for _, op := range legacyOps(c.spec) {
		params := pathParams(op.path)
		if !strings.HasPrefix(op.path, "/api/") || len(params) == 0 {
			continue
		}
		path := op.path
		for _, name := range params {
			v := cmp.Or(ids[name], "x")
			if r, has := real[op.path][name]; has {
				v = r
			}
			path = strings.ReplaceAll(path, "{"+name+"}", v)
		}
		if _, documents := op.schemas["404"]; documents {
			foreign := globex
			if strings.HasPrefix(op.path, "/api/connections/") || op.path == "/api/clients/{id}/check" || op.path == "/api/catalog/connectors/{name}/reconnect" {
				foreign = foreignPerson
			}
			body := valid[op.path]
			if op.path == "/api/model-providers/{name}" && op.method == http.MethodPatch {
				body = `{"enabled":false}`
			}
			c.call(foreign, op.method, op.path, path, body, http.StatusNotFound)
		}
		if refusesUnknownFields(op) {
			caller := acme
			if op.path == computersRoute || strings.HasPrefix(op.path, "/api/sessions/") || strings.HasPrefix(op.path, "/api/messages/") || op.path == "/api/alerts/{id}" || op.path == "/api/alerts/{id}/triage" {
				caller = sessionContract["token"]
			}
			if strings.HasPrefix(op.path, "/api/me/memory") || strings.HasPrefix(op.path, "/api/agent-setups/") || strings.HasSuffix(op.path, "/skill-draft") || strings.HasSuffix(op.path, "/decision-memory") {
				caller = auditAdmin
			}
			c.call(caller, op.method, op.path, path, `{"unknown_field":1}`, http.StatusBadRequest)
		}
	}

	c.call(acme, "DELETE", "/api/v1/artifacts/{id}", artifactPath, "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/artifacts/{id}", artifactPath, "", http.StatusNotFound)
	// A workspace's own model provider: set up, checked, in use, paused and removed.
	c.call(acme, "PUT", "/api/v1/model-providers/{name}", "/api/v1/model-providers/house", `{"kind":"openai","base_url":"http://127.0.0.1:9/v1"}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/model-providers/{name}/check", "/api/v1/model-providers/house/check", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/model-providers/{name}/native-tools", "/api/v1/model-providers/house/native-tools?model=gpt-5", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/model-providers/{name}/native-tools", "/api/v1/model-providers/house/native-tools", "", http.StatusBadRequest)
	c.call(acme, "GET", "/api/v1/model-providers/{name}/efforts", "/api/v1/model-providers/house/efforts?model=gpt-5", "", http.StatusOK)
	c.call(acme, "GET", "/api/v1/model-providers/{name}/efforts", "/api/v1/model-providers/house/efforts", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/model-providers/{name}/check", "/api/v1/model-providers/nowhere/check", "", http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/agents", "/api/v1/agents", `{"name":"house-agent","provider":"house","model":"llama3.2","system_prompt":"Answer."}`, http.StatusCreated)
	c.call(acme, "PATCH", "/api/v1/model-providers/{name}", "/api/v1/model-providers/house", `{"enabled":false}`, http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/model-providers/{name}", "/api/v1/model-providers/house", "", http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/model-providers/{name}", "/api/v1/model-providers/nowhere", "", http.StatusBadRequest)
	c.call(acme, "PUT", "/api/v1/model-providers/{name}", "/api/v1/model-providers/spare", `{"kind":"openai","base_url":"http://127.0.0.1:9/v1"}`, http.StatusOK)
	const providerPath = "/api/model-providers/{name}"
	const spare = "/api/model-providers/spare"
	c.call(acme, "PATCH", providerPath, spare, `{}`, http.StatusBadRequest)
	c.call(globex, "PATCH", providerPath, spare, `{"enabled":false}`, http.StatusNotFound)
	off := c.call(acme, "PATCH", providerPath, spare, `{"enabled":false}`, http.StatusOK)
	if off.field("disabled") != true || off.str("base_url") != "http://127.0.0.1:9/v1" {
		t.Fatalf("turning off spare did not keep its setup: %s", off.raw)
	}
	c.call(acme, "POST", "/api/v1/model-providers/{name}/check", spare+"/check", "", http.StatusBadRequest)
	on := c.call(acme, "PATCH", providerPath, spare, `{"enabled":true}`, http.StatusOK)
	if on.field("disabled") == true {
		t.Fatalf("spare was not turned back on: %s", on.raw)
	}
	c.call(acme, "DELETE", "/api/v1/model-providers/{name}", "/api/v1/model-providers/spare", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/clients/{id}", "/api/v1/clients/support", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/clients/{id}", "/api/v1/clients/support", "", http.StatusNotFound)
	// A reviewer accepts the candidate into a suite, or dismisses it. Either
	// way it leaves the queue.
	c.call(acme, "POST", "/api/v1/eval-candidates/{id}/accept", "/api/v1/eval-candidates/"+candidate+"/accept", `{"suite":"smoke","checks":[]}`, http.StatusBadRequest)
	c.call(acme, "POST", "/api/v1/eval-candidates/{id}/accept", "/api/v1/eval-candidates/"+candidate+"/accept", `{"suite":"smoke","checks":[{"kind":"contains","value":"hello"}]}`, http.StatusOK)
	c.call(acme, "POST", "/api/v1/eval-candidates/{id}/accept", "/api/v1/eval-candidates/"+candidate+"/accept", `{"suite":"smoke","checks":[{"kind":"contains","value":"hello"}]}`, http.StatusNotFound)
	rated := c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"Say it again"}`, http.StatusAccepted).str("id")
	c.settled(acme, rated)
	c.call(acme, "PUT", "/api/v1/runs/{id}/feedback", "/api/v1/runs/"+rated+"/feedback", `{"rating":"down","reason":"slow"}`, http.StatusOK)
	dismissed, _ := obj(sliceOf(c.call(acme, "GET", "/api/v1/eval-candidates", "/api/v1/eval-candidates?agent=helper", "", http.StatusOK).field("candidates"))[0])["id"].(string)
	c.call(acme, "DELETE", "/api/v1/eval-candidates/{id}", "/api/v1/eval-candidates/"+dismissed, "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/eval-candidates/{id}", "/api/v1/eval-candidates/"+dismissed, "", http.StatusNotFound)
	c.call(acme, "DELETE", "/api/v1/evals/{name}", "/api/v1/evals/smoke", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}", "/api/v1/corpora/policies?version=999999", "", http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}", "/api/v1/corpora/policies", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/corpora/{name}", "/api/v1/corpora/policies", "", http.StatusNotFound)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}/variants/{variant}", "/api/v1/knowledge/handbook/variants/lean", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}/documents/{id}", docPath, "", http.StatusNoContent)
	// A source a project names is not deleted from under it: Field names
	// handbook, so the delete is refused, naming Field, until Field drops it.
	if inUse := c.call(acme, "DELETE", "/api/v1/knowledge/{name}", "/api/v1/knowledge/handbook", "", http.StatusConflict); !strings.Contains(inUse.str("error"), "Field") {
		t.Errorf("the refusal does not name the project that names the source: %s", inUse.raw)
	}
	fieldKnows := c.call(acme, "GET", know, "/api/projects/Field/knowledge", "", http.StatusOK)
	c.call(acme, "PUT", know, "/api/projects/Field/knowledge", fmt.Sprintf(`{"version":%d,"knowledge":[]}`, version(fieldKnows)), http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/knowledge/{name}", "/api/v1/knowledge/handbook", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/alert-rules/{name}", "/api/v1/alert-rules/any", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/schedules/{name}", "/api/v1/schedules/nightly", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/schedules/{name}", "/api/v1/schedules/nightly", "", http.StatusNotFound)
	// A project is deleted once nothing points at it: its limit goes first,
	// and a delete never drops a limit itself. The app connection files its
	// conversations in Launch, so it moves its home out first.
	if inUse := c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Launch", "", http.StatusConflict); !strings.Contains(inUse.str("error"), "its limits") || !strings.Contains(inUse.str("error"), "the connection app") {
		t.Errorf("the refusal does not name what points at the project: %s", inUse.raw)
	}
	c.call(acme, "DELETE", "/api/v1/policies", "/api/v1/policies?kind=project&name=Launch", "", http.StatusNoContent)
	if inUse := c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Launch", "", http.StatusConflict); !strings.Contains(inUse.str("error"), "the connection app, which files its conversations there (change its home first)") {
		t.Errorf("the refusal does not name the connection homed in the project: %s", inUse.raw)
	}
	c.call(acme, "PUT", "/api/v1/clients/{id}", "/api/v1/clients/app", strings.Replace(homed, `"home":{"project":"Launch"},`, "", 1), http.StatusOK)
	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Launch", "", http.StatusNoContent)
	c.call(acme, "DELETE", "/api/v1/projects/{name}", "/api/v1/projects/Launch", "", http.StatusNotFound)
	// Its conversations are read, not continued.
	c.call(acme, "POST", "/api/v1/runs", "/api/v1/runs", `{"agent":"helper","text":"more","after":"`+inLaunch+`"}`, http.StatusConflict)
	c.call(acme, "DELETE", "/api/v1/agents/{name}/memory/{id}", "/api/v1/agents/ghost/memory/m1", "", http.StatusNotFound)

	// Every status code the contract documents was answered at least once,
	// or is listed in unexercised with the reason it is not.
	for key, op := range c.spec.ops {
		if !strings.HasPrefix(op.path, "/api/") || op.path == "/api/v1/events" {
			continue
		}
		perm, _ := op.raw["x-permission"].(string)
		for code := range op.schemas {
			switch {
			case c.seen[key+" "+code], unexercised[key+" "+code] != "":
			case code == "401":
				// TestSpecPermissionsAreTheOnesTheServerEnforces sends every
				// operation without a credential.
			case code == "403" && perm != permAuthenticated:
				// The same test sends every operation with no permissions.
			case code == "413", code == "500":
				// Shared by every operation: a body over the cap, and a
				// failure on the server's side. Neither is per route.
			default:
				t.Errorf("%s documents %s and no test produced it. Exercise it, remove it, or list it in unexercised", key, code)
			}
		}
	}

	// Every JSON operation in the contract answered with its success status
	// at least once above. An operation added to the spec has to be added
	// here before this passes.
	for key, op := range c.spec.ops {
		if !strings.HasPrefix(op.path, "/api/") || op.path == "/api/v1/events" {
			continue
		}
		if _, upgrade := op.schemas["101"]; upgrade {
			// A WebSocket succeeds by upgrading, which TestLiveVoiceHearsPostsAndSpeaksTheAnswer checks.
			continue
		}
		ok := false
		for code := range op.schemas {
			if strings.HasPrefix(code, "2") && c.seen[key+" "+code] {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%s was never checked against a real success response", key)
		}
	}
}

// unexercised lists documented status codes no test produces, each with why
// it is documented anyway. Keep it short: an entry is a code the server can
// send that is hard to provoke in a test, never a guess.
var unexercised = map[string]string{
	"PUT /api/v1/me/app-state 429":                                    "a new key in a group of 1000 records, covered by TestAProgramsAppStateIsBounded",
	"POST /api/v1/library/skills/{id}/versions/{version}/propose 429": "a project holds at most 3 open proposals and a workspace 50; TestProposalsAreCappedPerProject in pkg/library fills the cap",
	"POST /api/v1/files/shares 409":                                   "an opaque share ID collided during its atomic creation",
	"DELETE /api/v1/files/shares/{id} 409":                            "concurrent revocation lost the write after reading the grant",
	"PUT /api/v1/clients/{id}/repositories/{owner}/{repo} 429":        "a client's settings past its 1000th repository, covered by TestSettingsAreBounded in pkg/reposettings",
	"POST /api/v1/agents/{name}/slack-app 404":                        "an agent that does not exist, the same seenAgent and catalog read the GET covers",
	"PUT /api/v1/agents/{name}/home 409":                              "a home is refused only while the agent's default skills would not fit it; the guard is in platform.homeUsers",
	"POST /api/v1/sessions/{id}/messages 503":                         "a sandbox that cannot start an instance for a command, the same postCommand path POST /api/sessions answers 503 from (exerciseBangCommandContract)",
	"POST /api/v1/sessions 409":                                       "governed admission to a deleted project uses the same path tested by POST /api/runs deleted-project response",
	"POST /api/v1/sessions 200":                                       "a chat surface's reply landing in its existing root, covered by TestAChatServiceFindsOrStartsASlackThreadsRootSession",
	"POST /api/v1/messages/{id}/children 409":                         "a full or moved conversation, the same PostMessage path POST /api/sessions/{id}/messages takes",
	"POST /api/v1/messages/{id}/feedback 409":                         "rating an unfinished run, the same putFeedback path the legacy feedback route exercises",
	"POST /api/v1/messages 409":                                       "a place nobody answers (no entry agent, no client default, no mention), covered by TestAPlaceNobodyAnswersIsRefusedSayingWhy",
	"POST /api/v1/sessions/{id}/messages 409":                         "deleted-project admission uses the same PostMessage path tested by thread/run responses",
	"POST /api/v1/sessions/{id}/participants 409":                     "concurrent participant changes fail thread version CAS covered by participant race tests",
	"POST /api/v1/sessions/{id}/handoff 403":                          "someone in the session who did not start it, covered by TestASessionIsHandedToAnotherAgent",
	"POST /api/v1/sessions/{id}/handoff 409":                          "a handoff at a stale version fails the thread's CAS, covered by TestASessionIsHandedOffOnlyByHandOffAndTheTranscriptSaysSo",
	"PUT /api/v1/sessions/{id}/who-answers 403":                       "someone who may not post in the conversation, covered by TestWhoAnswersASessionsUntaggedMessages",
	"POST /api/v1/sessions/{id}/alerts 409":                           "random alert identity collision fails CreateSession CAS; callers cannot supply the ID",
	"POST /api/v1/alerts/{id}/review 400":                             "a review session whose key another source alert holds, the same StartSession check POST /api/sessions makes",
	"POST /api/v1/alerts/{id}/review 409":                             "deleted-project admission, the same StartSession path POST /api/sessions takes",
	"PUT /api/v1/sessions/{id}/messages/{mid}/feedback 409":           "same putFeedback handler unfinished-run409 is exercised via legacy feedback route",

	// Voice mode's refusals, each covered by its own test in voice_session_test.go.
	"POST /api/v1/sessions/{id}/voice/transcriptions 402": "a spend limit reached, covered by TestVoiceModeStopsAtTheSpendLimit",
	"POST /api/v1/sessions/{id}/voice/speech 402":         "a spend limit reached, covered by TestVoiceModeStopsAtTheSpendLimit",
	"POST /api/v1/sessions/{id}/voice/transcriptions 413": "a recording over the body cap, the same MaxBytesReader TestTheConsoleTranscribesARecording covers",
	"POST /api/v1/sessions/{id}/voice/transcriptions 422": "no words heard, covered by TestVoiceModeHearsAndSpeaksInASession",
	"POST /api/v1/sessions/{id}/voice/transcriptions 503": "a provider that fails, covered by TestVoiceModeHearsAndSpeaksInASession",
	"POST /api/v1/sessions/{id}/voice/speech 503":         "a provider that fails, covered by TestVoiceModeHearsAndSpeaksInASession",
	"POST /api/v1/runs/{id}/speech 402":                   "a spend limit reached, the same check TestVoiceModeStopsAtTheSpendLimit covers",
	"POST /api/v1/runs/{id}/speech 422":                   "an answer with no words, covered by TestAFinishedAnswerIsOneClip",
	"POST /api/v1/runs/{id}/speech 503":                   "a provider that fails, covered by TestAFinishedAnswerIsOneClip",

	// Live voice and computer WebSockets are exercised with their own clients.
	"GET /api/v1/sessions/{id}/computers/{computer}/connect 101": "the authenticated upgrade checked in TestComputerSocketStopsWithLease",
	"GET /api/v1/sessions/{id}/computers/{computer}/connect 409": "an image or isolation policy revoked while the lease still exists",
	"GET /api/v1/sessions/{id}/computers/{computer}/connect 429": "the concurrent WebSocket bound covered by TestComputerStreamLimit",
	"GET /api/v1/sessions/{id}/voice/live 101":                   "the upgrade, covered by TestLiveVoiceHearsPostsAndSpeaksTheAnswer",
	"GET /api/v1/sessions/{id}/voice/live 204":                   "asked without an upgrade when it would open, covered by TestLiveVoiceHearsPostsAndSpeaksTheAnswer",
	"GET /api/v1/sessions/{id}/voice/live 409":                   "no realtime provider, covered by TestLiveVoiceIsRefusedWhereItMayNotOpen",
	"GET /api/v1/sessions/{id}/voice/live 429":                   "the workspace's live conversations at their bound, covered by TestLiveVoiceIsRefusedWhereItMayNotOpen",
	"GET /api/v1/sessions/{id}/voice/live 402":                   "a spend limit reached, the same speechAllowed check TestVoiceModeStopsAtTheSpendLimit covers",
	"GET /api/v1/sessions/{id}/voice/live 503":                   "a provider that refuses the connection, covered by TestLiveVoiceSaysAProviderDidNotAnswer",

	"POST /api/v1/voice/transcriptions 404":            "a deployment with speech left out, covered by TestWithoutSpeechTheConsoleHasNoVoiceNotes",
	"POST /api/v1/catalog/connectors/{name}/crawl 409": "a crawl asked for while another of the same connector runs; the guard is in platform.crawl",
	"POST /api/v1/corpora/{name}/ontology/infer 409":   "the corpus changed between its owner check and the write; the store's version check, covered in pkg/corpora",
	"POST /api/v1/corpora/{name}/ontology/accept 409":  "the corpus changed between its owner check and the write; the store's version check, covered in pkg/corpora",
	"POST /api/v1/corpora/{name}/ontology/discard 409": "the corpus changed between its owner check and the write; the store's version check, covered in pkg/corpora",
	"POST /api/v1/graph/nodes/{id}/owner 429":          "MaxDecisions owner decisions per workspace, a bound in pkg/graph",
	"POST /api/v1/corpora 429":                         "MaxCorpora per workspace, covered by TestTwoProcessesAgreeOnCorpora in pkg/corpora",
	// The atomic source configuration race is covered by TestPromotionGuardAndProvenanceSurviveRestart.
	"POST /api/v1/artifacts/{id}/promote-knowledge 409":         "source audience changed concurrently",
	"POST /api/v1/projects/{name}/fork 429":                     "bounded private operation-plan capacity, covered by projectforks store tests",
	"POST /api/v1/sessions/{id}/forks 429":                      "bounded workspace or project thread cap, covered by thread store tests",
	"POST /api/v1/knowledge/{name}/documents/{id}/continue 429": "bounded workspace or project thread cap, the same Threads.Create the fork route reaches",
	"POST /api/v1/sessions/{id}/bring-back 429":                 "bounded per-person posting rate and thread message cap, covered by platform and thread store tests",
	"POST /api/v1/source-link-rules 409":                        "opaque random ID collision is rejected by store CAS; platform never accepts a caller ID",
	"PUT /api/v1/source-link-rules/{id} 409":                    "authorization snapshot CAS or immutable disabled fork copy; exercised in source-link store tests",
	"DELETE /api/v1/source-link-rules/{id} 409":                 "concurrent rule change is rejected by store snapshot test",

	"PUT /api/v1/knowledge/{name}/attachment 429": "bounded relation store refuses new attachments at10000 records; cap exercised in source-link suggestion store tests",

	"POST /api/v1/knowledge/{name}/documents 409": "source scope can change between authorization and insertion; atomic rejection is exercised by pkg/knowledge promotion and scope tests",
	"POST /api/v1/knowledge/{name}/imports 409":   "source scope can change between authorization and insertion, as for an ordinary add; the store's guard is the one AddForScope uses",
	// A workspace holds at most 1,000 call policies, one per agent. Making
	// that many agents here would only test a counter, which
	// pkg/callpolicy's tests do.
	"PUT /api/v1/agents/{name}/call-policy 429": "call policy cap",
	// The runtime here always has a bus to subscribe to and a ledger to
	// record in, so it can always carry a stop. TestAStopTheRuntimeCannotCarryIsA503
	// answers 503 from a server whose runtime cannot.
	"POST /api/v1/runs/{id}/stop 503": "stop unavailable",
	// A client the server's configuration owns cannot be changed through the
	// API. Making one needs HUMAGEN_SLACK_* in the environment, which
	// pkg/clients and internal/platform test.
	"PUT /api/v1/clients/{id} 409":    "managed client",
	"DELETE /api/v1/clients/{id} 409": "managed client",
	// Busy: a second start while the first eval is still running. Its timing
	// depends on the offline provider's speed, so a test would be flaky.
	"POST /api/v1/evals/{name}/run 409": "suite already running",
	// retry needs a failed turn a person asked, and the offline provider
	// never fails, so no test can raise one here.
	"POST /api/v1/inbox/{id}/parts/{part}/resolve 429": "retry refused by a limit",
	"POST /api/v1/inbox/{id}/parts/{part}/resolve 402": "retry refused by a limit",
	"POST /api/v1/inbox/{id}/parts/{part}/resolve 409": "retry of a turn whose project was deleted",
	// A workspace remembers at most 1,000 deleted names. Filling that with
	// names that all still hold conversations takes 2,000 calls and a
	// conversation each, and would only test a counter, which pkg/projects'
	// tests do.
	"DELETE /api/v1/projects/{name} 429": "tombstone cap",
	// A workspace holds at most 10,000 threads. Changing a conversation
	// from before threads writes its record, which that cap can refuse;
	// filling it here would only test a counter, which pkg/threads' tests do.
	"PATCH /api/v1/sessions/{id} 429":              "thread cap",
	"PATCH /api/v1/sessions/{id}/participants 429": "thread cap",
	// Sharing into another project counts the thread there, against the
	// 2,000 a project holds; pkg/threads' tests fill nothing so large.
	"POST /api/v1/sessions/{id}/share 429": "thread cap",
	// A spend refusal is the same answer through every route that starts a
	// run. createRun's 402 is exercised; a schedule's run now goes through
	// the same admission.
	"POST /api/v1/schedules/{name}/run 402": "spend refusal, exercised through createRun",
	// A person holds one credential per provider and at most 64, and a
	// workspace lists at most 64 providers that take one. pkg/credentials
	// tests the cap.
	"PUT /api/v1/me/credentials/{provider} 429": "credential cap",
}

// The event stream is server-sent events. Each message's data is validated
// against the union the spec gives the stream, data and all.
func TestEventStreamMatchesTheSpec(t *testing.T) {
	f := newFixture(t)
	s := loadSpec(t)
	runEvent, notice, posted := s.component(t, "RunEvent"), s.component(t, "InboxNotice"), s.component(t, "ThreadNotice")
	tok := f.machine(t, "acme", everything...)
	f.do(t, nil, "POST", "/api/agents", tok, helperSpec)
	f.do(t, nil, "POST", "/api/projects", tok, `{"name":"Launch"}`)
	f.do(t, nil, "PUT", "/api/policies", tok, `{"scope":{"kind":"project","name":"Launch"},"period":"day","max_runs":1}`)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}

	// One run that completes, then one a limit refuses, which raises an
	// inbox message and so a notice on the same stream.
	body := `{"agent":"helper","text":"Say hello","project":"Launch"}`
	_, run := f.do(t, nil, "POST", "/api/runs", tok, body)
	if res, _ := f.do(t, nil, "POST", "/api/runs", tok, body); res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("the second run = %d, want 429", res.StatusCode)
	}

	// A person's message in a thread is a notice on the stream too.
	if res, out := f.do(t, nil, "POST", "/api/threads", f.person(t, "acme", "00u-ana", "Ana", "humagen-admins"), `{"visibility":"shared","text":"hello room","post_only":true}`); res.StatusCode != http.StatusCreated {
		t.Fatalf("starting a thread = %d %v", res.StatusCode, out)
	}

	types, notices, posts, name := map[string]int{}, 0, 0, ""
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() && (types[event.TypeCompleted] == 0 || notices == 0 || posts == 0) {
		line := sc.Text()
		if v, isName := strings.CutPrefix(line, "event: "); isName {
			name = v
			continue
		}
		data, isData := strings.CutPrefix(line, "data: ")
		if !isData {
			if line == "" {
				name = ""
			} else if !strings.HasPrefix(line, ":") {
				t.Errorf("the stream sent a line the spec does not describe: %q", line)
			}
			continue
		}
		value, err := jsonschema.UnmarshalJSON(strings.NewReader(data))
		if err != nil {
			t.Fatalf("data is not JSON: %q", data)
		}
		switch name {
		case "":
			if err := runEvent.Validate(value); err != nil {
				t.Errorf("an event does not match RunEvent:\n%v\ndata: %s", err, data)
			}
			if obj(value)["run"] == run["id"] {
				types[obj(value)["type"].(string)]++
			}
		case "inbox":
			if err := notice.Validate(value); err != nil {
				t.Errorf("a notice does not match InboxNotice:\n%v\ndata: %s", err, data)
			}
			notices++
		case "thread":
			if err := posted.Validate(value); err != nil {
				t.Errorf("a notice does not match ThreadNotice:\n%v\ndata: %s", err, data)
			}
			posts++
		default:
			t.Errorf("the stream sent an event named %q, which the spec does not describe", name)
		}
	}
	for _, want := range []string{event.TypeAccepted, event.TypeStarted, event.TypeText, event.TypeCompleted, event.TypeUsageCall} {
		if types[want] == 0 {
			t.Errorf("the run's stream had no %s: %v", want, types)
		}
	}
	if notices == 0 {
		t.Error("the stream carried no inbox notice")
	}
	if posts == 0 {
		t.Error("the stream carried no thread notice")
	}
}

// The test's copy of the spec refuses properties a schema does not name, at
// every level and through allOf, so a key added to a handler's map or inline
// struct fails TestResponsesMatchTheSpec.
func TestClosedSchemasRejectUnknownProperties(t *testing.T) {
	s := loadSpec(t)
	me := s.ops["GET /api/v1/me"].schemas["200"]
	good := map[string]any{"principal": map[string]any{"subject": "a", "tenant": "t", "kind": "user"}, "permissions": nil, "first_admin": false}
	if err := me.Validate(good); err != nil {
		t.Fatalf("a valid answer is refused: %v", err)
	}
	for name, bad := range map[string]map[string]any{
		"at the top":   {"principal": good["principal"], "permissions": nil, "first_admin": false, "secret": "x"},
		"in an object": {"principal": map[string]any{"subject": "a", "tenant": "t", "kind": "user", "token": "x"}, "permissions": nil, "first_admin": false},
	} {
		if me.Validate(bad) == nil {
			t.Errorf("an unknown property %s is accepted", name)
		}
	}
	runEvent := s.component(t, "RunEvent")
	base := map[string]any{"id": "e1", "source": "humagen:t", "type": event.TypeText, "channel": "humagen://t", "time": "2026-01-01T00:00:00Z", "hops": json.Number("0"),
		"tenant": "t", "run": "r", "seq": json.Number("1"), "agent": "a", "data": map[string]any{"text": "hi"}}
	if err := runEvent.Validate(base); err != nil {
		t.Fatalf("a valid event is refused: %v", err)
	}
	base["extra"] = true
	if runEvent.Validate(base) == nil {
		t.Error("an unknown property on an allOf variant is accepted")
	}
	delete(base, "extra")
	base["data"] = map[string]any{"text": "hi", "extra": true}
	if runEvent.Validate(base) == nil {
		t.Error("an unknown property in an event's data is accepted")
	}
	// A type outside the catalog is an UnknownEvent, and a known one never is.
	unknown := s.component(t, "UnknownEvent")
	base["type"] = "run.delta.audio.v1"
	if err := unknown.Validate(base); err != nil {
		t.Errorf("an unknown type is refused as an UnknownEvent: %v", err)
	}
	if runEvent.Validate(base) == nil {
		t.Error("an unknown type is accepted as a RunEvent")
	}
	base["type"] = event.TypeText
	if unknown.Validate(base) == nil {
		t.Error("a known type is accepted as an UnknownEvent")
	}
}

// contractWarehouse is a connector kind that lists one table, or fails.
type contractWarehouse struct{ fail bool }

func (w contractWarehouse) Crawl(context.Context) ([]catalog.Entry, error) {
	if w.fail {
		return nil, errors.New("warehouse unreachable")
	}
	rows := int64(12)
	return []catalog.Entry{{System: "bigquery", Kind: "table", Path: "acme.billing.churn_monthly", Description: "Customers lost each month",
		Schema: []catalog.Column{{Name: "region", Type: "STRING", Mode: "NULLABLE"}}, Stats: catalog.Stats{Rows: &rows}}}, nil
}

func (contractWarehouse) Query(context.Context, string) (catalog.Result, error) {
	return catalog.Result{}, nil
}

// contractSpeech hears every recording as words, except one that ends in
// silence or reaches a provider that is offline.
type contractSpeech struct{}

func (contractSpeech) Transcribe(_ context.Context, audio io.Reader, _ string) (string, string, error) {
	b, err := io.ReadAll(audio)
	switch {
	case err != nil:
		return "", "", err
	case bytes.HasSuffix(b, []byte("silence")):
		return "", "", speech.ErrEmpty
	case bytes.HasSuffix(b, []byte("offline")):
		return "", "", speech.ErrUnavailable
	}
	return "Ship it on Friday.", "english", nil
}

// exerciseImagesContract adds, changes and removes a workspace's own image
// on a deployment that allows them, recording what it saw with c's, and
// asks for one on c's own deployment, which allows none.
func exerciseImagesContract(t *testing.T, c *contract) {
	t.Helper()
	c.call(c.f.person(t, "acme", "ivy", "Ivy", "humagen-admins"), "POST", "/api/v1/images", "/api/v1/images", `{"name":"Agent","ref":"ghcr.io/acme/agent:1"}`, http.StatusConflict)
	f, owner, _ := imagesFixture(t)
	on := &contract{t: t, f: f, spec: c.spec, seen: c.seen}
	img := on.call(owner, "POST", "/api/images", "/api/images", `{"name":"Agent","ref":"ghcr.io/acme/agent:1","credential":"bot:token"}`, http.StatusCreated)
	body, _ := img.body.(map[string]any)
	id, _ := body["id"].(string)
	settled(t, f, owner, id)
	on.call(owner, "POST", "/api/images", "/api/images", `{"name":"agent","ref":"ghcr.io/acme/other:1"}`, http.StatusConflict)
	on.call(owner, "POST", "/api/images", "/api/images", `{"name":"Other","ref":"ghcr.io/acme/other:1"}`, http.StatusCreated)
	on.call(owner, "GET", "/api/images", "/api/images", "", http.StatusOK)
	on.call(owner, "PATCH", "/api/images/{id}", "/api/images/"+id, `{"name":"other"}`, http.StatusConflict)
	on.call(owner, "PATCH", "/api/images/{id}", "/api/images/"+id, `{"warm":true}`, http.StatusOK)
	on.call(owner, "DELETE", "/api/images/{id}", "/api/images/"+id, "", http.StatusNoContent)
}
