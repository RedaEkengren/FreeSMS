-- rollback: safe
-- Dealer licences (saluvagnslicens), their plates, and every use of a plate on
-- a car (#171). A licence is a row; a renewal is another. A plate is a row of
-- a licence; being lost, found or retired are events beside it. A use is a row:
-- which plate on which car, driven by whom, why, out and in, and the database
-- itself refuses a plate out on two cars at once, and a car with two plates.
CREATE TABLE dealer_licences (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id     uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    reference   text        NOT NULL CHECK (length(reference) BETWEEN 1 AND 100),
    valid_from  date        NOT NULL,
    valid_to    date        NOT NULL CHECK (valid_to >= valid_from),
    insurer     text        NOT NULL CHECK (length(insurer) BETWEEN 1 AND 200),
    policy      text        NOT NULL CHECK (length(policy) BETWEEN 1 AND 100),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by  uuid        REFERENCES users(id) ON DELETE RESTRICT
);

CREATE TABLE dealer_plates (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id     uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    licence_id  uuid        NOT NULL REFERENCES dealer_licences(id) ON DELETE RESTRICT,
    plate       text        NOT NULL CHECK (length(plate) BETWEEN 1 AND 20),
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by  uuid        REFERENCES users(id) ON DELETE RESTRICT,
    UNIQUE (shop_id, plate)
);

-- A plate that is lost or stolen cannot be handed out; found, it can again;
-- retired, it never can.
CREATE TABLE dealer_plate_events (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id    uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    plate_id   uuid        NOT NULL REFERENCES dealer_plates(id) ON DELETE RESTRICT,
    seq        bigint      GENERATED ALWAYS AS IDENTITY,
    kind       text        NOT NULL CHECK (kind IN ('lost', 'found', 'retired')),
    reason     text        NOT NULL CHECK (length(reason) BETWEEN 1 AND 300),
    at         timestamptz NOT NULL DEFAULT clock_timestamp(),
    by         uuid        REFERENCES users(id) ON DELETE RESTRICT
);

CREATE TABLE dealer_plate_uses (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id           uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    plate_id          uuid        NOT NULL REFERENCES dealer_plates(id) ON DELETE RESTRICT,
    vehicle_id        uuid        NOT NULL REFERENCES vehicles(id) ON DELETE RESTRICT,
    -- Anybody: a customer, an employee, a transport firm. Erased with the
    -- party's personal data while the row stays.
    driver_party_id   uuid        REFERENCES parties(id) ON DELETE RESTRICT,
    purpose           text        NOT NULL CHECK (purpose IN ('test_drive', 'transport', 'inspection', 'other')),
    out_at            timestamptz NOT NULL DEFAULT clock_timestamp(),
    expected_back     timestamptz NOT NULL,
    in_at             timestamptz,
    km_out            integer     CHECK (km_out >= 0),
    km_in             integer     CHECK (km_in >= 0),
    -- The licence was looked at: the category and when it ends. The number is
    -- not kept here.
    licence_category  text        NOT NULL CHECK (length(licence_category) BETWEEN 1 AND 20),
    licence_expires   date        NOT NULL,
    checked_by        uuid        REFERENCES users(id) ON DELETE RESTRICT,
    -- Said when the car carries a registration of its own: whether a dealer
    -- licence covers that is not settled (gate G2).
    registered_warning boolean    NOT NULL DEFAULT false,
    handed_out_by     uuid        REFERENCES users(id) ON DELETE RESTRICT,
    CHECK (in_at IS NULL OR in_at >= out_at),
    CONSTRAINT dealer_plate_one_car EXCLUDE USING gist (plate_id WITH =, tstzrange(out_at, in_at) WITH &&),
    CONSTRAINT dealer_car_one_plate EXCLUDE USING gist (vehicle_id WITH =, tstzrange(out_at, in_at) WITH &&)
);
CREATE INDEX dealer_plate_uses_plate_idx ON dealer_plate_uses (plate_id, out_at);

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['dealer_licences', 'dealer_plates', 'dealer_plate_events', 'dealer_plate_uses'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY shop_isolation ON %I
            USING (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)
            WITH CHECK (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)$p$, t);
        EXECUTE format('REVOKE ALL ON %I FROM freesms_app', t);
        EXECUTE format('GRANT SELECT, INSERT ON %I TO freesms_app', t);
    END LOOP;
END $$;
-- Bringing a plate back writes the end of its use, once.
GRANT UPDATE (in_at, km_in) ON dealer_plate_uses TO freesms_app;
