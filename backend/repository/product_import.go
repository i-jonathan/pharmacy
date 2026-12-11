package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"pharmacy/internal/types"
	"pharmacy/model"

	"github.com/jmoiron/sqlx"
)

// Queries for the bulk product import (T-031).

// productImportLockKey is the advisory lock that lets one product import run at a time.
const productImportLockKey = 31031

const fetchProductKeysQuery = `SELECT id, name, COALESCE(barcode, '') AS barcode FROM product`

const findProductImportQuery = `
	SELECT details, COALESCE(actor_id, 0) AS actor_id FROM audit_log
	WHERE entity_type = 'inventory' AND action = 'products_imported' AND details->>'key' = $1
	ORDER BY id LIMIT 1`

// LockProductImportTx waits for any other import to finish; the lock ends with the transaction.
func (r *repo) LockProductImportTx(ctx context.Context, tx *sqlx.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, productImportLockKey)
	return err
}

// FindProductImportTx reads the saved import with this retry key, if there is one.
func (r *repo) FindProductImportTx(
	ctx context.Context, tx *sqlx.Tx, key string,
) (types.ProductImportRecord, bool, error) {
	var row struct {
		Details []byte `db:"details"`
		ActorID int    `db:"actor_id"`
	}
	err := tx.GetContext(ctx, &row, findProductImportQuery, key)
	if errors.Is(err, sql.ErrNoRows) {
		return types.ProductImportRecord{}, false, nil
	}
	if err != nil {
		return types.ProductImportRecord{}, false, err
	}
	var record types.ProductImportRecord
	if err = json.Unmarshal(row.Details, &record); err != nil {
		return types.ProductImportRecord{}, false, err
	}
	record.UserID = row.ActorID
	return record, true, nil
}

// FetchProductKeysTx lists every product's id, name and barcode.
func (r *repo) FetchProductKeysTx(
	ctx context.Context, tx *sqlx.Tx,
) ([]types.ExistingProductKey, error) {
	var keys []types.ExistingProductKey
	err := tx.SelectContext(ctx, &keys, fetchProductKeysQuery)
	return keys, err
}

// FetchCategoriesTx lists the categories inside a transaction.
func (r *repo) FetchCategoriesTx(ctx context.Context, tx *sqlx.Tx) ([]model.Category, error) {
	var categories []model.Category
	err := tx.SelectContext(ctx, &categories, fetchCategoriesQuery)
	return categories, err
}

// CreateCategoryTx adds a category inside a transaction.
func (r *repo) CreateCategoryTx(ctx context.Context, tx *sqlx.Tx, name string) (int, error) {
	var id int
	err := tx.GetContext(ctx, &id, createCategoryQuery, name)
	return id, err
}
