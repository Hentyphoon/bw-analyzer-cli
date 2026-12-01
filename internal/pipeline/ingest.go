package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/analyze"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// Result is the outcome for one replay.
type Result struct {
	ID        int64        // stored replay ID; the existing one for a duplicate
	Status    store.Status // ok, failed, or skipped; empty for a duplicate
	Reason    string       // why it failed or was skipped
	Duplicate bool         // the hash was already stored and nothing was written
}

// IngestBytes runs one replay through the same steps as Run: dedup,
// parse, 1v1 filter, analyze, persist. The returned error is fatal
// (database trouble); a bad replay is a Result with StatusFailed.
func (in *Ingester) IngestBytes(ctx context.Context, fileName string, data []byte) (Result, error) {
	if len(data) > replay.MaxFileSize {
		return in.ingest(ctx, fileName, replay.ContentHash(data), nil, replay.ErrTooLarge, &stats{})
	}
	return in.ingest(ctx, fileName, replay.ContentHash(data), data, nil, &stats{})
}

// ingestFile reads one file and ingests it, counting the outcome in st.
func (in *Ingester) ingestFile(ctx context.Context, path string, st *stats) error {
	st.seen.Add(1)
	name := filepath.Base(path)
	data, hash, readErr := readFile(path)
	if hash == "" {
		// Unreadable (permissions, vanished): without a hash there is no
		// row to write, so it is counted and logged only.
		st.failed.Add(1)
		in.log.Warn("cannot read replay", "file", name, "err", readErr)
		return nil
	}
	_, err := in.ingest(ctx, name, hash, data, readErr, st)
	return err
}

// readFile returns the file's bytes and sha256. A file over the size cap is
// hashed by streaming, never loaded, and returned with replay.ErrTooLarge
// and nil data so it can still be recorded as failed.
func readFile(path string) (data []byte, hash string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing

	data, err = io.ReadAll(io.LimitReader(f, replay.MaxFileSize+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) <= replay.MaxFileSize {
		return data, replay.ContentHash(data), nil
	}
	h := sha256.New()
	h.Write(data) // hash.Hash writes never fail
	if _, err := io.Copy(h, f); err != nil {
		return nil, "", err
	}
	return nil, hex.EncodeToString(h.Sum(nil)), replay.ErrTooLarge
}

// ingest is the per-replay work shared by Run and IngestBytes. readErr is a
// reason the bytes are unusable (too large). Outcomes and stage times are
// added to st.
func (in *Ingester) ingest(ctx context.Context, name, hash string, data []byte, readErr error, st *stats) (Result, error) {
	log := in.log.With("file", name, "hash", hash[:12])

	// Hash before parse: a duplicate costs one indexed lookup, not a parse.
	if !in.cfg.Force {
		id, err := in.lookup(ctx, hash)
		if err != nil {
			return Result{}, err
		}
		if id != 0 {
			st.duplicates.Add(1)
			return Result{ID: id, Duplicate: true}, nil
		}
	}

	rec := store.Record{Hash: hash, FileName: name}
	switch {
	case readErr != nil:
		rec.Status, rec.Reason = store.StatusFailed, readErr.Error()
	default:
		in.build(&rec, data, st)
	}

	start := time.Now()
	id, err := in.save(ctx, rec)
	st.persist.Add(int64(time.Since(start)))
	if errors.Is(err, store.ErrDuplicate) {
		// Another worker stored the same bytes between our lookup and our
		// insert; the unique constraint settled it.
		st.duplicates.Add(1)
		id, err := in.lookup(ctx, hash)
		return Result{ID: id, Duplicate: true}, err
	}
	if err != nil {
		return Result{}, err
	}

	switch rec.Status {
	case store.StatusOK:
		st.ok.Add(1)
	case store.StatusSkipped:
		st.skipped.Add(1)
		log.Debug("skipped replay", "reason", rec.Reason)
	case store.StatusFailed:
		st.failed.Add(1)
		log.Warn("failed replay", "reason", rec.Reason)
	}
	return Result{ID: id, Status: rec.Status, Reason: rec.Reason}, nil
}

// build parses and analyzes data into rec. Nothing here touches the
// database, and a panic anywhere in it (library or our code) turns into a
// failed record instead of killing the worker.
func (in *Ingester) build(rec *store.Record, data []byte, st *stats) {
	defer func() {
		if p := recover(); p != nil {
			rec.Status, rec.Reason = store.StatusFailed, fmt.Sprintf("panic while processing: %v", p)
			rec.Replay, rec.Matchup, rec.Players = nil, "", nil
		}
	}()

	start := time.Now()
	r, err := in.parser.Parse(data)
	st.parse.Add(int64(time.Since(start)))
	if err != nil {
		rec.Status, rec.Reason = store.StatusFailed, err.Error()
		return
	}
	rec.Replay = r

	if reason := r.SkipReason(); reason != "" {
		rec.Status, rec.Reason = store.StatusSkipped, reason
		return
	}

	start = time.Now()
	report, err := analyze.Analyze(r)
	st.analyze.Add(int64(time.Since(start)))
	if err != nil {
		rec.Status, rec.Reason = store.StatusSkipped, r.SkipReason()
		return
	}
	rec.Status = store.StatusOK
	rec.Matchup = report.Matchup
	for _, pr := range report.Players {
		rec.Players = append(rec.Players, toStorePlayer(pr))
	}
}

// toStorePlayer converts one player's analysis into the shape the store
// writes.
func toStorePlayer(pr analyze.PlayerReport) store.Player {
	p := store.Player{
		InGameID:     pr.Player.ID,
		Name:         pr.Player.Name,
		Race:         pr.Player.Race,
		OpponentRace: pr.OpponentRace,
		Result:       pr.Player.Result,
		APM:          pr.Activity.APM,
		EAPM:         pr.Activity.EAPM,
		Redundancy:   pr.Activity.Redundancy,
		// Opening stays empty until the M5 classifier fills it.
	}
	for _, s := range pr.BuildOrder {
		p.BuildOrder = append(p.BuildOrder, store.BuildEvent{Frame: s.Frame, Kind: string(s.Kind), Name: s.Name})
	}
	for _, m := range pr.Activity.Minutes {
		p.Minutes = append(p.Minutes, store.Minute{Minute: m.Minute, Actions: m.Actions, EffectiveActions: m.EffectiveActions})
	}
	return p
}

// dbContext bounds one replay's database work. It is detached from ctx's
// cancellation with WithoutCancel, so a write already under way when Ctrl-C
// arrives still completes instead of being torn down half-done; the
// timeout still stops it from hanging forever.
func (in *Ingester) dbContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), in.cfg.Timeout)
}

// lookup returns the stored ID for hash, or 0 if it is not stored.
func (in *Ingester) lookup(ctx context.Context, hash string) (int64, error) {
	dbCtx, cancel := in.dbContext(ctx)
	defer cancel()
	id, err := in.store.IDByHash(dbCtx, hash)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("checking for duplicate: %w", err)
	}
	return id, nil
}

// save writes one record on the bounded context from dbContext. It returns
// store.ErrDuplicate unwrapped, so the caller can treat it as a duplicate.
func (in *Ingester) save(ctx context.Context, rec store.Record) (int64, error) {
	dbCtx, cancel := in.dbContext(ctx)
	defer cancel()
	id, err := in.store.Save(dbCtx, rec, in.cfg.WriteMode, in.cfg.Force)
	if err != nil && !errors.Is(err, store.ErrDuplicate) {
		return 0, fmt.Errorf("saving %s: %w", rec.FileName, err)
	}
	return id, err
}

// walk sends the path of every .rep file under dir. It stops early, with
// ctx's error, when ctx is cancelled. A directory it cannot read is logged
// and skipped; only a missing or unreadable dir itself is fatal.
func walk(ctx context.Context, log *slog.Logger, dir string, paths chan<- string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return fmt.Errorf("reading %s: %w", dir, err)
			}
			log.Warn("skipping unreadable path", "path", path, "err", err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !isReplay(path) {
			return nil
		}
		select {
		case paths <- path: // blocks while the channel is full: backpressure
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// isReplay reports whether path ends in .rep, in any letter case.
func isReplay(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".rep")
}
