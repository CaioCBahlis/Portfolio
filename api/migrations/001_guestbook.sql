CREATE TABLE guestbook_notes (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    city       text NOT NULL CHECK (char_length(city) <= 40),
    note       text NOT NULL CHECK (char_length(note) BETWEEN 1 AND 140),
    sticker    text NOT NULL CHECK (sticker IN ('dot', 'square', 'tri', 'star')),
    created_at timestamptz NOT NULL DEFAULT now()
);
