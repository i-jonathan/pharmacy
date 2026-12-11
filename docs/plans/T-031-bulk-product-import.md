# T-031 Bulk product import (CSV/Excel)

Card: T-031 · Branch: feat/T-031-bulk-product-import

## Goal
A new shop can load its whole product list, with prices, price options and opening stock, from one
spreadsheet instead of typing each product into Add item. The card calls it the biggest onboarding
blocker for a new store, and it is the board's next pick (P0, no depends).

## What I found
- Products are created one at a time by `CreateProduct` (`backend/service/inventory.go:26`): name,
  category, cost and selling price required; barcode, manufacturer, reorder level optional; one
  default price option "Unit" with quantity 1 is created and set as `default_price_id` — `code`
- Extra price options (e.g. "Pack of 10") are only made through receiving or product edit
  (`ReceiveProductSupply`, `UpdateProduct`) — `code`
- Stock only comes from stock movements; receiving writes a `receiving_batch`, `product_batch`
  rows (quantity, cost, expiry; the batch number column exists but receiving never fills it) and `IN_PURCHASE` movements
  (`backend/service/inventory.go:167`). The stock view sums `IN%` minus `OUT%`
  (`000034_fix_inventory_view_stock_aggregation`) — `code`
- Categories are created in Administration only (`service/admin.go`); there is no unique rule on
  product name or barcode (`000003_create_product_table`) — `code`
- `POST /inventory/add-item` has no permission check: any signed-in user can add a product
  (`backend/adapter/http/router/inventory.go:17`) — `code`. Not changed here; proposed as a
  follow-up card.
- The old stock CSV export (`GET /inventory/report/stock`, T-002) is no longer linked from the SPA —
  `code`
- Money is kobo everywhere; `positivePriceKobo` already turns typed naira into kobo with the
  rounding rules from T-021 (`backend/service/money.go`) — `code`
- Shops usually keep their list in Excel, so a CSV-only import would make most of them export to
  CSV first — `model` (unverified)

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Downloadable template with the expected columns and one example row | `model` | yes |
| Preview that checks every row and lists problems by row and column before anything is saved | card | yes |
| All-or-nothing save, safe to retry (retry key) | `code` (receiving and sales already do this) | yes |
| Error report the user can download and fix | card | yes (CSV of the rows with their problems) |
| Opening stock with expiry | card | yes |
| Up to 3 extra price options per product | card | yes |
| Spot products that already exist (same barcode, or same name) | `model` | yes: flagged and skipped, never changed |
| Update prices of existing products from a sheet | `model` | follow-up |
| Lock down Add item to `inventory:edit` | `code` | follow-up |
| Import customers | T-120 | already its own card |

## Decisions for you
1. **File types.** (a) CSV and Excel `.xlsx`, (b) CSV only. I recommend (a): most shops keep the
   list in Excel. It adds one Go dependency, `github.com/xuri/excelize/v2` (BSD-3, the usual Go
   library for `.xlsx`), used only to read the first sheet.
2. **Products that already exist.** (a) Skip them and say so in the preview, (b) update their
   prices. I recommend (a) for this card; updating prices from a sheet is a follow-up, because a
   wrong column would silently change every price in the shop.
3. **Unknown categories.** (a) Refuse the row and name the categories that exist, (b) create the
   category. I recommend (b) shown clearly in the preview ("New category: Antibiotics"), because a
   new shop's sheet will name categories the app doesn't have yet, and making them one by one first
   is the work this card removes.
4. **Who can import.** I recommend `inventory:edit` (Manager and Admin), the same key as editing a
   product, with no new permission.

## Design
- **No migration.** Opening stock is saved as one `receiving_batch` with supplier
  "Opening stock (import)" (found or created like any supplier), its `product_batch` rows and
  `IN_PURCHASE` movements, so it shows in Received items history and the stock view unchanged.
- **Columns** (header row required, order free, names case-insensitive): `name`*, `category`*,
  `cost_price`*, `selling_price`*, `barcode`, `manufacturer`, `reorder_level`, `opening_quantity`,
  `expiry_date` (YYYY-MM-DD, also DD/MM/YYYY and Excel dates), and
  `option_1_name`, `option_1_quantity`, `option_1_price` up to `option_3_*`. Unknown columns are
  listed as ignored. Prices are naira as typed in the sheet (`1,250.50` and `₦1250` accepted),
  converted with the existing money helpers.
- **Row checks:** required fields; prices positive; whole-number quantities and reorder level;
  expiry optional (as in receiving) but not in the past, and read only with an opening quantity; an option needs all three of its cells; duplicate barcode or name within the sheet; existing
  product with the same barcode or the same name (case- and space-insensitive) is marked
  "already in the shop, skipped". Limits: 5 MB file, 5,000 rows.
- **API** (behind `inventory:edit`):
  - `GET /inventory/import/template.csv` — the template.
  - `POST /inventory/import/preview` (multipart `file`) — parses and checks; returns
    `{rows: [{row, name, status: new|skip|error, problems: [{column, message}]}], summary}`.
    Writes nothing.
  - `POST /inventory/import` (multipart `file` + `idempotency_key`) — parses and checks again;
    refuses with 400 and the same report if any row has an error; otherwise creates categories,
    products, prices, the opening-stock receiving batch and movements in one transaction. A retry
    with the same key and the same file returns the first result; same key with a different file
    is 409 `already_saved`.
- **Audit:** one entry `inventory`/`products_imported` with the counts and the file name
  (no row contents).
- **UI:** an **Import products** button on the Inventory page (only with `inventory:edit`) opening
  a page with: download template, pick file, preview table (new / skipped / problems, problems
  first), **Download problems** (CSV), and **Import N products** once there are no problems, with
  a confirmation through the shared dialog.

## Steps
1. Parser: CSV and `.xlsx` to rows of named cells, header matching, size and row limits —
   `service/product_import_parse_test.go`.
2. Row checks and the preview result, with a fake repository for existing products and
   categories — `service/product_import_test.go`.
3. Save in one transaction, retry key, audit — `service/product_import_integration_test.go`
   (`PHARMACY_TEST_DSN`).
4. Controller and routes with the permission — `router/product_import_test.go`.
5. Import page in the SPA, template download, problems CSV.
6. Feature docs (`docs/features/product-import/`), README, CLAUDE.md notes.

## Testing
Unit tests for parsing and every row check; integration test that imports a sheet and checks
products, prices, batches, movements and stock, plus retry and conflict; router test for the
permission. Manual: import the template and a 300-row sheet in the running app and sell one of the
imported products. Not tested: very old `.xls` files (refused with a message to save as `.xlsx`).

## Deploy notes
No migration. `make assets` and deploy backend and screens together. Managers and Admins see the
new button; nobody needs to sign in again.

## Commits
Style chosen by the owner: logical groups, committing without asking each time (2026-12-11).

## Changes while building
- No `batch_no` column: receiving doesn't save a batch number either, so the import would have had
  nowhere to keep it.
- An expiry date on a row with no opening quantity is ignored rather than refused, since there is
  no batch for it to go on.
- Excel files: `excelize` v2.10.1 is pinned, because v2.11 needs Go 1.26 and the Dockerfile builds
  with Go 1.25.

## Follow-up cards
- Update prices of existing products from a spreadsheet — P2, Inventory control
- Add item needs `inventory:edit` — P1, Security hardening

## Sources
- excelize: https://github.com/qax-os/excelize (BSD-3-Clause)
- RFC 4180 CSV: https://www.rfc-editor.org/rfc/rfc4180
