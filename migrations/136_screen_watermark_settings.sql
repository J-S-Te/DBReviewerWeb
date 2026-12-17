CREATE TABLE screen_watermark_settings (
    version bigint PRIMARY KEY CHECK (version > 0),
    text text NOT NULL CHECK (char_length(text) <= 40),
    changed_by uuid REFERENCES access_accounts(id),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

INSERT INTO screen_watermark_settings (version, text) VALUES (1, '');
