package main

import (
	"QS-Indy/src/db"
	"strings"
	"testing"
)

func TestOrderBoardGreysOutClaimWhenClaimingIsOff(t *testing.T) {
	o := partialOrder()
	o.AllowClaiming = false
	data := struct {
		CharacterName string
		Side          string
		Orders        []db.Order
	}{"Other", "buy", []db.Order{o}}
	page := renderPage(t, "order_board.html", data)
	wantAll(t, page, "order board with claiming off",
		`disabled title="The owner has turned off claiming for this order">Claim Order`,
		`href="/fulfill-order?id=9"`)
	if strings.Contains(page, `href="/claim-order`) {
		t.Error("order board links to the claim screen for an order with claiming off")
	}
}

func TestOrderFormsHaveClaimSettings(t *testing.T) {
	wantAll(t, renderPage(t, "create_order.html", nil), "create order",
		`name="order-allow-claiming" value="1" class="switch-input" checked`,
		`name="order-claim-expiry-hours" min="1"`, `value="24"`)

	o := partialOrder()
	o.ClaimExpiryHours = 72
	wantAll(t, renderPage(t, "manage_order.html", o), "manage order",
		`name="order-allow-claiming" value="1" class="switch-input" checked`, `value="72"`)

	o.AllowClaiming = false
	page := renderPage(t, "manage_order.html", o)
	if strings.Contains(page, `name="order-allow-claiming" value="1" class="switch-input" checked`) {
		t.Error("manage order shows Allow Claiming on for an order with claiming off")
	}
}

func TestClaimPageShowsExpiry(t *testing.T) {
	page := fillPage{Order: partialOrder(), Side: "buy", Available: 500, MinUnits: 250}
	page.Order.ClaimExpiryHours = 1
	wantAll(t, renderPage(t, "claim_order.html", page), "claim order",
		"released automatically after 1 hour.")
	page.Order.ClaimExpiryHours = 1000
	wantAll(t, renderPage(t, "claim_order.html", page), "claim order",
		"released automatically after 1,000 hours.")
}

func TestParseClaimExpiryHours(t *testing.T) {
	valid := map[string]int{"1": 1, "24": 24, " 72 ": 72, "1,000": 1000, "2147483647": 2147483647}
	for in, want := range valid {
		if got, err := parseClaimExpiryHours(in); err != nil || got != want {
			t.Errorf("parseClaimExpiryHours(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "0", "-3", "1.5", "abc", "2147483648"} {
		if got, err := parseClaimExpiryHours(in); err == nil {
			t.Errorf("parseClaimExpiryHours(%q) = %v; want an error", in, got)
		}
	}
}
