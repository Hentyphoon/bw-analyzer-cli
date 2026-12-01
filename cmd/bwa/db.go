package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// databaseURLEnv is the only configuration read from the environment.
const databaseURLEnv = "DATABASE_URL"

// errNoDatabaseURL is returned when DATABASE_URL is empty or unset.
var errNoDatabaseURL = errors.New(databaseURLEnv + " is not set")

// databaseURL returns the connection string from DATABASE_URL.
func databaseURL() (string, error) {
	url := os.Getenv(databaseURLEnv)
	if url == "" {
		return "", errNoDatabaseURL
	}
	return url, nil
}

// signalContext is cancelled by Ctrl-C (SIGINT) or SIGTERM. Long-running
// commands use it as their root context so they can stop cleanly.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// runMigrate implements bwa migrate: it applies pending schema migrations
// and prints the name of each one it applied.
func runMigrate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		printf(stderr, "Usage: bwa migrate\n\nApplies pending migrations to the database in %s.\n", databaseURLEnv)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return exitUsage
	}
	url, err := databaseURL()
	if err != nil {
		printf(stderr, "bwa migrate: %v\n", err)
		return exitUsage
	}

	ctx, stop := signalContext()
	defer stop()
	s, err := store.Open(ctx, url, 1)
	if err != nil {
		printf(stderr, "bwa migrate: %v\n", err)
		return exitFatal
	}
	defer s.Close()

	applied, err := s.Migrate(ctx)
	if err != nil {
		printf(stderr, "bwa migrate: %v\n", err)
		return exitFatal
	}
	if len(applied) == 0 {
		printf(stdout, "Database is up to date.\n")
		return exitOK
	}
	for _, v := range applied {
		printf(stdout, "Applied %s\n", v)
	}
	return exitOK
}
