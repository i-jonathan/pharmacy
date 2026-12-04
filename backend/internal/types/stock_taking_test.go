package types

import (
	"encoding/json"
	"testing"
)

// A count sent as null clears it; a count left out keeps what is stored.
func TestAStockTakingCountSentAsNullIsTold(t *testing.T) {
	var c StockTakingItemCount
	if err := json.Unmarshal(
		[]byte(`{"dispensary_count": null, "store_count": 4, "notes": ""}`), &c,
	); err != nil {
		t.Fatal(err)
	}
	if !c.DispensarySent || c.DispensaryCount != nil {
		t.Fatalf("dispensary: sent %v, count %v; want sent as null",
			c.DispensarySent, c.DispensaryCount)
	}
	if !c.StoreSent || c.StoreCount == nil || *c.StoreCount != 4 {
		t.Fatalf("store: sent %v, count %v; want 4", c.StoreSent, c.StoreCount)
	}

	var left StockTakingItemCount
	if err := json.Unmarshal([]byte(`{"notes": "x"}`), &left); err != nil {
		t.Fatal(err)
	}
	if left.DispensarySent || left.StoreSent || left.Notes == nil || *left.Notes != "x" {
		t.Fatalf("left out: %+v", left)
	}
}
