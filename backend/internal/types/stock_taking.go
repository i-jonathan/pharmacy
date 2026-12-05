package types

import (
	"encoding/json"
	"time"
)

type StockTakingItemData struct {
	ProductID         int        `db:"product_id" json:"product_id"`
	StockTakingItemID *int       `db:"stock_taking_item_id" json:"stock_taking_item_id"`
	SnapshotQuantity  *int       `db:"snapshot_quantity" json:"snapshot_quantity"`
	DispensaryCount   *int       `db:"dispensary_count" json:"dispensary_count"`
	StoreCount        *int       `db:"store_count" json:"store_count"`
	ProductName       string     `db:"product_name" json:"product_name"`
	Manufacturer      string     `db:"manufacturer" json:"manufacturer"`
	Category          string     `db:"category" json:"category"`
	Notes             *string    `db:"notes" json:"notes"`
	LastUpdatedBy     *string    `db:"last_updated_by" json:"last_updated_by"`
	EarliestExpiry    *time.Time `db:"earliest_expiry" json:"earliest_expiry"`
	// CurrentExpiry is the expiry stored on the product (the one the expiry alerts use), nil when
	// none is.
	CurrentExpiry *time.Time `db:"current_expiry" json:"current_expiry"`
	ExpiryOptions TimeArray  `db:"expiry_options" json:"expiry_options"`
	LastUpdatedAt *time.Time `db:"last_updated_at" json:"last_updated_at,omitempty"`
}

type StockTakingData struct {
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	CreatedBy   string     `json:"created_by"`
	CreatedByID int        `json:"created_by_id"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type StockTakingItems []StockTakingItemData

type StockTakingResponse struct {
	StockTakingData StockTakingData  `json:"stock_taking_data"`
	Items           StockTakingItems `json:"items"`
	Permissions     map[string]bool  `json:"permissions"` // temporary until login page moves to vue
}

// StockTakingItemCount is one save from the dashboard. A count sent as a number sets it, one sent
// as null clears it (DispensarySent/StoreSent tell null from left out), and one left out keeps
// what is stored.
type StockTakingItemCount struct {
	StockTakingID   int     `json:"stock_taking_id"`
	ProductID       int     `json:"product_id"`
	DispensaryCount *int    `json:"dispensary_count,omitempty"`
	StoreCount      *int    `json:"store_count,omitempty"`
	DispensarySent  bool    `json:"-"`
	StoreSent       bool    `json:"-"`
	UpdatedExpiry   *string `json:"updated_expiry"`
	Notes           *string `json:"notes"`
	UpdatedByID     int     `json:"-"`
}

func (c *StockTakingItemCount) UnmarshalJSON(data []byte) error {
	type plain StockTakingItemCount
	var body plain
	if err := json.Unmarshal(data, &body); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	_, body.DispensarySent = keys["dispensary_count"]
	_, body.StoreSent = keys["store_count"]
	*c = StockTakingItemCount(body)
	return nil
}

type StockTakingListItem struct {
	ID          int        `json:"id"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	CreatedBy   string     `json:"created_by"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	CompletedBy *string    `json:"completed_by,omitempty"`
}

type CreateStockTakingRequest struct {
	Name string `json:"name"`
}
