package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	"strings"
	"sync/atomic"
	"time"

	"github.com/urmzd/humagen/pkg/auth"
	"github.com/urmzd/humagen/pkg/clients"
	"github.com/urmzd/humagen/pkg/credref"
	"github.com/urmzd/humagen/pkg/leader"
	"github.com/urmzd/humagen/pkg/spec"

	"github.com/urmzd/humagen/internal/httpapi"
	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/slackapp"
	"github.com/urmzd/humagen/internal/slackmanifest"
)

// SlackManifest is a Slack app manifest, built by internal/slackmanifest so
// the API can build one for a single agent too (RFC 0012).
type SlackManifest = slackmanifest.Manifest

type slackCopy = slackmanifest.Copy

var slackCodeChannelScopes = slackmanifest.CodeChannelScopes

func slackManifest(name string, c slackCopy) SlackManifest { return slackmanifest.Build(name, c) }

// slackCmd is `humagenctl slack manifest`. With -f, the name and copy come from
// the spec: the workspace's Slack surface, else its display name, else the
// deployment's. Flags win. With -redirect-url, the manifest also asks for
// what linking a Slack account needs: that URL as a redirect URL, and the
// user scopes Sign in with Slack asks for. It is a flag so a deployment's CI
// can build the manifest without a spec. With -require-redirect-url, an empty
// or invalid -redirect-url is an error and nothing is printed: the deploy/slack
// hook and make slack-push pass it, so a push to a live app that links Slack
// accounts fails closed instead of dropping the redirect URL and user scopes.
// With -slack-mcp, the manifest also turns on Slack's MCP server for the app
// and asks for the user scopes the slack-mcp connection signs in with. That
// connection returns to the same redirect URL, so it needs -redirect-url.
func slackCmd(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "manifest" {
		return errors.New("usage: humagenctl slack manifest [-f PATH] [-workspace NAME] [-name NAME] [-redirect-url URL] [-require-redirect-url] [-slack-mcp]")
	}
	fs := flag.NewFlagSet("slack manifest", flag.ContinueOnError)
	var paths files
	fs.Var(&paths, "f", "a spec file or directory to take the name and copy from")
	workspace := fs.String("workspace", "", "with -f, which Platform document. Empty means the first with Slack")
	name := fs.String("name", "", `the app's name in Slack. Empty means the spec's, else "Humagen"`)
	redirect := fs.String("redirect-url", "", "where Sign in with Slack returns to link an account: the deployment's https://HOST/connections/callback. Empty leaves linking out")
	require := fs.Bool("require-redirect-url", false, "refuse an empty -redirect-url: the manifest is for a live app that links Slack accounts")
	mcp := fs.Bool("slack-mcp", false, "turn on Slack's MCP server for the app and ask for the user scopes the slack-mcp connection signs in with. Needs -redirect-url")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *mcp && *redirect == "" {
		return errors.New("-slack-mcp: -redirect-url is empty; the slack-mcp connection returns to the deployment's https://HOST/connections/callback")
	}
	if *require && *redirect == "" {
		return errors.New("-require-redirect-url: -redirect-url is empty; set SLACK_REDIRECT_URL to the deployment's https://HOST/connections/callback, or the push drops account linking")
	}
	if *redirect != "" {
		// Slack matches a redirect URL by prefix, so it is a plain https
		// address and a path: no user, no query and no fragment.
		if u, err := url.Parse(*redirect); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
			strings.Trim(u.Path, "/") == "" || strings.ContainsAny(*redirect, "?#") {
			return errors.New("-redirect-url: want an HTTPS URL with a path and no user, query or fragment, such as https://HOST/connections/callback")
		}
	}
	n := "Humagen"
	var said slackCopy
	if len(paths) > 0 {
		cfg, err := spec.Load(paths...)
		if err != nil {
			return err
		}
		cfg.System.Defaults()
		n = cfg.System.Metadata.DisplayName
		for _, p := range cfg.Platforms {
			sl := p.Spec.Surfaces.Slack
			if (*workspace != "" && p.Metadata.Name != *workspace) || (*workspace == "" && sl == nil) {
				continue
			}
			if p.Metadata.DisplayName != "" {
				n = p.Metadata.DisplayName
			}
			if sl != nil && sl.AppName != "" {
				n = sl.AppName
			}
			if sl != nil {
				said = slackCopy{Description: sl.Description, BackgroundColor: sl.BackgroundColor, CodeChannels: sl.CodeChannels}
			}
			break
		}
	}
	if *name == "" {
		*name = n
	}
	said.RedirectURL, said.MCP = *redirect, *mcp
	b, err := json.MarshalIndent(slackManifest(*name, said), "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}

// slackApp runs the Slack app (apps/slack) as a client of this server: it
// dials Slack over Socket Mode and calls humagen's API like the console does, so
// there is no public endpoint and no second backend. It is started and
// stopped with the server; its tokens are read from where the choices say
// they are kept and handed to it in its environment, never written down.
type slackApp struct {
	tenant string
	choice spec.Slack
	keys   credref.Resolver
	// dir is apps/slack. Empty means not found.
	dir string
	// token is the credential the server made for this app at start. It lives in memory and in
	// the app's environment only: never in a file, a log line or an error.
	token string
	// client is the id of the client record the server keeps for this app,
	// set once that record is in place (applySlackClients). Empty, the app is
	// told of no client and acts for nobody.
	client string
}

// slackMachine is the subject the app's credential signs in as: the one the
// server makes for the embedded app, or the one the file names.
func slackMachine(mode string, s spec.Slack) string {
	if s.UsesLocalMachine(mode) {
		return slackMachineSubject(s.Team)
	}
	return s.Machine
}

// applySlackClients keeps, for each Slack app the Platform documents turn on,
// the client record that makes it act for people, and returns each
// workspace's record id. The app acts for the people who linked their Slack
// account in its team, and for those the file maps, so a record is kept
// when the file maps people, or names the team and the credential's subject
// is known (the server's or the machine from the file). A
// workspace with neither gets no record, and one an earlier start kept
// loses its machine and its people. A record that cannot be kept because
// another client holds its id is said and left out: that app acts for
// nobody.
func applySlackClients(ctx context.Context, p *platform.Platform, cfg spec.Config, mode string, log *slog.Logger) (map[string]string, error) {
	kept := map[string]string{}
	for _, doc := range cfg.Platforms {
		tenant := doc.Metadata.Name
		if s := doc.Spec.Surfaces.Slack; s != nil && s.Enabled && (len(s.People) > 0 || spec.SlackTeamID(s.Team) && slackMachine(mode, *s) != "") {
			c, err := p.ApplySlackApp(ctx, tenant, "file", platform.SlackApp{Team: s.Team, Machine: slackMachine(mode, *s), People: s.People})
			switch {
			case errors.Is(err, clients.ErrExists):
				log.Warn("slack app's client from the file not applied, so the app acts for nobody: another client has its id", "tenant", tenant, "error", err)
			case err != nil:
				return nil, fmt.Errorf("platform %q: surfaces.slack.people: %w", tenant, err)
			default:
				kept[tenant] = c.ID
			}
		}
		if err := p.ClearSlackApps(ctx, tenant, "file", kept[tenant]); err != nil {
			return nil, fmt.Errorf("platform %q: surfaces.slack: %w", tenant, err)
		}
	}
	return kept, nil
}

// slackMachineSubject returns the stable identity of an embedded Slack app.
func slackMachineSubject(team string) string { return platform.SlackAppMachine(team) }

// slackMachineScopes are what that credential may do: the least the app's
// README asks an identity provider for, and no role.
var slackMachineScopes = []auth.Permission{
	auth.RunsRead, auth.RunsWrite, auth.AgentsRead, auth.ClientsRead, auth.ProjectsRead,
}

// mintSlackCredentials gives each Slack app the server will start a credential
// of its own, under the sign-ins that have no other way to give it one.
func mintSlackCredentials(mode string, authn *httpapi.Authn, apps []*slackApp) error {
	for _, app := range apps {
		if !app.choice.UsesLocalMachine(mode) {
			continue
		}
		token, err := authn.MintMachine(app.tenant, slackMachineSubject(app.choice.Team), "Slack app", slackMachineScopes)
		if err != nil {
			return fmt.Errorf("platform %q: surfaces.slack: %w", app.tenant, err)
		}
		app.token = token
	}
	return nil
}

// slackDir uses an explicitly configured app first, then the release
// binary's own bundle. Development builds look for the app's sources under
// the working directory or beside the binary.
func slackDir(getenv func(string) string) string {
	if d := strings.TrimSpace(getenv("HUMAGEN_SLACK_APP_DIR")); d != "" {
		return d
	}
	if slackapp.Embedded() {
		d, err := slackapp.Dir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "humagen: cannot write the built-in Slack app: %v\n", err)
			return ""
		}
		return d
	}
	for _, r := range searchRoots() {
		for _, c := range []string{filepath.Join(r, "apps", "slack"), filepath.Join(r, "slack")} {
			if _, err := os.Stat(filepath.Join(c, "src", "main.ts")); err == nil {
				return c
			}
		}
	}
	return ""
}

// isBundle reports whether dir holds the Slack app bundled into one file,
// which runs with Node.js alone.
func isBundle(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, slackapp.Bundle))
	return err == nil && st.Mode().IsRegular()
}

// slackPassEnv are the variables of this process the Slack app is given when
// they are set: what Node needs to run, to trust a CA and to reach Slack
// through a proxy, and the app's own optional settings. Nothing else is
// passed, since humagen's environment holds its database URL, its sign-in
// secret and its model keys, and the app runs npm dependencies.
var slackPassEnv = []string{
	"PATH", "HOME", "TMPDIR", "TZ", "XDG_STATE_HOME",
	"NODE_OPTIONS", "NODE_EXTRA_CA_CERTS", "NODE_USE_ENV_PROXY",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	"SLACK_BRANDING", "SLACK_SOCKET_IDLE_MS", "SLACK_SOCKET_MAX_ATTEMPTS",
}

// env is the Slack app's environment: the variables in slackPassEnv that
// lookup has, and its own, read from where the choices say they are kept.
func (s *slackApp) env(ctx context.Context, url, publicURL string, lookup func(string) (string, bool)) ([]string, error) {
	var env []string
	for _, k := range slackPassEnv {
		if v, ok := lookup(k); ok {
			env = append(env, k+"="+v)
		}
	}
	// A projected Secret belongs to exactly one workspace. Never forward
	// another team's path into a second Slack process.
	if path, ok := lookup("SLACK_BOT_TOKEN_FILE_" + s.choice.Team); ok && path != "" {
		env = append(env, "SLACK_BOT_TOKEN_FILE="+path)
	}
	bot, err := s.keys.Resolve(ctx, s.choice.BotToken.Ref)
	if err != nil {
		return nil, fmt.Errorf("bot token: %w", err)
	}
	app, err := s.keys.Resolve(ctx, s.choice.AppToken.Ref)
	if err != nil {
		return nil, fmt.Errorf("app token: %w", err)
	}
	env = append(env,
		"SLACK_BOT_TOKEN="+bot, "SLACK_APP_TOKEN="+app, "SLACK_TEAM_ID="+s.choice.Team,
		"SLACK_OPERATORS="+strings.Join(s.choice.Operators, ","),
		"HUMAGEN_URL="+url, "HUMAGEN_TENANT="+s.tenant, "HUMAGEN_PUBLIC_URL="+publicURL,
	)
	// Off, the name is not set at all, so the app starts exactly as it did.
	if s.choice.CodeChannels {
		env = append(env, "SLACK_CODE_CHANNELS=1")
	}
	// Which client record the app is, only once the server keeps one for it.
	if s.client != "" {
		env = append(env, "HUMAGEN_CLIENT="+s.client)
	}
	// How the app signs in to humagen's API (apps/slack/src/config.ts).
	if c := s.choice.HumagenClient; c != nil {
		secret, err := s.keys.Resolve(ctx, c.ClientSecret.Ref)
		if err != nil {
			return nil, fmt.Errorf("humagen_client.client_secret: %w", err)
		}
		env = append(env, "HUMAGEN_OIDC_TOKEN_URL="+c.TokenURL, "HUMAGEN_OIDC_CLIENT_ID="+c.ClientID,
			"HUMAGEN_OIDC_CLIENT_SECRET="+secret, "HUMAGEN_OIDC_SCOPES="+strings.Join(c.Scopes, " "))
		if c.Audience != "" {
			env = append(env, "HUMAGEN_OIDC_AUDIENCE="+c.Audience)
		}
	}
	if s.choice.HumagenToken.Set() {
		token, err := s.keys.Resolve(ctx, s.choice.HumagenToken.Ref)
		if err != nil {
			return nil, fmt.Errorf("humagen_token: %w", err)
		}
		env = append(env, "HUMAGEN_TOKEN="+token)
	} else if s.token != "" {
		env = append(env, "HUMAGEN_TOKEN="+s.token)
	}
	return env, nil
}

// slackLeaseKey names the lease a Slack app's one Socket Mode connection is
// held under: one per workspace and Slack team.
func (s *slackApp) leaseKey() string { return "slack-app:" + s.tenant + ":" + s.choice.Team }

// slackLeaseDelay is how much longer a process waits for the next Slack
// app's lease for each one it already runs, so apps spread across replicas.
const slackLeaseDelay = 2 * leader.DefaultInterval

// runLeased runs a Slack app only while this process holds its lease, so a
// deployment of any number of replicas holds one Socket Mode connection per
// app, and another replica takes the app over when the holder stops. held
// counts the apps this process runs. An error from run means the app cannot
// start here at all (see run): it ends the campaign and is returned.
func runLeased(ctx context.Context, lease leader.Elector, held *atomic.Int32, log *slog.Logger, key string, run func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var failed error
	err := lease.Campaign(ctx, func(ctx context.Context) {
		held.Add(1)
		defer held.Add(-1)
		log.Info("slack app lease held", "lease", key)
		if err := run(ctx); err != nil {
			failed = err
			cancel()
		}
	})
	if failed != nil {
		return failed
	}
	return err
}

// run keeps the Slack app running until ctx ends, restarting it with a
// growing pause when it exits. It returns an error only when the app cannot
// be started at all: no Slack app, no Node.js, no dependencies, or a token
// that cannot be read. The caller logs it and leaves the surface off; the
// server it is a client of keeps running.
func (s *slackApp) run(ctx context.Context, url, publicURL string, log *slog.Logger) error {
	if s.dir == "" {
		return errors.New("the Slack app was not found; use a release binary, run from a checkout, or set HUMAGEN_SLACK_APP_DIR")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return errors.New("the Slack app needs Node.js on PATH")
	}
	// A bundle runs as it is; sources run through tsx and need their
	// dependencies.
	args := []string{slackapp.Bundle}
	if !isBundle(s.dir) {
		if _, err := os.Stat(filepath.Join(s.dir, "node_modules")); err != nil {
			return fmt.Errorf("the Slack app's dependencies are not installed; run pnpm install at the repository root")
		}
		args = []string{"--import", "tsx", "src/main.ts"}
	}
	pause := time.Second
	for ctx.Err() == nil {
		env, err := s.env(ctx, url, publicURL, os.LookupEnv)
		if err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, node, args...)
		cmd.Dir, cmd.Env = s.dir, env
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 5 * time.Second
		began := time.Now()
		log.Info("slack app starting", "team", s.choice.Team)
		err = cmd.Run()
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(began) > time.Minute {
			pause = time.Second
		}
		log.Warn("slack app exited; restarting", "error", err, "in", pause)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
		pause = min(pause*2, time.Minute)
	}
	return nil
}
