package types

// Product import (T-031): a spreadsheet of products checked row by row, then saved all at once.

// Statuses of an import row.
const (
	ProductImportNew   = "new"   // will be created
	ProductImportSkip  = "skip"  // already in the shop; left as it is
	ProductImportError = "error" // has problems; the import is refused until they are fixed
)

// ProductImportProblem is one thing wrong with a row, naming the column it is in ("" for the row
// as a whole).
type ProductImportProblem struct {
	Column  string `json:"column"`
	Message string `json:"message"`
}

// ProductImportRow is one product row of the sheet as checked. Line is its line in the sheet,
// counting the header as line 1.
type ProductImportRow struct {
	Line            int                    `json:"line"`
	Name            string                 `json:"name"`
	Category        string                 `json:"category"`
	Status          string                 `json:"status"`
	NewCategory     bool                   `json:"new_category"`
	OpeningQuantity int                    `json:"opening_quantity"`
	PriceOptions    int                    `json:"price_options"`
	SkipReason      string                 `json:"skip_reason,omitempty"`
	Problems        []ProductImportProblem `json:"problems"`
}

// ProductImportSummary counts the rows of a report.
type ProductImportSummary struct {
	New           int `json:"new"`
	Skip          int `json:"skip"`
	Error         int `json:"error"`
	NewCategories int `json:"new_categories"`
	// OpeningStock is the number of new products that come with an opening quantity.
	OpeningStock int `json:"opening_stock"`
}

// ProductImportReport is what a preview, or a refused import, answers.
type ProductImportReport struct {
	Rows           []ProductImportRow   `json:"rows"`
	IgnoredColumns []string             `json:"ignored_columns"`
	NewCategories  []string             `json:"new_categories"`
	Summary        ProductImportSummary `json:"summary"`
}

// ProductImportResult is what a saved import answers. ReceivingBatchID is the opening-stock
// receipt, 0 when no product came with stock.
type ProductImportResult struct {
	Created          int `json:"created"`
	Skipped          int `json:"skipped"`
	NewCategories    int `json:"new_categories"`
	OpeningStock     int `json:"opening_stock"`
	ReceivingBatchID int `json:"receiving_batch_id"`
}

// ExistingProductKey is what the import compares a row with to tell whether the product is
// already in the shop.
type ExistingProductKey struct {
	ID      int    `db:"id"`
	Name    string `db:"name"`
	Barcode string `db:"barcode"`
}

// ProductImportRecord is the audit entry of a saved import, read back for a retry.
type ProductImportRecord struct {
	FileHash string              `json:"file_hash"`
	Result   ProductImportResult `json:"result"`
	UserID   int                 `json:"-"` // who saved it: the audit entry's actor
}
