package db

import (
	"QS-Indy/src/auth"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

type Item struct {
	Key     int     `json:"_key"` // Is typeID
	GroupId int     `json:"groupID"`
	Name    string  `json:"name"`
	IconId  int     `json:"iconID"`
	Volume  float64 `json:"volume"`
	// Published is false for internal SDE types (#System, Region, ...)
	// that never appear in game.
	Published bool `json:"published"`
}

type Order struct {
	InternalIdCounter int     `json:"internalIDCounter"`
	TypeId            int     `json:"typeID"`
	TypeName          string  `json:"typeName"`
	IsBuyOrder        bool    `json:"isBuyOrder"`
	Quantity          int     `json:"quantity"`
	Price             float64 `json:"price"`
	Location          string  `json:"location"`
	ContractTo        string  `json:"contractTo"`
	CreatedBy         string  `json:"createdBy"`
	// AllowPartial lets pilots claim and fulfill parts of the order, each
	// at least MinFillPct (0-100, one decimal) of it. Orders without
	// partial fills have a MinFillPct of 100.
	AllowPartial bool    `json:"allowPartial"`
	MinFillPct   float64 `json:"minFillPct"`
	// AllowClaiming lets pilots claim the order; ClaimExpiryHours (1 or
	// more) is how long each claim lasts.
	AllowClaiming    bool `json:"allowClaiming"`
	ClaimExpiryHours int  `json:"claimExpiryHours"`
	// Fills are the order's active claims, fulfillments waiting for
	// approval and confirmed fulfillments. Expired claims are left out.
	Fills []Fill `json:"fills"`
}

// PricePerUnit is the order's total price split across its quantity. Only
// the total is stored, so this can carry fractions of a cent; round it for
// display.
func (o Order) PricePerUnit() float64 {
	if o.Quantity <= 0 {
		return 0
	}
	return o.Price / float64(o.Quantity)
}

// orderColumns lists the columns scanOrder expects, in order. Fills are
// loaded separately by loadFills.
const orderColumns = `internal_order_id, order_type_id, order_is_buy_order, order_quantity, order_price,
	order_location, COALESCE(order_contract_to, ''), order_created_by,
	order_allow_partial, COALESCE(order_min_fill_pct, 100)::float8,
	order_allow_claiming, order_claim_expiry_hours`

// DefaultClaimExpiryHours is how long claims last unless the order's owner
// picks otherwise.
const DefaultClaimExpiryHours = 24

// openOrderSQL is true for orders not yet entirely fulfilled: some of them
// is still unclaimed, claimed, or never fulfilled.
const openOrderSQL = `order_quantity > COALESCE((SELECT SUM(fill_quantity)
	FROM meadow_works.industry_order_fills f
	WHERE f.internal_order_id = industry_orders.internal_order_id
	AND f.fill_state <> 'claimed'), 0)`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOrder(row rowScanner) (Order, error) {
	var order Order
	err := row.Scan(&order.InternalIdCounter, &order.TypeId, &order.IsBuyOrder, &order.Quantity, &order.Price, &order.Location, &order.ContractTo, &order.CreatedBy, &order.AllowPartial, &order.MinFillPct, &order.AllowClaiming, &order.ClaimExpiryHours)
	if err != nil {
		return Order{}, err
	}
	order.TypeName, err = mapIdToName(order.TypeId)
	return order, err
}

var (
	itemsCache map[int]Item
	itemsOnce  sync.Once
	itemsErr   error
)

// ProcessOrderCreation saves a new order. minFillPct is only stored for
// orders that allow partial fills. A claimExpiryHours of 0 means
// DefaultClaimExpiryHours.
func ProcessOrderCreation(orderItem string, orderIsBuyOrder bool, orderQuantity int64, orderPrice float64, orderLocation string, orderContractTo string, orderCreatedBy string, allowPartial bool, minFillPct float64, allowClaiming bool, claimExpiryHours int) (int, error) {
	if claimExpiryHours == 0 {
		claimExpiryHours = DefaultClaimExpiryHours
	}

	orderTypeId, err := mapNameToId(orderItem)
	if orderTypeId == 0 {
		log.Println("Invalid Item Name:", orderItem)
		return 0, errors.New("invalid item name")
	}

	if err != nil {
		return 0, err
	}

	conn, err := connectDB()
	if err != nil {
		return 0, err
	}

	internalIdCounter := 0

	err = conn.QueryRow(context.Background(),
		`SELECT COALESCE(MAX(internal_order_id),0) FROM meadow_works.industry_orders`).Scan(&internalIdCounter)
	if err != nil {
		log.Println("Encountered Error Fetching maximum internal order ID:", err)
		return 0, err
	}

	internalIdCounter++

	_, err = conn.Exec(context.Background(),
		`INSERT INTO meadow_works.industry_orders
		(internal_order_id, order_type_id, order_is_buy_order, order_quantity, order_price, order_location, order_contract_to, order_created_by, order_fulfilled, order_denied, order_allow_partial, order_min_fill_pct, order_allow_claiming, order_claim_expiry_hours)
    	VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8, false, false, $9, $10, $11, $12)
    	ON CONFLICT DO NOTHING`,
		internalIdCounter, orderTypeId, orderIsBuyOrder, orderQuantity, orderPrice, orderLocation, orderContractTo, orderCreatedBy, allowPartial, storedMinFillPct(allowPartial, minFillPct), allowClaiming, claimExpiryHours)
	if err != nil {
		log.Println("Encountered Error Inserting order into DB:", err)
		return 0, err
	}
	return internalIdCounter, nil
}

// storedMinFillPct is the order_min_fill_pct to save: NULL for orders
// without partial fills.
func storedMinFillPct(allowPartial bool, minFillPct float64) *float64 {
	if !allowPartial {
		return nil
	}
	return &minFillPct
}

// queryOrders runs a SELECT of orderColumns and loads each order's fills.
func queryOrders(conn *pgx.Conn, sql string, args ...any) ([]Order, error) {
	ctx := context.Background()
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	var orders []Order
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		orders = append(orders, order)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := loadFills(ctx, conn, orders); err != nil {
		return nil, err
	}
	return orders, nil
}

// LoadAllIndustryOrders returns every order still on the board: those with
// some quantity unclaimed or only claimed, not yet all fulfilled.
func LoadAllIndustryOrders() ([]Order, error) {
	start := time.Now()
	conn, err := connectDB()
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())
	log.Println("Connecting to DB took", time.Since(start))

	start = time.Now()
	orders, err := queryOrders(conn,
		`SELECT `+orderColumns+` FROM meadow_works.industry_orders
			WHERE `+openOrderSQL+`
			ORDER BY internal_order_id`)
	log.Println("Loading orders and fills took", time.Since(start))
	return orders, err
}

func mapNameToId(itemName string) (int, error) {
	items, err := getItems()
	if err != nil {
		return 0, err
	}

	for _, item := range items {
		if item.Name == itemName {
			return item.Key, nil
		}
	}

	return 0, nil
}

func mapIdToName(typeId int) (string, error) {
	items, err := getItems()
	if err != nil {
		return "", err
	}

	for _, item := range items {
		if item.Key == typeId {
			return item.Name, nil
		}
	}

	return "", nil
}

func getItems() (map[int]Item, error) {
	itemsOnce.Do(func() {
		itemsCache, itemsErr = loadItems("./data/sde/types.jsonl")
	})
	return itemsCache, itemsErr
}

func loadItems(path string) (map[int]Item, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func(file *os.File) {
		err := file.Close()
		if err != nil {

		}
	}(file)

	lang := "en"

	items := make(map[int]Item)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var raw struct {
			Key       int               `json:"_key"`
			GroupId   int               `json:"groupID"`
			Name      map[string]string `json:"name"`
			IconId    int               `json:"iconID"`
			Volume    float64           `json:"volume"`
			Published bool              `json:"published"`
		}

		if err := json.Unmarshal(scanner.Bytes(), &raw); err != nil {
			log.Println("Skipping bad item line:", err)
			continue
		}

		item := Item{
			Key:       raw.Key,
			GroupId:   raw.GroupId,
			Name:      raw.Name[lang],
			IconId:    raw.IconId,
			Volume:    raw.Volume,
			Published: raw.Published,
		}
		items[item.Key] = item
	}
	return items, scanner.Err()
}

type itemName struct {
	name  string
	lower string
	runes []rune // lower as runes, for edit distance
}

var (
	itemNamesCache []itemName
	itemNamesOnce  sync.Once
)

// getItemNames returns the distinct names of published items, sorted, with
// a lowercase copy for case-insensitive matching.
func getItemNames() ([]itemName, error) {
	items, err := getItems()
	if err != nil {
		return nil, err
	}
	itemNamesOnce.Do(func() {
		seen := make(map[string]bool)
		for _, item := range items {
			if !item.Published || item.Name == "" || seen[item.Name] {
				continue
			}
			seen[item.Name] = true
			lower := strings.ToLower(item.Name)
			itemNamesCache = append(itemNamesCache, itemName{item.Name, lower, []rune(lower)})
		}
		sort.Slice(itemNamesCache, func(i, j int) bool {
			return itemNamesCache[i].lower < itemNamesCache[j].lower
		})
	})
	return itemNamesCache, nil
}

// SuggestItemNames returns up to limit published item names matching
// query, ignoring case. Names starting with query come first, then names
// with a word starting with it, then any other name containing it, then
// names containing it with a few typos (see maxTypos), fewest typos first,
// so "tritainium" still suggests Tritanium. Shorter names rank higher
// within each group.
func SuggestItemNames(query string, limit int) ([]string, error) {
	names, err := getItemNames()
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || limit <= 0 {
		return []string{}, nil
	}

	qr := []rune(q)
	typos := maxTypos(len(qr))

	type match struct {
		name string
		rank int
	}
	var matches []match
	for _, n := range names {
		i := strings.Index(n.lower, q)
		if i < 0 {
			if d := typoDistance(qr, n.runes, typos); d <= typos {
				matches = append(matches, match{n.name, 3 + d})
			}
			continue
		}
		rank := 2
		if i == 0 {
			rank = 0
		} else if strings.Contains(n.lower, " "+q) {
			rank = 1
		}
		matches = append(matches, match{n.name, rank})
	}
	// names is already alphabetical, so a stable sort keeps ties in order.
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		return len(matches[i].name) < len(matches[j].name)
	})

	out := make([]string, 0, limit)
	for _, m := range matches {
		if len(out) == limit {
			break
		}
		out = append(out, m.name)
	}
	return out, nil
}

// maxTypos is how many typos a query of n characters may contain and still
// match: none for very short queries, which would match almost anything.
func maxTypos(n int) int {
	switch {
	case n < 4:
		return 0
	case n < 8:
		return 1
	default:
		return 2
	}
}

// typoDistance returns the fewest edits (insert, delete, substitute, or
// swap two neighbouring letters) that turn q into some substring of text,
// or limit+1 once that is certainly more than limit.
func typoDistance(q, text []rune, limit int) int {
	if limit <= 0 {
		return limit + 1
	}
	// Rows follow q and columns follow text. Row 0 is all zeros so a match
	// may start anywhere in text, and taking the minimum of the last row
	// lets it end anywhere.
	prev2 := make([]int, len(text)+1)
	prev := make([]int, len(text)+1)
	cur := make([]int, len(text)+1)
	for i := 1; i <= len(q); i++ {
		cur[0] = i
		rowMin := i
		for j := 1; j <= len(text); j++ {
			cost := 1
			if q[i-1] == text[j-1] {
				cost = 0
			}
			d := min(prev[j-1]+cost, prev[j]+1, cur[j-1]+1)
			if i > 1 && j > 1 && q[i-1] == text[j-2] && q[i-2] == text[j-1] {
				d = min(d, prev2[j-2]+1)
			}
			cur[j] = d
			rowMin = min(rowMin, d)
		}
		if rowMin > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return min(slices.Min(prev), limit+1)
}

func FetchOrderById(orderId int) (Order, error) {
	conn, err := connectDB()
	if err != nil {
		return Order{}, err
	}
	defer conn.Close(context.Background())

	orders, err := queryOrders(conn,
		`SELECT `+orderColumns+` FROM meadow_works.industry_orders
		WHERE internal_order_id = $1`,
		orderId)
	if err != nil {
		return Order{}, err
	}
	if len(orders) == 0 {
		return Order{}, pgx.ErrNoRows
	}
	return orders[0], nil
}

// ErrClaimNotAllowed is returned when a claim, unclaim or force-unclaim does
// not apply: the order or claim is gone, the caller already holds a claim on
// the order, or the caller is not the claimer or owner.
var ErrClaimNotAllowed = errors.New("order cannot be claimed or unclaimed right now")

func LoadUserOrders(sess *auth.Session) ([]Order, error) {
	conn, err := connectDB()
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())

	return queryOrders(conn,
		`SELECT `+orderColumns+` FROM meadow_works.industry_orders
			WHERE order_created_by = $1
			ORDER BY internal_order_id`,
		sess.CharacterName)
}

// ErrOrderNotEditable is returned when an order does not exist, belongs to
// another character, or has claims or fulfillments waiting for approval.
var ErrOrderNotEditable = errors.New("order not found, not owned by you, or claimed or waiting for approval (force-unclaim or confirm it first)")

// ErrQuantityBelowCompleted is returned when an order's quantity is changed
// to less than has already been confirmed fulfilled.
var ErrQuantityBelowCompleted = errors.New("quantity cannot be less than what has already been fulfilled")

// withEditableOrder runs change on an order owner may edit: theirs, with no
// active claims and nothing waiting for approval.
func withEditableOrder(orderId int, owner string, change func(ctx context.Context, tx pgx.Tx, order Order) error) error {
	err := withLockedOrder(orderId, func(ctx context.Context, tx pgx.Tx, order Order) error {
		if order.CreatedBy != owner || order.ClaimedQuantity() > 0 || order.PendingQuantity() > 0 {
			return ErrOrderNotEditable
		}
		return change(ctx, tx, order)
	})
	if errors.Is(err, ErrClaimNotAllowed) {
		return ErrOrderNotEditable
	}
	return err
}

// ProcessOrderModification saves changes to an order. A claimExpiryHours
// of 0 keeps the order's current expiry.
func ProcessOrderModification(sess *auth.Session, internalIdCounter int, orderQuantity int64, orderPrice float64, orderLocation string, orderContractTo string, allowPartial bool, minFillPct float64, allowClaiming bool, claimExpiryHours int) error {
	log.Println("Updating Order ID:", internalIdCounter)
	log.Println("With values (QTY, PRICE, LOC, CONTRACT_TO, PARTIAL, MIN%, CLAIMING, EXPIRY):", orderQuantity, orderPrice, orderLocation, orderContractTo, allowPartial, minFillPct, allowClaiming, claimExpiryHours)

	err := withEditableOrder(internalIdCounter, sess.CharacterName, func(ctx context.Context, tx pgx.Tx, order Order) error {
		// Lowering the quantity to what has been fulfilled is how an
		// owner closes the rest of a partly fulfilled order.
		if orderQuantity < int64(order.CompletedQuantity()) {
			return ErrQuantityBelowCompleted
		}
		_, err := tx.Exec(ctx,
			`UPDATE meadow_works.industry_orders SET
			order_quantity = $2,
			order_price = $3,
			order_location = $4,
			order_contract_to = NULLIF($5, ''),
			order_allow_partial = $6,
			order_min_fill_pct = $7,
			order_allow_claiming = $8,
			order_claim_expiry_hours = COALESCE(NULLIF($9::int, 0), order_claim_expiry_hours)
			WHERE internal_order_id = $1`,
			internalIdCounter, orderQuantity, orderPrice, orderLocation, orderContractTo, allowPartial, storedMinFillPct(allowPartial, minFillPct), allowClaiming, claimExpiryHours)
		return err
	})
	if err != nil {
		log.Println("Encountered Error Updating order in DB:", err)
		return err
	}

	log.Println("Modified order with the values:", internalIdCounter, orderQuantity, orderPrice, orderLocation, orderContractTo, "by", sess.CharacterName)

	return nil
}

// DeleteOrder deletes an order owned by owner, under the same rules as
// editing. Orders with confirmed fulfillments are kept as a record of them;
// lower the quantity to what was fulfilled to close one instead.
func DeleteOrder(orderId int, owner string) error {
	log.Println("Deleting order:", orderId)

	return withEditableOrder(orderId, owner, func(ctx context.Context, tx pgx.Tx, order Order) error {
		if order.CompletedQuantity() > 0 {
			return ErrOrderNotEditable
		}
		_, err := tx.Exec(ctx,
			`DELETE FROM meadow_works.industry_orders WHERE internal_order_id = $1`, orderId)
		return err
	})
}
