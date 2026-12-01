package analyze

import (
	"fmt"
	"testing"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// TestEvaluate checks the overall and per-race scores and the confusion
// counts on a small hand-built set.
func TestEvaluate(t *testing.T) {
	cases := []EvalCase{
		{replay.Zerg, TwelveHatch, TwelveHatch},
		{replay.Zerg, TwelveHatch, TwelvePool},
		{replay.Zerg, Overpool, Overpool},
		{replay.Terran, OneRaxFE, OneRaxFE},
		{replay.Protoss, ForgeFE, CannonRush},
	}
	ev := Evaluate(cases)
	if ev.Overall != (Score{Total: 5, Correct: 3}) {
		t.Errorf("overall = %+v, want 3 of 5", ev.Overall)
	}
	wantRace := map[replay.Race]Score{
		replay.Zerg:    {Total: 3, Correct: 2},
		replay.Terran:  {Total: 1, Correct: 1},
		replay.Protoss: {Total: 1, Correct: 0},
	}
	for race, want := range wantRace {
		if got := ev.ByRace[race]; got != want {
			t.Errorf("%s score = %+v, want %+v", race, got, want)
		}
	}
	if got := ev.Confusion[replay.Zerg][TwelveHatch][TwelvePool]; got != 1 {
		t.Errorf("Zerg 12 Hatch labeled as 12 Pool = %d, want 1", got)
	}
	if got := ev.Confusion[replay.Zerg][TwelveHatch][TwelveHatch]; got != 1 {
		t.Errorf("Zerg 12 Hatch correct = %d, want 1", got)
	}
	if got := ev.Overall.Accuracy(); got != 0.6 {
		t.Errorf("accuracy = %v, want 0.6", got)
	}
	if got := (Score{}).Accuracy(); got != 0 {
		t.Errorf("empty accuracy = %v, want 0", got)
	}
}

// TestInHoldout checks that the split ignores letter case and holds out
// roughly HoldoutPercent of a large set of names.
func TestInHoldout(t *testing.T) {
	if InHoldout("Game01.rep") != InHoldout("game01.REP") {
		t.Error("the split depends on letter case")
	}
	held := 0
	const n = 2000
	for i := range n {
		name := fmt.Sprintf("replay-%04d.rep", i)
		if InHoldout(name) {
			held++
		}
	}
	if share := 100 * held / n; share < HoldoutPercent-5 || share > HoldoutPercent+5 {
		t.Errorf("held out %d%% of names, want about %d%%", share, HoldoutPercent)
	}
}
