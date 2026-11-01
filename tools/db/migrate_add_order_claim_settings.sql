-- Adds per-order claim settings. Run after migrate_add_order_partial_fills.sql.
--
-- order_allow_claiming turns the Claim Order button off for everyone when
-- false. Fulfilling is unaffected.
-- order_claim_expiry_hours is how long a claim on the order lasts (1 or
-- more). Existing orders keep the old fixed 24 hours.
--
-- Each claim now records when it runs out in fill_claim_expires_at, set from
-- the order's expiry when it is made, so changing an order's expiry never
-- shortens or extends a claim already on it. Expired claims are ignored by
-- the app, so there is still no cleanup job. Existing claims get their old
-- 24 hours.
--
-- Safe to run more than once.
begin;

alter table meadow_works.industry_orders
    add column if not exists order_allow_claiming bool not null default true,
    add column if not exists order_claim_expiry_hours int not null default 24
        check (order_claim_expiry_hours >= 1);

alter table meadow_works.industry_order_fills
    add column if not exists fill_claim_expires_at timestamptz;

update meadow_works.industry_order_fills
    set fill_claim_expires_at = fill_claimed_at + interval '24 hours'
    where fill_state = 'claimed' and fill_claim_expires_at is null;

commit;
