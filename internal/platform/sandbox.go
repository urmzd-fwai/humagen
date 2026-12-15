package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
	"github.com/urmzd/humagen-sdk/orchestration/event"
	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/runtime"

	"github.com/urmzd/humagen/internal/textindex"
	"github.com/urmzd/humagen/pkg/alerts"
	"github.com/urmzd/humagen/pkg/artifacts"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/drive"
	"github.com/urmzd/humagen/pkg/locks"
	"github.com/urmzd/humagen/pkg/nativefiles"
	"github.com/urmzd/humagen/pkg/policy"
	"github.com/urmzd/humagen/pkg/projects"
	"github.com/urmzd/humagen/pkg/runs"
)

// Files an agent makes.
//
// A conversation has a scratch directory. An agent that is given the file
// tools reads and writes there and nowhere else, and what it writes is nobody's
// but the conversation's until it is published. Publishing copies one file into
// storage, where it gets a version, a hash and a place on the storage page.
//
// The directory belongs to the conversation, not the run, so a follow-up turn
// can keep working on what the last one wrote. It is removed when nothing has
// touched it for SandboxRetention.
//
// The directory is opened as an os.Root. A path a model supplies cannot leave
// it: not with "..", not with an absolute path, and not through a symbolic
// link, whoever made the link.

// The tools an agent is given by naming them in its spec.
const (
	ToolFileWrite = "file_write"
	ToolFileRead  = "file_read"
	ToolFileList  = "file_list"
	ToolPublish   = "publish_artifact"
	ToolOutcome   = "record_outcome"
)

// FileTools lists the names an agent's spec may grant.
func FileTools() []string {
	return []string{ToolFileWrite, ToolFileRead, ToolFileList, ToolPublish, ToolOutcome}
}

// Bounds on a conversation's scratch directory.
const (
	// MaxFileBytes is the largest file an agent may write or publish.
	MaxFileBytes = drive.MaxWorkingFileBytes
	// MaxSandboxFiles is how many files one conversation may hold.
	MaxSandboxFiles = drive.MaxWorkingFiles
	// MaxSandboxBytes is how much one conversation may hold in all.
	MaxSandboxBytes = drive.MaxWorkingBytes
	// SandboxRetention is how long an untouched scratch directory is kept.
	SandboxRetention = 7 * 24 * time.Hour
	// previewChars is how much of a text file is kept as its preview.
	previewChars = 600
)

// ErrSandbox reports a file request the sandbox refuses.
var ErrSandbox = errors.New("platform: sandbox")

// ErrStorage reports a publish that would pass a storage limit.
var ErrStorage = errors.New("platform: storage limit reached")

// dirName turns a tenant or a conversation id into a directory name. The id is
// hashed, so nothing in it can be a path.
func dirName(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:16])
}

func (p *Platform) sandboxDir(tenant, thread string) string {
	return filepath.Join(p.dir, "sandboxes", dirName(tenant), dirName(thread))
}

// openSandbox opens a conversation's scratch directory, creating it if needed.
func (p *Platform) openSandbox(tenant, thread string) (*os.Root, error) {
	dir := p.sandboxDir(tenant, thread)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("platform: sandbox: %w", err)
	}
	// Touching it is what keeps it past the retention sweep.
	now := p.now()
	_ = os.Chtimes(dir, now, now)
	return os.OpenRoot(dir)
}

// cleanPath checks a path a model supplied. os.Root would refuse an escape by
// itself; this says why, in words the model can act on.
func cleanPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case raw == "":
		return "", fmt.Errorf("%w: a path is required", ErrSandbox)
	case strings.ContainsRune(raw, 0) || strings.Contains(raw, `\`):
		return "", fmt.Errorf("%w: %q is not a usable path", ErrSandbox, raw)
	case path.IsAbs(raw) || filepath.IsAbs(raw):
		return "", fmt.Errorf("%w: use a path relative to your working directory, not %q", ErrSandbox, raw)
	}
	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("%w: %q is outside your working directory", ErrSandbox, raw)
	}
	if len(clean) > drive.MaxWorkingPathBytes {
		return "", fmt.Errorf("%w: that path is too long", ErrSandbox)
	}
	return clean, nil
}

type sandboxFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// listSandbox returns the regular files in a working directory. Links are
// not followed and not listed.
func listSandbox(ctx context.Context, area fileArea) ([]sandboxFile, int64, error) {
	files, err := area.list(ctx)
	var total int64
	for _, f := range files {
		total += f.Size
	}
	return files, total, err
}

func writeSandbox(ctx context.Context, area fileArea, name, content string) (sandboxFile, error) {
	clean, err := cleanPath(name)
	if err != nil {
		return sandboxFile{}, err
	}
	if len(content) > MaxFileBytes {
		return sandboxFile{}, fmt.Errorf("%w: a file is at most %d bytes, and this is %d", ErrSandbox, MaxFileBytes, len(content))
	}
	if _, own := area.(workdirArea); own {
		// The person's own directory: what a conversation holds does not
		// bound it.
		if err := area.write(ctx, clean, content); err != nil {
			return sandboxFile{}, err
		}
		return sandboxFile{Path: clean, Size: int64(len(content))}, nil
	}
	files, total, err := listSandbox(ctx, area)
	if err != nil {
		return sandboxFile{}, fmt.Errorf("platform: sandbox: %w", err)
	}
	var replacing int64 = -1
	for _, f := range files {
		if f.Path == clean {
			replacing = f.Size
		}
	}
	if replacing < 0 && len(files) >= MaxSandboxFiles {
		return sandboxFile{}, fmt.Errorf("%w: this conversation already holds %d files, the most allowed", ErrSandbox, len(files))
	}
	if total-max(replacing, 0)+int64(len(content)) > MaxSandboxBytes {
		return sandboxFile{}, fmt.Errorf("%w: this conversation may hold %d bytes in all", ErrSandbox, MaxSandboxBytes)
	}
	if err := area.write(ctx, clean, content); err != nil {
		return sandboxFile{}, err
	}
	return sandboxFile{Path: clean, Size: int64(len(content))}, nil
}

func readSandbox(ctx context.Context, area fileArea, name string) ([]byte, string, error) {
	clean, err := cleanPath(name)
	if err != nil {
		return nil, "", err
	}
	b, err := area.read(ctx, clean)
	if err != nil {
		return nil, "", err
	}
	return b, clean, nil
}

// fileArea is a working directory the file tools read and write: a
// conversation's scratch directory on this host (rootArea), or the work
// directory of a run's isolated instance (workArea). The bounds and the
// path rules are the callers'; an area refuses what it cannot hold safely.
type fileArea interface {
	// list returns the regular files, with their sizes.
	list(ctx context.Context) ([]sandboxFile, error)
	// read returns a regular file of at most MaxFileBytes.
	read(ctx context.Context, clean string) ([]byte, error)
	// write replaces a file, refusing to write through a link.
	write(ctx context.Context, clean, content string) error
	close() error
}

// rootArea is a directory on this host, opened as an os.Root.
type rootArea struct{ root *os.Root }

func (a rootArea) close() error { return a.root.Close() }

func (a rootArea) list(context.Context) ([]sandboxFile, error) {
	var files []sandboxFile
	err := fs.WalkDir(a.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, sandboxFile{Path: p, Size: info.Size()})
		return nil
	})
	return files, err
}

func (a rootArea) read(_ context.Context, clean string) ([]byte, error) {
	st, err := a.root.Lstat(clean)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: there is no file at %q", ErrSandbox, clean)
	}
	if st.Size() > MaxFileBytes {
		return nil, fmt.Errorf("%w: %q is larger than %d bytes", ErrSandbox, clean, MaxFileBytes)
	}
	b, err := a.root.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("%w: there is no file at %q", ErrSandbox, clean)
	}
	return b, nil
}

func (a rootArea) write(_ context.Context, clean, content string) error {
	// A link where the file would go is refused rather than written through.
	if st, err := a.root.Lstat(clean); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a file that can be written", ErrSandbox, clean)
	}
	if dir := path.Dir(clean); dir != "." {
		if err := a.root.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("%w: %q cannot be created there", ErrSandbox, clean)
		}
	}
	if err := a.root.WriteFile(clean, []byte(content), 0o600); err != nil {
		return fmt.Errorf("%w: %q cannot be written", ErrSandbox, clean)
	}
	return nil
}

func (a rootArea) remove(_ context.Context, clean string) error { return a.root.Remove(clean) }

// textTypes are what a text file is called by its extension. The bytes decide
// whether a file is text at all; the name only says which kind of text.
var textTypes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown", ".csv": "text/csv", ".tsv": "text/tab-separated-values",
	".json": "application/json", ".html": "text/html", ".htm": "text/html", ".svg": "image/svg+xml",
	".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml", ".txt": "text/plain",
}

// sniff says what bytes are. A name never makes binary content into text or
// text into something a browser would run as another type.
func sniff(name string, b []byte) string {
	if mime := nativefiles.MIME(name, b); mime != "" {
		return mime
	}
	found, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if strings.HasPrefix(found, "text/") && utf8.Valid(b) {
		if t, ok := textTypes[strings.ToLower(path.Ext(name))]; ok {
			return t
		}
		return "text/plain"
	}
	return found
}

func isText(mime string) bool {
	return strings.HasPrefix(mime, "text/") || slices.Contains([]string{"application/json", "application/xml", "application/yaml", "image/svg+xml"}, mime)
}

// kindOf picks a kind from what the bytes are, for a publish that names none.
func kindOf(mime, name string) artifacts.Kind {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case strings.Contains(mime, "wordprocessingml.document") || mime == "application/vnd.oasis.opendocument.text":
		return artifacts.Document
	case strings.Contains(mime, "presentationml.presentation") || mime == "application/vnd.oasis.opendocument.presentation":
		return artifacts.Presentation
	case strings.Contains(mime, "spreadsheetml.sheet") || mime == "application/vnd.oasis.opendocument.spreadsheet":
		return artifacts.Spreadsheet
	case mime == "application/pdf":
		return artifacts.PDF
	case mime == "text/html":
		return artifacts.HTML
	case strings.HasPrefix(mime, "image/"):
		return artifacts.Image
	case mime == "text/csv" || mime == "text/tab-separated-values":
		return artifacts.Spreadsheet
	case mime == "application/json" || mime == "application/xml" || mime == "application/yaml":
		return artifacts.Data
	case mime == "application/zip" || mime == "application/x-gzip":
		return artifacts.Archive
	case mime == "text/markdown" || ext == ".txt" || ext == "":
		return artifacts.Document
	case isText(mime):
		return artifacts.Code
	}
	return artifacts.Data
}

// PutFile writes a file into a conversation's sandbox, under the same bounds
// an agent's own writes are held to.
func (p *Platform) PutFile(tenant, thread, name, content string) error {
	if p.sharedWorkingFiles() {
		ctx := context.Background()
		area, err := p.workingTreeArea(ctx, tenant, thread)
		if err != nil {
			return err
		}
		_, err = writeSandbox(ctx, area, name, content)
		return err
	}
	defer p.workspaceLock(tenant, thread)()
	root, err := p.openSandbox(tenant, thread)
	if err != nil {
		return err
	}
	area := rootArea{root}
	defer func() { _ = area.close() }()
	_, err = writeSandbox(context.Background(), area, name, content)
	return err
}

// Publication is a request to publish one file from a conversation's sandbox.
type Publication struct {
	Tenant, Thread, Run, Agent, Project string
	// By is who published: an agent's name for a tool call.
	By          string
	Path        string
	Title       string
	Kind        string
	Description string
	// After, when set, is the version this one follows: the publish is
	// refused with artifacts.ErrStale unless it is still its file's latest.
	After string
	// To, when set, is the one person the inbox notice is addressed to.
	// It changes who is told, never who may read the file.
	To string
	// saveIdentity is set only by SaveArtifact after source authorization.
	saveIdentity string
}

// Publish copies a file out of a conversation's sandbox into storage.
func (p *Platform) Publish(ctx context.Context, pub Publication) (artifacts.Artifact, error) {
	if p.sharedWorkingFiles() {
		area, err := p.workingTreeArea(ctx, pub.Tenant, pub.Thread)
		if err != nil {
			return artifacts.Artifact{}, err
		}
		return p.publishFrom(ctx, area, pub)
	}
	// The file is read under the conversation's lock; storing it is not.
	b, clean, err := p.readScratch(ctx, pub.Tenant, pub.Thread, pub.Path)
	if err != nil {
		return artifacts.Artifact{}, err
	}
	return p.publishFrom(ctx, memArea{name: clean, data: b}, pub)
}

// readScratch reads one file of a conversation's scratch directory on this
// host, under the conversation's lock.
func (p *Platform) readScratch(ctx context.Context, tenant, thread, name string) ([]byte, string, error) {
	defer p.workspaceLock(tenant, thread)()
	root, err := p.openSandbox(tenant, thread)
	if err != nil {
		return nil, "", err
	}
	area := rootArea{root}
	defer func() { _ = area.close() }()
	return readSandbox(ctx, area, name)
}

// titled gives a heading the extension of the file it was published from. The
// title is the name a download is saved under and the name a file's type is
// read from, so a title a model wrote as a heading ("Launch plan" for
// plan.docx) would otherwise store a document as an archive that nothing can
// open.
//
// A title that already ends as the file does is left alone, and so is one
// with an extension of its own: the bytes, not the name, still decide what
// the file is stored as. office says the file is an Office document, whose
// type is read from its name alone: its extension is kept under any heading,
// one that ends in a dotted word ("Guide to ASP.NET") included.
func titled(title, file string, office bool) string {
	title = strings.TrimSpace(title)
	ext := extensionOf(file)
	if title == "" || ext == "" || strings.EqualFold(path.Ext(title), ext) {
		return title
	}
	if !office && extensionOf(title) != "" {
		return title
	}
	// A heading may end its sentence: "Launch plan." is "Launch plan.md".
	return strings.TrimRight(title, ". ") + ext
}

// extensionOf is the extension of a file's name, when what follows its last
// dot is one: ".md" and ".properties" are, and the ".2" of "Plan v1.2", the
// ". Q4 results" of "Q3 vs. Q4 results" and the whole of ".gitignore" are not.
func extensionOf(name string) string {
	base := path.Base(name)
	ext := path.Ext(base)
	if ext == base || !fileExtension.MatchString(ext) {
		return ""
	}
	return ext
}

var fileExtension = regexp.MustCompile(`^\.[A-Za-z][A-Za-z0-9]{0,15}$`)

// officeName reports whether a file's name is an Office document's.
func officeName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".docx", ".pptx", ".xlsx", ".odt", ".odp", ".ods":
		return true
	}
	return false
}

// publishFrom publishes a file from area: a conversation's directory, or
// the work directory of the run that publishes it.
func (p *Platform) publishFrom(ctx context.Context, area fileArea, pub Publication) (artifacts.Artifact, error) {
	b, clean, err := readSandbox(ctx, area, pub.Path)
	if err != nil {
		return artifacts.Artifact{}, err
	}
	title := pub.Title
	if strings.TrimSpace(title) == "" {
		title = path.Base(clean)
	}
	// The title is a name before it is given an extension: one that is no
	// name (".", "a/") is refused, not stored under the extension alone.
	if title, err = artifacts.CleanTitle(title); err != nil {
		return artifacts.Artifact{}, err
	}
	// A new version keeps the title of the file it follows.
	if pub.After == "" {
		if title, err = artifacts.CleanTitle(titled(title, clean, nativefiles.MIME(clean, b) != "")); err != nil {
			return artifacts.Artifact{}, err
		}
	}
	mime := sniff(title, b)
	kind := artifacts.Kind(strings.TrimSpace(pub.Kind))
	if kind == "" {
		kind = kindOf(mime, title)
	}
	if !slices.Contains(artifacts.Kinds(), kind) {
		return artifacts.Artifact{}, fmt.Errorf("%w: kind %q is not one of %v", artifacts.ErrInvalid, kind, artifacts.Kinds())
	}

	if pub.saveIdentity != "" {
		if saved, err := p.Artifacts.Saved(pub.Tenant, pub.saveIdentity); err == nil {
			return saved, nil
		} else if !errors.Is(err, artifacts.ErrNotFound) {
			return artifacts.Artifact{}, err
		}
	}
	// The bytes are stored first, under a new key nothing names yet, so the
	// tenant's storage lock below is not held while they are sent. They
	// are removed again unless the record that names them is written.
	id := p.Artifacts.NextID(pub.Tenant)
	key := "artifacts/" + id
	info, err := p.Blobs.Put(ctx, dirName(pub.Tenant), key, bytes.NewReader(b), MaxFileBytes)
	if err != nil {
		return artifacts.Artifact{}, err
	}
	kept := false
	defer func() {
		if !kept {
			_ = p.Blobs.Delete(context.WithoutCancel(ctx), dirName(pub.Tenant), key)
		}
	}()
	// The storage check and the write it allows are one step in every
	// process: another publication in the tenant is judged with this one
	// counted, and a saved identity another replica publishes meanwhile is
	// found (lockPublish).
	_, unlockPublish, err := p.lock(ctx, lockPublish, pub.Tenant, "", locks.Exclusive)
	if err != nil {
		return artifacts.Artifact{}, err
	}
	defer unlockPublish()
	if pub.saveIdentity != "" {
		if saved, err := p.Artifacts.Saved(pub.Tenant, pub.saveIdentity); err == nil {
			return saved, nil
		} else if !errors.Is(err, artifacts.ErrNotFound) {
			return artifacts.Artifact{}, err
		}
	}
	// A project the tree no longer holds has no ancestors to read, and a
	// file filed there would count toward none of their limits.
	tree := p.Projects.Tree(pub.Tenant)
	if !tree.Has(pub.Project) {
		return artifacts.Artifact{}, projectDeleted(pub.Project)
	}
	within := tree.Ancestors(pub.Project)
	existing, err := p.storageAllows(pub.Tenant, tree, pub.Project, within, pub.Agent, int64(len(b)), pub.saveIdentity)
	if err != nil {
		return artifacts.Artifact{}, err
	}
	if existing != nil {
		return *existing, nil
	}
	a := artifacts.Artifact{
		ID: id, Key: key, Title: title, Kind: kind, Mime: mime, Size: info.Size, SHA256: info.SHA256,
		Run: pub.Run, Thread: pub.Thread, Agent: pub.Agent, Project: pub.Project, Within: within,
		Description: clip(strings.TrimSpace(pub.Description), 300), CreatedBy: pub.By, CreatedAt: p.now(),
	}
	if isText(mime) {
		a.Preview = clip(string(b), previewChars)
		a.SearchText = clip(string(b), textindex.MaxText)
	}
	if a.SearchText == "" {
		if extracted, err := nativefiles.Text(title, b); err == nil {
			a.SearchText = clip(extracted, textindex.MaxText)
		}
	}
	var saved artifacts.Artifact
	switch {
	case pub.saveIdentity != "":
		saved, err = p.Artifacts.PublishOnce(pub.Tenant, a, pub.saveIdentity)
	case pub.After != "":
		saved, err = p.Artifacts.PublishAfter(pub.Tenant, a, pub.After)
	default:
		saved, err = p.Artifacts.Publish(pub.Tenant, a)
	}
	if err != nil {
		return artifacts.Artifact{}, err
	}
	if saved.ID != a.ID {
		return saved, nil
	}
	kept = true
	p.log.Info("platform: artifact published", "tenant", pub.Tenant, "artifact", saved.ID, "title", saved.Title, "version", saved.Version,
		"size", saved.Size, "sha256", saved.SHA256, "run", saved.Run, "agent", saved.Agent, "by", saved.CreatedBy)
	p.inboxArtifact(pub.Tenant, saved, pub.To)
	return saved, nil
}

// storageAllows checks a publish against every storage limit that applies, and
// returns an existing save if another replica published it before a limit
// refused it. Only a new publication refusal raises an inbox alert. A file counts
// toward the project's limit and every ancestor's (within, pinned with the
// file), and a project's use is what its whole subtree holds.
func (p *Platform) storageAllows(tenant string, tree *projects.Tree, project string, within []string, agent string, size int64, saveIdentity string) (*artifacts.Artifact, error) {
	// Even empty content allocates a blob object and artifact metadata. Usage
	// applies the same minimum, so repeated empty publications consume quota.
	size = max(size, int64(1))
	pols, err := p.Policies.For(tenant, chainOf(project, within), agent, "")
	if err != nil {
		return nil, err
	}
	for _, pol := range pols {
		if pol.MaxStorage <= 0 {
			continue
		}
		var used int64
		var err error
		switch pol.Scope.Kind {
		case policy.Tenant:
			used, err = p.Artifacts.Used(tenant, "")
		case policy.Project:
			used, err = p.storageUsed(tenant, tree, pol.Scope.Name)
		case policy.Agent:
			var u artifacts.Usage
			u, err = p.Artifacts.Usage(tenant)
			for _, s := range u.ByAgent {
				if s.Name == pol.Scope.Name {
					used = s.Bytes
				}
			}
		}
		if err != nil {
			// A limit that cannot be checked refuses the publish.
			return nil, err
		}
		if used+size > pol.MaxStorage {
			// The usage read may include a concurrent save that the initial
			// identity lookup missed. Returning it adds no bytes or version,
			// and must happen before creating a storage refusal alert.
			if saveIdentity != "" {
				saved, err := p.Artifacts.Saved(tenant, saveIdentity)
				if err == nil {
					return &saved, nil
				}
				if !errors.Is(err, artifacts.ErrNotFound) {
					return nil, err
				}
			}
			reason := fmt.Sprintf("%s has reached its storage limit of %d bytes", pol.Scope, pol.MaxStorage)
			a, ok, err := p.Alerts.Raise(tenant, "storage: "+pol.Scope.String(), alerts.Alert{
				Kind: alerts.Budget, Severity: alerts.Critical, Title: "Files are not being published: " + reason, At: p.now(),
			})
			if err != nil {
				p.log.Error("platform: alert could not be kept", "scope", pol.Scope.String(), "error", err)
			}
			if ok {
				p.inboxAlert(tenant, a)
			}
			return nil, fmt.Errorf("%w: %s", ErrStorage, reason)
		}
	}
	return nil, nil
}

// storageUsed is what a project and every project below it hold, in bytes:
// what its subtree holds now, and what was published below it in a project
// deleted since, which is kept and still counts. A project the tree no longer
// holds counts what is still filed under its name.
func (p *Platform) storageUsed(tenant string, tree *projects.Tree, project string) (int64, error) {
	names := tree.Subtree(project)
	if names == nil {
		names = []string{project}
	}
	return p.Artifacts.UsedUnder(tenant, project, names)
}

// OpenArtifact opens an artifact's bytes for a caller.
func (p *Platform) OpenArtifact(ctx context.Context, who auth.Principal, id string) (artifacts.Artifact, []byte, error) {
	a, err := p.Artifacts.Get(who.Tenant, id)
	if err != nil {
		return artifacts.Artifact{}, nil, err
	}
	r, _, err := p.Blobs.Get(ctx, dirName(who.Tenant), a.Key)
	if err != nil {
		return artifacts.Artifact{}, nil, fmt.Errorf("%w: artifact %q", artifacts.ErrNotFound, id)
	}
	defer func() { _ = r.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		return artifacts.Artifact{}, nil, err
	}
	p.log.Info("platform: artifact downloaded", "tenant", who.Tenant, "artifact", a.ID, "by", who.Subject)
	return a, buf.Bytes(), nil
}

// DeleteArtifact removes one version of an artifact and its bytes.
func (p *Platform) DeleteArtifact(ctx context.Context, who auth.Principal, id string) error {
	a, err := p.Artifacts.Delete(who.Tenant, id)
	if err != nil {
		return err
	}
	if err := p.Blobs.Delete(ctx, dirName(who.Tenant), a.Key); err != nil {
		p.log.Warn("platform: an artifact's bytes could not be removed", "artifact", a.ID, "error", err)
	}
	p.inboxArtifactGone(who.Tenant, a)
	p.log.Info("platform: artifact deleted", "tenant", who.Tenant, "artifact", a.ID, "title", a.Title, "version", a.Version, "by", who.Subject)
	return nil
}

// sweepSandboxes removes scratch directories nothing has touched for the
// retention period. Published files are in storage and are not affected.
func (p *Platform) sweepSandboxes() {
	base := filepath.Join(p.dir, "sandboxes")
	tenants, _ := os.ReadDir(base)
	cutoff := p.now().Add(-SandboxRetention)
	for _, t := range tenants {
		threads, _ := os.ReadDir(filepath.Join(base, t.Name()))
		for _, th := range threads {
			if info, err := th.Info(); err != nil || !th.IsDir() || info.ModTime().After(cutoff) {
				continue
			}
			p.sweepSandbox(filepath.Join(base, t.Name(), th.Name()), cutoff)
		}
	}
}

// sweepSandbox removes one scratch directory, under its conversation's
// lock, if nothing touched it since it was listed. Opening a directory
// touches it under the same lock, so a directory in use is never removed.
func (p *Platform) sweepSandbox(dir string, cutoff time.Time) {
	defer p.dirLock(dir)()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || info.ModTime().After(cutoff) {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		p.log.Warn("platform: a sandbox could not be removed", "error", err)
	}
}

func arg(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

// jsonArg is an argument a tool declares as an array or an object (kind is
// sdktypes.SchemaArray or SchemaObject), as JSON text for the tool to
// decode and bound as it always has. A model sends the value itself, which
// is encoded again. A caller that does not check a call's arguments against
// the schema may send the JSON as a string, as every caller did while these
// properties were declared as strings: the Humagen SDK refuses that form before the
// tool runs. Absent and null are "".
func jsonArg(args map[string]any, key, kind string) (string, error) {
	value := args[key]
	if value == nil {
		return "", nil
	}
	if s, ok := value.(string); ok {
		return s, nil
	}
	shape := reflect.ValueOf(value).Kind()
	fits := shape == reflect.Slice || shape == reflect.Array
	a := "an array"
	if kind == sdktypes.SchemaObject {
		fits, a = shape == reflect.Map || shape == reflect.Struct, "an object"
	}
	if !fits {
		return "", fmt.Errorf("%w: %s is %s", ErrSandbox, key, a)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("%w: %s is %s: %v", ErrSandbox, key, a, err)
	}
	return string(raw), nil
}

// numArg is an argument a tool declares as an integer, as the text the tool
// parses and bounds as it always has. A model sends a number, which arrives
// as a float64, or as a json.Number from a caller that decodes with
// UseNumber. A caller that does not check a call's arguments against the
// schema may send the text, as every caller did while these properties were
// declared as strings. Absent and null are "". Any other value is its text,
// which the tool's parsing refuses.
func numArg(args map[string]any, key string) string {
	switch v := args[key].(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// integers declares the named properties of params as integers. Each was
// built as a string by schema, which holds every property's description.
func integers(params sdktypes.ParameterSchema, names ...string) sdktypes.ParameterSchema {
	for _, name := range names {
		prop := params.Properties[name]
		prop.Type = sdktypes.SchemaInteger
		params.Properties[name] = prop
	}
	return params
}

func schema(required []string, props map[string]string) sdktypes.ParameterSchema {
	out := sdktypes.ParameterSchema{Type: "object", Required: required, Properties: map[string]sdktypes.PropertyDef{}}
	for name, desc := range props {
		out.Properties[name] = sdktypes.PropertyDef{Type: "string", Description: desc}
	}
	return out
}

// maxOutcomeDecisions is the most decisions one outcome holds, as
// runs.Outcome.Validate enforces.
const maxOutcomeDecisions = 20

// outcomeParams is what record_outcome takes. decisions is declared as the
// array of strings its description names: the Humagen SDK checks a call's arguments
// against this before the tool runs, so a property declared as a string
// refuses the array a model sends.
func outcomeParams() sdktypes.ParameterSchema {
	params := schema([]string{"kind", "summary"}, map[string]string{"kind": "recommendation, decision or update", "summary": "Result summary, up to 4000 bytes", "next_action": "Next action, up to 2000 bytes"})
	params.Properties["decisions"] = sdktypes.PropertyDef{Type: sdktypes.SchemaArray, Description: fmt.Sprintf("At most %d decisions, each up to 1000 bytes", maxOutcomeDecisions), Items: &sdktypes.PropertyDef{Type: sdktypes.SchemaString}}
	params.Properties["next_actions"] = sdktypes.PropertyDef{Type: sdktypes.SchemaArray, Description: fmt.Sprintf("Further follow-ups you propose, at most %d, each one line of up to 300 bytes. In a project they are listed as its action items for a person to start or leave", runs.MaxNextActions), Items: &sdktypes.PropertyDef{Type: sdktypes.SchemaString}}
	return params
}

// outcomeDecisions reads record_outcome's decisions: an array of strings, or
// a string holding that array as JSON, which is the form the tool declared
// before. Absent, null and an empty string are no decisions.
// runs.Outcome.Validate bounds each decision.
//
// The Humagen SDK refuses a string for a property declared as an array before the
// tool runs, so the string form is read only for a caller that does not
// check a call's arguments against the schema.
func outcomeDecisions(v any) ([]string, error) {
	bad := fmt.Errorf("outcome: decisions must be an array of at most %d strings", maxOutcomeDecisions)
	switch d := v.(type) {
	case nil:
		return nil, nil
	case []string:
		if len(d) == 0 {
			return nil, nil
		}
		return d, nil
	case []any:
		if len(d) > maxOutcomeDecisions {
			return nil, bad
		}
		var out []string
		for _, each := range d {
			s, ok := each.(string)
			if !ok {
				return nil, bad
			}
			out = append(out, s)
		}
		return out, nil
	case string:
		if d == "" {
			return nil, nil
		}
		var out []string
		if len(d) > 22000 || json.Unmarshal([]byte(d), &out) != nil {
			return nil, bad
		}
		return out, nil
	}
	return nil, bad
}

// outcomeLines reads an array of strings record_outcome takes, such as
// next_actions: absent or null is none. runs.Outcome.Validate bounds each.
func outcomeLines(v any, most int, name string) ([]string, error) {
	bad := fmt.Errorf("outcome: %s must be an array of at most %d strings", name, most)
	switch d := v.(type) {
	case nil:
		return nil, nil
	case []string:
		if len(d) > most {
			return nil, bad
		}
		return d, nil
	case []any:
		if len(d) > most {
			return nil, bad
		}
		out := make([]string, 0, len(d))
		for _, each := range d {
			s, ok := each.(string)
			if !ok {
				return nil, bad
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, bad
}

// publishParams is what publish_artifact takes. edits is declared as the
// array of replacements it is: the Humagen SDK checks a call's arguments against this
// before the tool runs, so a property declared as a string refuses the array
// a model sends.
func publishParams() sdktypes.ParameterSchema {
	params := schema(nil, map[string]string{
		"path":        "Relative path of the file to publish. Leave out only when giving edits",
		"title":       "File name to show and save it under. Defaults to the file's own name",
		"kind":        "One of document, spreadsheet, presentation, image, pdf, html, code, data, archive. Leave out to have it worked out",
		"description": "One line on what is in it",
		"to":          "What the publish is aimed at: conversation (the default), artifact:<id> for the next version of that artifact, or person:<name> to address the notice to one person",
	})
	text := func(desc string) sdktypes.PropertyDef {
		return sdktypes.PropertyDef{Type: sdktypes.SchemaString, Description: desc}
	}
	params.Properties["edits"] = sdktypes.PropertyDef{
		Type:        sdktypes.SchemaArray,
		Description: fmt.Sprintf("With to=artifact:<id>, up to %d replacements applied in order to that version's text. Each old text must be in it exactly once. All apply or nothing is published. Leave out when giving a path", MaxArtifactEdits),
		Items: &sdktypes.PropertyDef{
			Type:     sdktypes.SchemaObject,
			Required: []string{"old", "new"},
			Properties: map[string]sdktypes.PropertyDef{
				"old": text("The text to replace, exactly as it is in that version"),
				"new": text("The text to put in its place"),
			},
		},
	}
	return params
}

// fileReadDescription is file_read's description for an agent with tools.
// It reads the conversation's working files, not a repository; an agent
// that has github_read_file is pointed to it for a repository's files.
func fileReadDescription(tools []string) string {
	desc := "Read a file from this conversation's working files: text, or the editable revision JSON of a native Office file. These are the files written, saved or attached in this conversation, not a repository."
	if slices.Contains(tools, "github_read_file") {
		desc += " To read a file in a GitHub repository, use github_read_file."
	}
	return desc + " Read a scratchpad people keep in this conversation with path scratch:<name>. To revise an immutable published version, use path artifact:<id>@<version>. Read a pinned skill's supporting file with path skill:<name>/<path>. Other conversations and unselected skills are never read."
}

// fileTool is one of the file tools (FileTools) for one turn. An agent has a
// tool only if its spec names it; this decides what the tool does, not who
// has it.
func (p *Platform) fileTool(name string, req runtime.Request, action func(event.Action) error) sdktypes.Tool {
	// The conversation is looked up when a tool is used, not when the turn
	// starts. A turn delegated by another agent inside its own turn has no
	// run of its own, so it has no conversation and no files.
	//
	// In an isolated run the working directory is the run's instance's,
	// loaded from the conversation's when the instance was leased and
	// written back when it is released (runFiles). Unisolated, it is the
	// conversation's directory on this host, as it always was. A session
	// with a workdir works in that directory instead (workdir.go).
	where := func(ctx context.Context) (thread, project string, area fileArea, err error) {
		if req.RunID == "" {
			return "", "", nil, fmt.Errorf("%w: files are not available to a turn another agent delegated", ErrSandbox)
		}
		run, err := p.runRecordOf(req.Tenant, req.RunID)
		if err != nil {
			return "", "", nil, fmt.Errorf("%w: this run has no conversation", ErrSandbox)
		}
		thread = run.Thread
		if thread == "" {
			thread = run.ID
		}
		dir, err := p.runWorkdir(req.Tenant, req.RunID)
		if err != nil {
			return "", "", nil, err
		}
		if dir != "" {
			area, err := p.openWorkdir(dir)
			return thread, run.Project, area, err
		}
		if claim, ok := isolation.RunFrom(ctx); ok && claim.Isolated() {
			inst, files, unlock, err := p.workingInstance(ctx, req, claim)
			if err != nil {
				return "", "", nil, fmt.Errorf("%w: the run's sandbox could not start: %w", ErrSandbox, err)
			}
			if files != nil {
				return thread, run.Project, checkpointWorkingArea{files: files, inst: inst, unlock: unlock, now: p.now}, nil
			}
			return thread, run.Project, workArea{ws: inst.Files()}, nil
		}
		if p.sharedWorkingFiles() {
			value, ok := p.workingRuns.Load(workingRunKey{req.Tenant, req.RunID, req.Attempt})
			if !ok {
				return "", "", nil, fmt.Errorf("%w: the run's working files are unavailable", ErrSandbox)
			}
			area, err := value.(*workingRunArea).files()
			return thread, run.Project, area, err
		}
		unlock := p.workspaceLock(req.Tenant, thread)
		root, err := p.openSandbox(req.Tenant, thread)
		if err != nil {
			unlock()
			return "", "", nil, err
		}
		return thread, run.Project, lockedWorkspaceArea{fileArea: rootArea{root}, unlock: unlock}, nil
	}
	tool := func(name, desc string, params sdktypes.ParameterSchema, fn func(ctx context.Context, args map[string]any) (string, error)) sdktypes.Tool {
		return &sdktypes.ToolFunc{Def: sdktypes.ToolDef{Name: name, Description: desc, Parameters: params}, Fn: fn}
	}
	switch name {
	case ToolOutcome:
		return tool(ToolOutcome,
			"Record the result's recommendation, decision or update as structured authored content. This never approves or executes an external action. Keep tool/call execution claims grounded in their actual results. The summary is required; decisions is an array of strings; next_action describes what the person should do next.",
			outcomeParams(),
			func(_ context.Context, args map[string]any) (string, error) {
				outcome := runs.Outcome{Kind: arg(args, "kind"), Summary: arg(args, "summary"), NextAction: arg(args, "next_action")}
				decisions, err := outcomeDecisions(args["decisions"])
				if err != nil {
					return "", err
				}
				outcome.Decisions = decisions
				if outcome.NextActions, err = outcomeLines(args["next_actions"], runs.MaxNextActions, "next_actions"); err != nil {
					return "", err
				}
				if err := outcome.Validate(); err != nil {
					return "", err
				}
				if req.RunID == "" {
					return "", fmt.Errorf("outcome: a recorded run is required")
				}
				if _, err := p.runRecordOf(req.Tenant, req.RunID); err != nil {
					return "", err
				}
				data, _ := json.Marshal(outcome)
				if action == nil {
					return "", fmt.Errorf("outcome: recording is unavailable")
				}
				if err := action(event.Action{Name: ToolOutcome, Summary: "Recorded authored outcome", Data: data}); err != nil {
					return "", err
				}
				return "Recorded the authored outcome. This granted no approval and executed no external action.", nil
			})
	case ToolFileWrite:
		return tool(ToolFileWrite,
			"Write a file in this conversation's working directory, replacing it if it exists. Use format=native with an OpenDocument (.odt, .odp, .ods), Office (.docx, .pptx, .xlsx) or PDF path and JSON content: {title?, paragraphs?:string[], slides?:[{title,body:string[],notes?,sources?:string[]}], rows?:string[][], sources?:string[]}. Documents support title, paragraphs, rows and sources; presentations support title, slides and sources; spreadsheets support rows only; PDF supports title and sources with either paragraphs/rows or slides. Unsupported meaningful fields are rejected. Wait for a successful file_write before dependent file_read or publish calls; do not batch dependent calls in parallel. Max 100 slides, 1000 rows, 100 columns, 500 paragraphs, 32000 bytes per text, 1 MB JSON. PDF uses Windows-1252 text and refuses unsupported characters instead of dropping them. Other formats use plain text. Publish with publish_artifact to give it to the person.",
			schema([]string{"path", "content"}, map[string]string{"path": "Relative path, such as report.md or data/q3.csv", "content": "The whole file content; for format=native, the complete revision JSON", "format": "native for editable DOCX, PPTX, XLSX or PDF; omit for text"}),
			func(ctx context.Context, args map[string]any) (string, error) {
				_, _, area, err := where(ctx)
				if err != nil {
					return "", err
				}
				defer func() { _ = area.close() }()
				content := arg(args, "content")
				switch format := arg(args, "format"); format {
				case "native":
					data, err := nativefiles.Encode(arg(args, "path"), content)
					if err != nil {
						return "", fmt.Errorf("%w: %v", ErrSandbox, err)
					}
					content = string(data)
				case "", "text":
				default:
					return "", fmt.Errorf("%w: format must be text or native", ErrSandbox)
				}
				f, err := writeSandbox(ctx, area, arg(args, "path"), content)
				if err != nil {
					return "", err
				}
				// An isolated run's writes are recorded when its instance is
				// copied back; unisolated, they land in the conversation now.
				if _, isolated := area.(workArea); !isolated && !p.sharedWorkingFiles() {
					_ = p.Runs.RecordSandbox(req.Tenant, req.RunID, false, []runs.SandboxFile{{Path: f.Path, Size: f.Size, Revision: fileRevision([]byte(content))}}, nil)
				}
				return fmt.Sprintf("Wrote %s (%d bytes).", f.Path, f.Size), nil
			})
	case ToolFileRead:
		return tool(ToolFileRead,
			fileReadDescription(req.Definition.Spec.Tools),
			schema([]string{"path"}, map[string]string{"path": "Relative path of the file"}),
			func(ctx context.Context, args map[string]any) (string, error) {
				if requested := arg(args, "path"); strings.HasPrefix(requested, "skill:") {
					return p.readPinnedSkillFile(req, ToolFileRead, requested)
				}
				thread, _, area, err := where(ctx)
				if err != nil {
					return "", err
				}
				defer func() { _ = area.close() }()
				if requested := arg(args, "path"); strings.HasPrefix(requested, ScratchpadPrefix) {
					return p.readScratchpad(ctx, req.Tenant, thread, requested)
				}
				var b []byte
				requested := arg(args, "path")
				if strings.HasPrefix(requested, "artifact:") {
					id, rawVersion, ok := strings.Cut(strings.TrimPrefix(requested, "artifact:"), "@")
					version, parseErr := strconv.Atoi(rawVersion)
					artifact, getErr := p.Artifacts.Get(req.Tenant, id)
					if !ok || parseErr != nil || version < 1 || getErr != nil || artifact.Thread != thread || artifact.Version != version {
						return "", fmt.Errorf("%w: that version is not available in this conversation", ErrSandbox)
					}
					reader, _, openErr := p.Blobs.Get(ctx, dirName(req.Tenant), artifact.Key)
					if openErr != nil {
						return "", fmt.Errorf("%w: that version is not available in this conversation", ErrSandbox)
					}
					defer func() { _ = reader.Close() }()
					b, err = io.ReadAll(io.LimitReader(reader, MaxFileBytes+1))
					if len(b) > MaxFileBytes {
						return "", fmt.Errorf("%w: that file exceeds the read limit", ErrSandbox)
					}
				} else {
					b, _, err = readSandbox(ctx, area, requested)
				}
				if err != nil {
					return "", err
				}
				if model, err := nativefiles.Decode(b); err == nil {
					return model, nil
				}
				if !utf8.Valid(b) {
					return "", fmt.Errorf("%w: that file is not text or a native revision model", ErrSandbox)
				}
				return string(b), nil
			})
	case ToolFileList:
		return tool(ToolFileList,
			"List the files in this conversation's working directory, and the scratchpads people keep in it.",
			schema(nil, nil),
			func(ctx context.Context, _ map[string]any) (string, error) {
				thread, _, area, err := where(ctx)
				if err != nil {
					return "", err
				}
				defer func() { _ = area.close() }()
				files, _, err := listSandbox(ctx, area)
				if err != nil {
					return "", fmt.Errorf("platform: sandbox: %w", err)
				}
				pads := p.scratchpadLines(ctx, req.Tenant, thread)
				if len(files) == 0 {
					return "No files yet." + pads, nil
				}
				var b strings.Builder
				for _, f := range files {
					fmt.Fprintf(&b, "%s (%d bytes)\n", f.Path, f.Size)
				}
				return b.String() + pads, nil
			})
	case ToolPublish:
		return tool(ToolPublish,
			"Publish a file from the working directory so the person can open and download it. Publish work someone will open or keep; answer in the conversation otherwise. Publishing a title again in the same conversation makes a new version. To revise an artifact, set to=artifact:<id> with the id of its latest version: a publish that names an older version is refused and names the latest, so read that one with artifact_read first. With to=artifact:<id> you may give edits in place of path. To address the inbox notice to one person who can read this conversation, set to=person:<name>. A published file stays in this conversation: no target shares it more widely.",
			publishParams(),
			func(ctx context.Context, args map[string]any) (string, error) {
				// The run's reach is read before the working directory is
				// held, as where reads the run before it takes its lock.
				reach, err := p.artifactReach(req)
				if err != nil {
					return "", err
				}
				thread, project, area, err := where(ctx)
				if err != nil {
					return "", err
				}
				defer func() { _ = area.close() }()
				var a artifacts.Artifact
				edits, err := editsArg(args)
				if err == nil {
					a, err = p.publishTo(ctx, area, reach, Publication{
						Tenant: req.Tenant, Thread: thread, Run: req.RunID, Agent: req.Agent(), Project: project, By: "agent:" + req.Agent(),
						Path: arg(args, "path"), Title: arg(args, "title"), Kind: arg(args, "kind"), Description: arg(args, "description"),
					}, arg(args, "to"), edits)
				}
				if err != nil {
					// The failure goes on the run's stream as well as back to
					// the model, so the conversation shows a file that failed.
					_ = action(event.Action{Name: ToolPublish, Summary: arg(args, "title"), Error: err.Error()})
					return "", err
				}
				data, _ := json.Marshal(a)
				_ = action(event.Action{Name: ToolPublish, Summary: fmt.Sprintf("Published %s, version %d", a.Title, a.Version), Data: data})
				// The id is for the tools. A model handed one alone makes up
				// an address for it, so the result says not to.
				out := fmt.Sprintf("Published %s as version %d (%d bytes). The person can open it now from its card in this conversation. Its id is %s, for %s and to=artifact:<id>. Name the file by its title and write no link to it.", a.Title, a.Version, a.Size, a.ID, ToolArtifactRead)
				if person := strings.TrimPrefix(strings.TrimSpace(arg(args, "to")), targetPerson); person != strings.TrimSpace(arg(args, "to")) {
					out += " The notice is addressed to " + strings.TrimSpace(person) + "."
				}
				return out, nil
			})
	}
	return nil
}
