package analyze

import "github.com/Hentyphoon/bw-analyzer-cli/internal/replay"

// Opening is the label the classifier gives a player's opening build.
type Opening string

// Every label the classifier can give, defined in this one file
// (PLAN.md section 8). Hand labels in labels.csv must use these exact
// strings. Keep the names fixed once labeling has started.
const (
	// Zerg.
	FourPool    Opening = "4 Pool"
	TwelveHatch Opening = "12 Hatch"
	Overpool    Opening = "Overpool"
	NinePool    Opening = "9 Pool"
	TwelvePool  Opening = "12 Pool"

	// Terran.
	BBS        Opening = "BBS"
	FourteenCC Opening = "14 CC"
	TwoRax     Opening = "2 Rax"
	OneRaxFE   Opening = "1 Rax FE"
	TwoFact    Opening = "2 Fact"
	OneOneOne  Opening = "1-1-1"
	OneFactFE  Opening = "1 Fact FE"

	// Protoss.
	CannonRush   Opening = "Cannon Rush"
	ProxyGateway Opening = "Proxy Gateway"
	ForgeFE      Opening = "Forge FE"
	NexusFirst   Opening = "Nexus First"
	TwoGate      Opening = "2 Gate"
	OneGateFE    Opening = "1 Gate FE"
	Robo         Opening = "Robo"
	Citadel      Opening = "Citadel"
	Stargate     Opening = "Stargate"

	// Any race: no rule matched.
	Other Opening = "Other"
)

// openingsByRace lists each race's labels in rule order, followed by Other.
// It is a read-only lookup table, safe to share between goroutines.
var openingsByRace = map[replay.Race][]Opening{
	replay.Zerg:    {FourPool, TwelveHatch, Overpool, NinePool, TwelvePool, Other},
	replay.Terran:  {BBS, FourteenCC, TwoRax, OneRaxFE, TwoFact, OneOneOne, OneFactFE, Other},
	replay.Protoss: {CannonRush, ProxyGateway, ForgeFE, NexusFirst, TwoGate, OneGateFE, Robo, Citadel, Stargate, Other},
}

// OpeningsFor returns a race's labels in the order its rules are checked,
// ending with Other.
func OpeningsFor(race replay.Race) []Opening {
	return append([]Opening(nil), openingsByRace[race]...)
}

// ParseOpening returns the label with this exact name, and whether it
// exists. Hand labels are checked with it before scoring.
func ParseOpening(name string) (Opening, bool) {
	for _, labels := range openingsByRace {
		for _, o := range labels {
			if string(o) == name {
				return o, true
			}
		}
	}
	return "", false
}
