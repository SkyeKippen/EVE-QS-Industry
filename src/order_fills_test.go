package main

import (
	"QS-Indy/src/db"
	"net/http/httptest"
	"strings"
	"testing"
)

// partialOrder is a buy order of 1,000 units for 5,000 ISK allowing 25%
// fills, with a claim, a fulfillment waiting for approval and a confirmed one.
func partialOrder() db.Order {
	return db.Order{
		InternalIdCounter: 9, TypeName: "Tritanium", IsBuyOrder: true,
		Quantity: 1000, Price: 5000, Location: "Jita", CreatedBy: "Owner",
		AllowPartial: true, MinFillPct: 25,
		AllowClaiming: true, ClaimExpiryHours: 24,
		Fills: []db.Fill{
			{Id: 1, OrderId: 9, Character: "Claimer", Quantity: 300, State: db.FillClaimed},
			{Id: 2, OrderId: 9, Character: "Hauler", Quantity: 250, State: db.FillFulfilled},
			{Id: 3, OrderId: 9, Character: "Miner", Quantity: 250, State: db.FillCompleted},
		},
	}
}

func renderPage(t *testing.T, name string, data any) string {
	t.Helper()
	w := httptest.NewRecorder()
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return w.Body.String()
}

func wantAll(t *testing.T, page, name string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(page, want) {
			t.Errorf("%s is missing %q", name, want)
		}
	}
}

func TestOrderBoardShowsPartialClaims(t *testing.T) {
	whole := db.Order{InternalIdCounter: 10, TypeName: "Pyerite", IsBuyOrder: true, Quantity: 500, Price: 1000, MinFillPct: 100,
		Fills: []db.Fill{{Id: 4, Character: "Someone", Quantity: 500, State: db.FillClaimed}}}
	data := struct {
		CharacterName string
		Side          string
		Orders        []db.Order
	}{"Claimer", "buy", []db.Order{partialOrder(), whole}}
	page := renderPage(t, "order_board.html", data)
	wantAll(t, page, "order board",
		`partly-taken" title="200 of 1,000">200 of 1.0K`,
		`title="1,000.00 of 5,000.00 ISK">1.0K of 5.0K`,
		`action="/order-board/unclaim"`,
		`title="Claimed by Someone">Claim Order`,
	)
	data.CharacterName = "Other"
	wantAll(t, renderPage(t, "order_board.html", data), "order board for another pilot",
		`href="/claim-order?id=9&amp;side=buy"`)
}

func TestFillPages(t *testing.T) {
	page := fillPage{Order: partialOrder(), Side: "buy", Available: 500, MinUnits: 250, Claimed: 300}
	for _, name := range []string{"claim_order.html", "fulfill_order.html"} {
		html := renderPage(t, name, page)
		wantAll(t, html, name,
			`name="order-id" value="9"`,
			`value="300" placeholder="500"`,
			"Minimum 250 units (25% of the order)",
			`partly-taken">200 of 1,000`,
		)
	}

	whole := fillPage{Order: db.Order{InternalIdCounter: 10, Quantity: 500, MinFillPct: 100}, Side: "sell", Available: 500, MinUnits: 500}
	wantAll(t, renderPage(t, "claim_order.html", whole), "whole-order claim",
		`value="500" readonly`, "must be taken in full", `href="/order-board?side=sell"`)

	page.Error = "invalid quantity: at least 250 units are required"
	page.Quantity = "100"
	wantAll(t, renderPage(t, "fulfill_order.html", page), "fulfill with error",
		"at least 250 units are required", `value="100"`)
}

func TestMyOrdersShowsEachFill(t *testing.T) {
	data := struct {
		LoggedIn        bool
		CharacterName   string
		BuyOrders       []db.Order
		SellOrders      []db.Order
		CompletedOrders []db.Order
	}{LoggedIn: true, CharacterName: "Owner", BuyOrders: []db.Order{partialOrder()}}
	wantAll(t, renderPage(t, "user_orders.html", data), "my orders",
		"250 by Hauler",
		`name="fill-id" value="2"`,
		"300 claimed by Claimer",
		`name="fill-id" value="1"`,
		"badge-pending", "badge-claimed", "badge-open",
	)
}

func TestOrderFormsHavePartialFill(t *testing.T) {
	wantAll(t, renderPage(t, "create_order.html", nil), "create order",
		`name="order-allow-partial"`, `name="order-min-fill-pct"`, "Don't type the % sign")
	o := partialOrder()
	o.MinFillPct = 12.5
	wantAll(t, renderPage(t, "manage_order.html", o), "manage order",
		`value="1" class="switch-input" checked`, `value="12.5"`, "250 units are already fulfilled")
}

func TestPartialOrderFulfilledNotification(t *testing.T) {
	n := orderFulfilledNotification(partialOrder(), 7, "Hauler", 250)
	if n.Title != "Order #9 partly fulfilled: 250 of 1,000 x Tritanium" {
		t.Errorf("title = %q", n.Title)
	}
	for _, f := range n.Fields {
		if f.Name == "Total price" && f.Value != "1,250 of 5,000 ISK" {
			t.Errorf("total price = %q", f.Value)
		}
	}
}

func TestParsePercent(t *testing.T) {
	valid := map[string]float64{"25": 25, "12.5": 12.5, "0": 0, "100": 100, " 7.0 ": 7, "50%": 50, ".5": 0.5}
	for in, want := range valid {
		if got, err := parsePercent(in); err != nil || got != want {
			t.Errorf("parsePercent(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "100.1", "12.25", "-5", "abc", "1e2", "."} {
		if got, err := parsePercent(in); err == nil {
			t.Errorf("parsePercent(%q) = %v; want an error", in, got)
		}
	}
}
