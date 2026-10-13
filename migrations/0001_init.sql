-- Initial schema (PLAN.md section 9).

CREATE TABLE replays (
  id            BIGSERIAL PRIMARY KEY,
  content_hash  TEXT NOT NULL UNIQUE,             -- sha256 hex of file bytes
  file_name     TEXT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('ok','failed','skipped')),
  status_reason TEXT,
  map_name      TEXT,
  version       TEXT,                             -- version range reported by the library
  game_type     TEXT,
  frames        INT,
  played_at     TIMESTAMPTZ,
  matchup       TEXT,
  ingested_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE players (
  id            BIGSERIAL PRIMARY KEY,
  replay_id     BIGINT NOT NULL REFERENCES replays(id) ON DELETE CASCADE,
  ingame_id     SMALLINT NOT NULL,
  name          TEXT NOT NULL,
  race          CHAR(1) NOT NULL CHECK (race IN ('T','P','Z')),
  opponent_race CHAR(1) NOT NULL CHECK (opponent_race IN ('T','P','Z')),
  result        TEXT NOT NULL CHECK (result IN ('win','loss','unknown')),
  apm           REAL NOT NULL,
  eapm          REAL NOT NULL,
  redundancy    REAL NOT NULL,
  opening       TEXT NOT NULL,
  UNIQUE (replay_id, ingame_id)
);
CREATE INDEX players_name_idx    ON players (lower(name));
CREATE INDEX players_matchup_idx ON players (race, opponent_race);

CREATE TABLE build_events (
  player_id BIGINT NOT NULL REFERENCES players(id) ON DELETE CASCADE,
  seq       INT NOT NULL,
  frame     INT NOT NULL,
  kind      TEXT NOT NULL CHECK (kind IN ('structure','unit','research')),
  name      TEXT NOT NULL,
  PRIMARY KEY (player_id, seq)
);

CREATE TABLE apm_minutes (
  player_id         BIGINT NOT NULL REFERENCES players(id) ON DELETE CASCADE,
  minute            INT NOT NULL,
  actions           INT NOT NULL,
  effective_actions INT NOT NULL,
  PRIMARY KEY (player_id, minute)
);
