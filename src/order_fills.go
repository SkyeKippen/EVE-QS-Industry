package main

import (
	"QS-Indy/src/auth"
	"QS-Indy/src/db"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// fillPage is the data for the Claim Order and Confirm Order Fulfillment
// screens, which ask how much of the order to take.
type fillPage struct {
	Order db.Order
	// Side is the Order Board table to return to.
	Side string
	// Available is how many units the pilot can take: what is left on the
	// board plus their own claim. A blank quantity takes all of it.
	Available int
	MinUnits  int
	// Claimed is the pilot's own active claim, which the fulfill screen
	// fills in; 0 when they have none.
	Claimed int
	// Quantity is what the pilot typed, kept when the page is shown
	// again with Error.
	Quantity string
	Error    string
}

// loadFillPage loads the order named by the id query or form value for
// character, writing an error response and returning false when there is
// nothing left of it for them to take.
func loadFillPage(w http.ResponseWriter, r *http.Request, idValue, character string) (fillPage, bool) {
	orderId, err := strconv.Atoi(idValue)
	if err != nil {
		http.Error(w, "invalid order id", http.StatusBadRequest)
		return fillPage{}, false
	}
	order, err := db.FetchOrderById(orderId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return fillPage{}, false
	}

	page := fillPage{Order: order, Side: "buy", Available: order.AvailableTo(character)}
	if !order.IsBuyOrder {
		page.Side = "sell"
	}
	if page.Available <= 0 {
		http.Error(w, "nothing is left on this order for you to claim or fulfill", http.StatusConflict)
		return fillPage{}, false
	}
	page.MinUnits = order.MinFillUnits(page.Available)
	if claim := order.ClaimBy(character); claim != nil {
		page.Claimed = claim.Quantity
	}
	return page, true
}

// fillQuantityFromForm reads the fill-quantity box: blank (0) means all
// available.
func fillQuantityFromForm(r *http.Request) (int, error) {
	input := strings.TrimSpace(r.PostFormValue("fill-quantity"))
	if input == "" {
		return 0, nil
	}
	n, err := parseQuantity(input)
	return int(n), err
}

// showFillError shows the claim or fulfill screen again with err, keeping
// what the pilot typed. It returns false if err is not about the quantity.
func showFillError(w http.ResponseWriter, r *http.Request, name string, character string, err error) bool {
	if !errors.Is(err, db.ErrFillQuantity) && !errors.Is(err, errBadFillQuantity) {
		return false
	}
	page, ok := loadFillPage(w, r, r.PostFormValue("order-id"), character)
	if !ok {
		return true
	}
	page.Quantity = r.PostFormValue("fill-quantity")
	page.Error = err.Error()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	if err := tmpl.ExecuteTemplate(w, name, page); err != nil {
		log.Println("Error rendering", name+":", err)
	}
	return true
}

// errBadFillQuantity wraps a fill-quantity box that isn't a number.
var errBadFillQuantity = errors.New("invalid quantity")

// renderFillPage shows the claim or fulfill screen named name, unless check
// (when given) rejects the order.
func renderFillPage(w http.ResponseWriter, r *http.Request, name string, check func(db.Order) error) {
	sess, _ := auth.CurrentSession(r)
	page, ok := loadFillPage(w, r, r.URL.Query().Get("id"), sess.CharacterName)
	if !ok {
		return
	}
	if check != nil {
		if err := check(page.Order); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, name, page); err != nil {
		log.Println("Error rendering", name+":", err)
	}
}

func renderClaimOrder(w http.ResponseWriter, r *http.Request) {
	renderFillPage(w, r, "claim_order.html", func(order db.Order) error {
		if !order.AllowClaiming {
			return db.ErrClaimingDisabled
		}
		return nil
	})
}

func renderFulfillOrder(w http.ResponseWriter, r *http.Request) {
	renderFillPage(w, r, "fulfill_order.html", nil)
}

func handleClaimOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	orderId, err := strconv.Atoi(r.PostFormValue("order-id"))
	if err != nil {
		http.Error(w, "invalid order id", http.StatusBadRequest)
		return
	}
	sess, _ := auth.CurrentSession(r)

	quantity, err := fillQuantityFromForm(r)
	if err == nil {
		err = db.ClaimOrder(orderId, sess.CharacterName, quantity)
	} else {
		err = fmt.Errorf("%w: %v", errBadFillQuantity, err)
	}
	if err != nil {
		if showFillError(w, r, "claim_order.html", sess.CharacterName, err) {
			return
		}
		if errors.Is(err, db.ErrClaimNotAllowed) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Order Id", orderId, "claimed by", sess.CharacterName, "quantity", quantity)
	http.Redirect(w, r, orderBoardURL(r), http.StatusSeeOther)
}

func handleFulfillOrderConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	orderId, err := strconv.Atoi(r.PostFormValue("order-id"))
	if err != nil {
		http.Error(w, "invalid order id", http.StatusBadRequest)
		return
	}
	sess, _ := auth.CurrentSession(r)

	quantity, err := fillQuantityFromForm(r)
	filled := 0
	if err == nil {
		filled, err = db.MarkOrderFulfilled(orderId, sess.CharacterName, quantity)
	} else {
		err = fmt.Errorf("%w: %v", errBadFillQuantity, err)
	}
	if err != nil {
		if showFillError(w, r, "fulfill_order.html", sess.CharacterName, err) {
			return
		}
		if errors.Is(err, db.ErrClaimNotAllowed) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Order Id", orderId, "marked as fulfilled by", sess.CharacterName, "quantity", filled)
	go notifyOrderFulfilled(orderId, sess.CharacterName, filled)

	http.Redirect(w, r, orderBoardURL(r), http.StatusSeeOther)
}

// fillIdFromForm reads the fill-id field of the My Orders buttons.
func fillIdFromForm(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PostFormValue("fill-id"), 10, 64)
}

// handleFillChange applies change to the posted fill for the logged-in
// character, maps notAllowed to statusNotAllowed and returns to My Orders.
func handleFillChange(w http.ResponseWriter, r *http.Request, action string, notAllowed error, statusNotAllowed int, change func(sess *auth.Session, fillId int64) error) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	fillId, err := fillIdFromForm(r)
	if err != nil {
		http.Error(w, "invalid fill id", http.StatusBadRequest)
		return
	}
	sess, _ := auth.CurrentSession(r)

	err = change(sess, fillId)
	if errors.Is(err, notAllowed) {
		http.Error(w, err.Error(), statusNotAllowed)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Fill Id", fillId, action, "by", sess.CharacterName)
	http.Redirect(w, r, "/user-orders", http.StatusSeeOther)
}

func handleVerifyFulfillment(w http.ResponseWriter, r *http.Request) {
	handleFillChange(w, r, "fulfillment verified", db.ErrNotAwaitingVerification, http.StatusForbidden, db.VerifyFulfilledFill)
}

func handleDenyFulfillment(w http.ResponseWriter, r *http.Request) {
	handleFillChange(w, r, "fulfillment denied", db.ErrNotAwaitingVerification, http.StatusForbidden, db.DenyFulfilledFill)
}

func handleForceUnclaimOrder(w http.ResponseWriter, r *http.Request) {
	handleFillChange(w, r, "force-unclaimed", db.ErrClaimNotAllowed, http.StatusConflict, func(sess *auth.Session, fillId int64) error {
		return db.ForceUnclaimFill(fillId, sess.CharacterName)
	})
}
