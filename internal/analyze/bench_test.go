package analyze

import (
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// benchReplay builds a 20-minute 1v1 shaped like a busy real game: about
// 450 APM per player with one command in five ineffective, and a
// production command every 2.5 seconds, including spam-clicked structures
// for the build order de-noising to collapse. The real samples average
// 8,309 build steps over 20 players, about 400 per player.
func benchReplay() *replay.Replay {
	const minutes = 20
	end := at(minutes, 0)
	r := &replay.Replay{Frames: end, Players: []replay.Player{zerg, terran}}

	for f := replay.Frame(0); f < end; f += 3 {
		for _, p := range r.Players {
			r.Actions = append(r.Actions, act(f, p.ID, f%15 != 0))
		}
	}

	names := map[byte][]string{
		zerg.ID:   {"Drone", "Overlord", "Hatchery", "Zergling", "Spawning Pool", "Hydralisk", "Lair", "Metabolic Boost (Zergling Speed)"},
		terran.ID: {"SCV", "Supply Depot", "Marine", "Barracks", "Factory", "Siege Tank (Tank Mode)", "Starport", "Stim Packs"},
	}
	kinds := map[string]replay.ProductionKind{
		"Hatchery": replay.KindBuild, "Spawning Pool": replay.KindBuild, "Supply Depot": replay.KindBuild,
		"Barracks": replay.KindBuild, "Factory": replay.KindBuild, "Starport": replay.KindBuild,
		"Lair": replay.KindBuildingMorph, "Metabolic Boost (Zergling Speed)": replay.KindTech, "Stim Packs": replay.KindTech,
		"Overlord": replay.KindUnitMorph, "Drone": replay.KindUnitMorph, "Zergling": replay.KindUnitMorph, "Hydralisk": replay.KindUnitMorph,
	}
	step := replay.FrameAt(2500 * time.Millisecond)
	for i, f := 0, replay.Frame(0); f < end; i, f = i+1, f+step {
		for _, p := range r.Players {
			name := names[p.ID][i%len(names[p.ID])]
			kind, ok := kinds[name]
			if !ok {
				kind = replay.KindTrain
			}
			if kind != replay.KindBuild {
				r.Production = append(r.Production, prod(f, p.ID, kind, name))
				continue
			}
			// Each structure goes on a new tile and is clicked three times.
			pos := tile(i%120, i/120)
			for click := range 3 {
				r.Production = append(r.Production, build(f+replay.Frame(click*5), p.ID, name, pos))
			}
		}
	}
	return r
}

// BenchmarkPlayerActivity measures the APM, EAPM, and per-minute curve for
// one player.
func BenchmarkPlayerActivity(b *testing.B) {
	r := benchReplay()
	b.ReportAllocs()
	for b.Loop() {
		PlayerActivity(r, zerg.ID)
	}
}

// BenchmarkBuildOrder measures the de-noised build order for one player.
func BenchmarkBuildOrder(b *testing.B) {
	r := benchReplay()
	b.ReportAllocs()
	for b.Loop() {
		BuildOrder(r, terran)
	}
}

// BenchmarkWorkersBefore measures one worker estimate at the end of the
// game, the worst case: it walks every step.
func BenchmarkWorkersBefore(b *testing.B) {
	r := benchReplay()
	steps := BuildOrder(r, terran)
	b.ReportAllocs()
	for b.Loop() {
		WorkersBefore(steps, r.Frames)
	}
}

// BenchmarkAnalyze measures the whole analysis of one replay, as one ingest
// worker runs it.
func BenchmarkAnalyze(b *testing.B) {
	r := benchReplay()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Analyze(r); err != nil {
			b.Fatal(err)
		}
	}
}
