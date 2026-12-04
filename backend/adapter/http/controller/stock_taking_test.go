package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pharmacy/adapter/websocket"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/service"
)

type savedCountService struct {
	service.StockTakingService
	items types.StockTakingItems
}

func (s savedCountService) UpdateStockTakingItemCount(
	context.Context, types.StockTakingItemCount,
) error {
	return nil
}

func (s savedCountService) FetchStockTakingItems(
	context.Context, int,
) (types.StockTakingItems, error) {
	return s.items, nil
}

// The reply to a count save carries the saved row, so the page has the new System figure even
// when its live connection is down.
func TestACountSaveRepliesWithTheSavedRow(t *testing.T) {
	snapshot, count := 45, 45
	svc := savedCountService{items: types.StockTakingItems{
		{ProductID: 6},
		{ProductID: 7, SnapshotQuantity: &snapshot, DispensaryCount: &count},
	}}
	r := httptest.NewRequest(http.MethodPost, "/stock-taking/api/3/item/7",
		strings.NewReader(`{"dispensary_count": 45}`))
	r.SetPathValue("id", "3")
	r.SetPathValue("product_id", "7")
	r = r.WithContext(context.WithValue(r.Context(), constant.UserIDKey, 1))
	rec := httptest.NewRecorder()
	NewStockTakingController(svc, websocket.NewHub()).UpdateStockTakingItemCount(rec, r)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var reply struct {
		Item *types.StockTakingItemData `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Item == nil || reply.Item.ProductID != 7 || reply.Item.SnapshotQuantity == nil ||
		*reply.Item.SnapshotQuantity != 45 {
		t.Fatalf("reply %s, want the saved row of product 7", rec.Body)
	}
}
