package constant

import (
	"strings"
)

type contextKey string

const UserIDKey contextKey = "userID"

// SessionContextKey holds the request's server-side session id (int64), put there by Auth.
const SessionContextKey contextKey = "sessionID"

// UserAccessKey holds the request's types.UserAccess, put there by the auth middleware.
const UserAccessKey contextKey = "userAccess"
const UserSessionKey string = "user_id"

// SessionIDKey holds, in the session cookie, the id of its user_session row (int64).
const SessionIDKey string = "session_id"

// PermissionsSessionKey is the request context key of the user's permissions
// (map[string]bool). They are no longer kept in the session cookie.
const PermissionsSessionKey string = "permissions"

const DefaultPriceName string = "Base"

const CompleteSaleStatus = "COMPLETED"

const CashPaymentMethod = "Cash"
const CardPaymentMethod = "Card"
const TransferPaymentMethod = "Transfer"

type HoldTransactionType string

const HoldSaleType HoldTransactionType = "SALE"
const HoldReceivingItemType HoldTransactionType = "RECEIVING_ITEMS"

func NormalizePaymentMethod(input string) string {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "cash":
		return CashPaymentMethod
	case "card":
		return CardPaymentMethod
	case "transfer":
		return TransferPaymentMethod
	default:
		return CashPaymentMethod
	}
}

const (
	PurchaseOrderDraft    = "draft"
	PurchaseOrderPending  = "pending_approval"
	PurchaseOrderOpen     = "open"
	PurchaseOrderPartial  = "partial"
	PurchaseOrderReceived = "received"
	PurchaseOrderClosed   = "closed"
)

const (
	AuditEntityPurchaseOrder = "purchase_order"
	AuditEntityUser          = "user"
	AuditEntitySale          = "sale"

	AuditEntityStockAdjustment = "stock_adjustment"
	AuditEntityStockFlag       = "stock_flag"
	AuditEntityProduct         = "product"
)

const (
	AuditCreated   = "created"
	AuditEdited    = "edited"
	AuditReceived  = "received"
	AuditClosed    = "closed"
	AuditMoved     = "moved"
	AuditMerged    = "merged"
	AuditSubmitted = "submitted"
	AuditWithdrawn = "withdrawn"
	AuditApproved  = "approved"
	AuditRejected  = "rejected"
	AuditResolved  = "resolved"
	AuditDismissed = "dismissed"

	AuditActionReceiptReprinted    = "receipt_reprinted"
	AuditActionSaleCustomerChanged = "customer_changed"
	AuditActionSaleOversold        = "oversold"
	// AuditActionSignedOutEverywhere: an admin ended every session of a user.
	AuditActionSignedOutEverywhere = "signed_out_everywhere"
	// AuditActionLockedOut: too many wrong passwords locked a user's sign-in (T-150); no actor.
	AuditActionLockedOut = "locked_out"
	// AuditActionUnlocked: an admin ended a user's sign-in lock early.
	AuditActionUnlocked = "unlocked"
)

// Stock flag statuses (stock_flag.status).
const (
	StockFlagOpen      = "open"
	StockFlagResolved  = "resolved"
	StockFlagDismissed = "dismissed"
)

type RequirePermissionMode string

const RequireAllPermissions RequirePermissionMode = "ALL"
const RequireAnyPermissions RequirePermissionMode = "ANY"
