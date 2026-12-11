package service_test

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"pharmacy/internal/testdb"
	"pharmacy/internal/types"
	"pharmacy/repository"
	"pharmacy/service"
)

// Held sales and held receiving lists (T-137): each hold gets its own reference, and one hold
// never replaces or removes another.

type heldRow struct {
	Type      string `db:"type"`
	Reference string `db:"reference"`
	Payload   string `db:"payload"`
}

func newHeldFixture(
	t *testing.T,
) (service.SaleService, service.InventoryService, func() []heldRow) {
	t.Helper()
	db := testdb.New(t, 0)
	store := repository.NewStore(db)
	rows := func() []heldRow {
		var out []heldRow
		if err := db.Select(&out,
			`SELECT type, reference, payload::text AS payload FROM held_transaction ORDER BY id`,
		); err != nil {
			t.Fatal(err)
		}
		return out
	}
	return service.NewSaleService(store), service.NewInventoryService(store), rows
}

func saleHold(reference, item string) types.HoldTransactionRequest {
	return types.HoldTransactionRequest{
		Reference: reference,
		Payload:   json.RawMessage(`{"cart": ["` + item + `"]}`),
	}
}

func receivingHold(reference, supplier string) types.HoldTransactionRequest {
	return types.HoldTransactionRequest{
		Reference: reference,
		Payload:   json.RawMessage(`{"supplier": "` + supplier + `"}`),
	}
}

func TestHoldsGetTheirOwnReferences(t *testing.T) {
	sales, inventory, rows := newHeldFixture(t)
	ctx := context.Background()
	for i := 0; i < 50; i++ {
		if err := sales.HoldSale(ctx, saleHold("", "paracetamol")); err != nil {
			t.Fatal(err)
		}
	}
	if err := inventory.HoldReceivingItems(ctx, receivingHold("", "Emzor")); err != nil {
		t.Fatal(err)
	}

	got := rows()
	if len(got) != 51 {
		t.Fatalf("want 51 holds, got %d", len(got))
	}
	shape := regexp.MustCompile(`^(SALE|RECEIVING_ITEMS)-\d{8}-[0-9A-HJKMNP-TV-Z]{8}$`)
	for _, r := range got {
		if !shape.MatchString(r.Reference) {
			t.Fatalf("reference %q isn't TYPE-YYYYMMDD-XXXXXXXX", r.Reference)
		}
	}
}

func TestHoldingAgainUpdatesTheSameHold(t *testing.T) {
	sales, _, rows := newHeldFixture(t)
	ctx := context.Background()
	if err := sales.HoldSale(ctx, saleHold("", "paracetamol")); err != nil {
		t.Fatal(err)
	}
	ref := rows()[0].Reference

	if err := sales.HoldSale(ctx, saleHold(ref, "ibuprofen")); err != nil {
		t.Fatal(err)
	}
	got := rows()
	if len(got) != 1 || got[0].Reference != ref || got[0].Payload != `{"cart": ["ibuprofen"]}` {
		t.Fatalf("want the one hold %s updated, got %+v", ref, got)
	}
}

func TestAReceivingHoldNeverReplacesAHeldSale(t *testing.T) {
	sales, inventory, rows := newHeldFixture(t)
	ctx := context.Background()
	if err := sales.HoldSale(ctx, saleHold("", "paracetamol")); err != nil {
		t.Fatal(err)
	}
	saleRef := rows()[0].Reference

	// Holding a receiving list under the sale's reference makes a new hold instead.
	if err := inventory.HoldReceivingItems(ctx, receivingHold(saleRef, "Emzor")); err != nil {
		t.Fatal(err)
	}
	got := rows()
	if len(got) != 2 {
		t.Fatalf("want the sale and a new receiving hold, got %+v", got)
	}
	if got[0].Type != "SALE" || got[0].Payload != `{"cart": ["paracetamol"]}` {
		t.Fatalf("the held sale changed: %+v", got[0])
	}
	if got[1].Type != "RECEIVING_ITEMS" || got[1].Reference == saleRef {
		t.Fatalf("want a receiving hold with its own reference, got %+v", got[1])
	}

	// Deleting through the receiving side leaves the sale alone, and the other way round.
	if err := inventory.DeleteHeldTransaction(ctx, saleRef); err != nil {
		t.Fatal(err)
	}
	if err := sales.DeleteHeldTransaction(ctx, got[1].Reference); err != nil {
		t.Fatal(err)
	}
	if len(rows()) != 2 {
		t.Fatalf("a delete of the other type removed a hold: %+v", rows())
	}

	if err := sales.DeleteHeldTransaction(ctx, saleRef); err != nil {
		t.Fatal(err)
	}
	if left := rows(); len(left) != 1 || left[0].Type != "RECEIVING_ITEMS" {
		t.Fatalf("want only the receiving hold left, got %+v", left)
	}
}

func TestHoldingAFinishedHoldAgainMakesANewOne(t *testing.T) {
	sales, _, rows := newHeldFixture(t)
	ctx := context.Background()
	// A reference nobody holds (finished or deleted meanwhile, or made up) isn't taken as given.
	if err := sales.HoldSale(ctx, saleHold("SALE-20261211-0001", "paracetamol")); err != nil {
		t.Fatal(err)
	}
	got := rows()
	if len(got) != 1 || got[0].Reference == "SALE-20261211-0001" {
		t.Fatalf("want a new hold with a server reference, got %+v", got)
	}
}
