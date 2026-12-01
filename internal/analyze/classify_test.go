package analyze

import (
	"testing"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// steps builds a build order from names, one step per second from 0:01.
// Drones, SCVs, Probes, and Overlords are units; everything else is a
// structure.
func steps(names ...string) []BuildStep {
	var out []BuildStep
	for i, n := range names {
		kind := Structure
		switch n {
		case "Drone", "SCV", "Probe", "Overlord":
			kind = Unit
		}
		out = append(out, step(at(0, i+1), kind, n))
	}
	return out
}

// repeat returns name n times, for runs of workers.
func repeat(name string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = name
	}
	return out
}

// seq joins name lists, so a case can read as a build.
func seq(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// one wraps a single name for seq.
func one(names ...string) []string { return names }

// TestClassifyZerg checks each Zerg rule, the worker-count boundaries, and
// that an earlier rule wins when two match.
func TestClassifyZerg(t *testing.T) {
	tests := []struct {
		name  string
		build []string
		want  Opening
	}{
		{"4 pool at 5 workers", seq(repeat("Drone", 1), one("Spawning Pool")), FourPool},
		{"4 pool boundary: 6 workers", seq(repeat("Drone", 2), one("Spawning Pool")), FourPool},
		{"7 workers is no longer 4 pool", seq(repeat("Drone", 3), one("Spawning Pool")), NinePool},
		{"4 pool beats an earlier hatchery", seq(one("Hatchery"), one("Spawning Pool")), FourPool},
		{"12 hatch", seq(repeat("Drone", 5), one("Overlord"), repeat("Drone", 3), one("Hatchery", "Spawning Pool")), TwelveHatch},
		{"hatch with no pool at all", seq(repeat("Drone", 8), one("Hatchery")), TwelveHatch},
		{"overpool", seq(repeat("Drone", 5), one("Overlord", "Spawning Pool")), Overpool},
		{"9 pool, overlord after", seq(repeat("Drone", 5), one("Spawning Pool", "Overlord")), NinePool},
		{"9 pool boundary: 10 workers is 12 pool", seq(repeat("Drone", 5), one("Overlord"), repeat("Drone", 1), one("Spawning Pool", "Hatchery")), TwelvePool},
		{"12 pool", seq(repeat("Drone", 5), one("Overlord"), repeat("Drone", 3), one("Spawning Pool", "Hatchery")), TwelvePool},
		{"nothing ordered", nil, Other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Classify(OpeningInput{Race: replay.Zerg, Steps: steps(tt.build...)})
			if got != tt.want {
				t.Errorf("Classify = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestClassifyTerran checks each Terran rule and the order between them.
func TestClassifyTerran(t *testing.T) {
	tests := []struct {
		name  string
		build []string
		want  Opening
	}{
		{"BBS", one("Barracks", "Barracks", "Supply Depot"), BBS},
		{"BBS beats 2 rax", one("Barracks", "Barracks", "Supply Depot", "Factory"), BBS},
		{"14 CC", one("Supply Depot", "Command Center", "Barracks"), FourteenCC},
		{"2 rax", one("Supply Depot", "Barracks", "Barracks", "Factory"), TwoRax},
		{"2 rax, one base, no factory", one("Supply Depot", "Barracks", "Barracks"), TwoRax},
		{"1 rax FE", one("Supply Depot", "Barracks", "Command Center", "Barracks", "Factory"), OneRaxFE},
		{"2 fact", one("Supply Depot", "Barracks", "Factory", "Factory", "Command Center"), TwoFact},
		{"1-1-1", one("Supply Depot", "Barracks", "Factory", "Starport", "Command Center"), OneOneOne},
		{"2 fact beats 1-1-1", one("Supply Depot", "Barracks", "Factory", "Factory", "Starport", "Command Center"), TwoFact},
		{"1 fact FE", one("Supply Depot", "Barracks", "Factory", "Command Center", "Starport"), OneFactFE},
		{"1 fact, never expands", one("Supply Depot", "Barracks", "Factory"), Other},
		{"nothing ordered", nil, Other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Classify(OpeningInput{Race: replay.Terran, Steps: steps(tt.build...)})
			if got != tt.want {
				t.Errorf("Classify = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestClassifyProtoss checks each Protoss rule, including the proxy
// distance boundary and the time limits on proxies. The starts are 1000
// pixels apart, so the proxy distance is anything past 400.
func TestClassifyProtoss(t *testing.T) {
	start, oppStart := &replay.Point{X: 0, Y: 0}, &replay.Point{X: 1000, Y: 0}
	placed := func(f replay.Frame, name string, x int) Placement {
		return Placement{Frame: f, Name: name, Pos: replay.Point{X: x, Y: 0}}
	}
	forgeFE := one("Pylon", "Forge", "Nexus", "Gateway", "Cybernetics Core")
	tests := []struct {
		name       string
		build      []string
		placements []Placement
		noStarts   bool
		want       Opening
	}{
		{"cannon rush", forgeFE, []Placement{placed(at(2, 0), "Photon Cannon", 600)}, false, CannonRush},
		{"cannon at exactly 40% is not a proxy", forgeFE, []Placement{placed(at(2, 0), "Photon Cannon", 400)}, false, ForgeFE},
		{"cannon just past 40% is a proxy", forgeFE, []Placement{placed(at(2, 0), "Photon Cannon", 401)}, false, CannonRush},
		{"far cannon after 4:00 is an expansion, not a rush", forgeFE, []Placement{placed(at(9, 0), "Photon Cannon", 700)}, false, ForgeFE},
		{"proxy cannon needs forge before gateway", one("Pylon", "Gateway", "Forge", "Cybernetics Core"), []Placement{placed(at(2, 0), "Photon Cannon", 600)}, false, Other},
		{"unknown starts: no proxy", forgeFE, []Placement{placed(at(2, 0), "Photon Cannon", 600)}, true, ForgeFE},
		{"proxy gateway", one("Pylon", "Gateway", "Gateway"), []Placement{placed(at(1, 30), "Gateway", 700)}, false, ProxyGateway},
		{"proxy gateway after 2:30 does not count", one("Pylon", "Gateway", "Gateway", "Cybernetics Core"), []Placement{placed(at(2, 31), "Gateway", 700)}, false, TwoGate},
		{"forge FE", forgeFE, nil, false, ForgeFE},
		{"nexus first", one("Pylon", "Nexus", "Gateway", "Cybernetics Core"), nil, false, NexusFirst},
		{"nexus, forge, gateway reads as forge FE (rule order)", one("Pylon", "Nexus", "Forge", "Gateway", "Cybernetics Core"), nil, false, ForgeFE},
		{"2 gate", one("Pylon", "Gateway", "Gateway", "Cybernetics Core"), nil, false, TwoGate},
		{"1 gate FE", one("Pylon", "Gateway", "Cybernetics Core", "Nexus", "Robotics Facility"), nil, false, OneGateFE},
		{"robo", one("Pylon", "Gateway", "Cybernetics Core", "Robotics Facility", "Nexus"), nil, false, Robo},
		{"citadel", one("Pylon", "Gateway", "Cybernetics Core", "Citadel of Adun"), nil, false, Citadel},
		{"stargate", one("Pylon", "Gateway", "Cybernetics Core", "Stargate"), nil, false, Stargate},
		{"gateway, nexus, core falls through to its tech (rule order)", one("Pylon", "Gateway", "Nexus", "Cybernetics Core", "Stargate"), nil, false, Stargate},
		{"nothing ordered", nil, nil, false, Other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := OpeningInput{Race: replay.Protoss, Steps: steps(tt.build...), Placements: tt.placements, Start: start, OpponentStart: oppStart}
			if tt.noStarts {
				in.Start, in.OpponentStart = nil, nil
			}
			if got := Classify(in); got != tt.want {
				t.Errorf("Classify = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestClassifyUnknownRace checks that a race without rules is Other.
func TestClassifyUnknownRace(t *testing.T) {
	if got := Classify(OpeningInput{Race: replay.RaceUnknown, Steps: steps("Barracks", "Barracks")}); got != Other {
		t.Errorf("Classify = %q, want Other", got)
	}
}

// TestOpeningLabels checks that every race ends with Other, that no label
// is listed twice, and that ParseOpening finds every label and nothing else.
func TestOpeningLabels(t *testing.T) {
	seen := map[Opening]bool{}
	for _, race := range []replay.Race{replay.Zerg, replay.Terran, replay.Protoss} {
		labels := OpeningsFor(race)
		if labels[len(labels)-1] != Other {
			t.Errorf("%s labels do not end with Other: %v", race, labels)
		}
		for _, o := range labels {
			if o != Other && seen[o] {
				t.Errorf("label %q listed twice", o)
			}
			seen[o] = true
			if got, ok := ParseOpening(string(o)); !ok || got != o {
				t.Errorf("ParseOpening(%q) = %q, %v", o, got, ok)
			}
		}
	}
	for _, bad := range []string{"", "12 hatch", "Twelve Hatch", "3 Hatch"} {
		if _, ok := ParseOpening(bad); ok {
			t.Errorf("ParseOpening(%q) accepted an unknown label", bad)
		}
	}
}

// TestAnalyzeFillsOpening checks that Analyze classifies each player with
// the opponent's start location for proxies.
func TestAnalyzeFillsOpening(t *testing.T) {
	p1 := replay.Player{ID: 0, Race: replay.Protoss, Team: 1, Human: true, Start: &replay.Point{X: 0, Y: 0}}
	p2 := replay.Player{ID: 1, Race: replay.Terran, Team: 2, Human: true, Start: &replay.Point{X: 1000, Y: 0}}
	r := &replay.Replay{
		Frames:  at(10, 0),
		Players: []replay.Player{p1, p2},
		Production: []replay.ProductionCmd{
			build(at(0, 30), 0, "Pylon", tile(1, 1)),
			build(at(1, 0), 0, "Forge", tile(2, 2)),
			build(at(2, 0), 0, "Photon Cannon", &replay.Point{X: 700, Y: 0}),
			build(at(2, 30), 0, "Gateway", tile(3, 3)),
			build(at(0, 40), 1, "Supply Depot", &replay.Point{X: 990, Y: 0}),
			build(at(1, 10), 1, "Command Center", &replay.Point{X: 800, Y: 0}),
			build(at(1, 30), 1, "Barracks", &replay.Point{X: 980, Y: 32}),
		},
	}
	rep, err := Analyze(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Players[0].Opening; got != CannonRush {
		t.Errorf("Protoss opening = %q, want Cannon Rush", got)
	}
	if got := rep.Players[1].Opening; got != FourteenCC {
		t.Errorf("Terran opening = %q, want 14 CC", got)
	}
}
