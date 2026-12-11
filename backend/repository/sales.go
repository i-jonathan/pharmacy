package repository

import (
	"context"
	"database/sql"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// saleCustomerKey is the foreign key from sales.customer_id to customer; a violation of any other
// key (a cashier who no longer exists) is not a customer problem and is returned as it is.
const saleCustomerKey = "sales_customer_id_fkey"

func mapSaleCustomerError(err error) error {
	if isForeignKeyViolation(err, saleCustomerKey) {
		return ErrInvalidReference
	}
	return err
}

func (r *repo) CreateSaleTx(ctx context.Context, tx *sqlx.Tx, sale model.Sale) (int, error) {
	var id int

	err := tx.QueryRowContext(
		ctx, createSaleQuery, sale.ReceiptNumber, sale.Status,
		sale.CashierID, sale.Subtotal, sale.Discount, sale.Total,
		sale.IdempotencyKey, sale.CustomerID,
	).Scan(&id)

	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, mapSaleCustomerError(err)
	}
	return id, nil
}

func (r *repo) BulkCreateSaleItemsTx(
	ctx context.Context, tx *sqlx.Tx, saleItems []model.SaleItem,
) error {
	_, err := tx.NamedExecContext(ctx, bulkCreateSaleItemQuery, saleItems)
	if err != nil {
		return err
	}
	return nil
}

func (r *repo) BulkCreateSalePaymentsTX(
	ctx context.Context, tx *sqlx.Tx, salePayments []model.SalePayment,
) error {
	_, err := tx.NamedExecContext(ctx, bulkCreateSalePaymentQuery, salePayments)
	if err != nil {
		return err
	}
	return nil
}

func (r *repo) FetchSalesTx(
	ctx context.Context, tx *sqlx.Tx, filter types.SaleFilter,
) ([]model.Sale, error) {
	var sales []model.Sale
	var startDate, endDate any
	if filter.StartDate != nil {
		startDate = *filter.StartDate
	}
	if filter.EndDate != nil {
		endDate = *filter.EndDate
	}
	limit := filter.PerPage
	offset := (filter.Page - 1) * filter.PerPage

	err := tx.SelectContext(ctx, &sales, fetchSalesQuery, startDate, endDate, limit, offset)
	if err != nil {
		return nil, err
	}
	return sales, nil
}

func (r *repo) SumSalesTotal(ctx context.Context, filter types.SaleFilter) (int, error) {
	var startDate, endDate any
	if filter.StartDate != nil {
		startDate = *filter.StartDate
	}
	if filter.EndDate != nil {
		endDate = *filter.EndDate
	}
	var total int
	err := r.Data.GetContext(ctx, &total, sumSalesTotalQuery, startDate, endDate)
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (r *repo) SumReturnTotal(ctx context.Context, filter types.SaleFilter) (int, error) {
	var startDate, endDate any
	if filter.StartDate != nil {
		startDate = *filter.StartDate
	}
	if filter.EndDate != nil {
		endDate = *filter.EndDate
	}
	var total int
	err := r.Data.GetContext(ctx, &total, sumReturnTotalQuery, startDate, endDate)
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (r *repo) CountSales(ctx context.Context, filter types.SaleFilter) (int, error) {
	var startDate, endDate any
	if filter.StartDate != nil {
		startDate = *filter.StartDate
	}
	if filter.EndDate != nil {
		endDate = *filter.EndDate
	}
	var count int
	err := r.Data.GetContext(ctx, &count, countSalesQuery, startDate, endDate)
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (r *repo) BulkFetchSaleItems(
	ctx context.Context, tx *sqlx.Tx, saleIDs []int,
) ([]model.SaleItem, error) {
	var items []model.SaleItem

	err := tx.SelectContext(ctx, &items, bulkFetchSaleItemsQuery, pq.Array(saleIDs))
	if err != nil {
		return nil, err
	}

	return items, nil
}

func (r *repo) BulkFetchSalePayments(
	ctx context.Context, tx *sqlx.Tx, saleIDs []int,
) ([]model.SalePayment, error) {
	var payments []model.SalePayment

	err := tx.SelectContext(ctx, &payments, bulkFetchSalePaymentsQuery, pq.Array(saleIDs))
	if err != nil {
		return nil, err
	}

	return payments, nil
}

// InsertHeldTransaction saves a new hold, or nothing (false) when its reference is taken.
func (r *repo) InsertHeldTransaction(
	ctx context.Context, transaction model.HeldTransaction,
) (bool, error) {
	res, err := r.Data.ExecContext(
		ctx, insertHeldTransactionQuery, transaction.Type,
		transaction.Reference, transaction.Payload,
	)
	return rowsChanged(res, err)
}

// UpdateHeldTransaction replaces the payload of the hold with this type and reference, and says
// whether there was one.
func (r *repo) UpdateHeldTransaction(
	ctx context.Context, transaction model.HeldTransaction,
) (bool, error) {
	res, err := r.Data.ExecContext(
		ctx, updateHeldTransactionQuery, transaction.Type,
		transaction.Reference, transaction.Payload,
	)
	return rowsChanged(res, err)
}

func rowsChanged(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r *repo) FetchHeldTransactionsByType(
	ctx context.Context, transactionType constant.HoldTransactionType,
) ([]model.HeldTransaction, error) {
	var heldTransactions []model.HeldTransaction
	err := r.Data.SelectContext(
		ctx, &heldTransactions, fetchHeldTransactionByTypeQuery, string(transactionType),
	)
	if err != nil {
		return nil, err
	}
	return heldTransactions, nil
}

func (r *repo) DeleteHeldTransaction(
	ctx context.Context, transactionType constant.HoldTransactionType, reference string,
) error {
	_, err := r.Data.ExecContext(
		ctx,
		deleteHeldTransactionQuery,
		string(transactionType),
		reference,
	)
	return err
}

func (r *repo) DeleteHeldTransactionTx(
	ctx context.Context, tx *sqlx.Tx, transactionType constant.HoldTransactionType,
	reference string,
) error {
	_, err := tx.ExecContext(ctx, deleteHeldTransactionQuery, string(transactionType), reference)
	return err
}

func (r *repo) CreateReturnTx(ctx context.Context, tx *sqlx.Tx, rtn model.Return) (int, error) {
	var id int
	err := tx.QueryRowContext(
		ctx, createReturnQuery, rtn.SaleID, rtn.CashierID, rtn.TotalRefunded, rtn.Notes,
	).Scan(&id)

	return id, err
}

func (r *repo) BulkCreateReturnItemsTx(
	ctx context.Context, tx *sqlx.Tx, returnItems []model.ReturnItems,
) error {
	_, err := tx.NamedExecContext(ctx, bulkCreateReturnItemQuery, returnItems)
	if err != nil {
		return err
	}
	return nil
}

func (r *repo) FetchSaleByID(ctx context.Context, tx *sqlx.Tx, saleID int) (model.Sale, error) {
	var sale model.Sale

	err := tx.GetContext(ctx, &sale, fetchSalesByIDQuery, saleID)
	if err != nil {
		return model.Sale{}, err
	}

	var items []model.SaleItem
	err = tx.SelectContext(ctx, &items, fetchSaleItemsBySaleIDQuery, saleID)
	if err != nil {
		return model.Sale{}, err
	}

	sale.SaleItems = items
	return sale, nil
}

// FetchSaleReceiptNumberByID reads a sale's receipt number without locking the sale.
func (r *repo) FetchSaleReceiptNumberByID(
	ctx context.Context, tx *sqlx.Tx, saleID int,
) (string, error) {
	var number string
	err := tx.GetContext(ctx, &number, fetchSaleReceiptNumberByIDQuery, saleID)
	return number, err
}

// FetchSaleCustomerForUpdateTx reads a sale's receipt, customer and whether it is less than 24
// hours old, and locks the sale until the transaction ends. sql.ErrNoRows when there is no such
// sale.
func (r *repo) FetchSaleCustomerForUpdateTx(
	ctx context.Context, tx *sqlx.Tx, saleID int,
) (types.SaleCustomerState, error) {
	var state types.SaleCustomerState
	err := tx.GetContext(ctx, &state, fetchSaleCustomerForUpdateQuery, saleID)
	return state, err
}

// UpdateSaleCustomerTx sets a sale's customer, or clears it when customerID is nil. An unknown
// customer is ErrInvalidReference.
func (r *repo) UpdateSaleCustomerTx(
	ctx context.Context, tx *sqlx.Tx, saleID int, customerID *int,
) error {
	_, err := tx.ExecContext(ctx, updateSaleCustomerQuery, saleID, customerID)
	return mapSaleCustomerError(err)
}

// FetchSaleByKeyTx finds the sale a retry key was first used for.
func (r *repo) FetchSaleByKeyTx(
	ctx context.Context, tx *sqlx.Tx, key string,
) (types.SavedSale, error) {
	var saved types.SavedSale
	err := tx.GetContext(ctx, &saved, fetchSaleByKeyQuery, key)
	return saved, err
}

func (r *repo) FetchAllSaleReturns(
	ctx context.Context, tx *sqlx.Tx, saleID int,
) ([]model.ReturnItems, error) {
	var returnItems []model.ReturnItems
	err := tx.SelectContext(ctx, &returnItems, fetchReturnsForSaleBySaleIDQuery, saleID)
	if err != nil {
		return nil, err
	}
	return returnItems, nil
}

func (r *repo) BulkFetchReturnItemsBySaleIDs(
	ctx context.Context, saleIDs []int,
) ([]model.ReturnItemWithSale, error) {
	var returnItems []model.ReturnItemWithSale
	err := r.Data.SelectContext(ctx, &returnItems, bulkFetchReturnsForSaleBySaleIDQuery, saleIDs)
	if err != nil {
		return nil, err
	}
	return returnItems, nil
}
