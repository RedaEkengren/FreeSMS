-- rollback: safe
-- A courtesy car lent to a workshop customer is an ordinary rental booking (so
-- it has the profile's agreement, licence check and protocols at handover),
-- and this row says which job it was lent for. A link, not a copy: the booking
-- is the fact, and what is lent, until when and in what state is read from it.
CREATE TABLE courtesy_loans (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    shop_id       uuid        NOT NULL REFERENCES shops(id) ON DELETE RESTRICT,
    work_order_id uuid        NOT NULL REFERENCES work_orders(id) ON DELETE RESTRICT,
    booking_id    uuid        NOT NULL UNIQUE REFERENCES rental_bookings(id) ON DELETE RESTRICT,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_by    uuid        REFERENCES users(id) ON DELETE RESTRICT
);
CREATE INDEX courtesy_loans_job_idx ON courtesy_loans (work_order_id);

ALTER TABLE courtesy_loans ENABLE ROW LEVEL SECURITY;
ALTER TABLE courtesy_loans FORCE ROW LEVEL SECURITY;
CREATE POLICY shop_isolation ON courtesy_loans
    USING (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid)
    WITH CHECK (shop_id = nullif(current_setting('app.current_shop', true), '')::uuid);
REVOKE ALL ON courtesy_loans FROM freesms_app;
GRANT SELECT, INSERT ON courtesy_loans TO freesms_app;
