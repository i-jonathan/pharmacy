# T-158 Stock taking: send expiry only when it is changed

Card: T-158 · Branch: fix/T-158-stock-take-expiry

## Goal
Saving a count or a note during a stock take should leave the product's expiry alone unless the counter changed it. Today every save rewrites it, which can undo an expiry set by a receipt or an adjustment, and give a product an expiry it never had. The "expiring soon" alerts on the dashboard read that date, so getting it wrong hides or invents expiring stock.

## What I found
- Verified on the card: the dashboard sends `updated_expiry: item._expiry` on every save (`StockTakingDashboard.vue:634`). `_expiry` starts as the loaded `earliest_expiry` (`:352-353`). `code`
- Verified: the server writes any expiry it is sent to `product.current_expiry` (`service/stock_taking.go:120-131`, `:177-182`), with no check against what is stored and no audit entry. `code`
- Verified: `earliest_expiry` is `COALESCE(p.current_expiry, MIN(pb.expiry_date))` over **every batch ever received** (`repository/query.go:374`). So a product with no `current_expiry` gets the oldest batch's date on its first count or note save, even if that batch is long sold. `code`
- Correction to the card: "used-up batch" can't be detected today. `product_batch.quantity` is the quantity received, not what is left (`db/migrations/000007_product_batch_table.up.sql`). Tracking what is left is T-049 (Batch tracking & FEFO, Backlog). `code`
- **Not on the card:** the expiry box never picks up someone else's change. A live update or a refresh replaces `earliest_expiry` on the row, but `_expiry` is only set when it is still undefined (`:352`). The box keeps the old date, and today the next save writes it back. `code`
- **Not on the card:** the dashboard's expiry alerts read `p.current_expiry` (`repository/dashboard.go:68-70`, `:151-159`, `:180-182`), so a wrong date changes what the shop is warned about. `code`
- Other writers of `current_expiry`:
  - Receiving writes it only when the new batch expires sooner (`repository/query.go:425-430`), and after its transaction commits (`service/inventory.go:347-353`).
  - Adjustments write it only when it differs (`service/stock_adjustments.go:300`), and record from/to in the adjustment's audit entry (`:368-370`).
  - Stock taking is the only writer with no audit. `code`
- The count save already locks the product with `LockProductStockTx`, whose row includes `CurrentExpiry` (`repository/stock_adjustments.go:27`). So the save can compare the new date with the stored one at no extra cost. `code`
- No web research: this is an internal correctness fix, not a regulation, security or library question.

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Send `updated_expiry` only after the user changes the expiry box (tracked like counts and notes in `_dirty`) | `code` | yes |
| Server: write the expiry only when it differs from what is stored | `code` (same rule as adjustments) | yes |
| Audit entry for an expiry changed during a stock take (from, to, stock taking) | `code`, card | yes |
| The expiry box picks up a new expiry from live updates and refreshes, unless the user changed it | `code` | yes |
| The box shows what is stored (`current_expiry`), not the oldest batch, when nothing is stored | `code` | decision 1 |
| Know which batches are used up, so old dates stop being offered | `code` | already T-049 |

## Decisions for you

**1. What the expiry box shows for a product with no stored expiry.**
- (a) **"—" (nothing stored), with the batch dates still in the list to pick from** (recommended). The box then shows the date the alerts actually use. Today it shows the oldest batch's date as if it were set. Needs `current_expiry` added to the items reply (one column, no migration).
- (b) Keep showing the oldest batch date. Nothing is saved unless someone picks a date, but the box suggests a date that isn't stored.

**2. Where the audit goes.**
- (a) **An `audit_log` entry, `product`/`expiry_changed`, with from, to and the stock taking id, written in the count save's transaction** (recommended). No migration, and it matches how other changes are audited.
- (b) No audit (the card says "consider"). An expiry is safety data, and adjustments already audit theirs, so I'd rather not leave a gap.

I'm not proposing a stale-page check here (send the expiry the page showed, 409 if it moved). A changed expiry is someone reading the shelf on purpose, so it should win. The audit entry shows what it replaced.

## Design
- **No migration.**
- `getStockTakingItemsQuery` also returns `p.current_expiry AS current_expiry` (decision 1a). `StockTakingItemData` gains `CurrentExpiry *time.Time` (json `current_expiry`). `earliest_expiry` and `expiry_options` stay as they are.
- `UpdateStockTakingItemCount`:
  - Uses the product row it already locks.
  - When `updated_expiry` is sent and differs from `CurrentExpiry` by day (reuses `sameDay`), it sets the expiry and writes the audit entry in the same transaction: `product`/`expiry_changed` with `{from, to, stock_taking_id}`.
  - When the date is the same, it writes nothing.
  - When `updated_expiry` is left out, the expiry is untouched (already true on the server).
- Dashboard:
  - The expiry box binds to `_expiry`, which starts as `current_expiry` (decision 1a). Choosing a date marks `expiry` dirty and queues a save. A save sends `updated_expiry` only when `expiry` is dirty.
  - A server row (save reply, live update, refresh) applied to a row with nothing pending also sets `_expiry` from its `current_expiry`. Rows with typing or a save on its way are already skipped (`isPending`).
  - Choosing "—" sends nothing and doesn't clear the date. Clearing an expiry stays with adjustments, as today.
- Permissions: unchanged. Anyone who can save counts can change the expiry, as today.

### Added after review
- "—" is disabled in the box when an expiry is stored (it can't be cleared here), and a save with nothing to send makes no request.
- The completed view shows the stored expiry, "—" when none. Before, it fell back to the oldest batch date. This is intended: it's the date the alerts use.
- A change lost to a completion reads "this change was not saved", since it may be an expiry rather than a count.
- Second review (owner approved 2026-12-05):
  - A save with nothing to send clears the row's "Not saved".
  - The completed view's column reads "Expiry (now)".
  - Left as known: the box doesn't follow expiries changed by receipts or adjustments until that row is saved or the page reloads. Pushing those to the page is added to T-157.
- Third review (owner approved 2026-12-05):
  - Every saved reply updates the row's stored expiry, even while typing, so "—" is disabled once a date is saved. A save with nothing to send puts the box back to the stored date.
  - Going back to "—" on a product with no expiry is no change, so a completion doesn't mark it lost.
  - The page reloads after its own Complete, so "Expiry (now)" is today's.
  - The unused `earliest_expiry` is gone from the items read.
  - The audit test compares dates safely, and a new test covers a product going from no expiry to a date.

## Steps
1. Server, with TDD: integration tests in `service/stock_taking_integration_test.go`:
   - A count save without `updated_expiry` keeps `current_expiry`.
   - A note save on a product with no expiry leaves it NULL.
   - A changed expiry is written, with one audit entry carrying from/to and the stock taking id.
   - The same expiry sent again writes no audit entry.
2. Items query returns `current_expiry`. Covered by a test that the items read shows it.
3. Dashboard:
   - Expiry tracked in `_dirty` and sent only when changed.
   - The box starts from and follows `current_expiry`.
   - Browser check (no JS tests in this repo).
4. CLAUDE.md: replace "The dashboard still sends the expiry on every save (T-158)" in the stock-taking gotcha.

## Testing
- `PHARMACY_TEST_DSN=… go test ./...`
- Browser, on the demo database:
  - Count a product whose expiry was changed after the page loaded: the expiry is unchanged.
  - Count and note a product with no expiry: it stays empty and the box shows "—".
  - Change an expiry: it is saved and audited, and a second page's box updates live.
- Not tested: batches that are used up (T-049).

## Deploy notes
No migration, no permission, no re-login. `make assets` for the dashboard. Expiries already overwritten by past stock takes are not repaired. Earlier stock takes left no audit, so the overwritten ones can't be found. **Reload any open stock-taking page after deploying:** a page loaded before still runs the old script and keeps sending the expiry with every save.

## Commits
Style to be chosen at approval.

## Follow-up cards
None new. T-049 covers used-up batches.

## Sources
- Code references above; no external sources.
