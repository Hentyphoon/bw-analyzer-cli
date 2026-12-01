package main

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/analyze"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// labelRow is one line of the labels CSV: a replay file, a player in it,
// and the opening a person gave that player.
type labelRow struct {
	line   int // line number in the CSV, for error messages
	file   string
	player string
	label  string
}

// evalSets are the accepted values of --set.
var evalSets = []string{"all", "tune", "holdout"}

// runEval implements bwa eval: it classifies every hand-labeled player and
// prints overall accuracy, accuracy per race, and a confusion matrix per
// race. It reads replay files directly and needs no database.
func runEval(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	labelsPath := fs.String("labels", "", "CSV of hand labels with columns file,player,label (required)")
	dir := fs.String("dir", "", "directory the file column is relative to (required)")
	set := fs.String("set", "all", "which labels to score: all, tune (used for tuning rules), or holdout (never used for tuning)")
	fs.Usage = func() {
		printf(stderr, "Usage: bwa eval --labels labels.csv --dir <dir> [--set all|tune|holdout]\n\n"+
			"Scores the opening classifier against hand labels. --set holdout reports\n"+
			"accuracy on the %d%% of replay files held out from tuning.\n\nFlags:\n", analyze.HoldoutPercent)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *labelsPath == "" || *dir == "" || !slices.Contains(evalSets, *set) {
		fs.Usage()
		return exitUsage
	}

	rows, err := readLabels(*labelsPath)
	if err != nil {
		printf(stderr, "bwa eval: %v\n", err)
		return exitFatal
	}

	reports := map[string]analyzedFile{} // each replay is parsed once, however many rows name it
	var cases []analyze.EvalCase
	inSet, problems := 0, 0
	for _, row := range rows {
		if !inEvalSet(*set, row.file) {
			continue
		}
		inSet++
		want, ok := analyze.ParseOpening(row.label)
		if !ok {
			problems++
			printf(stderr, "bwa eval: %s:%d: unknown label %q\n", *labelsPath, row.line, row.label)
			continue
		}
		af, ok := reports[row.file]
		if !ok {
			af = analyzeFile(filepath.Join(*dir, row.file))
			reports[row.file] = af
		}
		if af.err != nil {
			problems++
			printf(stderr, "bwa eval: %s:%d: %s: %v\n", *labelsPath, row.line, row.file, af.err)
			continue
		}
		pr, ok := findPlayer(af.report, row.player)
		if !ok {
			problems++
			printf(stderr, "bwa eval: %s:%d: no player %q in %s\n", *labelsPath, row.line, row.player, row.file)
			continue
		}
		cases = append(cases, analyze.EvalCase{Race: pr.Player.Race, Want: want, Got: pr.Opening})
	}

	if len(cases) == 0 {
		printf(stderr, "bwa eval: none of the %d labeled players in set %q could be scored\n", inSet, *set)
		return exitFatal
	}
	printf(stdout, "Scored %d of %d labeled players in set %q (the file has %d rows).\n",
		len(cases), inSet, *set, len(rows))
	if problems > 0 {
		printf(stdout, "%d rows could not be scored; see the messages above.\n", problems)
	}
	printEvaluation(stdout, analyze.Evaluate(cases))
	return exitOK
}

// inEvalSet reports whether a labeled file belongs to the chosen --set.
func inEvalSet(set, file string) bool {
	switch set {
	case "tune":
		return !analyze.InHoldout(file)
	case "holdout":
		return analyze.InHoldout(file)
	}
	return true
}

// analyzedFile is the analysis of one labeled replay, or why there is none.
type analyzedFile struct {
	report analyze.Report
	err    error
}

// analyzeFile reads, parses, and analyzes one replay for scoring.
func analyzeFile(path string) analyzedFile {
	data, err := readReplayFile(path)
	if err != nil {
		return analyzedFile{err: err}
	}
	r, err := parser.Screp{}.Parse(data)
	if err != nil {
		return analyzedFile{err: err}
	}
	rep, err := analyze.Analyze(r)
	return analyzedFile{report: rep, err: err}
}

// findPlayer returns the competitor whose name matches, ignoring letter
// case: a player's identity is their name.
func findPlayer(rep analyze.Report, name string) (analyze.PlayerReport, bool) {
	for _, pr := range rep.Players {
		if strings.EqualFold(pr.Player.Name, name) {
			return pr, true
		}
	}
	return analyze.PlayerReport{}, false
}

// readLabels reads the labels CSV. A first row of "file,player,label" is
// treated as a header and skipped. Every row must have exactly three
// fields; surrounding spaces are trimmed.
func readLabels(path string) ([]labelRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("reading labels: %w", err)
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing

	cr := csv.NewReader(f)
	cr.FieldsPerRecord = 3
	cr.TrimLeadingSpace = true
	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("reading labels %s: %w", path, err)
	}
	var rows []labelRow
	for i, rec := range records {
		for j := range rec {
			rec[j] = strings.TrimSpace(rec[j])
		}
		if i == 0 && strings.EqualFold(strings.Join(rec, ","), "file,player,label") {
			continue
		}
		rows = append(rows, labelRow{line: i + 1, file: rec[0], player: rec[1], label: rec[2]})
	}
	return rows, nil
}

// printEvaluation prints overall and per-race accuracy, then one confusion
// matrix per race. Rows are the hand labels and columns the classifier's
// labels, numbered so the table stays narrow: column 3 is row 3's label.
func printEvaluation(w io.Writer, ev analyze.Evaluation) {
	printf(w, "\nOverall accuracy: %s\n\n", formatScore(ev.Overall))
	races := []replay.Race{replay.Terran, replay.Protoss, replay.Zerg}
	for _, race := range races {
		if s, ok := ev.ByRace[race]; ok {
			printf(w, "  %s  %s\n", race, formatScore(s))
		}
	}
	for _, race := range races {
		conf := ev.Confusion[race]
		if conf == nil {
			continue
		}
		labels := confusionLabels(race, conf)
		printf(w, "\nConfusion matrix, %s (rows: hand label, columns: classifier)\n\n", race)
		printf(w, "%-18s", "")
		for i := range labels {
			printf(w, "%4d", i+1)
		}
		printf(w, "\n")
		for i, want := range labels {
			printf(w, "%2d %-15s", i+1, want)
			for _, got := range labels {
				if n := conf[want][got]; n > 0 {
					printf(w, "%4d", n)
				} else {
					printf(w, "%4s", ".")
				}
			}
			printf(w, "\n")
		}
	}
}

// confusionLabels returns the labels to show for a race: its own labels in
// rule order, plus any other label that occurs in its cases (for example a
// hand label from another race's list), so no case is hidden.
func confusionLabels(race replay.Race, conf map[analyze.Opening]map[analyze.Opening]int) []analyze.Opening {
	labels := analyze.OpeningsFor(race)
	var extra []analyze.Opening
	add := func(o analyze.Opening) {
		if !slices.Contains(labels, o) && !slices.Contains(extra, o) {
			extra = append(extra, o)
		}
	}
	for want, row := range conf {
		add(want)
		for got := range row {
			add(got)
		}
	}
	slices.Sort(extra)
	return append(labels, extra...)
}

// formatScore prints a score as a percentage with its counts.
func formatScore(s analyze.Score) string {
	return sprintf("%.1f%% (%d of %d)", 100*s.Accuracy(), s.Correct, s.Total)
}
