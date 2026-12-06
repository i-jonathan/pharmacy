package controller

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"pharmacy/adapter/http/helper"
	"pharmacy/httperror"
	"pharmacy/internal/constant"
	"pharmacy/internal/types"
	"pharmacy/model"
	"pharmacy/service"
	"strconv"
	"time"
)

func (c *inventoryController) FetchReceivedItemsHistory(w http.ResponseWriter, r *http.Request) {
	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")
	var filter types.SaleFilter

	if startStr != "" {
		if start, err := time.Parse("2006-01-02", startStr); err == nil {
			filter.StartDate = &start
		}
	}
	if endStr != "" {
		if end, err := time.Parse("2006-01-02", endStr); err == nil {
			filter.EndDate = &end
		}
	}

	batches, err := c.service.FetchReceivingBatches(r.Context(), filter)
	if err != nil {
		log.Printf("FetchReceivedItemsHistory: %v", err)
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch received items history", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]any{
		"batches": batches,
	})
}

type inventoryController struct {
	service service.InventoryService
}

func NewInventoryController(svc service.InventoryService) *inventoryController {
	return &inventoryController{service: svc}
}

func (c *inventoryController) CreateProduct(w http.ResponseWriter, r *http.Request) {
	var params types.CreateProductRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}

	itemResponse, err := c.service.CreateProduct(r.Context(), params)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": err})
		return
	}

	helper.JSONResponse(w, http.StatusOK, itemResponse)
}

// respondServiceError writes service errors that carry their own status as-is and
// anything else as a server error.
func respondServiceError(w http.ResponseWriter, err error, msg string) {
	var httperr *httperror.HTTPError
	if errors.As(err, &httperr) {
		httperr.JSONRespond(w)
		return
	}
	httperror.ServerError(msg, err).JSONRespond(w)
}

// requestUserID is the signed-in user's id, set by the auth middleware.
func requestUserID(r *http.Request) int {
	id, _ := r.Context().Value(constant.UserIDKey).(int)
	return id
}

func (c *inventoryController) SubmitPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	c.versionedAction(w, r, "could not submit purchase order", func(id, version int) error {
		return c.service.SubmitPurchaseOrder(r.Context(), id, version, requestUserID(r))
	})
}

func (c *inventoryController) WithdrawPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	c.versionedAction(w, r, "could not pull back purchase order", func(id, version int) error {
		return c.service.WithdrawPurchaseOrder(r.Context(), id, version, requestUserID(r))
	})
}

func (c *inventoryController) MergePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	var req types.MergePurchaseOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	if err := c.service.MergePurchaseOrder(r.Context(), id, req, requestUserID(r)); err != nil {
		respondServiceError(w, err, "could not merge purchase orders")
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": id})
}

func (c *inventoryController) ApprovePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	c.versionedAction(w, r, "could not approve purchase order", func(id, version int) error {
		return c.service.ApprovePurchaseOrder(r.Context(), id, version, requestUserID(r))
	})
}

// versionedAction decodes {version} and the order id, runs the action and replies with the id.
func (c *inventoryController) versionedAction(
	w http.ResponseWriter, r *http.Request, failure string, act func(id, version int) error,
) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	var req types.PurchaseOrderActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	if err := act(id, req.Version); err != nil {
		respondServiceError(w, err, failure)
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": id})
}

func (c *inventoryController) RejectPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	var req types.ClosePurchaseOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	err = c.service.RejectPurchaseOrder(r.Context(), id, req.Version, req.Reason, requestUserID(r))
	if err != nil {
		respondServiceError(w, err, "could not reject purchase order")
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": id})
}

func (c *inventoryController) CountPendingPurchaseOrders(w http.ResponseWriter, r *http.Request) {
	counts, err := c.service.CountPendingPurchaseOrders(r.Context())
	if err != nil {
		respondServiceError(w, err, "could not count purchase orders")
		return
	}
	helper.JSONResponse(w, http.StatusOK, counts)
}

func (c *inventoryController) SavePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	var order types.PurchaseOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&order); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	userID := requestUserID(r)
	id, err := c.service.SavePurchaseOrder(r.Context(), order, userID)
	if err != nil {
		respondServiceError(w, err, "could not save purchase order")
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": id})
}

func (c *inventoryController) ListPurchaseOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := c.service.ListPurchaseOrders(
		r.Context(), r.URL.Query().Get("view"), requestUserID(r),
	)
	if err != nil {
		respondServiceError(w, err, "could not fetch purchase orders")
		return
	}
	helper.JSONResponse(w, http.StatusOK, orders)
}

func (c *inventoryController) GetPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	order, err := c.service.GetPurchaseOrder(r.Context(), id, requestUserID(r))
	if err != nil {
		respondServiceError(w, err, "could not fetch purchase order")
		return
	}
	helper.JSONResponse(w, http.StatusOK, order)
}

func (c *inventoryController) ClosePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	var req types.ClosePurchaseOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	userID, _ := r.Context().Value(constant.UserIDKey).(int)
	if err := c.service.ClosePurchaseOrder(
		r.Context(),
		id,
		req.Version,
		req.Reason,
		userID,
	); err != nil {
		respondServiceError(w, err, "could not close purchase order")
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": id})
}

func (c *inventoryController) GetPurchaseOrderHistory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	records, err := c.service.GetPurchaseOrderHistory(r.Context(), id, requestUserID(r))
	if err != nil {
		respondServiceError(w, err, "could not fetch purchase order history")
		return
	}
	helper.JSONResponse(w, http.StatusOK, records)
}

func (c *inventoryController) MovePurchaseOrderOutstanding(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		httperror.BadRequest("invalid purchase order id", err).JSONRespond(w)
		return
	}
	var req types.MoveOutstandingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	userID, _ := r.Context().Value(constant.UserIDKey).(int)
	newID, err := c.service.MovePurchaseOrderOutstanding(
		r.Context(), id, req.Version, req.Supplier, req.Reason, userID,
	)
	if err != nil {
		respondServiceError(w, err, "could not move outstanding items")
		return
	}
	helper.JSONResponse(w, http.StatusOK, map[string]int{"id": newID})
}

func (c *inventoryController) SearchForProduct(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	if query == "" {
		httperror.BadRequest("Missing query string", nil).JSONRespond(w)
		return
	}

	products, err := c.service.SearchProducts(r.Context(), query)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": err})
		return
	}

	helper.JSONResponse(w, http.StatusOK, products)
}

func (c *inventoryController) SearchForSuppliers(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	if query == "" {
		httperror.BadRequest("Missing search query in parameters", nil).JSONRespond(w)
		return
	}

	suppliers, err := c.service.SearchForSuppliers(r.Context(), query)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": err})
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]any{
		"data": suppliers,
	})
}

func (c *inventoryController) ReceiveSupply(w http.ResponseWriter, r *http.Request) {
	userID := r.Context().Value(constant.UserIDKey)
	uid, ok := userID.(int)
	if !ok {
		httperror.Unauthorized("User ID is missing in context", nil).JSONRespond(w)
		return
	}

	var params types.ReceiveSupplyRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}
	params.UserID = uid
	err := c.service.ReceiveProductSupply(r.Context(), params)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": err})
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Items saved successfully"})
}

func (c *inventoryController) HoldReceivingItems(w http.ResponseWriter, r *http.Request) {
	var heldTransaction types.HoldTransactionRequest

	if err := json.NewDecoder(r.Body).Decode(&heldTransaction); err != nil {
		httperror.BadRequest("Invalid JSON", err).JSONRespond(w)
		return
	}

	err := c.service.HoldReceivingItems(r.Context(), heldTransaction)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			http.Error(w, httperr.Message, httperr.Code)
			return
		}

		http.Error(w, "held receiving items save error", http.StatusInternalServerError)
		return
	}

	helper.JSONResponse(w, http.StatusOK, map[string]string{"message": "Held Successfully"})
}

func (c *inventoryController) FetchHeldReceivingItemsJSON(w http.ResponseWriter, r *http.Request) {
	heldTransactions, err := c.service.FetchHeldReceivingItems(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch held receiving items", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, heldTransactions)
}

func (c *inventoryController) DeleteHeldReceivingItems(w http.ResponseWriter, r *http.Request) {
	reference := r.PathValue("reference")
	if reference == "" {
		http.Error(w, "missing reference", http.StatusBadRequest)
		return
	}

	err := c.service.DeleteHeldTransaction(r.Context(), reference)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			http.Error(w, httperr.Message, httperr.Code)
			return
		}

		http.Error(w, "held receiving items delete error", http.StatusInternalServerError)
		return
	}
}

func (c *inventoryController) DownloadInventoryReport(w http.ResponseWriter, r *http.Request) {
	inventory, err := c.service.FetchInventory(r.Context())
	if err != nil {
		http.Error(w, "error fetching inventory", http.StatusInternalServerError)
		return
	}

	now := time.Now()
	filename := fmt.Sprintf("attachment; filename=Stock-%s.csv", now.Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", filename)

	writer := csv.NewWriter(w)
	defer writer.Flush()

	writer.Write(
		[]string{
			"ID",
			"Category",
			"Name",
			"Price",
			"Qty.",
			"Expiry Date",
			"Store Qty.",
			"Disp. Qty",
		},
	)
	for _, item := range inventory.Items {
		expiry := ""
		if item.EarliestExpiry != nil {
			expiry = item.EarliestExpiry.Format("01/2006")
		}

		writer.Write([]string{
			strconv.Itoa(item.ID),
			item.Category,
			item.Name,
			strconv.FormatFloat(float64(item.DefaultPrice)/100, 'f', 2, 64),
			strconv.Itoa(item.Stock),
			expiry,
		})
	}
}

func (c *inventoryController) FetchInventory(w http.ResponseWriter, r *http.Request) {
	inventory, err := c.service.FetchInventory(r.Context())
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]any{"error": err})
		return
	}

	resp := struct {
		Items      []model.InventoryItem `json:"items"`
		Categories []model.Category      `json:"categories"`
	}{
		Items:      inventory.Items,
		Categories: inventory.Categories,
	}

	helper.JSONResponse(w, http.StatusOK, resp)
}

func (c *inventoryController) GetTopSellingProducts(w http.ResponseWriter, r *http.Request) {
	limit := 4
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	products, err := c.service.GetTopSellingProducts(r.Context(), limit)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch top selling products", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, products)
}

func (c *inventoryController) UpdateProduct(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		httperror.BadRequest("invalid product id", err).JSONRespond(w)
		return
	}

	var params types.UpdateProductRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httperror.BadRequest("invalid json", err).JSONRespond(w)
		return
	}

	if err := c.service.UpdateProduct(r.Context(), id, params); err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to update product", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(
		w,
		http.StatusOK,
		map[string]string{"message": "Product updated successfully"},
	)
}

func (c *inventoryController) GetProductDetails(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		httperror.BadRequest("invalid product id", err).JSONRespond(w)
		return
	}

	product, err := c.service.FetchProductByID(r.Context(), id)
	if err != nil {
		var httperr *httperror.HTTPError
		if errors.As(err, &httperr) {
			httperr.JSONRespond(w)
			return
		}
		httperror.ServerError("failed to fetch product", err).JSONRespond(w)
		return
	}

	helper.JSONResponse(w, http.StatusOK, product)
}
