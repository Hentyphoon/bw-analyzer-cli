package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store/storetest"
)

// TestBenchMatrix checks the run order from PLAN.md section 13 and that a
// NumCPU equal to a listed worker count is not run twice.
func TestBenchMatrix(t *testing.T) {
	tests := []struct {
		numCPU      int
		wantWorkers []int
	}{
		{numCPU: 12, wantWorkers: []int{1, 1, 2, 4, 8, 12}},
		{numCPU: 8, wantWorkers: []int{1, 1, 2, 4, 8}},
		{numCPU: 6, wantWorkers: []int{1, 1, 2, 4, 8, 6}},
		{numCPU: 1, wantWorkers: []int{1, 1, 2, 4, 8}},
	}
	for _, tt := range tests {
		t.Run(sprintf("%d CPUs", tt.numCPU), func(t *testing.T) {
			runs := benchMatrix(tt.numCPU)
			var workers []int
			for _, r := range runs {
				workers = append(workers, r.workers)
			}
			if !slices.Equal(workers, tt.wantWorkers) {
				t.Errorf("workers = %v, want %v", workers, tt.wantWorkers)
			}
			if runs[0].mode != store.WriteRows || runs[0].name != "Baseline" {
				t.Errorf("first run = %+v, want the rows baseline", runs[0])
			}
			for _, r := range runs[1:] {
				if r.mode != store.WriteCopy {
					t.Errorf("run %+v should use copy", r)
				}
			}
		})
	}
}

// TestWriteBenchReport checks the report's tables, including the speedup
// relative to the first run.
func TestWriteBenchReport(t *testing.T) {
	env := benchEnv{date: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), goVersion: "go1.25.0",
		osArch: "linux/amd64", numCPU: 4, postgres: "17.2", commit: "abc123"}
	results := []benchResult{
		{benchRun{"Baseline", 1, store.WriteRows}, pipeline.Summary{Seen: 10, OK: 8, Skipped: 1, Failed: 1,
			Wall: 10 * time.Second, Parse: time.Second, Analyze: time.Second, Persist: 8 * time.Second}},
		{benchRun{"+ workers", 4, store.WriteCopy}, pipeline.Summary{Seen: 10, OK: 8, Skipped: 1, Failed: 1,
			Wall: 2 * time.Second}},
	}
	var buf bytes.Buffer
	writeBenchReport(&buf, env, "corpus", results)
	out := buf.String()
	for _, want := range []string{
		"| PostgreSQL version | 17.2 |",
		"| Git commit | abc123 |",
		"| Files | 10 |",
		"| Baseline | 1 | rows | 10s | 1.0 | 1.0x |",
		"| + workers | 4 | copy | 2s | 5.0 | 5.0x |",
		"| Baseline | 1 | rows | 1s | 1s | 8s |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
}

// TestBenchUsage checks that bench refuses to run without a directory or
// without the explicit confirmation that it deletes stored replays.
func TestBenchUsage(t *testing.T) {
	t.Setenv(databaseURLEnv, "")
	runCLICases(t, []cliCase{
		{"no directory", []string{"bench", "--confirm-truncate"}, exitUsage, "", "Usage: bwa bench"},
		{"no confirmation", []string{"bench", "corpus"}, exitUsage, "", "refusing to run without --confirm-truncate"},
		{"no DATABASE_URL", []string{"bench", "corpus", "--confirm-truncate"}, exitUsage, "", "DATABASE_URL is not set"},
		{"help", []string{"bench", "-h"}, exitOK, "", "DELETES ALL STORED REPLAYS"},
	})
}

// TestBenchAndProfiles runs bwa bench and an ingest with both profiles
// against a private test schema. The corpus is two files the parser
// rejects, so it runs without sample replays.
func TestBenchAndProfiles(t *testing.T) {
	_, url := storetest.OpenURL(t, 1)
	t.Setenv(databaseURLEnv, url)
	dir := t.TempDir()
	for _, name := range []string{"a.rep", "b.rep"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not a replay "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"bench", dir, "--confirm-truncate"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("bench exit %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{"| Files | 2 |", "| Failed to parse | 2 |", "| Baseline | 1 | rows |", "| + COPY | 1 | copy |", "| + workers | 8 | copy |"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("bench report missing %q:\n%s", want, stdout.String())
		}
	}

	profDir := t.TempDir()
	cpu, mem := filepath.Join(profDir, "cpu.prof"), filepath.Join(profDir, "mem.prof")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"ingest", dir, "--force", "--cpuprofile", cpu, "--memprofile", mem}, &stdout, &stderr); code != exitOK {
		t.Fatalf("ingest exit %d, stderr: %s", code, stderr.String())
	}
	for _, path := range []string{cpu, mem} {
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Errorf("profile %s not written: %v", path, err)
		}
	}
}
