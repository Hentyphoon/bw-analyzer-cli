package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeLabels writes a labels CSV into a temporary directory.
func writeLabels(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "labels.csv")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEvalUsage checks flag errors and an unreadable or malformed labels
// file.
func TestEvalUsage(t *testing.T) {
	badCSV := writeLabels(t, "file,player\nonly,two\n")
	runCLICases(t, []cliCase{
		{"no flags", []string{"eval"}, exitUsage, "", "Usage: bwa eval"},
		{"no dir", []string{"eval", "--labels", "x.csv"}, exitUsage, "", "Usage: bwa eval"},
		{"bad set", []string{"eval", "--labels", "x.csv", "--dir", ".", "--set", "train"}, exitUsage, "", "Usage: bwa eval"},
		{"missing labels file", []string{"eval", "--labels", "does-not-exist.csv", "--dir", "."}, exitFatal, "", "reading labels"},
		{"wrong column count", []string{"eval", "--labels", badCSV, "--dir", "."}, exitFatal, "", "wrong number of fields"},
		{"help", []string{"eval", "-h"}, exitOK, "", "held out from tuning"},
	})
}

// TestEvalNothingScorable checks that rows with an unknown label or a
// missing replay are reported, and that a run with nothing to score fails.
func TestEvalNothingScorable(t *testing.T) {
	labels := writeLabels(t, "file,player,label\nmissing.rep,someone,12 Hatch\nmissing.rep,someone,Twelve Hatch\n")
	runCLICases(t, []cliCase{
		{"no row scorable", []string{"eval", "--labels", labels, "--dir", t.TempDir()}, exitFatal, "",
			"none of the 2 labeled players"},
		{"unknown label reported with its line", []string{"eval", "--labels", labels, "--dir", t.TempDir()}, exitFatal, "",
			`labels.csv:3: unknown label "Twelve Hatch"`},
	})
}

// TestEvalSample scores two labels on the screp sample, one right and one
// wrong, plus a row naming a player who is not in the game.
func TestEvalSample(t *testing.T) {
	requireSample(t)
	file := filepath.Base(sample)
	labels := writeLabels(t, "file,player,label\n"+
		file+",[Z]HOME,12 Hatch\n"+ // right; the name matches regardless of case
		file+",IlIIlIlIlIIllII,2 Rax\n"+ // wrong: the classifier says 1 Rax FE
		file+",nobody,BBS\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"eval", "--labels", labels, "--dir", replayDir}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	for _, want := range []string{
		"Scored 2 of 3 labeled players",
		"1 rows could not be scored",
		"Overall accuracy: 50.0% (1 of 2)",
		"Z  100.0% (1 of 1)",
		"T  0.0% (0 of 1)",
		"Confusion matrix, Z",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout.String())
		}
	}
	if !strings.Contains(stderr.String(), `no player "nobody"`) {
		t.Errorf("stderr should name the missing player: %s", stderr.String())
	}
}

// TestInEvalSet checks that tune and holdout split every file and that all
// keeps every file.
func TestInEvalSet(t *testing.T) {
	for _, file := range []string{"a.rep", "b.rep", "game-0042.rep", "Game-0042.REP"} {
		tune, holdout := inEvalSet("tune", file), inEvalSet("holdout", file)
		if tune == holdout {
			t.Errorf("%s: tune = %v and holdout = %v, want exactly one", file, tune, holdout)
		}
		if !inEvalSet("all", file) {
			t.Errorf("%s: not in set all", file)
		}
	}
}
