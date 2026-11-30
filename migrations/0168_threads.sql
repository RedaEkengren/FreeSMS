-- rollback: safe
-- Colleagues talking about a record (#238): a message hangs on a job, a vehicle,
-- a stock unit or a rental booking. A message is a row and so is each edit of
-- it, pointing at the one it replaces, so what was said first is never lost; no
-- message is deleted. A mention is a row beside the message, and reading it is
-- another, so "for me" needs no inbox of its own.
CREATE TABLE thread_messages (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id     uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    record_kind text        NOT NULL CHECK (record_kind IN ('job', 'vehicle', 'stock_unit', 'rental_booking')),
    record_id   uuid        NOT NULL,
    author_id   uuid        NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    body        text        NOT NULL CHECK (length(trim(body)) BETWEEN 1 AND 2000),
    -- The version this one replaces, if it is an edit.
    supersedes  uuid        UNIQUE REFERENCES thread_messages(id) ON DELETE RESTRICT,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX thread_messages_record_idx ON thread_messages (record_kind, record_id, created_at);

CREATE TABLE thread_mentions (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id     uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    message_id  uuid        NOT NULL REFERENCES thread_messages(id) ON DELETE RESTRICT,
    user_id     uuid        NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    UNIQUE (message_id, user_id)
);
CREATE INDEX thread_mentions_user_idx ON thread_mentions (user_id);

CREATE TABLE thread_mention_reads (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id     uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    mention_id  uuid        NOT NULL UNIQUE REFERENCES thread_mentions(id) ON DELETE RESTRICT,
    read_at     timestamptz NOT NULL DEFAULT clock_timestamp()
);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['thread_messages', 'thread_mentions', 'thread_mention_reads'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY shop_isolation ON %I
            USING (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)
            WITH CHECK (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)$p$, t);
        EXECUTE format('REVOKE ALL ON %I FROM freesms_app', t);
        EXECUTE format('GRANT SELECT, INSERT ON %I TO freesms_app', t);
    END LOOP;
END $$;
