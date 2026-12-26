-- The rest of the editable metadata set on a staged item. bookdrop_items
-- held five of the twelve fields a sidecar carries (title, author,
-- description, language, isbn), so the other seven were read at ingest
-- and lost before Approve could copy them onto the book.
--
-- published_date is text, as the sidecar has it: "1925" is a published
-- date a DATE column could not hold.
ALTER TABLE bookdrop_items
    ADD COLUMN subtitle       TEXT    NOT NULL DEFAULT '',
    ADD COLUMN publisher      TEXT    NOT NULL DEFAULT '',
    ADD COLUMN published_date TEXT    NOT NULL DEFAULT '',
    ADD COLUMN series         TEXT    NOT NULL DEFAULT '',
    ADD COLUMN series_index   INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN tags           TEXT[]  NOT NULL DEFAULT '{}',
    ADD COLUMN genres         TEXT[]  NOT NULL DEFAULT '{}';
