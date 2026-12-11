package service

import (
	"context"
	"pharmacy/internal/types"
	"pharmacy/model"
	"time"
)

// AccessService keeps the server-side sessions and answers what a signed-in session may do,
// read fresh rather than from the cookie. Admin changes call Forget or ForgetAll so they apply on
// the user's next request.
type AccessService interface {
	// StartSession records a sign-in and returns the id the session cookie carries.
	StartSession(ctx context.Context, userID int, expiresAt time.Time) (int64, error)
	// Access returns found false when the session is ended, expired or not the user's, or the
	// user no longer exists; err is a failed read.
	Access(
		ctx context.Context, userID int, sessionID int64,
	) (access types.UserAccess, found bool, err error)
	// EndSession signs out one session: the device it was signed in on.
	EndSession(ctx context.Context, sessionID int64) error
	Forget(userID int)
	ForgetAll()
}

type UserService interface {
	AuthenticateUser(ctx context.Context, user *model.User, clientAddr string) error
}

type InventoryService interface {
	StockAdjustmentService
	SavePurchaseOrder(
		ctx context.Context, order types.PurchaseOrderRequest, userID int,
	) (int, error)
	ListPurchaseOrders(ctx context.Context, view string, userID int) ([]types.PurchaseOrder, error)
	GetPurchaseOrder(ctx context.Context, id, userID int) (types.PurchaseOrder, error)
	ClosePurchaseOrder(ctx context.Context, id, version int, reason string, userID int) error
	MovePurchaseOrderOutstanding(
		ctx context.Context, id, version int, supplierName, reason string, userID int,
	) (int, error)
	GetPurchaseOrderHistory(ctx context.Context, id, userID int) ([]types.AuditRecord, error)
	SubmitPurchaseOrder(ctx context.Context, id, version, userID int) error
	MergePurchaseOrder(
		ctx context.Context, id int, req types.MergePurchaseOrderRequest, userID int,
	) error
	WithdrawPurchaseOrder(ctx context.Context, id, version, userID int) error
	ApprovePurchaseOrder(ctx context.Context, id, version, userID int) error
	RejectPurchaseOrder(ctx context.Context, id, version int, reason string, userID int) error
	CountPendingPurchaseOrders(ctx context.Context) (types.PendingPurchaseOrders, error)
	CreateProduct(
		ctx context.Context, params types.CreateProductRequest,
	) (types.AddItemResponse, error)
	// PreviewProductImport and ImportProducts are the bulk product import (T-031). A refused
	// import answers the sheet's report instead of a result.
	PreviewProductImport(ctx context.Context, data []byte) (types.ProductImportReport, error)
	ImportProducts(
		ctx context.Context, data []byte, fileName, key string, userID int,
	) (types.ProductImportResult, *types.ProductImportReport, error)
	UpdateProduct(ctx context.Context, id int, params types.UpdateProductRequest) error
	FetchCategories(ctx context.Context) ([]types.CategoriesResponse, error)
	SearchProducts(ctx context.Context, query string) ([]types.ProductResult, error)
	SearchForSuppliers(ctx context.Context, query string) ([]string, error)
	ReceiveProductSupply(ctx context.Context, params types.ReceiveSupplyRequest) error
	HoldReceivingItems(ctx context.Context, holdRequest types.HoldTransactionRequest) error
	FetchHeldReceivingItems(ctx context.Context) ([]types.HeldTransactionResponse, error)
	DeleteHeldTransaction(ctx context.Context, reference string) error
	FetchInventory(ctx context.Context) (*model.Inventory, error)
	FetchProductByID(ctx context.Context, id int) (types.ProductResult, error)
	FetchReceivingBatches(
		ctx context.Context, filter types.SaleFilter,
	) ([]types.ReceivedBatch, error)
	GetTopSellingProducts(ctx context.Context, limit int) ([]types.TopSellingProductData, error)
}

type StockAdjustmentService interface {
	CreateStockAdjustment(
		ctx context.Context, req types.StockAdjustmentRequest, userID int,
	) (int, error)
	ListStockAdjustments(ctx context.Context, page int) (types.StockAdjustmentPage, error)
	FlagStock(ctx context.Context, req types.StockFlagRequest, userID int) (int, error)
	ListStockFlags(ctx context.Context) ([]types.StockFlag, error)
	CountStockFlags(ctx context.Context) (int, error)
	DismissStockFlag(ctx context.Context, id int, note string, userID int) error
}

type CustomerService interface {
	// CreateCustomer returns the new customer's id.
	CreateCustomer(ctx context.Context, req types.CustomerRequest, userID int) (int, error)
	UpdateCustomer(ctx context.Context, req types.CustomerRequest, userID int) error
	// SetCustomerActive deactivates or reactivates a customer; version is the one the caller saw.
	SetCustomerActive(ctx context.Context, id, version int, active bool, userID int) error
	GetCustomer(ctx context.Context, id int) (types.Customer, error)
	// ListCustomers searches names (text) or phone numbers (digits) and pages the result.
	// activeFirst lists active customers before deactivated ones (the till); otherwise one
	// alphabetical list.
	ListCustomers(
		ctx context.Context, search string, includeInactive, activeFirst bool, page int,
	) (types.CustomerPage, error)
}

type SaleService interface {
	// CreateSale returns the sale's receipt number; a repeat of a saved sale returns the first
	// save's number.
	CreateSale(ctx context.Context, saleParams types.Sale) (string, error)
	// ReprintReceipt records that userID reprinted a sale's receipt and says when.
	ReprintReceipt(ctx context.Context, saleID, userID int) (types.ReceiptReprint, error)
	// ChangeSaleCustomer changes or removes the customer on a saved sale and returns the new one
	// (nil for a walk-in). Anyone with customer:manage may do it for a sale less than 24 hours
	// old; an older sale needs sale:changeoldcustomer. A repeat of a change that already saved is
	// answered as saved at any age.
	ChangeSaleCustomer(
		ctx context.Context, req types.ChangeSaleCustomerRequest, userID int,
	) (*types.SaleCustomer, error)
	FetchSalesHistory(ctx context.Context, filter types.SaleFilter) (types.SaleHistory, error)
	HoldSale(ctx context.Context, holdSaleRequest types.HoldTransactionRequest) error
	FetchHeldSaleTransactions(ctx context.Context) ([]types.HeldTransactionResponse, error)
	DeleteHeldTransaction(ctx context.Context, reference string) error
	ReturnItems(ctx context.Context, returnParams types.ReturnSale) error
}

type StockTakingService interface {
	CreateStockTaking(ctx context.Context, data types.StockTakingData) (int, error)
	FetchStockTaking(ctx context.Context, stockTakingID int) (types.StockTakingData, error)
	FetchStockTakingItems(ctx context.Context, stockTakingID int) (types.StockTakingItems, error)
	UpdateStockTakingItemCount(ctx context.Context, data types.StockTakingItemCount) error
	CompleteStockTaking(ctx context.Context, stockTakingID, userID int) error
	ListAllStockTakings(ctx context.Context) ([]types.StockTakingListItem, error)
}

type DashboardService interface {
	GetDashboardData(
		ctx context.Context, startDate, endDate *time.Time,
	) (*types.DashboardResponse, error)
}

type AdminService interface {
	GetModules(ctx context.Context) []types.AdminModuleInfo
	GetPermissions(ctx context.Context) ([]types.PermissionInfo, error)
	CreatePermission(ctx context.Context, resource, action string) error
	DeletePermission(ctx context.Context, id int) error
	GetRolePermissions(ctx context.Context, roleID int) ([]types.PermissionInfo, error)
	AssignPermissionToRole(ctx context.Context, roleID, permissionID int) error
	RemovePermissionFromRole(ctx context.Context, roleID, permissionID int) error
	GetRoles(ctx context.Context) ([]types.RoleWithPermissions, error)
	GetUsers(ctx context.Context) ([]types.UserListItem, error)
	UpdateUserRole(ctx context.Context, userID, roleID int) error
	ResetUserPassword(ctx context.Context, userID int, newPassword string) error
	// SignOutUser ends every session of the user, audited under actorID.
	SignOutUser(ctx context.Context, userID, actorID int) error
	// UnlockUser ends the user's sign-in lock early (T-150), audited under actorID.
	UnlockUser(ctx context.Context, userID, actorID int) error
	// GetSignInPauses lists paused client addresses; ClearSignInPauses lifts them all (T-150).
	GetSignInPauses(ctx context.Context) ([]types.SignInPause, error)
	ClearSignInPauses(ctx context.Context, actorID int) error
	CreateUser(ctx context.Context, req types.CreateUserRequest, actorID int) (int, error)
	GetCategories(ctx context.Context) ([]types.CategoryListItem, error)
	CreateCategory(ctx context.Context, name string) error
	UpdateCategory(ctx context.Context, id int, name string) error
	DeleteCategory(ctx context.Context, id int) error
}

// HealthCheckService records customers' blood pressure and glucose readings and serves their
// history. Every method checks its own permissions.
type HealthCheckService interface {
	// RecordHealthCheck saves a reading for a customer and returns it for the slip.
	RecordHealthCheck(
		ctx context.Context, req types.HealthCheckRequest, userID int,
	) (types.HealthCheck, error)
	// CustomerHealthChecks returns one page of a customer's readings, newest first, and audits
	// that they were looked at.
	CustomerHealthChecks(
		ctx context.Context, customerID, page, userID int,
	) (types.HealthCheckPage, error)
	CorrectHealthCheck(
		ctx context.Context, req types.HealthCheckCorrection, userID int,
	) (types.HealthCheck, error)
	ReprintHealthCheck(ctx context.Context, id, userID int) (types.HealthCheck, error)
}

// BackupService makes and reports the shop's database backups (T-026).
type BackupService interface {
	Status(ctx context.Context) (types.BackupStatus, error)
	Warning(ctx context.Context) (types.BackupWarning, error)
	// RunNow makes a backup at an admin's request, audited under userID.
	RunNow(ctx context.Context, userID int) (types.BackupRun, error)
}

// StoreSettingsService serves the pharmacy's own details (T-030).
type StoreSettingsService interface {
	// Get is for page loads: it never fails (last copy read, else the default name).
	Get(ctx context.Context) types.StoreSettings
	// Load is for the edit form: a fresh read, failing when the database does.
	Load(ctx context.Context) (types.StoreSettings, error)
	Update(
		ctx context.Context,
		userID int,
		req types.StoreSettingsRequest,
	) (types.StoreSettings, error)
}
