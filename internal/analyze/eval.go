package analyze

import (
	"hash/fnv"
	"strings"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// EvalCase is one hand-labeled player and the classifier's label for them.
type EvalCase struct {
	Race replay.Race
	Want Opening // the hand label
	Got  Opening // what Classify said
}

// Score counts cases and how many the classifier got right.
type Score struct {
	Total, Correct int
}

// Accuracy is Correct over Total, or 0 when there are no cases.
func (s Score) Accuracy() float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.Correct) / float64(s.Total)
}

// Evaluation summarizes how well the classifier matched the hand labels.
type Evaluation struct {
	Overall Score
	ByRace  map[replay.Race]Score
	// Confusion counts cases per race, by hand label (the row), then by the
	// classifier's label (the column). The diagonal is the correct cases.
	Confusion map[replay.Race]map[Opening]map[Opening]int
}

// Evaluate scores the classifier's labels against the hand labels.
func Evaluate(cases []EvalCase) Evaluation {
	ev := Evaluation{
		ByRace:    map[replay.Race]Score{},
		Confusion: map[replay.Race]map[Opening]map[Opening]int{},
	}
	for _, c := range cases {
		correct := 0
		if c.Want == c.Got {
			correct = 1
		}
		ev.Overall.Total++
		ev.Overall.Correct += correct
		rs := ev.ByRace[c.Race]
		rs.Total++
		rs.Correct += correct
		ev.ByRace[c.Race] = rs

		if ev.Confusion[c.Race] == nil {
			ev.Confusion[c.Race] = map[Opening]map[Opening]int{}
		}
		if ev.Confusion[c.Race][c.Want] == nil {
			ev.Confusion[c.Race][c.Want] = map[Opening]int{}
		}
		ev.Confusion[c.Race][c.Want][c.Got]++
	}
	return ev
}

// HoldoutPercent is the share of labeled replay files held out from rule
// tuning, so accuracy can be reported on labels the rules were not fitted
// to (docs/goals.md).
const HoldoutPercent = 30

// InHoldout reports whether a labeled replay file belongs to the held-out
// set. The split hashes the file name (ignoring letter case), so it is the
// same on every run and machine, and both players of one replay always
// land on the same side.
func InHoldout(file string) bool {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(file))) // hash.Hash writes never fail
	return h.Sum32()%100 < HoldoutPercent
}
