#!/bin/sh
# Smoke test of the packaged app, from a clean checkout: build and start the
# compose stack, upload a real replay, and query what was stored. Needs
# Docker, Go, and curl. CI runs it on every push; locally, `make smoke`.
#
# The replay is screp's public sample (Apache-2.0), read from the Go module
# cache, because nothing under testdata/ is committed.
set -eu

BASE=${BASE:-http://localhost:8080}
tmp=$(mktemp -d)

cleanup() {
	docker compose logs app >"$tmp/app.log" 2>&1 || true
	docker compose down -v >/dev/null 2>&1 || true
}
fail() {
	echo "smoke test FAILED: $*" >&2
	echo "--- app log" >&2
	docker compose logs app >&2 || true
	exit 1
}
trap cleanup EXIT

go mod download github.com/icza/screp
sample="$(go list -m -f '{{.Dir}}' github.com/icza/screp)/repparser/testdata/shieldbattery_raw_trailing_0x78.rep"
[ -f "$sample" ] || fail "sample replay not found at $sample"

docker compose up -d --build

# Wait up to 60 s for the API to answer: migrate runs first, then the app.
i=0
until curl -fs "$BASE/healthz" >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -le 60 ] || fail "API not healthy after 60 s"
	sleep 1
done
echo "healthz ok"

# status METHOD-ARGS... prints only the HTTP status, saving the body.
status() {
	curl -s -o "$tmp/body" -w '%{http_code}' "$@"
}

code=$(status -F "file=@$sample;filename=zvt.rep" "$BASE/replays")
[ "$code" = 201 ] || fail "upload: status $code, want 201: $(cat "$tmp/body")"
echo "upload ok: $(cat "$tmp/body")"

code=$(status -F "file=@$sample;filename=again.rep" "$BASE/replays")
[ "$code" = 200 ] || fail "second upload: status $code, want 200 (duplicate): $(cat "$tmp/body")"
echo "duplicate upload ok"

printf 'not a replay' >"$tmp/bad.rep"
code=$(status -F "file=@$tmp/bad.rep" "$BASE/replays")
[ "$code" = 422 ] || fail "bad upload: status $code, want 422: $(cat "$tmp/body")"
echo "bad upload rejected ok"

code=$(status "$BASE/players/%5Bz%5Dhome/openings?vs=T")
[ "$code" = 200 ] || fail "scouting report: status $code: $(cat "$tmp/body")"
grep -q '"12 Hatch"' "$tmp/body" || fail "scouting report missing 12 Hatch: $(cat "$tmp/body")"
echo "scouting report ok: $(cat "$tmp/body")"

code=$(status "$BASE/stats/matchups")
[ "$code" = 200 ] || fail "matchup stats: status $code"
grep -q '"matchup":"TvZ","games":1' "$tmp/body" || fail "matchup stats missing the TvZ game: $(cat "$tmp/body")"
echo "matchup stats ok"

echo "smoke test passed"
