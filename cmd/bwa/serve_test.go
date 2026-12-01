package main

import "testing"

// TestServeUsage checks that bad flags and a missing DATABASE_URL are
// usage errors, reported before anything listens.
func TestServeUsage(t *testing.T) {
	t.Setenv(databaseURLEnv, "")
	runCLICases(t, []cliCase{
		{"extra argument", []string{"serve", "extra"}, exitUsage, "", "Usage: bwa serve"},
		{"zero upload concurrency", []string{"serve", "--max-upload-concurrency", "0"}, exitUsage, "", "Usage: bwa serve"},
		{"no DATABASE_URL", []string{"serve"}, exitUsage, "", "DATABASE_URL is not set"},
		{"help", []string{"serve", "-h"}, exitOK, "", "--max-upload-concurrency"},
	})
}
