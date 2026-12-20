-- Songs visitors added to the shared playlist. Postgres is the record; synced_at
-- is set once the song is on the Spotify playlist too.
CREATE TABLE song_suggestions (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    track_id   text NOT NULL UNIQUE CHECK (track_id ~ '^[0-9A-Za-z]{22}$'),
    title      text NOT NULL,
    artist     text NOT NULL,
    url        text NOT NULL,
    cover      text NOT NULL,
    added_by   text NOT NULL CHECK (char_length(added_by) <= 40),
    created_at timestamptz NOT NULL DEFAULT now(),
    synced_at  timestamptz
);
CREATE INDEX song_suggestions_unsynced ON song_suggestions (id) WHERE synced_at IS NULL;
