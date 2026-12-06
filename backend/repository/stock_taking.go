package repository

import (
	"context"
	"database/sql"
	"errors"
	"pharmacy/internal/types"
	"pharmacy/model"
	"time"

	"github.com/jmoiron/sqlx"
)

func (r *repo) CreateStockTaking(
	ctx context.Context,
	stockTakingData model.StockTaking,
) (int, error) {
	var id int
	err := r.Data.QueryRowContext(
		ctx,
		createStockTakingQuery,
		stockTakingData.Name,
		stockTakingData.Status,
		stockTakingData.CreatedByID,
	).Scan(&id)

	if err != nil {
		return 0, err
	}

	return id, nil
}

func (r *repo) GetStockTaking(ctx context.Context, stockTakingID int) (model.StockTaking, error) {
	var stockTaking model.StockTaking
	err := r.Data.GetContext(ctx, &stockTaking, getStockTakingByIDQuery, stockTakingID)

	if err != nil {
		return model.StockTaking{}, err
	}

	return stockTaking, nil
}

func (r *repo) GetStockTakingItems(
	ctx context.Context,
	stockTakingID int,
) (types.StockTakingItems, error) {
	var stockTakingItems types.StockTakingItems

	err := r.Data.SelectContext(ctx, &stockTakingItems, getStockTakingItemsQuery, stockTakingID)
	if err != nil {
		return nil, err
	}

	return stockTakingItems, nil
}

func (r *repo) HasActiveStockTaking(ctx context.Context) (bool, error) {
	var exists bool
	err := r.Data.GetContext(ctx, &exists, checkIfActiveStockTaking, model.StockTakingInProgress)
	if err != nil {
		return false, err
	}

	return exists, nil
}

// LockStockTakingTx locks a stock taking and returns its status (sql.ErrNoRows if there is none).
// Count saves take it FOR SHARE, so they run side by side but wait for a completion, which takes
// it FOR UPDATE; a save that arrives after the completion then sees it completed.
func (r *repo) LockStockTakingTx(
	ctx context.Context, tx *sqlx.Tx, stockTakingID int, forUpdate bool,
) (model.StockTakingStatus, error) {
	query := `SELECT status FROM stock_taking WHERE id = $1 FOR SHARE`
	if forUpdate {
		query = `SELECT status FROM stock_taking WHERE id = $1 FOR UPDATE`
	}
	var status model.StockTakingStatus
	err := tx.GetContext(ctx, &status, query, stockTakingID)
	return status, err
}

// FetchStockTakingItemTx returns a product's row in a stock taking, or nil if it has none yet.
func (r *repo) FetchStockTakingItemTx(
	ctx context.Context, tx *sqlx.Tx, stockTakingID, productID int,
) (*model.StockTakingItem, error) {
	var item model.StockTakingItem
	err := tx.GetContext(ctx, &item, getStockTakingItemByProductIDQuery, stockTakingID, productID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// SaveStockTakingItemTx writes a product's row in a stock taking, creating it on its first save.
func (r *repo) SaveStockTakingItemTx(
	ctx context.Context, tx *sqlx.Tx, item model.StockTakingItem,
) error {
	_, err := tx.ExecContext(
		ctx, saveStockTakingItemQuery, item.StockTakingID, item.ProductID, item.SnapshotQuantity,
		item.DispensaryCount, item.StoreCount, item.Notes, item.LastUpdatedByID,
	)
	return err
}

// CountedStockTakingItemsTx returns the rows of a stock taking that have a count, by product id.
func (r *repo) CountedStockTakingItemsTx(
	ctx context.Context, tx *sqlx.Tx, stockTakingID int,
) ([]types.StockTakingItemData, error) {
	var items []types.StockTakingItemData
	err := tx.SelectContext(ctx, &items, countedStockTakingItemsQuery, stockTakingID)
	return items, err
}

func (r *repo) CompleteStockTakingTx(
	ctx context.Context,
	tx *sqlx.Tx,
	stockTakingID, userID int,
) error {
	_, err := tx.ExecContext(
		ctx,
		completeStockTakingQuery,
		stockTakingID,
		model.StockTakingCompleted,
		time.Now(),
		userID,
	)
	return err
}

func (r *repo) ListAllStockTakings(ctx context.Context) ([]model.StockTaking, error) {
	var stockTakings []model.StockTaking
	err := r.Data.SelectContext(ctx, &stockTakings, listAllStockTakingsQuery)
	if err != nil {
		return nil, err
	}
	return stockTakings, nil
}
