package db

import (
	"QS-Indy/src/auth"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Fill states, stored in industry_order_fills.fill_state.
const (
	FillClaimed   = "claimed"   // reserved until fill_claim_expires_at, see fillActiveSQL
	FillFulfilled = "fulfilled" // waiting for the order's owner to confirm it
	FillCompleted = "completed" // confirmed by the owner
)

// Fill is one pilot's part of an order: a claim, a fulfillment waiting for
// approval, or a confirmed fulfillment. Orders without partial fills only
// ever have fills for their whole quantity.
type Fill struct {
	Id        int64
	OrderId   int
	Character string
	Quantity  int
	State     string
}

// fillActiveSQL is true for fill rows that still count: everything except
// expired claims. A claim's expiry is fixed from the order's
// ClaimExpiryHours when it is made.
const fillActiveSQL = `(fill_state <> 'claimed' OR fill_claim_expires_at > now())`

// quantityIn sums the order's fills in state.
func (o Order) quantityIn(state string) int {
	n := 0
	for _, f := range o.Fills {
		if f.State == state {
			n += f.Quantity
		}
	}
	return n
}

// ClaimedQuantity is how much of the order active claims hold.
func (o Order) ClaimedQuantity() int { return o.quantityIn(FillClaimed) }

// PendingQuantity is how much of the order is fulfilled and waiting for
// the owner to confirm it.
func (o Order) PendingQuantity() int { return o.quantityIn(FillFulfilled) }

// CompletedQuantity is how much of the order the owner has confirmed.
func (o Order) CompletedQuantity() int { return o.quantityIn(FillCompleted) }

// Remaining is how much of the order nobody has claimed or fulfilled yet.
func (o Order) Remaining() int {
	return max(o.Quantity-o.ClaimedQuantity()-o.PendingQuantity()-o.CompletedQuantity(), 0)
}

// IsPartlyTaken is true once part of an order with partial fills is
// claimed or fulfilled, which the order tables show as "remaining of
// quantity". Orders without partial fills are only ever taken whole.
func (o Order) IsPartlyTaken() bool { return o.AllowPartial && o.Remaining() < o.Quantity }

// IsCompleted is true once the owner has confirmed the whole order.
func (o Order) IsCompleted() bool { return o.CompletedQuantity() >= o.Quantity }

// RemainingPrice is the price of the remaining quantity.
func (o Order) RemainingPrice() float64 { return o.PriceOf(o.Remaining()) }

// PriceOf is the price of quantity units of the order.
func (o Order) PriceOf(quantity int) float64 {
	if quantity >= o.Quantity {
		return o.Price
	}
	return o.PricePerUnit() * float64(quantity)
}

// ClaimBy returns character's active claim on the order, or nil.
func (o Order) ClaimBy(character string) *Fill {
	for i, f := range o.Fills {
		if f.State == FillClaimed && f.Character == character {
			return &o.Fills[i]
		}
	}
	return nil
}

// Claims returns the order's active claims.
func (o Order) Claims() []Fill { return o.fillsIn(FillClaimed) }

// ClaimerNames lists who holds the order's active claims, e.g. "A, B".
func (o Order) ClaimerNames() string {
	var names []string
	for _, f := range o.Claims() {
		names = append(names, f.Character)
	}
	return strings.Join(names, ", ")
}

// PendingFills returns the order's fills waiting for the owner to confirm.
func (o Order) PendingFills() []Fill { return o.fillsIn(FillFulfilled) }

func (o Order) fillsIn(state string) []Fill {
	var fills []Fill
	for _, f := range o.Fills {
		if f.State == state {
			fills = append(fills, f)
		}
	}
	return fills
}

// MinFillUnits is the fewest units one claim or fill must take: the
// order's minimum fill percentage of its whole quantity, rounded up, and at
// least 1. Orders without partial fills must be taken whole. When less than
// that is left, available units is the minimum, so the last part of an
// order can always be taken.
func (o Order) MinFillUnits(available int) int {
	tenths := 1000 // 100.0%
	if o.AllowPartial {
		tenths = int(o.MinFillPct*10 + 0.5)
	}
	// ceil(quantity * tenths / 1000) without overflowing on huge quantities.
	q := o.Quantity
	units := q/1000*tenths + (q%1000*tenths+999)/1000
	return max(min(units, available), 1)
}

// AvailableTo is how many units character could claim or fulfill: what is
// left on the board plus their own active claim.
func (o Order) AvailableTo(character string) int {
	n := o.Remaining()
	if c := o.ClaimBy(character); c != nil {
		n += c.Quantity
	}
	return n
}

// ErrFillQuantity is returned, wrapped with the reason, when a claim or
// fill asks for more than is available or less than the order's minimum.
var ErrFillQuantity = errors.New("invalid quantity")

// checkFillQuantity returns how many units to take for a request of
// quantity (0 means everything available to character), or ErrFillQuantity.
func (o Order) checkFillQuantity(character string, quantity int) (int, error) {
	available := o.AvailableTo(character)
	if available <= 0 {
		return 0, fmt.Errorf("%w: nothing is left on this order to take", ErrFillQuantity)
	}
	if quantity == 0 {
		quantity = available
	}
	if quantity > available {
		return 0, fmt.Errorf("%w: only %d units are available", ErrFillQuantity, available)
	}
	if minUnits := o.MinFillUnits(available); quantity < minUnits {
		if !o.AllowPartial {
			return 0, fmt.Errorf("%w: this order must be taken in full (%d units)", ErrFillQuantity, minUnits)
		}
		return 0, fmt.Errorf("%w: at least %d units are required", ErrFillQuantity, minUnits)
	}
	return quantity, nil
}

// loadFills attaches active fills to orders.
func loadFills(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, orders []Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]int32, len(orders))
	byId := make(map[int]int, len(orders))
	for i, o := range orders {
		ids[i] = int32(o.InternalIdCounter)
		byId[o.InternalIdCounter] = i
	}

	rows, err := q.Query(ctx,
		`SELECT fill_id, internal_order_id, fill_character, fill_quantity, fill_state
			FROM meadow_works.industry_order_fills
			WHERE internal_order_id = ANY($1) AND `+fillActiveSQL+`
			ORDER BY fill_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var f Fill
		if err := rows.Scan(&f.Id, &f.OrderId, &f.Character, &f.Quantity, &f.State); err != nil {
			return err
		}
		i := byId[f.OrderId]
		orders[i].Fills = append(orders[i].Fills, f)
	}
	return rows.Err()
}

// withLockedOrder runs change on the order inside a transaction holding the
// order's row lock, so two pilots taking parts of it at once can't take
// more than is there. change returning an error rolls everything back.
func withLockedOrder(orderId int, change func(ctx context.Context, tx pgx.Tx, order Order) error) error {
	ctx := context.Background()
	conn, err := connectDB()
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	order, err := scanOrder(tx.QueryRow(ctx,
		`SELECT `+orderColumns+` FROM meadow_works.industry_orders
			WHERE internal_order_id = $1 FOR UPDATE`, orderId))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClaimNotAllowed
	}
	if err != nil {
		return err
	}
	orders := []Order{order}
	if err := loadFills(ctx, tx, orders); err != nil {
		return err
	}

	if err := change(ctx, tx, orders[0]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ErrClaimingDisabled is returned when claiming an order whose owner has
// turned claiming off. It is also an ErrClaimNotAllowed.
var ErrClaimingDisabled = fmt.Errorf("%w: the owner has turned off claiming for this order", ErrClaimNotAllowed)

// ClaimOrder reserves quantity units of an order (0 for all that is left)
// for claimer for the order's ClaimExpiryHours. A pilot holds at most one
// claim per order.
func ClaimOrder(orderId int, claimer string, quantity int) error {
	return withLockedOrder(orderId, func(ctx context.Context, tx pgx.Tx, order Order) error {
		if !order.AllowClaiming {
			return ErrClaimingDisabled
		}
		if order.ClaimBy(claimer) != nil {
			return ErrClaimNotAllowed
		}
		// Only what is left on the board can be claimed, not the
		// claimer's own claim again.
		n, err := order.checkFillQuantity("", quantity)
		if err != nil {
			return err
		}
		// Expired claims no longer count; clear them out while here.
		if _, err := tx.Exec(ctx,
			`DELETE FROM meadow_works.industry_order_fills
				WHERE internal_order_id = $1 AND NOT `+fillActiveSQL, orderId); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO meadow_works.industry_order_fills
				(internal_order_id, fill_character, fill_quantity, fill_state, fill_claimed_at, fill_claim_expires_at)
				VALUES ($1, $2, $3, 'claimed', now(), now() + make_interval(hours => $4::int))`,
			orderId, claimer, n, order.ClaimExpiryHours)
		return err
	})
}

// MarkOrderFulfilled records that fulfilledBy fulfilled quantity units of an
// order (0 for all available to them), to wait for the owner to confirm it.
// Their own claim on the order, if any, is used up; any of it they did not
// fulfill goes back on the board. It returns the quantity fulfilled.
func MarkOrderFulfilled(orderId int, fulfilledBy string, quantity int) (int, error) {
	var filled int
	err := withLockedOrder(orderId, func(ctx context.Context, tx pgx.Tx, order Order) error {
		n, err := order.checkFillQuantity(fulfilledBy, quantity)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM meadow_works.industry_order_fills
				WHERE internal_order_id = $1 AND fill_state = 'claimed' AND fill_character = $2`,
			orderId, fulfilledBy); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO meadow_works.industry_order_fills
				(internal_order_id, fill_character, fill_quantity, fill_state, fill_fulfilled_at)
				VALUES ($1, $2, $3, 'fulfilled', now())`,
			orderId, fulfilledBy, n); err != nil {
			return err
		}
		filled = n
		return nil
	})
	return filled, err
}

// execFillChange runs sql, which must match one row, and maps "no row
// matched" to notFound so every rule lives in the WHERE clause.
func execFillChange(notFound error, sql string, args ...any) error {
	conn, err := connectDB()
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	tag, err := conn.Exec(context.Background(), sql, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return notFound
	}
	return nil
}

// UnclaimOrder releases claimer's own active claim on an order.
func UnclaimOrder(orderId int, claimer string) error {
	return execFillChange(ErrClaimNotAllowed,
		`DELETE FROM meadow_works.industry_order_fills
			WHERE internal_order_id = $1
			AND fill_character = $2
			AND fill_state = 'claimed' AND `+fillActiveSQL,
		orderId, claimer)
}

// ownedFillSQL limits a fill change to fill $1 on an order owned by $2.
const ownedFillSQL = `fill_id = $1 AND internal_order_id IN
	(SELECT internal_order_id FROM meadow_works.industry_orders WHERE order_created_by = $2)`

// ForceUnclaimFill lets an order's owner release one active claim on it.
func ForceUnclaimFill(fillId int64, owner string) error {
	return execFillChange(ErrClaimNotAllowed,
		`DELETE FROM meadow_works.industry_order_fills
			WHERE `+ownedFillSQL+`
			AND fill_state = 'claimed' AND `+fillActiveSQL,
		fillId, owner)
}

// ErrNotAwaitingVerification is returned when confirming or denying a fill
// that isn't on the caller's order or isn't awaiting verification.
var ErrNotAwaitingVerification = errors.New("fill not found, not on your order, or not awaiting verification")

// VerifyFulfilledFill confirms a fill on one of the session's orders.
func VerifyFulfilledFill(sess *auth.Session, fillId int64) error {
	return execFillChange(ErrNotAwaitingVerification,
		`UPDATE meadow_works.industry_order_fills
			SET fill_state = 'completed', fill_completed_at = now()
			WHERE `+ownedFillSQL+` AND fill_state = 'fulfilled'`,
		fillId, sess.CharacterName)
}

// DenyFulfilledFill rejects a fill on one of the session's orders, putting
// its quantity back on the board.
func DenyFulfilledFill(sess *auth.Session, fillId int64) error {
	return execFillChange(ErrNotAwaitingVerification,
		`DELETE FROM meadow_works.industry_order_fills
			WHERE `+ownedFillSQL+` AND fill_state = 'fulfilled'`,
		fillId, sess.CharacterName)
}
