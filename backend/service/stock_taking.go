package service

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/repository"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

type stockTakingService struct {
	repo repository.PharmacyRepository
}

func NewStockTakingService(repo repository.PharmacyRepository) *stockTakingService {
	return &stockTakingService{
		repo: repo,
	}
}

func (s *stockTakingService) CreateStockTaking(
	ctx context.Context,
	data types.StockTakingData,
) (int, error) {
	active, err := s.repo.HasActiveStockTaking(ctx)
	if err != nil {
		log.Println(err)
		return 0, httperror.ServerError("failed checking active stock taking", err)
	}

	if active {
		return 0, httperror.BadRequest("another stock taking is currently in progress", nil)
	}

	name := strings.TrimSpace(data.Name)
	if name == "" {
		return 0, httperror.BadRequest("stock taking name is required", nil)
	}

	if len(name) > 100 {
		return 0, httperror.BadRequest("stock taking name is too long", nil)
	}

	if data.CreatedByID <= 0 {
		return 0, httperror.BadRequest("invalid creator", nil)
	}

	stockData := model.StockTaking{
		Name:        strings.TrimSpace(strings.ToTitle(data.Name)),
		CreatedByID: data.CreatedByID,
		Status:      model.StockTakingInProgress,
	}

	id, err := s.repo.CreateStockTaking(ctx, stockData)
	if err != nil {
		log.Println(err)
		return 0, httperror.ServerError("error occurred while creating stock", err)
	}

	return id, nil
}

func (s *stockTakingService) FetchStockTaking(
	ctx context.Context,
	stockTakingID int,
) (types.StockTakingData, error) {
	if stockTakingID <= 0 {
		return types.StockTakingData{}, httperror.BadRequest("invalid stock taking id", nil)
	}

	data, err := s.repo.GetStockTaking(ctx, stockTakingID)
	if err != nil {
		log.Println(err)
		return types.StockTakingData{}, httperror.ServerError("failed to fetch stock taking", err)
	}

	return types.StockTakingData{
		Name:        data.Name,
		Status:      data.Status.ToString(),
		CreatedBy:   data.CreatedByName,
		StartedAt:   data.StartedAt,
		CompletedAt: data.CompletedAt,
	}, nil
}

func (s *stockTakingService) FetchStockTakingItems(
	ctx context.Context,
	stockTakingID int,
) (types.StockTakingItems, error) {
	if stockTakingID <= 0 {
		return nil, httperror.BadRequest("invalid stock taking id", nil)
	}

	data, err := s.repo.GetStockTakingItems(ctx, stockTakingID)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch items", err)
	}

	return data, nil
}

// MaxStockTakingCount is the most one place's count may be: far above any shelf, and small enough
// that two counts and their difference always fit stock_movement's INTEGER quantity.
const MaxStockTakingCount = 1_000_000

// UpdateStockTakingItemCount saves a product's counts, note and expiry. The product is locked and
// its stock read in the same transaction, so a sale, receipt or adjustment in flight finishes
// first. The snapshot is taken again whenever a count changes: completion posts the count minus
// the stock at count time, and later movements stand.
func (s *stockTakingService) UpdateStockTakingItemCount(
	ctx context.Context, data types.StockTakingItemCount,
) error {
	for _, count := range []*int{data.DispensaryCount, data.StoreCount} {
		if count != nil && *count < 0 {
			return badRequest("a count cannot be below zero")
		}
		if count != nil && *count > MaxStockTakingCount {
			return badRequest("a count cannot be more than 1,000,000")
		}
	}
	var expiry *time.Time
	if data.UpdatedExpiry != nil {
		dateStr := strings.TrimSpace(*data.UpdatedExpiry)
		if len(dateStr) > 10 {
			dateStr = dateStr[0:10]
		}
		parsed, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			return httperror.BadRequest("invalid expiry date format", err)
		}
		expiry = &parsed
	}

	return runInTx(ctx, s.repo, "failed to save the count", func(tx *sqlx.Tx) error {
		if err := s.lockInProgress(ctx, tx, data.StockTakingID, false); err != nil {
			return err
		}
		products, err := s.repo.LockProductStockTx(ctx, tx, []int{data.ProductID})
		if err != nil {
			return httperror.ServerError("failed to read the product's stock", err)
		}
		if len(products) == 0 {
			return httperror.NotFound("product not found", nil)
		}
		existing, err := s.repo.FetchStockTakingItemTx(ctx, tx, data.StockTakingID, data.ProductID)
		if err != nil {
			return httperror.ServerError("failed to read the count", err)
		}

		item := model.StockTakingItem{
			StockTakingID:    data.StockTakingID,
			ProductID:        data.ProductID,
			SnapshotQuantity: products[0].Stock,
			LastUpdatedByID:  data.UpdatedByID,
		}
		if existing != nil {
			item.SnapshotQuantity = existing.SnapshotQuantity
			item.DispensaryCount, item.StoreCount = existing.DispensaryCount, existing.StoreCount
			item.Notes = existing.Notes
		}
		if data.DispensaryCount != nil || data.DispensarySent {
			item.DispensaryCount = data.DispensaryCount
		}
		if data.StoreCount != nil || data.StoreSent {
			item.StoreCount = data.StoreCount
		}
		if data.Notes != nil {
			item.Notes = *data.Notes
		}
		if existing != nil && (!sameCount(existing.DispensaryCount, item.DispensaryCount) ||
			!sameCount(existing.StoreCount, item.StoreCount)) {
			item.SnapshotQuantity = products[0].Stock
		}

		if err := s.repo.SaveStockTakingItemTx(ctx, tx, item); err != nil {
			return httperror.ServerError("failed to save the count", err)
		}
		if expiry != nil && !sameDay(products[0].CurrentExpiry, *expiry) {
			return s.changeExpiry(ctx, tx, data, products[0].CurrentExpiry, *expiry)
		}
		return nil
	})
}

// changeExpiry sets a product's expiry read off the shelf during a stock take, and records what
// it replaced: the expiry alerts read this date.
func (s *stockTakingService) changeExpiry(
	ctx context.Context, tx *sqlx.Tx, data types.StockTakingItemCount, from *time.Time,
	to time.Time,
) error {
	if err := s.repo.SetProductCurrentExpiryTx(ctx, tx, data.ProductID, to); err != nil {
		return httperror.ServerError("failed to update expiry", err)
	}
	return appendAudit(ctx, s.repo, tx, data.UpdatedByID, constant.AuditEntityProduct,
		data.ProductID, "expiry_changed", "", map[string]any{
			"from": from, "to": to, "stock_taking_id": data.StockTakingID,
		})
}

func sameCount(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// lockInProgress locks the stock taking (see LockStockTakingTx) and refuses one that is unknown
// or no longer in progress.
func (s *stockTakingService) lockInProgress(
	ctx context.Context, tx *sqlx.Tx, stockTakingID int, forUpdate bool,
) error {
	status, err := s.repo.LockStockTakingTx(ctx, tx, stockTakingID, forUpdate)
	if errors.Is(err, sql.ErrNoRows) {
		return httperror.NotFound("stock taking not found", err)
	}
	if err != nil {
		return httperror.ServerError("failed to read the stock taking", err)
	}
	if status != model.StockTakingInProgress {
		return conflictWithCode("not_in_progress", "this stock taking is no longer in progress")
	}
	return nil
}

// CompleteStockTaking posts each counted product's count minus its snapshot. The stock taking is
// locked first, so two completions can't both post and no count saves half way through; then the
// products are locked in id order (as sales, receiving and adjustments do) before posting.
func (s *stockTakingService) CompleteStockTaking(
	ctx context.Context, stockTakingID, userID int,
) error {
	return runInTx(ctx, s.repo, "failed to complete stock taking", func(tx *sqlx.Tx) error {
		if err := s.lockInProgress(ctx, tx, stockTakingID, true); err != nil {
			return err
		}
		items, err := s.repo.CountedStockTakingItemsTx(ctx, tx, stockTakingID)
		if err != nil {
			return httperror.ServerError("failed to fetch items", err)
		}
		if len(items) > 0 {
			ids := make([]int, len(items))
			for i, item := range items {
				ids[i] = item.ProductID
			}
			if _, err := s.repo.LockProductStockTx(ctx, tx, ids); err != nil {
				return httperror.ServerError("failed to lock products", err)
			}
		}

		for _, item := range items {
			diff, movementType, skip := calculateStockDifference(item)
			if skip {
				continue
			}
			movement := model.StockMovement{
				ProductID:    item.ProductID,
				Quantity:     diff,
				ReferenceID:  stockTakingID,
				MovementType: movementType,
			}
			if err := s.repo.CreateStockMovementTx(ctx, tx, movement); err != nil {
				return httperror.ServerError("failed to create stock movement", err)
			}
		}

		if err := s.repo.CompleteStockTakingTx(ctx, tx, stockTakingID, userID); err != nil {
			return httperror.ServerError("failed to complete stock taking", err)
		}
		return nil
	})
}

func (s *stockTakingService) ListAllStockTakings(
	ctx context.Context,
) ([]types.StockTakingListItem, error) {
	stockTakings, err := s.repo.ListAllStockTakings(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch stock takings", err)
	}

	items := make([]types.StockTakingListItem, len(stockTakings))
	for i, st := range stockTakings {
		items[i] = types.StockTakingListItem{
			ID:          st.ID,
			Name:        st.Name,
			Status:      st.Status.ToString(),
			CreatedBy:   st.CreatedByName,
			StartedAt:   st.StartedAt,
			CompletedAt: st.CompletedAt,
			CompletedBy: st.CompletedByName,
		}
	}

	return items, nil
}
