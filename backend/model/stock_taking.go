package model

import (
	"strings"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

type StockTakingStatus string

const (
	StockTakingInProgress StockTakingStatus = "in_progress"
	StockTakingCompleted  StockTakingStatus = "completed"
	StockTakingCancelled  StockTakingStatus = "cancelled"
)

func (s StockTakingStatus) ToString() string {
	value := strings.ReplaceAll(string(s), "_", " ")
	return cases.Title(language.English).String(value)
}

type StockTaking struct {
	baseModel
	Name            string            `db:"name"`
	Status          StockTakingStatus `db:"status"`
	CreatedByID     int               `db:"created_by_id"`
	CompletedByID   int               `db:"completed_by_id"`
	StartedAt       time.Time         `db:"started_at"`
	CompletedAt     *time.Time        `db:"completed_at"`
	CreatedByName   string            `db:"created_by_name"`
	CompletedByName *string           `db:"completed_by_name"`
}

// StockTakingItem is one product's count in a stock taking. A count is nil until someone enters
// it. SnapshotQuantity is the product's stock when a count last changed: completion posts
// (dispensary + store) - snapshot, so movements after the count stand.
type StockTakingItem struct {
	ID               int    `db:"id"`
	StockTakingID    int    `db:"stock_taking_id"`
	ProductID        int    `db:"product_id"`
	SnapshotQuantity int    `db:"snapshot_quantity"`
	DispensaryCount  *int   `db:"dispensary_count"`
	StoreCount       *int   `db:"store_count"`
	LastUpdatedByID  int    `db:"last_updated_by_id"`
	Notes            string `db:"notes"`
}
