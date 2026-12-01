// Package storetest opens a migrated store in a private schema for
// integration tests. Tests skip unless TEST_DATABASE_URL is set.
//
// Each test gets its own schema, dropped and recreated at the start, so
// tests in different packages can run at the same time against one
// database without seeing each other's rows.
package storetest

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// EnvVar names the database used by integration tests.
const EnvVar = "TEST_DATABASE_URL"

// Open returns a store whose connections use a fresh schema named after
// the test, with every migration applied. It is closed when the test ends.
func Open(t testing.TB, maxConns int32) *store.Store {
	t.Helper()
	ctx := context.Background()
	s, _ := OpenURL(t, maxConns)
	if _, err := s.Migrate(ctx); err != nil {
		t.Fatalf("migrating test schema: %v", err)
	}
	return s
}

// OpenURL is Open without the migrations. It also returns the connection
// string with the schema set, for tests that open their own store.
func OpenURL(t testing.TB, maxConns int32) (*store.Store, string) {
	t.Helper()
	base := lookupEnv(t)
	ctx := context.Background()

	schema := schemaName(t.Name())
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connecting to %s: %v", EnvVar, err)
	}
	ident := pgx.Identifier{schema}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+ident+" CASCADE; CREATE SCHEMA "+ident); err != nil {
		t.Fatalf("creating schema %s: %v", schema, err)
	}
	_ = conn.Close(ctx)

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("%s must be a URL: %v", EnvVar, err)
	}
	q := u.Query()
	q.Set("search_path", schema) // pgx sends unknown URL parameters as session settings
	u.RawQuery = q.Encode()

	s, err := store.Open(ctx, u.String(), maxConns)
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}
	t.Cleanup(s.Close)
	return s, u.String()
}

// RequireDB skips the test unless TEST_DATABASE_URL is set. Use it at the
// top of a test that only opens stores inside subtests.
func RequireDB(t testing.TB) {
	t.Helper()
	lookupEnv(t)
}

// lookupEnv returns TEST_DATABASE_URL, skipping the test when it is unset.
func lookupEnv(t testing.TB) string {
	t.Helper()
	v := strings.TrimSpace(os.Getenv(EnvVar))
	if v == "" {
		t.Skipf("%s not set; skipping integration test", EnvVar)
	}
	return v
}

// schemaName turns a test name into a valid Postgres identifier under the
// 63-byte limit. The hash keeps long subtest names that share a prefix apart.
func schemaName(test string) string {
	s := regexp.MustCompile(`[^a-z0-9_]+`).ReplaceAllString(strings.ToLower(test), "_")
	if len(s) > 40 {
		s = s[:40]
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(test)) // hash.Hash writes never fail
	return fmt.Sprintf("t_%s_%08x", s, h.Sum32())
}
