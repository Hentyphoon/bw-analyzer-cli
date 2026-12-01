package analyze

import (
	"math"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// ProxyShare decides what counts as a proxy structure: one placed farther
// from the player's own start location than this share of the distance
// between the two start locations. A share rather than a fixed distance
// works on any map size.
const ProxyShare = 0.4

// ProxyGatewayBy is the latest a proxy Gateway may be ordered for the
// Proxy Gateway opening.
const ProxyGatewayBy = 2*time.Minute + 30*time.Second

// ProxyCannonBy is the latest a proxy Photon Cannon may be ordered for the
// Cannon Rush opening. PLAN.md sets no limit, but build orders cover the
// whole game, and in the samples three Forge FE players later put cannons
// at expansions past the proxy distance, which read as Cannon Rush. A rush
// places its cannons in the first three minutes. Provisional until it is
// checked against hand labels.
const ProxyCannonBy = 4 * time.Minute

// Placement is one effective build command: a structure ordered at a
// position. The classifier uses placements to find proxies, because build
// order steps carry no position.
type Placement struct {
	Frame replay.Frame
	Name  string
	Pos   replay.Point
}

// OpeningInput is everything the classifier looks at for one player.
type OpeningInput struct {
	Race       replay.Race
	Steps      []BuildStep // the de-noised build order, from BuildOrder
	Placements []Placement // every effective build command, for proxies
	// Start and OpponentStart are the two start locations. When either is
	// nil the distance is unknown and no structure counts as a proxy.
	Start, OpponentStart *replay.Point
}

// never stands for an order that never happened. It sorts after every real
// frame, so "A before B" reads naturally: true when A happened and B never
// did, false when A never happened.
const never = replay.Frame(math.MaxInt32)

// techStructures are the Protoss tech buildings the classifier tells apart.
var techStructures = map[string]bool{"Robotics Facility": true, "Citadel of Adun": true, "Stargate": true}

// Classify labels a player's opening with the rules of PLAN.md section 8.
// Each race's rules are checked top to bottom and the first match wins, so
// the order of the cases is part of the definition. A race without rules,
// or a build no rule matches, is Other.
//
// "Second Hatchery", "second Command Center", and "second Nexus" in the
// plan mean the first one ordered: every player starts with one.
func Classify(in OpeningInput) Opening {
	switch in.Race {
	case replay.Zerg:
		return classifyZerg(in.Steps)
	case replay.Terran:
		return classifyTerran(in.Steps)
	case replay.Protoss:
		return classifyProtoss(in)
	}
	return Other
}

// classifyZerg applies the Zerg rules. Worker counts come from
// WorkersBefore at the Spawning Pool order.
func classifyZerg(steps []BuildStep) Opening {
	pool := nth(steps, "Spawning Pool", 1)
	hatch := nth(steps, "Hatchery", 1)
	overlord := nth(steps, "Overlord", 1)
	workers := WorkersBefore(steps, pool) // only used when the pool exists

	switch {
	case pool != never && workers <= 6:
		return FourPool
	case hatch < pool:
		return TwelveHatch
	case pool != never && workers <= 9 && overlord < pool:
		return Overpool
	case pool != never && workers <= 9:
		return NinePool
	case pool < hatch && workers >= 10:
		return TwelvePool
	}
	return Other
}

// classifyTerran applies the Terran rules.
func classifyTerran(steps []BuildStep) Opening {
	rax1, rax2 := nth(steps, "Barracks", 1), nth(steps, "Barracks", 2)
	depot := nth(steps, "Supply Depot", 1)
	cc := nth(steps, "Command Center", 1)
	fact1, fact2 := nth(steps, "Factory", 1), nth(steps, "Factory", 2)
	port := nth(steps, "Starport", 1)

	switch {
	case rax2 < depot:
		return BBS
	case cc < rax1:
		return FourteenCC
	case rax2 < min(fact1, cc):
		return TwoRax
	case cc < fact1:
		return OneRaxFE
	case fact2 < cc:
		return TwoFact
	case fact1 < cc && port < cc:
		return OneOneOne
	case cc != never && fact1 < cc:
		return OneFactFE
	}
	return Other
}

// classifyProtoss applies the Protoss rules. Only the first two need
// positions, for the proxy checks.
func classifyProtoss(in OpeningInput) Opening {
	steps := in.Steps
	forge := nth(steps, "Forge", 1)
	gate1, gate2 := nth(steps, "Gateway", 1), nth(steps, "Gateway", 2)
	core := nth(steps, "Cybernetics Core", 1)
	nexus := nth(steps, "Nexus", 1)
	tech, techName := firstTech(steps)

	switch {
	case forge < gate1 && hasProxy(in, "Photon Cannon", replay.FrameAt(ProxyCannonBy)):
		return CannonRush
	case hasProxy(in, "Gateway", replay.FrameAt(ProxyGatewayBy)):
		return ProxyGateway
	case forge < gate1 && nexus < core:
		return ForgeFE
	case nexus < gate1:
		return NexusFirst
	case gate2 < core:
		return TwoGate
	case core < nexus && nexus < tech:
		return OneGateFE
	case techName == "Robotics Facility" && core < tech:
		return Robo
	case techName == "Citadel of Adun":
		return Citadel
	case techName == "Stargate":
		return Stargate
	}
	return Other
}

// nth returns the frame of the nth order (counting from 1) of name in
// steps, or never if there were fewer than n.
func nth(steps []BuildStep, name string, n int) replay.Frame {
	for _, s := range steps {
		if s.Name != name {
			continue
		}
		if n--; n == 0 {
			return s.Frame
		}
	}
	return never
}

// firstTech returns the frame and name of the first Protoss tech structure
// ordered, or never and "" if there was none.
func firstTech(steps []BuildStep) (replay.Frame, string) {
	for _, s := range steps {
		if techStructures[s.Name] {
			return s.Frame, s.Name
		}
	}
	return never, ""
}

// hasProxy reports whether the player ordered name as a proxy before frame
// before.
func hasProxy(in OpeningInput, name string, before replay.Frame) bool {
	for _, pl := range in.Placements {
		if pl.Name == name && pl.Frame < before && isProxy(pl.Pos, in.Start, in.OpponentStart) {
			return true
		}
	}
	return false
}

// isProxy reports whether pos is farther from start than ProxyShare of the
// distance between the two starts. Exactly at the boundary is not a proxy.
func isProxy(pos replay.Point, start, oppStart *replay.Point) bool {
	if start == nil || oppStart == nil {
		return false
	}
	between := distance(*start, *oppStart)
	return between > 0 && distance(*start, pos) > ProxyShare*between
}

// distance is the straight-line distance between two points, in pixels.
func distance(a, b replay.Point) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

// placements returns the effective build commands of a player, in order.
func placements(r *replay.Replay, playerID byte) []Placement {
	var out []Placement
	for _, pc := range r.Production {
		if pc.PlayerID == playerID && pc.Effective && pc.Kind == replay.KindBuild && pc.Pos != nil {
			out = append(out, Placement{Frame: pc.Frame, Name: pc.Name, Pos: *pc.Pos})
		}
	}
	return out
}
