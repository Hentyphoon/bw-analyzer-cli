package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/store/storetest"
)

// TestIngestAndMigrateUsage checks that bad flags and a missing DATABASE_URL
// give a usage error before any database work.
func TestIngestAndMigrateUsage(t *testing.T) {
	t.Setenv(databaseURLEnv, "")
	runCLICases(t, []cliCase{
		{"ingest without a directory", []string{"ingest"}, exitUsage, "", "Usage: bwa ingest"},
		{"ingest with two directories", []string{"ingest", "a", "b"}, exitUsage, "", "Usage: bwa ingest"},
		{"ingest with zero workers", []string{"ingest", "a", "--workers", "0"}, exitUsage, "", "Usage: bwa ingest"},
		{"ingest with a bad write mode", []string{"ingest", "a", "--write-mode", "fast"}, exitUsage, "", `unknown write mode "fast"`},
		{"ingest without DATABASE_URL", []string{"ingest", "a"}, exitUsage, "", "DATABASE_URL is not set"},
		{"ingest help", []string{"ingest", "-h"}, exitOK, "", "Usage: bwa ingest"},
		{"migrate with an argument", []string{"migrate", "extra"}, exitUsage, "", "Usage: bwa migrate"},
		{"migrate without DATABASE_URL", []string{"migrate"}, exitUsage, "", "DATABASE_URL is not set"},
	})
}

// TestMigrateAndIngest runs the real commands against a private test
// schema: migrate, ingest a directory, ingest it again. CI has no sample
// replays, so the directory holds files the parser rejects, which must be
// stored as failed; locally the sample replays are ingested too.
func TestMigrateAndIngest(t *testing.T) {
	_, url := storetest.OpenURL(t, 1)
	t.Setenv(databaseURLEnv, url)

	dir := t.TempDir()
	for i, content := range []string{"not a replay", "also not a replay"} {
		name := filepath.Join(dir, "bad"+strconv.Itoa(i)+".rep")
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	samples, _ := filepath.Glob(filepath.Join(replayDir, "*.rep"))
	for _, f := range samples {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	total := 2 + len(samples)

	run1 := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != exitOK {
			t.Fatalf("bwa %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}

	if out := run1("migrate"); !strings.Contains(out, "Applied 0001_init") {
		t.Errorf("first migrate output = %q", out)
	}
	if out := run1("migrate"); !strings.Contains(out, "up to date") {
		t.Errorf("second migrate output = %q", out)
	}

	first := run1("ingest", dir, "--workers", "2")
	for _, want := range []string{
		"files seen    " + strconv.Itoa(total),
		"failed        2",
		"duplicates    0",
		"replays/sec",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("first ingest output missing %q:\n%s", want, first)
		}
	}

	second := run1("ingest", dir, "--write-mode", "rows")
	if !strings.Contains(second, "duplicates    "+strconv.Itoa(total)) {
		t.Errorf("second ingest should find every file already stored:\n%s", second)
	}

	forced := run1("ingest", dir, "--force")
	if !strings.Contains(forced, "duplicates    0") {
		t.Errorf("forced ingest should re-ingest everything:\n%s", forced)
	}
}
