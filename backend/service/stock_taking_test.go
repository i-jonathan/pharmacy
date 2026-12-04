package service

import (
	"testing"

	"pharmacy/internal/types"
	"pharmacy/model"
)

func TestStockDifferenceIsCountMinusSnapshot(t *testing.T) {
	ten, seven, fifty := 10, 7, 50
	tests := []struct {
		name       string
		dispensary *int
		store      *int
		snapshot   *int
		wantQty    int
		wantType   model.MovementType
		wantSkip   bool
	}{
		{"both places counted, less than snapshot", &ten, &seven, &fifty, 33,
			model.MovementTypeOutStockTaking, false},
		{"one place counted, more than snapshot", &ten, nil, &seven, 3,
			model.MovementTypeInStockTaking, false},
		{"count equals snapshot", &ten, nil, &ten, 0, "", true},
		// A note or expiry saved on a product nobody counted must not zero its stock.
		{"nothing counted", nil, nil, &fifty, 0, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			qty, kind, skip := calculateStockDifference(types.StockTakingItemData{
				DispensaryCount: tc.dispensary, StoreCount: tc.store, SnapshotQuantity: tc.snapshot,
			})
			if qty != tc.wantQty || kind != tc.wantType || skip != tc.wantSkip {
				t.Fatalf("got (%d, %q, %v), want (%d, %q, %v)",
					qty, kind, skip, tc.wantQty, tc.wantType, tc.wantSkip)
			}
		})
	}
}
