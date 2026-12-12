-- rollback: safe
-- A new table the previous release never reads, a CHECK widened by one value
-- it never writes, and the job trigger replaced by one that does what the
-- old one did for every job the previous release opens: it never says how
-- long a job is to hold its car, and then the block is open-ended as before.
--
-- A job blocks its car from when it is opened with no end (0070, 0073), so a
-- car with anything booked ahead cannot be given a job at all: the open end
-- runs into the booking. That is right for a car that came in broken and
-- nobody knows for how long. It is wrong for the fleet's tyre change (#233):
-- an hour's work, on exactly the cars that have rentals coming.
--
-- So whoever opens a job may say how long it holds the car, in the
-- transaction that opens it (app.job_holds_until). The block then runs from
-- now to that moment and is refused only by what it overlaps. Nothing else
-- is promised: a job still open when its time has run out holds nothing, and
-- a rental's handover lists that as something it lacks (job_open) for
-- whoever runs the shop to decide on.
--
-- Two things follow for every job. A job opened on a car already in the
-- workshop joins the block that holds it now, whether or not that has an
-- end. And the last job to leave ends the block then, if it had time left.

-- Time set aside ahead for a fleet car's tyre change: a service block of a
-- set length, found before a date the shop names, which the job takes the
-- length of when it is opened.
CREATE TABLE fleet_tyre_blocks (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id    uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    unit_id    uuid        NOT NULL REFERENCES rental_units(id) ON DELETE RESTRICT,
    block_id   uuid        NOT NULL UNIQUE REFERENCES resource_blocks(id) ON DELETE RESTRICT,
    season     text        NOT NULL CHECK (season IN ('summer', 'winter')),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by uuid        REFERENCES users(id) ON DELETE RESTRICT
);
CREATE INDEX fleet_tyre_blocks_unit_idx ON fleet_tyre_blocks (unit_id);

ALTER TABLE fleet_tyre_blocks ENABLE ROW LEVEL SECURITY;
ALTER TABLE fleet_tyre_blocks FORCE ROW LEVEL SECURITY;
CREATE POLICY shop_isolation ON fleet_tyre_blocks
    USING (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)
    WITH CHECK (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid);
REVOKE ALL ON fleet_tyre_blocks FROM freesms_app;
GRANT SELECT, INSERT ON fleet_tyre_blocks TO freesms_app;

SELECT widen_text_check('rental_gap_overrides', 'rental_gap_overrides_code_check', 'code', ARRAY['job_open']);

CREATE OR REPLACE FUNCTION jobs_block_resources() RETURNS trigger AS $$
DECLARE
    res uuid;
    blk uuid;
    -- A correction job is paperwork, opened as invoiced: it holds no car.
    open_now boolean := NEW.state NOT IN ('closed', 'cancelled', 'declined') AND NEW.corrects_work_order_id IS NULL;
    was_open boolean := TG_OP = 'UPDATE' AND OLD.state NOT IN ('closed', 'cancelled', 'declined')
                        AND OLD.corrects_work_order_id IS NULL;
    taken text;
    -- How long this job holds its car, when whoever opens it has said; a
    -- moment already past says nothing.
    until timestamptz := nullif(current_setting('app.job_holds_until', true), '')::timestamptz;
    span  tstzrange;
BEGIN
    IF until IS NOT NULL AND until <= clock_timestamp() THEN
        until := NULL;
    END IF;
    -- Leaving: closed, cancelled, declined, or moved to another car. The
    -- block it shares ends now, if it had time left, unless another job
    -- sharing it is still open on that car.
    IF TG_OP = 'UPDATE' AND was_open AND (NOT open_now OR NEW.vehicle_id IS DISTINCT FROM OLD.vehicle_id) THEN
        -- The resource row is the lock: two jobs on one car leaving, or one
        -- leaving as another joins, take their turns.
        PERFORM 1 FROM resources WHERE vehicle_id = OLD.vehicle_id FOR UPDATE;
        UPDATE resource_blocks b
           SET period = tstzrange(lower(b.period), greatest(clock_timestamp(), lower(b.period) + interval '1 microsecond'))
         WHERE b.kind = 'workshop' AND b.status = 'confirmed' AND (upper_inf(b.period) OR upper(b.period) > clock_timestamp())
           AND EXISTS (SELECT 1 FROM resource_block_jobs j WHERE j.block_id = b.id AND j.work_order_id = NEW.id)
           AND NOT EXISTS (SELECT 1 FROM resource_block_jobs j JOIN work_orders w ON w.id = j.work_order_id
                            WHERE j.block_id = b.id AND w.id <> NEW.id AND w.vehicle_id = OLD.vehicle_id
                              AND w.state NOT IN ('closed', 'cancelled', 'declined'));
    END IF;
    IF open_now AND (TG_OP = 'INSERT' OR NOT was_open OR NEW.vehicle_id IS DISTINCT FROM OLD.vehicle_id) THEN
        SELECT id INTO res FROM resources WHERE vehicle_id = NEW.vehicle_id AND retired_at IS NULL FOR UPDATE;
        IF res IS NOT NULL THEN
            -- Already in the workshop for another job: this one shares it.
            SELECT b.id INTO blk FROM resource_blocks b
             WHERE b.resource_id = res AND b.kind = 'workshop' AND b.status = 'confirmed' AND b.period @> clock_timestamp()
             ORDER BY lower(b.period) LIMIT 1;
            IF blk IS NULL THEN
                span := tstzrange(clock_timestamp(), until);
                PERFORM release_expired_holds(res, span);
                SELECT kind INTO taken FROM resource_blocks
                 WHERE resource_id = res AND status IN ('held', 'confirmed') AND period && span
                 ORDER BY lower(period) LIMIT 1;
                IF taken IS NOT NULL THEN
                    RAISE EXCEPTION 'the vehicle is a resource taken by a %', taken
                        USING ERRCODE = 'exclusion_violation', CONSTRAINT = 'resource_blocks_no_overlap', DETAIL = taken;
                END IF;
                INSERT INTO resource_blocks (shop_id, resource_id, kind, status, period, source_kind, source_id, created_by)
                VALUES (NEW.shop_id, res, 'workshop', 'confirmed', span, 'work_order', NEW.id, NEW.created_by)
                RETURNING id INTO blk;
            END IF;
            INSERT INTO resource_block_jobs (shop_id, block_id, work_order_id) VALUES (NEW.shop_id, blk, NEW.id)
                ON CONFLICT DO NOTHING;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
