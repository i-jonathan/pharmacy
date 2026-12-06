package service

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/repository"
	"sort"
	"strings"
	"time"
)

type inventoryService struct {
	repo repository.PharmacyRepository
}

func NewInventoryService(repo repository.PharmacyRepository) *inventoryService {
	return &inventoryService{repo: repo}
}

func (s *inventoryService) CreateProduct(
	ctx context.Context,
	params types.CreateProductRequest,
) (types.AddItemResponse, error) {
	if params.Name == "" {
		return types.AddItemResponse{}, httperror.BadRequest(
			"product name is required",
			fmt.Errorf("empty name"),
		)
	}
	if params.CategoryID <= 0 {
		return types.AddItemResponse{}, httperror.BadRequest(
			"category is required",
			fmt.Errorf("invalid category"),
		)
	}
	costKobo, err := positivePriceKobo("cost price", params.CostPrice)
	if err != nil {
		return types.AddItemResponse{}, err
	}
	sellingKobo, err := positivePriceKobo("selling price", params.SellingPrice)
	if err != nil {
		return types.AddItemResponse{}, err
	}

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		log.Println(err)
		return types.AddItemResponse{}, httperror.ServerError("could not begin transaction", err)
	}

	product := model.Product{
		Name:          params.Name,
		Barcode:       &params.Barcode,
		CategoryID:    params.CategoryID,
		ReorderLevel:  params.ReorderLevel,
		Manufacturer:  &params.Manufacturer,
		CostPriceKobo: costKobo,
	}
	productID, err := s.repo.CreateProductTx(ctx, tx, product)
	if err != nil {
		log.Println(err)
		return types.AddItemResponse{}, httperror.ServerError("failed to create product", err)
	}

	productPrice := model.ProductPrice{
		Name:             constant.DefaultPriceName,
		ProductID:        productID,
		QuantityPerUnit:  1,
		SellingPriceKobo: sellingKobo,
	}
	priceID, err := s.repo.CreateProductPriceTx(ctx, tx, productPrice)
	if err != nil {
		log.Println(err)
		return types.AddItemResponse{}, httperror.ServerError("failed to create base price", err)
	}

	err = s.repo.UpdateProductDefaultPriceTx(ctx, tx, priceID, productID)
	if err != nil {
		log.Println(err)
		return types.AddItemResponse{}, httperror.ServerError(
			"failed to update product default price",
			err,
		)
	}

	err = s.repo.CommitTx(tx)
	if err != nil {
		log.Println(err)
		return types.AddItemResponse{}, httperror.ServerError("failed to commit transaction", err)
	}

	return types.AddItemResponse{
		ID:           productID,
		Name:         product.Name,
		Manufacturer: *product.Manufacturer,
		Barcode:      *product.Barcode,
	}, nil
}

func (s *inventoryService) FetchCategories(
	ctx context.Context,
) ([]types.CategoriesResponse, error) {
	categories, err := s.repo.FetchProductCategories(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch categories", err)
	}

	response := make([]types.CategoriesResponse, len(categories))
	for i, value := range categories {
		response[i] = types.CategoriesResponse{
			ID:   value.ID,
			Name: value.Name,
		}
	}
	return response, nil
}

func (s *inventoryService) SearchProducts(
	ctx context.Context,
	query string,
) ([]types.ProductResult, error) {
	products, err := s.repo.SearchProductByName(ctx, strings.ToLower(query))
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to execute search", err)
	}

	response := make([]types.ProductResult, len(products))
	for i, value := range products {
		priceOptions := make([]types.ProductPriceResult, len(value.PriceOptions))
		for j, po := range value.PriceOptions {
			priceOptions[j] = types.ProductPriceResult{
				ID:           po.ID,
				Name:         po.Name,
				SellingPrice: po.SellingPriceFloat(),
				Quantity:     po.QuantityPerUnit,
			}
		}

		response[i] = types.ProductResult{
			ID:           value.ID,
			Name:         value.Name,
			Manufacturer: *value.Manufacturer,
			Barcode:      *value.Barcode,
			CostPrice:    value.CostPriceFloat(),
			DefaultPrice: types.ProductPriceResult{
				ID:           value.DefaultPrice.ID,
				SellingPrice: value.DefaultPrice.SellingPriceFloat(),
			},
			PriceOptions: priceOptions,
		}
	}
	return response, nil
}

func (s *inventoryService) SearchForSuppliers(ctx context.Context, query string) ([]string, error) {
	suppliers, err := s.repo.SearchSuppliersName(ctx, query)
	if err != nil {
		log.Println(err)
		return nil, err
	}
	return suppliers, nil
}

func (s *inventoryService) ReceiveProductSupply(
	ctx context.Context,
	params types.ReceiveSupplyRequest,
) error {
	log.Printf("Starting receive items process for %d products", len(params.Products))

	// Validate
	if strings.TrimSpace(params.Supplier) == "" {
		return httperror.BadRequest("supplier is required", fmt.Errorf("empty supplier"))
	}
	if len(params.Products) == 0 {
		return httperror.BadRequest("at least one product is required", fmt.Errorf("no products"))
	}
	priced := make([]pricedReceiveItem, len(params.Products))
	for i, value := range params.Products {
		line, err := priceReceiveItem(i+1, value)
		if err != nil {
			return err
		}
		priced[i] = line
		if value.Quantity <= 0 {
			return httperror.BadRequest(
				fmt.Sprintf("product %d: quantity must be > 0", i+1),
				fmt.Errorf("invalid quantity"),
			)
		}
		// Validate expiry date is not in the past
		if !value.Expiry.IsZero() && value.Expiry.Before(time.Now()) {
			return httperror.BadRequest(
				fmt.Sprintf("product %d: expiry date is in the past", i+1),
				fmt.Errorf("expired"),
			)
		}
	}

	// Start timing
	start := time.Now()
	defer func() {
		log.Printf("Receive items process completed in %v", time.Since(start))
	}()

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to start transaction", err)
	}
	committed := false
	defer func() {
		if !committed {
			s.repo.RollbackTx(tx)
		}
	}()
	log.Printf("Transaction started successfully")

	idempotencyKey := strings.TrimSpace(params.IdempotencyKey)
	supplier, err := s.resolveSupplier(ctx, tx, params.Supplier)
	if err != nil {
		return err
	}
	if supplier == nil {
		return httperror.BadRequest("supplier is required", fmt.Errorf("empty supplier"))
	}
	receivingBatch := model.ReceivingBatch{
		SupplierName:   supplier.Name,
		SupplierID:     &supplier.ID,
		ReceviedByID:   params.UserID,
		IdempotencyKey: nil,
	}
	if idempotencyKey != "" {
		receivingBatch.IdempotencyKey = &idempotencyKey
	}
	log.Printf("Created receiving batch: %+v", receivingBatch)

	receivingBatchID, err := s.repo.CreateReceivingBatchTx(ctx, tx, receivingBatch)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to create receiving batch transaction", err)
	}
	if receivingBatchID == 0 {
		log.Printf("duplicate receiving idempotency key ignored: %s", idempotencyKey)
		return nil
	}
	log.Printf("Receiving batch created with ID: %d", receivingBatchID)

	// Product rows are updated in id order, as stock adjustments lock them, so the two can't
	// each hold a product the other is waiting for.
	sort.SliceStable(priced, func(i, j int) bool {
		return priced[i].ID < priced[j].ID
	})
	for i := range priced {
		params.Products[i] = priced[i].ReceiveItem
	}
	var updatePriceData []map[string]any
	productBatch := make([]model.ProductBatch, len(priced))

	for i, value := range priced {
		log.Printf("Processing product %d/%d: ID=%d", i+1, len(params.Products), value.ID)
		priceID, err := s.repo.FetchDefaultPriceID(ctx, value.ID)
		if err != nil {
			log.Printf("Error: %v; priceID", err)
			return httperror.ServerError("Failed to fetch default price id", err)
		}
		log.Printf("Fetched price ID %d for product ID %d", priceID, value.ID)

		productBatch[i] = model.ProductBatch{
			ProductID:        value.ID,
			PriceID:          priceID,
			ReceivingBatchID: receivingBatchID,
			Quantity:         value.Quantity,
			CostPriceKobo:    value.costKobo,
			ExpiryDate:       &value.Expiry,
		}
		if value.PurchaseOrderItemID > 0 {
			itemID := value.PurchaseOrderItemID
			productBatch[i].PurchaseOrderItemID = &itemID
		}
		updatePriceData = append(updatePriceData, map[string]any{
			"product_id":    value.ID,
			"cost_price":    value.costKobo,
			"selling_price": value.sellingKobo,
		})

		// Handle price options changes
		for k, priceChange := range value.PriceOptionsChanges {
			if priceChange.ID == nil {
				// Create new price option
				_, err = s.repo.CreateProductPriceTx(ctx, tx, model.ProductPrice{
					ProductID:        value.ID,
					Name:             priceChange.Name,
					SellingPriceKobo: value.optionKobo[k],
					QuantityPerUnit:  priceChange.QuantityPerUnit,
				})
			} else {
				// Update existing price option
				err = s.repo.UpdateProductPriceByIDTx(ctx, tx, *priceChange.ID, model.ProductPrice{
					Name:             priceChange.Name,
					SellingPriceKobo: value.optionKobo[k],
					QuantityPerUnit:  priceChange.QuantityPerUnit,
				})
			}
			if err != nil {
				log.Println(err)
				return httperror.ServerError("Failed to process price option change", err)
			}
		}
	}

	err = s.repo.BulkUpdateProductPricesTx(ctx, tx, updatePriceData)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("Failed to update product prices", err)
	}

	log.Printf("Creating %d product batches", len(productBatch))
	stockData, err := s.repo.BulkCreateProductBatchTx(ctx, tx, productBatch)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("Failed to create product batch", err)
	}
	log.Printf("Product batches created successfully")

	log.Printf("Creating %d stock movements", len(stockData))
	stockMovements := make([]model.StockMovement, len(stockData))
	for i, value := range stockData {
		stockMovements[i] = model.StockMovement{
			ProductID:    value.ProductID,
			Quantity:     value.Quantity,
			ReferenceID:  value.ID,
			MovementType: model.MovementTypeInPurchase,
		}
	}

	log.Printf("Creating stock movements in database")
	err = s.repo.BulkCreateStockMovementTx(ctx, tx, stockMovements)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("Failed to bulk create stock movement", err)
	}
	log.Printf("Stock movements created successfully")

	if err = s.applyPurchaseOrderReceipt(ctx, tx, params, receivingBatchID); err != nil {
		return err
	}

	if params.HeldReceivingReference != "" {
		err = s.repo.DeleteHeldTransactionByReferenceTx(ctx, tx, params.HeldReceivingReference)
		if err != nil {
			log.Println(err)
			return httperror.ServerError("Failed to delete held receiving items", err)
		}
	}

	log.Printf("Committing transaction with %d expiry updates", len(updatePriceData))
	err = s.repo.CommitTx(tx)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("Failed to commit transaction", err)
	}
	committed = true
	log.Printf("Transaction committed successfully")

	// Update product current expiry dates AFTER successful transaction commit
	for _, item := range params.Products {
		if err := s.repo.UpdateProductCurrentExpiryAfterReceiving(
			ctx,
			item.ID,
			item.Expiry,
		); err != nil {
			log.Printf("Failed to update current expiry for product %d: %v", item.ID, err)
			// Don't fail the overall operation, just log the error
		}
	}

	return nil
}

// pricedReceiveItem is a received line with its prices in kobo, worked out before anything is
// written so a bad price refuses the whole receipt.
type pricedReceiveItem struct {
	types.ReceiveItem
	costKobo    int
	sellingKobo int
	optionKobo  []int // one per PriceOptionsChanges entry
}

func priceReceiveItem(n int, item types.ReceiveItem) (pricedReceiveItem, error) {
	line := pricedReceiveItem{ReceiveItem: item}
	var err error
	what := fmt.Sprintf("product %d: cost price", n)
	if line.costKobo, err = positivePriceKobo(what, item.CostPrice); err != nil {
		return line, err
	}
	what = fmt.Sprintf("product %d: selling price", n)
	if line.sellingKobo, err = positivePriceKobo(what, item.SellingPrice); err != nil {
		return line, err
	}
	line.optionKobo = make([]int, len(item.PriceOptionsChanges))
	for k, option := range item.PriceOptionsChanges {
		what := fmt.Sprintf("product %d: %s", n, priceOptionLabel(k+1, option.Name))
		if line.optionKobo[k], err = positivePriceKobo(what, option.SellingPrice); err != nil {
			return line, err
		}
	}
	return line, nil
}

func (s *inventoryService) HoldReceivingItems(
	ctx context.Context,
	holdRequest types.HoldTransactionRequest,
) error {
	reference := holdRequest.Reference
	if reference == "" {
		reference = fmt.Sprintf("%s-%s-%04d",
			string(constant.HoldReceivingItemType),
			time.Now().Format("20060102"),
			rand.Intn(10000),
		)
	}

	holdTransaction := model.HeldTransaction{
		Type:      string(constant.HoldReceivingItemType),
		Reference: reference,
		Payload:   holdRequest.Payload,
	}

	err := s.repo.SaveHeldTransaction(ctx, holdTransaction)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to hold receiving items", err)
	}
	return nil
}

func (s *inventoryService) FetchHeldReceivingItems(
	ctx context.Context,
) ([]types.HeldTransactionResponse, error) {
	transactions, err := s.repo.FetchHeldTransactionsByType(ctx, constant.HoldReceivingItemType)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch held receiving items", err)
	}

	response := make([]types.HeldTransactionResponse, 0, len(transactions))
	for _, transaction := range transactions {
		response = append(response, types.HeldTransactionResponse{
			Reference: transaction.Reference,
			Payload:   transaction.Payload,
			CreatedAt: transaction.CreatedAt,
			UpdatedAt: transaction.UpdatedAt,
		})
	}

	return response, nil
}

func (s *inventoryService) DeleteHeldTransaction(ctx context.Context, reference string) error {
	err := s.repo.DeleteHeldTransactionByReference(ctx, reference)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("failed to delete held transaction", err)
	}
	return nil
}

func (s *inventoryService) FetchInventory(ctx context.Context) (*model.Inventory, error) {
	categories, err := s.repo.FetchProductCategories(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch categories", err)
	}

	inventoryItems, err := s.repo.FetchInventoryItems(ctx)
	if err != nil {
		log.Println(err)
		return nil, httperror.ServerError("failed to fetch inventory items", err)
	}

	return &model.Inventory{
		Items:      inventoryItems,
		Categories: categories,
	}, nil
}

func (s *inventoryService) UpdateProduct(
	ctx context.Context,
	id int,
	params types.UpdateProductRequest,
) error {
	costKobo, err := positivePriceKobo("cost price", params.CostPrice)
	if err != nil {
		return err
	}
	priceKobos := make([]int, len(params.Prices))
	for i, p := range params.Prices {
		what := priceOptionLabel(i+1, p.Name)
		if priceKobos[i], err = positivePriceKobo(what, p.SellingPrice); err != nil {
			return err
		}
	}

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		log.Println(err)
		return httperror.ServerError("could not begin transaction", err)
	}

	product := model.Product{
		Name:          params.Name,
		Barcode:       &params.Barcode,
		CategoryID:    params.CategoryID,
		ReorderLevel:  params.ReorderLevel,
		Manufacturer:  &params.Manufacturer,
		CostPriceKobo: costKobo,
	}
	product.ID = id

	if err := s.repo.UpdateProductTx(ctx, tx, product); err != nil {
		log.Println(err)
		s.repo.RollbackTx(tx)
		return httperror.ServerError("failed to update product", err)
	}

	// Fetch current price IDs to identify which ones to delete
	currentProduct, err := s.repo.FetchProductByIDWithPrices(ctx, id)
	if err != nil {
		log.Println(err)
		s.repo.RollbackTx(tx)
		return httperror.ServerError("failed to fetch existing prices", err)
	}

	existingPriceMap := make(map[int]bool)
	for _, p := range currentProduct.PriceOptions {
		existingPriceMap[p.ID] = true
	}

	var defaultPriceID int
	updatedPriceIDs := make(map[int]bool)

	for i, p := range params.Prices {
		price := model.ProductPrice{
			ProductID:        id,
			Name:             p.Name,
			QuantityPerUnit:  p.QuantityPerUnit,
			SellingPriceKobo: priceKobos[i],
		}

		var priceID int
		if p.ID != nil {
			price.ID = *p.ID
			if err := s.repo.UpdateProductPriceTx(ctx, tx, price); err != nil {
				log.Println(err)
				s.repo.RollbackTx(tx)
				return httperror.ServerError("failed to update price", err)
			}
			priceID = *p.ID
			updatedPriceIDs[priceID] = true
		} else {
			id, err := s.repo.CreateProductPriceTx(ctx, tx, price)
			if err != nil {
				log.Println(err)
				s.repo.RollbackTx(tx)
				return httperror.ServerError("failed to create new price", err)
			}
			priceID = id
		}

		if p.IsDefault {
			defaultPriceID = priceID
		}
	}

	// Delete prices that were not in the update request
	for _, p := range currentProduct.PriceOptions {
		if !updatedPriceIDs[p.ID] && !containsPrice(params.Prices, p.ID) {
			if err := s.repo.DeleteProductPriceTx(ctx, tx, p.ID); err != nil {
				log.Println(err)
				s.repo.RollbackTx(tx)
				return httperror.ServerError("failed to delete removed price", err)
			}
		}
	}

	if defaultPriceID != 0 {
		if err := s.repo.UpdateProductDefaultPriceTx(ctx, tx, defaultPriceID, id); err != nil {
			log.Println(err)
			s.repo.RollbackTx(tx)
			return httperror.ServerError("failed to update default price", err)
		}
	}

	return s.repo.CommitTx(tx)
}

func (s *inventoryService) FetchProductByID(
	ctx context.Context,
	id int,
) (types.ProductResult, error) {
	product, err := s.repo.FetchProductByIDWithPrices(ctx, id)
	if err != nil {
		return types.ProductResult{}, httperror.NotFound("product not found", err)
	}

	priceOptions := make([]types.ProductPriceResult, len(product.PriceOptions))
	for i, po := range product.PriceOptions {
		priceOptions[i] = types.ProductPriceResult{
			ID:           po.ID,
			Name:         po.Name,
			SellingPrice: po.SellingPriceFloat(),
			Quantity:     po.QuantityPerUnit,
		}
	}

	return types.ProductResult{
		ID:           product.ID,
		Name:         product.Name,
		Manufacturer: *product.Manufacturer,
		Barcode:      *product.Barcode,
		CostPrice:    product.CostPriceFloat(),
		CategoryID:   product.CategoryID,
		ReorderLevel: product.ReorderLevel,
		Stock:        product.Stock,
		DefaultPrice: types.ProductPriceResult{
			ID:           product.DefaultPrice.ID,
			Name:         product.DefaultPrice.Name,
			SellingPrice: product.DefaultPrice.SellingPriceFloat(),
			Quantity:     product.DefaultPrice.QuantityPerUnit,
		},
		PriceOptions: priceOptions,
	}, nil
}

func (s *inventoryService) GetTopSellingProducts(
	ctx context.Context,
	limit int,
) ([]types.TopSellingProductData, error) {
	products, err := s.repo.GetTopSellingProductsAllTime(ctx, limit)
	if err != nil {
		log.Println("error fetching top selling products:", err)
		return nil, httperror.ServerError("failed to fetch top selling products", err)
	}

	result := make([]types.TopSellingProductData, len(products))
	for i, p := range products {
		result[i] = types.TopSellingProductData{
			ProductName:  p.ProductName,
			Manufacturer: p.Manufacturer,
			Quantity:     p.Quantity,
			RevenueKobo:  p.RevenueKobo,
		}
	}
	return result, nil
}

func (s *inventoryService) FetchReceivingBatches(
	ctx context.Context,
	filter types.SaleFilter,
) ([]types.ReceivedBatch, error) {
	batches, err := s.repo.FetchReceivingBatches(ctx, filter.StartDate, filter.EndDate)
	if err != nil {
		log.Println("error fetching receiving batches from repo:", err)
		return nil, httperror.ServerError("failed to fetch receiving batches", err)
	}

	for i := range batches {
		items, err := s.repo.FetchBatchItemsByReceivingBatchID(ctx, batches[i].ID)
		if err != nil {
			log.Println("error fetching items for batch", batches[i].ID, ":", err)
			return nil, httperror.ServerError("failed to fetch batch items", err)
		}
		batches[i].Items = items
	}

	return batches, nil
}

func containsPrice(prices []types.ProductPriceUpdate, id int) bool {
	for _, p := range prices {
		if p.ID != nil && *p.ID == id {
			return true
		}
	}
	return false
}
