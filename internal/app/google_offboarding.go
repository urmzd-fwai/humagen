package app

import (
	"context"
	"errors"
	"flag"
	"time"

	"github.com/urmzd/humagen/internal/googledirectory"
)

func syncGoogleDirectory(args []string, getenv func(string) string) error {
	fs := flag.NewFlagSet("authz sync-google-directory", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "Humagen tenant")
	customer := fs.String("customer", "", "immutable Google Directory customer ID")
	reader := fs.String("reader", "", "Google service account with directory user read access")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *tenant == "" || !googledirectory.ValidCustomer(*customer) || *reader == "" || fs.NArg() != 0 {
		return errors.New("usage: humagenctl authz sync-google-directory -tenant TENANT -customer CUSTOMER_ID -reader READER_SERVICE_ACCOUNT")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	pool, err := openPostgresPool(ctx, getenv, nil, 0, 0)
	if err != nil {
		return err
	}
	defer pool.Close()
	disable, err := googledirectory.PostgresDisabler(ctx, pool, *tenant)
	if err != nil {
		return err
	}
	svc, err := googledirectory.NewReader(ctx, *reader)
	if err != nil {
		return err
	}
	return googledirectory.Reconcile(ctx, svc, disable, *customer)
}
