\set schema_name meadow_works
create schema if not exists meadow_works;
set search_path to meadow_works;

create table if not exists industry_orders (
    internal_order_id int primary key,
    order_type_id int not null,
    order_is_buy_order bool not null,
    order_quantity bigint not null,
    order_price numeric(20,2) not null,
    order_location text not null,
    order_contract_to text,
    order_created_by text not null,
    order_fulfilled bool not null,
    order_denied bool default false not null,
    order_completed bool default false not null,
    -- order_claimed_by and order_claimed_at are no longer used; claims
    -- live in industry_order_fills.
    order_claimed_by text,
    order_claimed_at timestamptz,
    order_allow_partial bool not null default false,
    order_min_fill_pct numeric(4,1) check (order_min_fill_pct between 0 and 100),
    -- See migrate_add_order_claim_settings.sql.
    order_allow_claiming bool not null default true,
    order_claim_expiry_hours int not null default 24 check (order_claim_expiry_hours >= 1)
);

-- Each claim and fulfillment of part (or all) of an order. See
-- migrate_add_order_partial_fills.sql for what the states mean.
create table if not exists industry_order_fills (
    fill_id bigserial primary key,
    internal_order_id int not null
        references industry_orders (internal_order_id) on delete cascade,
    fill_character text not null,
    fill_quantity bigint not null check (fill_quantity > 0),
    fill_state text not null check (fill_state in ('claimed', 'fulfilled', 'completed')),
    fill_claimed_at timestamptz,
    fill_claim_expires_at timestamptz,
    fill_fulfilled_at timestamptz,
    fill_completed_at timestamptz
);

create index if not exists industry_order_fills_order_idx
    on industry_order_fills (internal_order_id);