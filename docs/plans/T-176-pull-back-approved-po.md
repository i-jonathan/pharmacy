# T-176 Pull an approved purchase order back to a draft, and merge two open orders

Card: T-176 · Branch: feat/T-176-pull-back-approved-po

## Goal
A manager with two approved (open) purchase orders for the same need cannot combine them today:
merge takes only a draft, and an approved order can never become a draft again. Let a manager
merge two open orders directly, and pull an open order back to a draft.

## What I found
- Merge needs the target open with nothing received and the other order a draft — `code`
  `backend/service/purchase_order_merge.go:128-134`.
- Pull back accepts only a submitted (`pending_approval`) order, open to drafters and
  managers — `code` `backend/service/purchase_order_approval.go:65-80`; route gated
  `mayDraft` — `code` `backend/adapter/http/router/inventory.go:43`.
- Reverting a merged target to draft clears the approval (`revertPurchaseOrderToDraftQuery`,
  `backend/repository/query.go:738`); plain pull back only sets the status — `code`.
- The merge panel lists only drafts (`?view=drafts`, filtered to `draft`) and the
  "Merge a draft in" button shows only when a draft exists — `code`
  `frontend/src/next/views/PurchaseOrders.vue:906-923, 1271-1295`.
- "Nothing received" is `purchaseOrderHasReceipts` (any line with `received_quantity > 0`) — `code`.

## Design
**Pull back an open order (approvers only).** `WithdrawPurchaseOrder` also accepts an `open`
order with nothing received, but only for a user with `purchaseorder:approve` (403 otherwise).
It uses `RevertPurchaseOrderToDraftTx`, so the approval (`approved_by_id`, `approved_at`) is
cleared and the order needs approving again. Audit stays `withdrawn` with `status_before: open`.
A partly received or received order is still refused (409). Submitted orders behave as today.
The route stays `mayDraft`; the service decides.

**Merge an open order into another open order.** The order being merged in (`draft_id` in the
request, name kept) may be a draft **or** an open order with nothing received. Everything else
is unchanged: same line rule (higher quantity kept, notes joined), the target goes back to a
draft for approval, the merged-in order is closed, both audited `merged` (the merged-in order's
entry gains `status_before`). Managers only, as today.

**Screen.** The merge panel lists drafts and open orders with nothing received (other than the
target), each marked "draft" or "approved". "Merge a draft in" becomes "Merge another order in"
and shows whenever such an order may exist. "Pull back to draft" shows on open orders with
nothing received for managers, with its own confirm text ("its approval is cleared; it must be
approved again before it is sent"). The history line for `withdrawn` from open says "Pulled back
to a draft (approval cleared)".

No migration, no new permission.

## Decisions for you
- After merging two approved orders, the result goes back to a draft for approval (as merge does
  today). Recommended: keep it, since the combined order is not the one anyone approved. Say if
  you'd rather it stay open.

## Steps
1. Service: `WithdrawPurchaseOrder` accepts open-with-nothing-received for approvers (unit tests:
   approver ok + approval cleared, drafter 403, received 409).
2. Service: `MergePurchaseOrder` accepts an open-with-nothing-received order as the one merged in
   (unit tests: open into open ok, partly received refused, closed/received refused).
3. Integration test: two open orders merge, the result is a draft, the other closed.
4. Screen: merge picker, button labels, pull back on open orders, history text.
5. `make check`, `go test` with the test database, `make assets`, manual check in the app.

## Testing
Unit tests with the fake repo in `purchase_order_merge_test.go` / `purchase_orders_test.go`;
integration test in `purchase_orders_integration_test.go`; manual run in the app.

## Deploy notes
No migration. `make assets` before building the image.

## Commits
Per the owner's standing rule: one confirmation for all commits and the push, after
implementation and review.

## Follow-up cards
None planned.
