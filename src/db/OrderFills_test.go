package db

import (
	"errors"
	"testing"
)

func TestMinFillUnits(t *testing.T) {
	cases := []struct {
		name      string
		order     Order
		available int
		want      int
	}{
		{"whole order without partial fills", Order{Quantity: 1000, MinFillPct: 100}, 1000, 1000},
		{"25 percent", Order{Quantity: 1000, AllowPartial: true, MinFillPct: 25}, 1000, 250},
		{"rounds up", Order{Quantity: 7, AllowPartial: true, MinFillPct: 50}, 7, 4},
		{"one decimal", Order{Quantity: 1000, AllowPartial: true, MinFillPct: 12.5}, 1000, 125},
		{"zero percent is still one unit", Order{Quantity: 1000, AllowPartial: true, MinFillPct: 0}, 1000, 1},
		{"capped at what is left", Order{Quantity: 1000, AllowPartial: true, MinFillPct: 50}, 300, 300},
		{"huge quantity", Order{Quantity: 9_000_000_000_000_000, AllowPartial: true, MinFillPct: 33.3}, 9_000_000_000_000_000, 2_997_000_000_000_000},
	}
	for _, c := range cases {
		if got := c.order.MinFillUnits(c.available); got != c.want {
			t.Errorf("%s: MinFillUnits(%d) = %d; want %d", c.name, c.available, got, c.want)
		}
	}
}

func TestCheckFillQuantity(t *testing.T) {
	partial := Order{Quantity: 1000, AllowPartial: true, MinFillPct: 20, Fills: []Fill{
		{Id: 1, Character: "A", Quantity: 300, State: FillClaimed},
		{Id: 2, Character: "B", Quantity: 200, State: FillFulfilled},
	}}
	whole := Order{Quantity: 1000, MinFillPct: 100}
	claimedWhole := Order{Quantity: 1000, MinFillPct: 100, Fills: []Fill{
		{Id: 3, Character: "A", Quantity: 1000, State: FillClaimed},
	}}

	cases := []struct {
		name      string
		order     Order
		character string
		quantity  int
		want      int
		wantErr   bool
	}{
		{"blank takes what is left", partial, "C", 0, 500, false},
		{"own claim counts as available", partial, "A", 0, 800, false},
		{"part of what is left", partial, "C", 250, 250, false},
		{"below the minimum", partial, "C", 100, 0, true},
		{"more than is left", partial, "C", 600, 0, true},
		{"whole order", whole, "C", 0, 1000, false},
		{"part of a whole-only order", whole, "C", 500, 0, true},
		{"claimed by someone else", claimedWhole, "C", 0, 0, true},
		{"fulfilling your own claim", claimedWhole, "A", 1000, 1000, false},
	}
	for _, c := range cases {
		got, err := c.order.checkFillQuantity(c.character, c.quantity)
		if c.wantErr {
			if !errors.Is(err, ErrFillQuantity) {
				t.Errorf("%s: err = %v; want ErrFillQuantity", c.name, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %d, %v; want %d", c.name, got, err, c.want)
		}
	}
}

func TestOrderQuantities(t *testing.T) {
	o := Order{Quantity: 1000, Price: 5000, AllowPartial: true, Fills: []Fill{
		{Quantity: 100, State: FillClaimed},
		{Quantity: 200, State: FillFulfilled},
		{Quantity: 300, State: FillCompleted},
	}}
	if o.Remaining() != 400 || !o.IsPartlyTaken() || o.IsCompleted() {
		t.Errorf("remaining %d, partly taken %v, completed %v", o.Remaining(), o.IsPartlyTaken(), o.IsCompleted())
	}
	if o.RemainingPrice() != 2000 {
		t.Errorf("RemainingPrice = %v; want 2000", o.RemainingPrice())
	}
}
