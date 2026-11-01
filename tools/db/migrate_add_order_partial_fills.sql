-- Adds partial fills. An order can now be claimed and fulfilled in parts,
-- each part a row in industry_order_fills:
--   claimed    reserved by fill_character for 24 hours from fill_claimed_at
--              (expired claims are ignored by the app, so no cleanup job)
--   fulfilled  marked fulfilled, waiting for the order's owner to confirm it
--   completed  confirmed by the owner
-- A denied fill is deleted, which puts its quantity back on the board.
--
-- order_allow_partial lets an order be split; order_min_fill_pct (0-100, one
-- decimal) is the smallest share of the order one claim or fill may take.
--
-- Existing claims and fulfillments are copied into industry_order_fills as
-- whole-order fills. Nobody was recorded as the fulfiller before, so those
-- rows say 'Unknown pilot'. The old order_fulfilled, order_denied,
-- order_completed, order_claimed_by and order_claimed_at columns are left in
-- place but no longer read or written, except order_fulfilled and
-- order_denied, which new orders still set to false because they are NOT NULL.
--
-- Run once: the copy step would duplicate fills if run again, so the script
-- stops if industry_order_fills already exists.
begin;

do $$
begin
    if to_regclass('meadow_works.industry_order_fills') is not null then
        raise exception 'industry_order_fills already exists; this migration has already been run';
    end if;
end $$;

alter table meadow_works.industry_orders
    add column order_allow_partial bool not null default false,
    add column order_min_fill_pct numeric(4,1)
        check (order_min_fill_pct between 0 and 100);

create table meadow_works.industry_order_fills (
    fill_id bigserial primary key,
    internal_order_id int not null
        references meadow_works.industry_orders (internal_order_id) on delete cascade,
    fill_character text not null,
    fill_quantity bigint not null check (fill_quantity > 0),
    fill_state text not null check (fill_state in ('claimed', 'fulfilled', 'completed')),
    fill_claimed_at timestamptz,
    fill_fulfilled_at timestamptz,
    fill_completed_at timestamptz
);

create index industry_order_fills_order_idx
    on meadow_works.industry_order_fills (internal_order_id);

-- Active claims on open orders.
insert into meadow_works.industry_order_fills
    (internal_order_id, fill_character, fill_quantity, fill_state, fill_claimed_at)
select internal_order_id, order_claimed_by, order_quantity, 'claimed', order_claimed_at
from meadow_works.industry_orders
where order_fulfilled is false
  and order_claimed_by is not null
  and order_claimed_at > now() - interval '24 hours';

-- Fulfilled orders, waiting for approval or already confirmed.
insert into meadow_works.industry_order_fills
    (internal_order_id, fill_character, fill_quantity, fill_state, fill_fulfilled_at, fill_completed_at)
select internal_order_id, 'Unknown pilot', order_quantity,
       case when order_completed then 'completed' else 'fulfilled' end,
       now(),
       case when order_completed then now() end
from meadow_works.industry_orders
where order_fulfilled is true;

commit;
