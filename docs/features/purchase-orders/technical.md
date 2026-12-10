# Purchase orders: technical

## Purpose

Plan what to reorder (from customer requests, low stock or judgement), get it approved, export it as a PDF to send to the supplier (mostly on WhatsApp), and track deliveries received against it. Staff guide: [guide.md](./guide.md)

## Overview

```mermaid
flowchart LR
    View[PurchaseOrders.vue] -->|POST /inventory/purchase-orders| Save[SavePurchaseOrder]
    View -->|POST /inventory/purchase-orders/:id/approve| Approve[ApprovePurchaseOrder]
    View -->|POST /inventory/purchase-orders/:id/close| Close[ClosePurchaseOrder]
    View -->|query purchase_order| Receive[ReceiveItems.vue]
    Receive -->|POST /inventory/receive-items| Supply[ReceiveProductSupply]
    Supply --> Apply[applyPurchaseOrderReceipt]
    Save --> PO[(purchase_order)]
    Approve --> PO
    Close --> PO
    Apply --> Items[(purchase_order_item)]
    Save -.->|same transaction| Audit[(audit_log)]
    Apply -.->|same transaction| Audit
```

## Code map

| Layer | Location |
|---|---|
| Screens | `frontend/src/next/views/PurchaseOrders.vue` (list, editor, details dialog, PDF export); `views/ReceiveItems.vue` (receive against an order); `components/SupplierInput.vue`, `ReasonPicker.vue`, `reasons.js`, `QuantityStepper.vue`, `PagerBar.vue` |
| Entry points | `components/Sidebar.vue` (link and pending badge), `components/DashboardView.vue` (approval banner), `components/LowStockPage.vue` (`/purchase-orders?lowStock=1`) |
| Badge polling | `composables/usePendingPurchaseOrders.js`, built on the shared `usePolledCounts.js` (one timer per count, also used by the stock flag badge) |
| Routes | `backend/adapter/http/router/inventory.go` (mounted at `/inventory/` in `main.go`) |
| Controller | `backend/adapter/http/controller/inventory.go` (`SavePurchaseOrder`, `ListPurchaseOrders`, `SubmitPurchaseOrder`, `ApprovePurchaseOrder`, `RejectPurchaseOrder`, `ClosePurchaseOrder`, `MovePurchaseOrderOutstanding`, `MergePurchaseOrder`, `CountPendingPurchaseOrders`, `GetPurchaseOrderHistory`) |
| Services | `backend/service/purchase_orders.go` (save, edit, list, get, close, move, receipt), `purchase_order_approval.go` (submit, approve, reject, pending counts, `inPurchaseOrderTx`), `purchase_order_merge.go` (merge a draft or an unreceived open order into an open order), `purchase_order_audit.go` (audit entries, history, reason rules); the shared `inTx`, `audit` and `badRequest` helpers are in `helpers.go` |
| Repository | `backend/repository/purchase_orders.go`; SQL in `repository/query.go` |
| Migrations | `000040_purchase_orders_and_suppliers`, `000041_audit_log`, `000042_purchase_order_approval`, `000043_purchase_order_permissions` |
| Constants | `internal/constant/constant.go` (statuses, audit actions), `internal/constant/permissions.go` |

## Statuses

`draft` → `pending_approval` → `open` → `partial` → `received`, with `closed` reachable from any of them. Stored in `purchase_order.status` (check constraint from 000042).

| Status | Set by | Meaning |
|---|---|---|
| `draft` | `createPurchaseOrder` for users without approve; `WithdrawPurchaseOrder`; `MergePurchaseOrder` (the kept order) | Being written; any drafter can edit it |
| `pending_approval` | `SubmitPurchaseOrder` | A drafter is done; waiting for a manager. Can go back to `draft` |
| `open` | `ApprovePurchaseOrder`, or `createPurchaseOrder` / `MovePurchaseOrderOutstanding` for approvers | Approved; can be sent and received against |
| `partial` / `received` | `refreshPurchaseOrderStatusQuery` after receipts or edits | Some / all lines fully received |
| `closed` | `ClosePurchaseOrder`, `RejectPurchaseOrder`, `MovePurchaseOrderOutstanding` (the original) | No longer waiting for anything |

The UI shows a closed order that received something as "partially filled" (`shownStatus`); that is display only, not a stored status. Tabs map to statuses in `ListPurchaseOrders`: `drafts` = draft + pending_approval, `active` = open + partial, `history` = received + closed (newest 100).

## Actions

### Save (create or edit)

| Step | Where | Detail |
|---|---|---|
| Starts | `PurchaseOrders.vue` `save()` | `validateLines` (whole quantities ≥ 1, not below received); `confirmLargeOrder` asks when a line is ≥ `CONFIRM_QUANTITY` (100,000) or there are more than `CONFIRM_LINES` (200) lines |
| Request | `POST /inventory/purchase-orders` | `{id, version, supplier, note, items: [{id, product_id, name, manufacturer, note, quantity}]}`; `id: 0` creates. No idempotency key |
| Gate | `middleware.Auth`, `RequirePermissions(any: purchaseorder:draft, purchaseorder:approve)`, CSRF | Before T-050, "any" mode let a user with neither permission through to the handler (the service still refused); it now answers 403 |
| Service | `SavePurchaseOrder` | `normalizePurchaseOrderRequest` (trim, lengths, ≥ 1 item, quantity 1..`math.MaxInt32`, no duplicate product or duplicate new-item name+manufacturer). Create: status `open` for approvers, `draft` for drafters. Edit: `GetPurchaseOrderForUpdateTx` (row lock), version must match, `checkPurchaseOrderEditable`, `planPurchaseOrderEdit` (received lines keep their identity, can't drop below received, can't be removed). Supplier resolved by `resolveSupplier` (find-or-create, case-insensitive). No-op edits write nothing |
| Data | `purchase_order`, `purchase_order_item`, `supplier` | Header update bumps `version`; active orders get `refreshPurchaseOrderStatusQuery` |
| Side effects | `audit_log` | `created` or `edited` with a diff (`describePurchaseOrderEdit`) |
| Response | `{id}` | With "Save and submit" / "Save and approve" the screen re-reads the order for its new version, then calls submit or approve |

### Submit, approve, reject

| Step | Where | Detail |
|---|---|---|
| Request | `POST /inventory/purchase-orders/:id/submit` \| `/withdraw` \| `/approve` \| `/reject` | `{version}`; reject also `{reason}` |
| Gate | submit and withdraw: draft or approve; approve and reject: `RequirePermissions(all: purchaseorder:approve)` | Services re-check (`requireApprover`; submit and withdraw need `canWorkOnPurchaseOrders`, i.e. draft or approve) |
| Service | `inPurchaseOrderTx` + `SubmitPurchaseOrder` / `ApprovePurchaseOrder` / `RejectPurchaseOrder` | Row lock and version check in one place. Submit: any drafter or approver, status `draft` (the audit entry names who submitted). Withdraw (`WithdrawPurchaseOrder`; the page shows **Pull back to draft** by `canWithdraw` and, for an open order, a confirm saying the approval is cleared): `pending_approval` → `draft` for any drafter or approver; `open` with every `received_quantity` 0 → `draft` for approvers only (403 for a drafter), through `RevertPurchaseOrderToDraftTx`, which clears `approved_by_id` and `approved_at`; any other status 409. Audit `withdrawn` with `status_before`. Approve: draft or pending → `open`, sets `approved_by_id`, `approved_at`. Reject: draft or pending → `closed`, reason 3–300 chars (`normalizeAuditReason`) |
| Side effects | `audit_log` | `submitted`, `withdrawn`, `approved` or `rejected` |

### Close and move outstanding

| Step | Where | Detail |
|---|---|---|
| Request | `POST /inventory/purchase-orders/:id/close` `{version, reason}`; `.../move-outstanding` `{version, supplier, reason}` | |
| Gate | `RequirePermissions(all: purchaseorder:approve)` | Plus `requireApprover` in the service |
| Service | `ClosePurchaseOrder`, `MovePurchaseOrderOutstanding` | Own transaction, row lock and version check (not `inPurchaseOrderTx`). Only `open`/`partial`. Move: outstanding lines (`outstandingPurchaseOrderItems`) go onto a new `open` order with `source_purchase_order_id`; the supplier must differ; the original is closed |
| Side effects | `audit_log` | `closed` (with `abandoned` lines) or `moved` on the original plus `created` on the new order |
| Response | close: empty; move: `{id}` of the new order | |

### Merge two orders

| Step | Where | Detail |
|---|---|---|
| Request | `POST /inventory/purchase-orders/:id/merge` | `{version, draft_id, draft_version}`: the open order kept in the URL and the order merged in (`draft_id`, named for history: it may be an open order), each with the version the user saw |
| Gate | route `mayApprove` | Service re-checks `canApprovePurchaseOrders` (403 otherwise): the merge undoes the approval of an order that may already be with the supplier, so a drafter cannot do it. The order merged in can be anyone's |
| Service | `MergePurchaseOrder` in `purchase_order_merge.go` | One transaction. Locks both orders, lower id first (no deadlock between two merges). Target must be `open` with every `received_quantity` 0 (409 otherwise, so `partial` is refused); source must be `draft`, or `open` with every `received_quantity` 0 (409 otherwise, `purchaseOrderMergeable`). Same order or no draft id: 400. Stale version on either: 409 `purchaseOrderChangedElsewhere` |
| Rules | `planPurchaseOrderMerge` | Pure function. Same item = same product id, or for lines without a product the same name and manufacturer ignoring case; a typed line never matches a product line. A matched line keeps the higher quantity; notes join (`"; "` for lines, newline for the order). Lines only on the merged-in order are inserted. A joined note over 1000 (order) or 500 (line) characters is 400. The page's `mergePreview` mirrors this and must be kept in step |
| Writes | repository | Target header (own supplier kept, joined note), line updates and inserts, `RevertPurchaseOrderToDraftTx` (status `draft`, `approved_by_id`/`approved_at` cleared, version bumped), `ClosePurchaseOrderTx` on the merged-in order (closed; a draft has no PDF, like a rejected draft, while an approved one keeps its unstamped PDF, like any order closed with nothing received) |
| Side effects | `audit_log` | `merged` on both orders: on the target `merged_purchase_order_id`, `status_before`, `added`, `raised` (name, from, to), and only when they apply `note` (from, to), `line_notes` (name, from, to) and `draft_supplier` (the merged-in order's supplier name when it differs from the kept order's; the key name predates merging approved orders); on the merged-in order `merged_into_purchase_order_id` and `status_before` |
| Response | `{id}` of the open order | |

No migration: the retired draft uses the existing `closed` status.

### Receive against an order

| Step | Where | Detail |
|---|---|---|
| Starts | `PurchaseOrders.vue` `receive()` → `/receive-items?purchase_order=:id`; `ReceiveItems.vue` `openPurchaseOrderFromRoute` | Lines pre-filled with outstanding quantities (`claimPurchaseOrderLine`); lines without a product must be created or linked first. Before sending, `receiveItems()` adds rows per order line (`purchaseOrderExcess`) and asks "More than was ordered" through the shared confirm dialog when a line is over; the check is screen-only, and `refreshPurchaseOrderOutstanding` re-reads the order first (`syncRowsWithOrder`) so the figures aren't stale |
| Or starts | `ReceiveItems.vue` `pickPurchaseOrder` (**Related purchase order** on a new receipt; choices from `GET /inventory/purchase-orders?view=active`) | Adds no rows and keeps quantities (`prefilled` is false). `linkMatchingRows` links rows already entered and `addProduct` links later ones, through `purchaseOrderLineFor` (lines still outstanding only). In both ways of starting, several rows of one product share its line. Rows with no line are sent without a `purchase_order_item_id` and are ordinary stock; if no row is linked, the receipt is sent without the order. A held draft keeps `prefilled`. A product with its own line is never linked to an unregistered one (`onAnotherLine`; screen-only) |
| Request | `POST /inventory/receive-items` | `ReceiveSupplyRequest` with `purchase_order_id` and per-row `purchase_order_item_id`; carries the receipt's idempotency key |
| Gate | `middleware.Auth`, CSRF | No permission check. The Receive button is shown only to approvers, but the related order picker and the route are open to anyone signed in (the picker lists every open order to drafters and approvers, and only their own to anyone else) |
| Service | `ReceiveProductSupply` → `applyPurchaseOrderReceipt` in the same transaction | `groupPurchaseOrderReceipts` totals rows per order line (one line may arrive as several batches); order locked; must be `open`/`partial`; each line matches its product and its received total stays within 32 bits (`maxPurchaseOrderQuantity`, checked under the order lock); more than ordered is allowed (T-123); `receivePurchaseOrderItemQuery` guards the line's product and fills `product_id` for new items |
| Data | `receiving_batch`, `product_batch.purchase_order_item_id`, `stock_movement` (`IN_PURCHASE`), `purchase_order_item.received_quantity` | Then `refreshPurchaseOrderStatusQuery` |
| Side effects | `audit_log` | `received` with each line, `outstanding_after` (never below 0) and `over_received_by` |

### Read

| Request | Gate | Service behaviour |
|---|---|---|
| `GET /inventory/purchase-orders?view=drafts\|active\|history` | Auth only | Drafters and approvers see all (`canWorkOnPurchaseOrders`); anyone else only their own (`created_by_id` filter) |
| `GET /inventory/purchase-orders/:id` | Auth only | `visiblePurchaseOrder`: drafts and pending orders to drafters, approvers and their author; approved orders to anyone (needed for receiving) |
| `GET /inventory/purchase-orders/:id/history` | Auth only | Approvers: any order; drafters: any order they can see; others: only orders they created |
| `GET /inventory/purchase-orders/pending-count` | approve | `{pending, drafts}` for the badge and banner |

### PDF export

Generated in the browser by `exportOrder` (jsPDF + autotable); the server isn't involved. Columns: Item, Manufacturer, Quantity (or Ordered / Received / Outstanding once anything arrived), Notes when any line has one. `watermarkText` stamps DRAFT before approval, RECEIVED or PARTIALLY RECEIVED after. A rejected order has no PDF (`hasPdf` needs `approved_at` unless it's awaiting approval). The editor's Export PDF button is shown only to approvers.

## Permissions

| Key | Default roles | Checked in |
|---|---|---|
| `purchaseorder:draft` | Cashier (migration 000043) | Route `mayDraft` on save and submit; services `canDraftPurchaseOrders`; UI `canDraft`, `Sidebar.vue`, `LowStockPage.vue` |
| `purchaseorder:approve` | Manager, Admin (000043) | Route `mayApprove` on approve, reject, close, move, pending-count; services `requireApprover`, `canApprovePurchaseOrders`; UI `canApprove` |

Migration 000043 grants by role name. Permissions are read fresh on every request (cached up to a minute, cleared by admin changes), so a change applies on the person's next request without signing in again (T-023).

## Data model

| Table | Role in this feature | Notes |
|---|---|---|
| `purchase_order` | Order header | `status`, `version` (bumped on every change), `supplier_id` + `supplier_name` as written, `note`, `source_purchase_order_id` (unique: an order's outstanding items can move once), `created_by_id`, `approved_by_id`, `approved_at` |
| `purchase_order_item` | Order lines | `product_id` null for items not yet registered; `quantity` > 0; `received_quantity` ≥ 0 and may exceed `quantity` (the check constraint was dropped in 000048); 32-bit integers |
| `supplier` | Suppliers | Unique on `lower(btrim(name))`; backfilled from receipts in 000040 |
| `product_batch.purchase_order_item_id` | Which line a stock batch filled | Set during receiving |
| `audit_log` | Activity | Append-only (trigger blocks UPDATE and DELETE); `entity_type = 'purchase_order'` |

Purchase orders carry no money; costs are recorded only on receipt (T-037).

## Invariants and how they're enforced

- A line may receive more than ordered (000048 dropped the table check; T-123), so every "outstanding" figure is per line and floored at 0 (`totals()`, the detail table, the PDF, the receive toast, `outstandingPurchaseOrderItems`); a line at or over its quantity counts as complete in `refreshPurchaseOrderStatusQuery`. The received total is still capped at 2,147,483,647 in `applyPurchaseOrderReceipt`. Rolling 000048 back fails while any line is over-received.
- Stock and order progress move together: receipt, order update and audit entry share one transaction.
- Received lines keep their product and can't be removed or reduced below what arrived: `planPurchaseOrderEdit` (the floor is `min(received, ordered)`, so an over-received order can be saved without raising what was ordered; `quantity_floor` set in the editor's `startEdit`). The clamped figures live in `lib/purchaseOrders.js` (`outstandingOf`, `extraOf`).
- Only approved orders are received against, closed or moved: `purchaseOrderActive` checks under the row lock.
- Every change leaves a record: `auditPurchaseOrder` in the same transaction as the change.

## Concurrency and retries

- Every write locks the order row (`GetPurchaseOrderForUpdateTx`) and compares the client's `version`; a mismatch is a 409 "changed by someone else". The editor then shows the conflict banner with Reload latest.
- Two receipts against one order serialise on the row lock, and the SQL guard stops them overfilling a line.
- Receipts are idempotent through the receipt's idempotency key. Creating an order is not: a retry after a lost response can create a duplicate (T-067).
- The pending badge polls every 60 seconds and refreshes after each change made in this browser.

## Configuration

| Value | Where | Effect |
|---|---|---|
| `CONFIRM_QUANTITY` = 100,000, `CONFIRM_LINES` = 200 | `PurchaseOrders.vue` | Large-order confirmation |
| `MAX_QUANTITY` / `maxPurchaseOrderQuantity` = 2,147,483,647 | `PurchaseOrders.vue`, `service/purchase_orders.go` | Quantity ceiling (32-bit column) |
| Text limits 200 / 1,000 / 500 | `service/purchase_orders.go` | Supplier and item names / order note / item note |
| Reason 3–300 chars | `service/purchase_order_audit.go` | Close, move, reject |
| `purchaseOrderHistoryMax` = 100 | `service/purchase_orders.go` | Completed tab cap |
| Poll 60 s | `usePendingPurchaseOrders.js` | Badge refresh |

These are candidates for the settings screen (T-093).

## Tests

- Unit tests with mock repositories: `backend/service/purchase_orders_test.go` and `purchase_order_merge_test.go` (merge rules and refusals).
- Database integration tests: `backend/service/purchase_orders_integration_test.go` (lifecycle, partial supply, retries, concurrent receipts and moves, merges, stale edits, audit atomicity, approval workflow) and `backend/db/migrations_test.go`; they run when `PHARMACY_TEST_DSN` is set.
- No committed browser or end-to-end tests for these screens (T-076).

## Known gaps

- Receiving against an order needs no permission: the Receive button on an order is shown only to approvers, but anyone who can receive can pick a related order on a new receipt — T-099.
- The supplier on an order with receipts can be changed or cleared silently — T-067.
- Creating an order has no idempotency key — T-067.
- Close, move and edit each do their own lock-and-version check instead of `inPurchaseOrderTx` — T-067.
- No costs or totals on orders — T-037.
- Completed tab capped at 100 with no search or filters — T-069.
- No send-back on approvals, and an order with received stock can't be pulled back; a rejected order shows as "closed" — T-089.
- On-order quantities appear only inside the order editor, not on Products or Low Stock — T-053.
- No supplier contact details, so the PDF is sent by hand outside the app — T-038.
- Approvers are told about pending orders only by the polled badge and banner — T-103.
- Permission grants in 000043 depend on role names — T-099.

## History

- PR #28: purchase orders, suppliers, receive against an order, move outstanding, audit log (DONE T-014, T-015).
- PR #29: draft / approval workflow, the two permissions, shared confirm dialog, PDF watermarks (DONE T-087, T-039).
- T-123: receiving more than ordered is allowed, with a confirmation on the screen (000048).
