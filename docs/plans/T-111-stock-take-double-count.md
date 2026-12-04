# T-111 Sales and receipts during a stock take are counted twice

Card: T-111 · Branch: fix/T-111-stock-take-double-count

## Goal
When a stock taking is completed, each product's stock should end up equal to what was counted on the shelf plus whatever sold or arrived after the count. Today a sale or receipt that happens between a product's first save and its final count is applied twice. Fixing this, and the races around saving counts and completing, keeps stock numbers right through a stock take while the shop stays open.

## What I found
- Verified on the card: the snapshot is taken only the first time a product is saved (`service/stock_taking.go:104-126`); later saves change the counts but never the snapshot (`repository/query.go:331-340`), and completion posts `(dispensary + store) − snapshot` (`service/helpers.go:25-49`). So: first save at stock 50, 5 sold, count corrected to 45 → posts −5 on top of the sale → 40. `code`
- Verified: adjustments refuse products counted in an open stock taking (`service/stock_adjustments.go:454`, `repository/stock_adjustments.go:49-60`); sales and receiving don't check. `code`
- Verified: a count save uses no transaction and takes no lock (`service/stock_taking.go:97-165`). Its snapshot read can run while an adjustment is mid-transaction (after the adjustment's "already counted?" check, before its commit), so the snapshot misses the adjustment and completion applies it a second time. `code`
- Verified: completion posts movements without locking products (`service/stock_taking.go:182-209`), so it can commit next to a sale that has already passed its stock check. `code`
- **Not on the card:** completion reads the status and the items *before* its transaction (`service/stock_taking.go:168-180`). Two Complete clicks at once both pass the check and both post every difference (double adjustment). A count saved between that read and the commit is silently dropped. `code`
- **Not on the card:** `CreateStockTakingItem` returns `(0, nil)` on error (`repository/stock_taking.go:88-89`). Two devices saving the same product's first count at once: the second insert hits `uq_stock_taking_item`, the error is swallowed, the update runs `WHERE id = 0`, and the server answers 200. That count is lost. `code`
- **Not on the card:** `model.StockTakingItem` counts are plain `int` (`model/stock_taking.go:41-42`), so the first save of a product writes 0 for any count not entered. Typing a note or changing the expiry on a product nobody has counted therefore stores 0 + 0, and completion posts `0 − snapshot`, **wiping that product's stock**. The SPA sends both counts, notes and expiry on every save (`StockTakingDashboard.vue:537-548`). `code`
- **Not on the card:** saving counts doesn't check that the stock taking is still in progress, so counts on a completed taking can be edited (stock doesn't change, but the record does). Negative counts aren't refused either. `code`
- Existing pattern to copy: `LockProductStockTx` (`repository/stock_adjustments.go:36`, id order, `FOR NO KEY UPDATE`), which sales, receiving and adjustments all use, and `runInTx` in `service/helpers.go`. `code`
- Common practice in retail stock counts is a per-item count cutoff: compare the count to the system quantity at the moment it was counted, and let later sales and receipts stand. `model` (unverified; not load-bearing)
- No web research: this is an internal correctness and concurrency fix with no regulation or library choice involved.

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Take the snapshot again whenever a count changes, so completion posts count − stock at count time | `code` | yes |
| Count save in one transaction: lock the stock taking (must be in progress), lock the product, read stock, upsert the item, update expiry | `code` | yes |
| Upsert the item (no swallowed insert error) | `code` | yes |
| Counts stay NULL until entered; completion skips items with no count | `code` | yes |
| Refuse negative counts, and counts above 1,000,000 (400) | `code`, review | yes |
| Products nobody counted: left alone at completion (owner's decision); dashboard shows them as "Not counted", in Issues, out of Total Variance | `code`, review | yes |
| Adjustments: refuse only products with a count, not note-only rows | review | yes |
| Completion: lock the stock taking `FOR UPDATE`, check status and read items inside the transaction, lock products (id order) before posting | `code` | yes |
| Audit entry for completing a stock taking (who, how many products moved) | `code` | follow-up |
| Dashboard: show "sold/received since count" per product | `model` | follow-up |
| T-146 (SPA shows a refused count as saved) | board | already a card; the server now refuses more, which makes T-146 more pressing |

## Decisions for you

**1. When the snapshot is retaken.**
- (a) **On every save that changes a count** (recommended). A recount after sales is then right. Notes-only and expiry-only saves leave it alone. Trade-off: if someone fixes a *typo* hours later, sales in between are counted again in the other direction. The staff guide will say "recount rather than correct an old number".
- (b) Only on the first save (today's behaviour plus the other fixes). A recount after sales is still wrong, which is the bug on the card.
- (c) Keep a snapshot per place (dispensary, store). More precise when the two places are counted far apart, but sales can't be tied to a place, so it doesn't actually fix the split. Not worth it.

Known limit with (a): if the dispensary is counted at 10:00, a sale happens, and the store is entered at 11:00, the snapshot is from 11:00 and the dispensary number is from before the sale. Count both places of a product close together.

**2. Completion that ends with stock below zero.** With the lock, a sale can no longer slip past a completion. A product can still end below zero if it sold more after its count than was counted (that means the count or the sale is wrong).
- (a) **Allow it (the count is the shelf truth) and leave reporting to the completion-audit follow-up** (recommended; keeps this card small).
- (b) Open a stock flag per such product at completion.
- (c) Refuse to complete. This blocks the whole stock taking over one product, so not recommended.

## Design
- **No migration.** `stock_taking_item.snapshot_quantity`, `dispensary_count` and `store_count` already exist, and the counts are already nullable.
- `model.StockTakingItem`: `DispensaryCount` and `StoreCount` become `*int`.
- Repository (new, all `Tx`):
  - `LockStockTakingTx(ctx, tx, id, forUpdate bool)` → status (`FOR SHARE` for count saves, `FOR UPDATE` for completion). Count saves then queue behind a completion, and a save that arrives after it sees `completed`.
  - `FetchStockTakingItemTx` (`FOR UPDATE` on the item row).
  - `UpsertStockTakingItemTx`: `INSERT … ON CONFLICT (stock_taking_id, product_id) DO UPDATE` setting snapshot, counts, notes, user and `last_updated_at`.
  - `GetStockTakingItemsTx` (completion's own read, counted rows only).
  - `UpdateProductCurrentExpiryTx`.
  - Reuse `LockProductStockTx` for the lock and the stock read.
- `UpdateStockTakingItemCount` in `runInTx`:
  1. Lock the taking. Not found → 404; not in progress → 409 `code: "not_in_progress"`.
  2. Validate the expiry and that counts are ≥ 0, all before any write.
  3. Lock the product and read its stock.
  4. Read the existing item.
  5. Merge counts and notes. A nil field in the body keeps the stored value, as today.
  6. New snapshot = current stock if the item is new or either count changed, else keep the stored snapshot.
  7. Upsert, then update the expiry.
- `CompleteStockTaking` in `runInTx`:
  1. Lock the taking `FOR UPDATE` and check it's in progress (409 as above).
  2. Read the items in the transaction.
  3. Lock all their products in one `LockProductStockTx` call (id order, the same as sales and receiving, so no deadlock).
  4. Post the differences, skipping items with both counts NULL, then mark the taking completed.
- `calculateStockDifference` returns skip for an item with both counts nil.
- Permissions, audit, API shape: unchanged. Two new refusals: 409 `not_in_progress` and 400 for a negative count.
- UI (`StockTakingDashboard.vue`, added after review, approved by the owner): a product with no count is left alone at completion, so the dashboard stops showing it as a loss of its whole stock.
  - Its Var cell reads "Not counted".
  - It still counts under **Issues** (and under the issues filter), so the manager sees what's left before Complete.
  - **Total Variance** and each category's Var add up only counted products, so they match what Complete posts.
  - The summary adds "Not counted: N (stock S)", so the uncounted stock is still visible.
  - A retaken snapshot shows as the new "System" number on the next echo.

### Added after the PR review (owner approved 2026-12-02)
- An emptied count box sends `null`, and the server clears a count sent as `null` (left out still keeps it), so a product can go back to "Not counted". Before this, clearing a box saved 0 and completion zeroed the product.
- T-146 is folded in. A refused save shows its reason on the row with Retry and is not stamped as saved. `not_in_progress` reloads the stock taking as completed, with the message kept on the row. Complete reads the server's `{error, code}` and treats `not_in_progress` as already completed.
- A row with no count shows today's stock as System, not the stock when its note was saved.
- A line on the counting screen: count both places together, and recount rather than correct an old number after sales.
- Not in this PR: the expiry sent on every save (T-158).

### Added after the third review (owner approved 2026-12-02)
- A save sends only the counts the user changed on that row, so a page that hasn't seen someone else's count can't clear it.
- A completion from anywhere (live update, a refused save, Complete, a refresh) cancels waiting saves, reloads once and marks every lost count.
- Complete first sends every waiting save and waits for those on their way; a refused one stops it.
- Live updates and refreshes skip rows with typing or a save on its way. Leaving a count sends its waiting saves.
- The save replies with the saved row, so System and Var are right without the live connection.

### Added after the fourth review (owner approved 2026-12-04)
- Complete also resends rows whose save failed (they keep their changes), and a completion marks them as lost.
- A row's saves go out one after another, so a quick correction can't be overtaken by the save before it.
- A reply for a stock taking the page has left is ignored, so it can't mark the one open now as completed.
- The note is sent only when edited, like the counts.
- The store box unlocks when anyone has counted the dispensary.
- A count that isn't a whole number is refused on the row ("Counts are whole numbers.") and not sent.

## Steps
1. `calculateStockDifference` skips items with no counts. Unit test in `service/helpers_test.go` (or the existing helpers test file).
2. Repository Tx methods plus `*int` counts on the model. Covered through the integration tests below.
3. Rewrite `UpdateStockTakingItemCount`. Integration tests:
   - First save snapshots the stock.
   - A count change after a sale retakes the snapshot.
   - A notes-only save keeps the snapshot and leaves counts NULL on a new item.
   - A negative count gets 400.
   - A save on a completed taking gets 409.
   - Two concurrent first saves both land.
4. Rewrite `CompleteStockTaking`. Integration tests:
   - The card's scenario ends at counted − sold-after.
   - A receipt after the count is kept.
   - An uncounted item with only a note leaves stock alone.
   - Two concurrent completions post once.
   - Completion and a sale on the same product, both starting together, don't both pass on stale stock.
5. Dashboard: uncounted products shown as "Not counted", in Issues, out of Total Variance, with a "Not counted: N (stock S)" summary. Manual check in the running app (no JS tests in this repo).
6. Update CLAUDE.md (the stock-adjustment gotcha mentions T-111) and add a short stock-taking note to Gotchas.

## Testing
- Integration tests in a new `service/stock_taking_integration_test.go` using the existing `fixture` (`stocked`, sales via `CreateSale`, a receipt via the receiving service), run with `PHARMACY_TEST_DSN`.
- Existing unit tests: `go test ./...`.
- Manual: start a stock taking, count a product, sell it at the till, recount, complete, and check the stock in inventory. Repeat with a notes-only edit on an uncounted product.
- Not tested: the dispensary/store split timing (a known limit, documented).

## Deploy notes
No migration, no new permission, no re-login. **Complete or check any stock taking in progress before deploying.** The old code saved 0, not empty, for a count nobody typed, so a note-only or expiry-only row saved before the deploy looks like a real count of 0. Completing after the deploy would still take that product to zero, and a real 0 can't be told apart from it in the data. A stock taking in progress also keeps its old snapshots until each product is next counted.

## Commits
Logical groups (owner's choice), each shown for a yes before committing:
1. Completion skips items with no counts (`calculateStockDifference`) + the plan file.
2. Count save in one transaction: repository Tx methods, nullable counts, retaken snapshot, its integration tests.
3. Completion locks the taking and products and reads items in the transaction, its integration tests, CLAUDE.md.

Added after review (owner approved 2026-12-02): uncounted products are left alone at completion, and the dashboard change in Design. Also from review: adjustments are not refused for a product with only a note; counts above 1,000,000 are refused.

Decisions approved: snapshot retaken on every count change (1a); completion may end below zero, reporting left to the follow-up (2a).

## Follow-up cards
- Audit entry and summary for completing a stock taking (products moved, any ending below zero). P1, Inventory control.
- Stock taking dashboard shows sales and receipts since each product's count. P2, Inventory control.

## Sources
- Code references above; no external sources.
