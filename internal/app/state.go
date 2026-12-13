package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/urmzd/humagen/internal/platform"
	"github.com/urmzd/humagen/internal/ready"
	"github.com/urmzd/humagen/internal/wire"
	"github.com/urmzd/humagen/pkg/leader"
	"github.com/urmzd/humagen/pkg/metrics"
	"github.com/urmzd/humagen/pkg/state"
)

// postgresURLEnv names the database everything is kept in with
// -state=postgres. It is read from the environment, never from a flag: the
// URL usually carries a password.
const postgresURLEnv = "HUMAGEN_POSTGRES_URL"

// stateFlags say where the platform keeps what must outlive the process.
type stateFlags struct {
	kind *string
	// metrics, when set, counts the statements the database is sent and
	// reports its connection pool. It is not a flag: the command sets it.
	metrics *metrics.Set
}

func addStateFlags(fs *flag.FlagSet, getenv func(string) string) stateFlags {
	def := "memory"
	if strings.TrimSpace(getenv(postgresURLEnv)) != "" {
		def = "postgres"
	}
	return stateFlags{
		kind: fs.String("state", def, `where agents, runs, settings, clients and every other store are kept: "memory", lost on exit, or "postgres", the database $`+postgresURLEnv+` names. The default is postgres when that is set. One process per database`),
	}
}

// backend names the store the flags select: memory or postgres.
func (f stateFlags) backend() string {
	if k := strings.TrimSpace(*f.kind); k != "" {
		return k
	}
	return "memory"
}

// openState returns the backends the flags name, a function that lets them
// go, to be called once the platform has stopped, and the readiness checks
// of the connections they hold. The zero Backends with no error means
// memory, which has nothing to check.
func openState(ctx context.Context, f stateFlags, getenv func(string) string, log *slog.Logger, providerNames ...string) (platform.Backends, func(), []ready.Check, error) {
	b, release, pool, err := openStateBackends(ctx, f, getenv, log, providerNames...)
	if err != nil || pool == nil {
		return b, release, nil, err
	}
	// The stores, the run queue and the bus share the one pool, so a ping
	// answers for all of them.
	return b, release, []ready.Check{{Name: "database", Probe: pool.Ping}}, nil
}

func openStateBackends(ctx context.Context, f stateFlags, getenv func(string) string, log *slog.Logger, providerNames ...string) (platform.Backends, func(), *pgxpool.Pool, error) {
	switch strings.TrimSpace(*f.kind) {
	case "", "memory":
		log.Warn("state is kept in memory and lost on exit; set " + postgresURLEnv + " to keep it")
		return platform.Backends{}, func() {}, nil, nil
	case "postgres":
	default:
		return platform.Backends{}, nil, nil, fmt.Errorf("state: -state=%q is not memory or postgres", *f.kind)
	}
	pool, err := openPostgresPool(ctx, getenv, f.metrics.Tracer(state.TableName))
	if err != nil {
		return platform.Backends{}, nil, nil, err
	}
	f.metrics.Pool(pool)
	b, release, err := platform.OpenPostgresLogged(ctx, pool, log, providerNames...)
	if err != nil {
		pool.Close()
		return platform.Backends{}, nil, nil, fmt.Errorf("state: postgres: %w", err)
	}
	log.Info("state is kept in postgres", "host", pool.Config().ConnConfig.Host, "database", pool.Config().ConnConfig.Database)
	return b, func() {
		if err := release(); err != nil {
			log.Warn("state: postgres: release", "error", err)
		}
		pool.Close()
	}, pool, nil
}

func openPostgresPool(ctx context.Context, getenv func(string) string, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	url := strings.TrimSpace(getenv(postgresURLEnv))
	if url == "" {
		return nil, fmt.Errorf("state: -state=postgres needs $%s", postgresURLEnv)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The error could quote the URL, password and all.
		return nil, fmt.Errorf("state: $%s is not a Postgres URL", postgresURLEnv)
	}
	// The stores, the run queue and the bus share this pool, so its tracer
	// counts every statement the process sends.
	if tracer != nil {
		cfg.ConnConfig.Tracer = tracer
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("state: postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("state: postgres: %w", err)
	}
	return pool, nil
}

// openLeader returns the elector for the work done once per deployment: on
// the stores' Postgres, a lock every process on that schema campaigns for;
// in memory, nil, which always leads, since memory is one process.
func openLeader(f stateFlags, getenv func(string) string, log *slog.Logger) (leader.Elector, error) {
	if strings.TrimSpace(*f.kind) != "postgres" {
		return nil, nil
	}
	return openElector(getenv, leader.WithLogger(log))
}

// openLease returns a lease on key: on the stores' Postgres, held by one
// process on that schema at a time and taken over when it stops; in memory,
// leader.Always, since memory is one process.
func openLease(f stateFlags, getenv func(string) string, log *slog.Logger, key string, delay func() time.Duration) (leader.Elector, error) {
	if strings.TrimSpace(*f.kind) != "postgres" {
		return leader.Always{}, nil
	}
	return openElector(getenv, leader.WithLogger(log), leader.WithKey(key), leader.WithDelay(delay))
}

func openElector(getenv func(string) string, opts ...leader.Option) (*leader.Postgres, error) {
	cfg, err := pgx.ParseConfig(strings.TrimSpace(getenv(postgresURLEnv)))
	if err != nil {
		// The error could quote the URL, password and all.
		return nil, fmt.Errorf("leader: $%s is not a Postgres URL", postgresURLEnv)
	}
	return leader.NewPostgres(cfg, opts...)
}

// registerFlagSpec is registerSpec for an -agent flag's spec: the flag owns
// the agent as the platform file owns its own, so nobody retires it, and a
// name retired before the flag named it is skipped, loudly, not revived and
// not a failed start (retiredNameSkipped).
func registerFlagSpec(ctx context.Context, p *platform.Platform, tenant string, spec wire.AgentSpec, log *slog.Logger) error {
	p.DeclareFileAgent(tenant, spec.Name)
	err := registerSpec(ctx, p.Agents, tenant, spec)
	if errors.Is(err, wire.ErrRetired) {
		retiredNameSkipped(log, tenant, spec.Name, "-agent")
		return nil
	}
	return err
}

// registerSpec puts an agent spec from a file in the registry: a new agent,
// or the next revision of one a kept registry already holds. A spec that has
// not changed adds no revision.
func registerSpec(ctx context.Context, agents wire.AgentStore, tenant string, spec wire.AgentSpec) error {
	_, err := agents.Create(ctx, tenant, spec, "startup")
	if !errors.Is(err, wire.ErrExists) {
		return err
	}
	head, err := agents.Get(ctx, tenant, spec.Name, 0)
	if err != nil {
		return err
	}
	_, err = agents.Revise(ctx, tenant, spec, head.Rev, "startup")
	return err
}
