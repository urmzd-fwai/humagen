package platform_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urmzd/humagen-sdk/orchestration/isolation"
	"github.com/urmzd/humagen-sdk/orchestration/isolation/isolationtest"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/images"
	"github.com/urmzd/humagen/pkg/settings"
	"github.com/urmzd/humagen/pkg/threads"
)

func computerConfig(t *testing.T) (platform.Config, *isolationtest.Leaser) {
	t.Helper()
	leaser := &isolationtest.Leaser{Dir: t.TempDir()}
	return platform.Config{
		Sandbox:          isolation.Sandbox{Leaser: leaser, Name: "test"},
		SandboxContained: true,
	}, leaser
}

func computerSessionID(t *testing.T, p *platform.Platform) string {
	t.Helper()
	v, err := p.StartSession(t.Context(), admin, platform.SessionInput{Project: "~", Agent: "lead", Text: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	sessionAnswers(t, p, admin, v.ID)
	return v.ID
}

func TestComputerSharedConversationSeparatesEachLease(t *testing.T) {
	cfg, leaser := computerConfig(t)
	p := startWith(t, cfg)
	ctx := t.Context()
	id := sharedSession(t, p).ID
	if err := p.PutFile(tenant, id, "room.txt", "context"); err != nil {
		t.Fatal(err)
	}
	start, cancel := context.WithCancel(ctx)
	first, err := p.StartComputer(start, operator, id, platform.ComputerInput{Name: "Time machine"})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.StartComputer(ctx, operator, id, platform.ComputerInput{})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.SSHHostKey == second.SSHHostKey || first.ExpiresAt.Sub(first.CreatedAt) != time.Hour || first.Agent {
		t.Fatalf("unexpected lease pair: %+v %+v", first, second)
	}
	a, life, err := p.ComputerInstance(ctx, operator, id, first.ID)
	if err != nil || life.Err() != nil {
		t.Fatalf("owner: %v", err)
	}
	b, _, err := p.ComputerInstance(ctx, operator, id, second.ID)
	if err != nil || b.ID() == a.ID() {
		t.Fatalf("second instance: %v", err)
	}
	terms, lifetime, err := p.ComputerTerminals(ctx, operator, id, first.ID)
	if err != nil || terms.HostKey() != first.SSHHostKey || lifetime != life {
		t.Fatalf("terminal: %v", err)
	}
	if _, err := a.Files().Read(ctx, "room.txt"); err == nil {
		t.Fatal("copied the session's files into a computer")
	}
	if err := a.Files().Write(ctx, "local.txt", strings.NewReader("private")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Files().Read(ctx, "local.txt"); err == nil {
		t.Fatal("copied one computer's files to a sibling")
	}
	for _, other := range []auth.Principal{admin, otto} {
		list, err := p.ListComputers(ctx, other, id)
		if err != nil || len(list) != 0 {
			t.Fatalf("other reader sees %v, %v", list, err)
		}
		if _, _, err := p.ComputerInstance(ctx, other, id, first.ID); !errors.Is(err, threads.ErrNotFound) {
			t.Fatalf("other reader attached: %v", err)
		}
		if err := p.StopComputer(ctx, other, id, first.ID); !errors.Is(err, threads.ErrNotFound) {
			t.Fatalf("other reader stopped: %v", err)
		}
	}
	otherTenant := operator
	otherTenant.Tenant = "globex"
	if _, _, err := p.ComputerTerminals(ctx, otherTenant, id, first.ID); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("other tenant attached: %v", err)
	}
	if _, _, err := p.ComputerInstance(ctx, operator, id+"other", first.ID); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("different conversation attached: %v", err)
	}
	if err := p.StopComputer(ctx, operator, id, first.ID); err != nil {
		t.Fatal(err)
	}
	if life.Err() == nil || len(leaser.Open()) != 1 {
		t.Fatalf("stop did not close only its lease: %v", life.Err())
	}
	if _, err := os.Stat(filepath.Join(p.SandboxDir(tenant, id), "local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private file copied back: %v", err)
	}
	list, err := p.ListComputers(ctx, operator, id)
	if err != nil || len(list) != 1 || list[0] != second {
		t.Fatalf("remaining: %v, %v", list, err)
	}
}

func TestComputerRefusalsAndSideAgentGrant(t *testing.T) {
	ctx := t.Context()
	cfg, leaser := computerConfig(t)
	cfg.SandboxContained = false
	uncontained := startWith(t, cfg)
	id := computerSessionID(t, uncontained)
	if _, err := uncontained.StartComputer(ctx, admin, id, platform.ComputerInput{}); !errors.Is(err, platform.ErrUnisolated) {
		t.Fatalf("uncontained sandbox: %v", err)
	}
	cfg.SandboxContained = true
	p := startWith(t, cfg)
	id = sharedSession(t, p).ID
	for _, test := range []struct {
		who  auth.Principal
		in   platform.ComputerInput
		want error
	}{
		{viewer, platform.ComputerInput{}, auth.ErrForbidden},
		{auth.Principal{Tenant: tenant, Kind: auth.Machine, Subject: operator.Subject, Scopes: []auth.Permission{auth.RunsWrite}}, platform.ComputerInput{}, auth.ErrForbidden},
		{operator, platform.ComputerInput{Name: strings.Repeat("a", 61)}, platform.ErrSandbox},
		{operator, platform.ComputerInput{Image: "arbitrary/image"}, platform.ErrImageGone},
		{operator, platform.ComputerInput{Agent: true}, auth.ErrForbidden},
		{admin, platform.ComputerInput{Agent: true}, auth.ErrForbidden},
	} {
		if _, err := p.StartComputer(ctx, test.who, id, test.in); !errors.Is(err, test.want) {
			t.Fatalf("%+v: %v", test, err)
		}
	}
	side, err := p.OpenSideThread(ctx, operator, id, platform.SideInput{Agent: "helper", Text: "Prepare changes"})
	if err != nil {
		t.Fatal(err)
	}
	granted, err := p.StartComputer(ctx, operator, side.ID, platform.ComputerInput{Agent: true})
	if err != nil || !granted.Agent {
		t.Fatalf("owner did not opt in: %v", err)
	}
	if _, _, err := p.ComputerInstance(ctx, operator, id, granted.ID); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("side grant escaped to shared session: %v", err)
	}
	for _, inst := range leaser.Instances() {
		req := inst.Request()
		if req.Run == granted.ID && (req.Connectors || len(req.Egress) != 0 || req.Tenant != tenant) {
			t.Fatalf("unexpected grants: %+v", req)
		}
	}
}

func TestComputerPinsApprovedImageAndRechecksPolicy(t *testing.T) {
	cfg, leaser := computerConfig(t)
	cfg.Sandbox.Egress = true
	cfg.SandboxImages = &platform.ImageConfig{Default: "default:current", Registries: []string{"ghcr.io"}, Puller: &pinPuller{}}
	p := startWith(t, cfg)
	ctx := t.Context()
	id := computerSessionID(t, p)
	img, err := p.AddImage(ctx, admin, platform.ImageInput{Name: "Ready", Ref: "ghcr.io/acme/dev:2"})
	if err != nil {
		t.Fatal(err)
	}
	img = readyImage(t, p, img.ID)
	if img.Status != images.Ready {
		t.Fatal(img.Status)
	}
	hosts := []string{"example.org"}
	if err := p.SetRunSettings(tenant, settings.Layer{Ceilings: settings.Ceilings{Egress: hosts}}, nil); err != nil {
		t.Fatal(err)
	}
	machine, err := p.StartComputer(ctx, admin, id, platform.ComputerInput{Image: img.ID})
	if err != nil {
		t.Fatal(err)
	}
	all := leaser.Instances()
	req := all[len(all)-1].Request()
	if req.Image != img.Digest || machine.Digest != img.Digest || !slices.Equal(req.Egress, hosts) || req.Connectors {
		t.Fatalf("wrong lease: %+v", req)
	}
	if err := p.SetRunSettings(tenant, settings.Layer{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.ComputerInstance(ctx, admin, id, machine.ID); !errors.Is(err, auth.ErrForbidden) {
		t.Fatalf("ignored narrower egress: %v", err)
	}
	if err := p.RemoveImage(ctx, admin, img.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.ComputerInstance(ctx, admin, id, machine.ID); !errors.Is(err, platform.ErrImageGone) {
		t.Fatalf("ignored image removal: %v", err)
	}
}

func TestComputerConcurrentStartsAndExpiry(t *testing.T) {
	cfg, _ := computerConfig(t)
	var elapsed atomic.Int64
	cfg.Now = func() time.Time { return time.Now().Add(time.Duration(elapsed.Load())) }
	p := startWith(t, cfg)
	id := computerSessionID(t, p)
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := p.StartComputer(ctx, admin, id, platform.ComputerInput{}); err != nil && !errors.Is(err, platform.ErrWorkspaceBusy) {
				t.Errorf("start: %v", err)
			}
		})
	}
	wg.Wait()
	rows, err := p.ListComputers(ctx, admin, id)
	if err != nil || len(rows) != 4 {
		t.Fatalf("capacity: %d %v", len(rows), err)
	}
	elapsed.Store(int64(time.Hour + time.Second))
	if _, _, err := p.ComputerInstance(ctx, admin, id, rows[0].ID); !errors.Is(err, threads.ErrNotFound) {
		t.Fatalf("expired lease: %v", err)
	}
	if rows, err := p.ListComputers(ctx, admin, id); err != nil || len(rows) != 0 {
		t.Fatalf("expired listing: %+v %v", rows, err)
	}
	if _, err := p.StartComputer(ctx, admin, id, platform.ComputerInput{}); err != nil {
		t.Fatalf("expired leases still counted: %v", err)
	}
}

type sizedComputerLeaser struct {
	*isolationtest.Leaser
	class platform.ComputerClass
}

func (l sizedComputerLeaser) ComputerClasses() []platform.ComputerClass {
	return []platform.ComputerClass{l.class}
}

func (l sizedComputerLeaser) LeaseComputer(ctx context.Context, req isolation.Request, c platform.ComputerClass) (isolation.Instance, error) {
	if c != l.class {
		return nil, errors.New("invalid class")
	}
	return l.Lease(ctx, req)
}

func TestComputerClassSelectionIsPinned(t *testing.T) {
	cfg, leaser := computerConfig(t)
	size := platform.ComputerClass{Name: "dev", CPUMillis: 2000, MemoryMiB: 2048, DiskMiB: 1024, PIDs: 512}
	cfg.Sandbox.Leaser = sizedComputerLeaser{Leaser: leaser, class: size}
	p := startWith(t, cfg)
	id := computerSessionID(t, p)
	if !slices.Equal(p.ComputerClasses(), []platform.ComputerClass{size}) {
		t.Fatal("missing class")
	}
	ctx := t.Context()
	if _, err := p.StartComputer(ctx, admin, id, platform.ComputerInput{Class: "unapproved"}); !errors.Is(err, platform.ErrSandbox) {
		t.Fatalf("unapproved: %v", err)
	}
	pc, err := p.StartComputer(ctx, admin, id, platform.ComputerInput{Class: size.Name})
	if err != nil || pc.Resources == nil || *pc.Resources != size {
		t.Fatalf("class: %+v %v", pc, err)
	}
	rows, err := p.ListComputers(ctx, admin, id)
	if err != nil || len(rows) != 1 || rows[0].Resources == nil || *rows[0].Resources != size {
		t.Fatalf("returned class: %+v %v", rows, err)
	}
}
