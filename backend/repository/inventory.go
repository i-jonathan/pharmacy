package repository

import (
	"context"
	"database/sql"
	"pharmacy/internal/types"
	"pharmacy/model"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

func (r *repo) CreateProductTx(
	ctx context.Context,
	tx *sqlx.Tx,
	product model.Product,
) (int, error) {
	var id int

	err := tx.QueryRowContext(
		ctx, createProductQuery, product.Name, product.Barcode, product.CategoryID,
		product.ReorderLevel, product.Manufacturer, product.CostPriceKobo,
	).Scan(&id)

	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *repo) CreateProductPriceTx(
	ctx context.Context,
	tx *sqlx.Tx,
	productPrice model.ProductPrice,
) (int, error) {
	var id int
	err := tx.QueryRowContext(
		ctx, createProductPriceQuery, productPrice.ProductID,
		productPrice.QuantityPerUnit, productPrice.SellingPriceKobo, productPrice.Name,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *repo) UpdateProductDefaultPriceTx(
	ctx context.Context,
	tx *sqlx.Tx,
	price_id int,
	product_id int,
) error {
	_, err := tx.ExecContext(ctx, updateProductDefaultPrice, price_id, product_id)
	return err
}

func (r *repo) FetchProductCategories(ctx context.Context) ([]model.Category, error) {
	var categories []model.Category
	err := r.Data.SelectContext(ctx, &categories, fetchCategoriesQuery)
	if err != nil {
		return nil, err
	}
	return categories, nil
}

func (r *repo) SearchProductByName(
	ctx context.Context,
	searchTerm string,
) ([]model.Product, error) {
	var products []model.Product

	err := r.Data.SelectContext(ctx, &products, searchProductsQuery, searchTerm)
	if err != nil {
		return nil, err
	}
	return products, nil
}

func (r *repo) SearchSuppliersName(ctx context.Context, query string) ([]string, error) {
	var suppliers []string
	err := r.Data.SelectContext(ctx, &suppliers, searchSupplierQuery, query)
	if err != nil {
		return nil, err
	}
	return suppliers, nil
}

func (r *repo) CreateReceivingBatchTx(
	ctx context.Context,
	tx *sqlx.Tx,
	receivingBatch model.ReceivingBatch,
) (int, error) {
	var receivingBatchID int

	err := tx.QueryRowContext(
		ctx, createReceivingBatchQuery, receivingBatch.SupplierName, receivingBatch.SupplierID,
		receivingBatch.ReceviedByID, receivingBatch.IdempotencyKey,
	).Scan(&receivingBatchID)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}

	return receivingBatchID, nil
}

func (r *repo) CreateStockMovementTx(
	ctx context.Context,
	tx *sqlx.Tx,
	stockMovement model.StockMovement,
) error {
	_, err := tx.ExecContext(
		ctx, createStockMovementQuery, stockMovement.ProductID,
		stockMovement.ReferenceID, stockMovement.MovementType, stockMovement.Quantity,
	)
	if err != nil {
		return err
	}
	return nil
}

func (r *repo) BulkCreateProductBatchTx(
	_ context.Context,
	tx *sqlx.Tx,
	productBatches []model.ProductBatch,
) ([]types.BatchInsertReturn, error) {
	rows, err := tx.NamedQuery(createProductBatchQuery, productBatches)
	if err != nil {
		return nil, err
	}

	var batchReturn []types.BatchInsertReturn
	for rows.Next() {
		var batch types.BatchInsertReturn
		err = rows.StructScan(&batch)
		if err != nil {
			return nil, err
		}
		batchReturn = append(batchReturn, batch)
	}

	return batchReturn, nil
}

func (r *repo) BulkCreateStockMovementTx(
	ctx context.Context,
	tx *sqlx.Tx,
	stockMovements []model.StockMovement,
) error {
	_, err := tx.NamedExecContext(ctx, createMovementFromBatchQuery, stockMovements)
	if err != nil {
		return err
	}
	return nil
}

func (r *repo) FetchDefaultPriceID(ctx context.Context, productID int) (int, error) {
	var priceID int
	err := r.Data.GetContext(ctx, &priceID, fetchDefaultPriceIDQuery, productID)
	if err != nil {
		return 0, err
	}
	return priceID, nil
}

func (r *repo) FetchPriceByID(ctx context.Context, priceID int) (model.ProductPrice, error) {
	var price model.ProductPrice
	err := r.Data.GetContext(ctx, &price, fetchPriceByIDQuery, priceID)
	if err != nil {
		return model.ProductPrice{}, err
	}
	return price, nil
}

func (r *repo) BulkUpdateProductPricesTx(
	ctx context.Context,
	tx *sqlx.Tx,
	updateValues []map[string]any,
) error {
	for _, v := range updateValues {
		_, err := tx.NamedExecContext(ctx, updateProductPricesQuery, v)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *repo) BulkFetchProductByIDsTx(
	ctx context.Context,
	tx *sqlx.Tx,
	productIDs []int,
) ([]model.Product, error) {
	var products []model.Product

	err := tx.SelectContext(ctx, &products, bulkFetchProductByIDQuery, pq.Array(productIDs))
	if err != nil {
		return nil, err
	}
	return products, nil
}

func (r *repo) FetchInventoryItems(ctx context.Context) ([]model.InventoryItem, error) {
	var inventoryItems []model.InventoryItem
	err := r.Data.SelectContext(ctx, &inventoryItems, fetchInventoryViewQuery)
	if err != nil {
		return nil, err
	}
	return inventoryItems, nil
}

func (r *repo) UpdateProductTx(ctx context.Context, tx *sqlx.Tx, product model.Product) error {
	_, err := tx.ExecContext(
		ctx, updateProductQuery, product.Name, product.Barcode, product.CategoryID,
		product.ReorderLevel, product.Manufacturer, product.CostPriceKobo, product.ID,
	)
	return err
}

func (r *repo) UpdateProductPriceTx(
	ctx context.Context,
	tx *sqlx.Tx,
	price model.ProductPrice,
) error {
	_, err := tx.ExecContext(
		ctx,
		updateProductPriceQuery,
		price.QuantityPerUnit,
		price.SellingPriceKobo,
		price.Name,
		price.ID,
	)
	return err
}

func (r *repo) UpdateProductPriceByIDTx(
	ctx context.Context,
	tx *sqlx.Tx,
	priceID int,
	price model.ProductPrice,
) error {
	_, err := tx.ExecContext(
		ctx,
		updateProductPriceQuery,
		price.QuantityPerUnit,
		price.SellingPriceKobo,
		price.Name,
		priceID,
	)
	return err
}

func (r *repo) DeleteProductPriceTx(ctx context.Context, tx *sqlx.Tx, priceID int) error {
	_, err := tx.ExecContext(ctx, deleteProductPriceQuery, priceID)
	return err
}

func (r *repo) UpdateProductCurrentExpiryAfterReceiving(
	ctx context.Context,
	productID int,
	expiryDate time.Time,
) error {
	_, err := r.Data.ExecContext(
		ctx,
		updateProductCurrentExpiryAfterReceiving,
		productID,
		expiryDate,
	)
	return err
}

func (r *repo) FetchProductByIDWithPrices(ctx context.Context, id int) (model.Product, error) {
	var product model.Product
	err := r.Data.GetContext(ctx, &product, fetchProductByIDWithPricesQuery, id)
	if err != nil {
		return model.Product{}, err
	}
	return product, nil
}

func (r *repo) FetchReceivingBatches(
	ctx context.Context,
	startDate, endDate *time.Time,
) ([]types.ReceivedBatch, error) {
	var batches []types.ReceivedBatch
	err := r.Data.SelectContext(ctx, &batches, fetchReceivingBatchesQuery, startDate, endDate)
	if err != nil {
		return nil, err
	}
	return batches, nil
}

func (r *repo) FetchBatchItemsByReceivingBatchID(
	ctx context.Context,
	batchID int,
) ([]types.ReceivedBatchItem, error) {
	var items []types.ReceivedBatchItem
	err := r.Data.SelectContext(ctx, &items, fetchBatchItemsByReceivingBatchIDQuery, batchID)
	if err != nil {
		return nil, err
	}
	return items, nil
}
