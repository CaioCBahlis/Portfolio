-- One row: the last Spotify data, so a restart neither loses it nor asks again too soon.
CREATE TABLE music_cache (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    state    jsonb NOT NULL
);
