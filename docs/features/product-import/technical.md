# Product import: technical

## Purpose

Load products, their prices, up to three extra price options and opening stock from one CSV or `.xlsx` file, checked row by row before anything is saved. Staff guide: [guide.md](./guide.md)

## Overview

```mermaid
flowchart LR
    Screen[ProductImport.vue] -->|POST /inventory/import/preview| Route[router/inventory.go]
    Screen -->|POST /inventory/import| Route
    Route --> Ctl[controller/product_import.go]
    Ctl --> Svc[InventoryService.PreviewProductImport / ImportProducts]
    Svc --> Parse[parseImportFile]
    Svc --> Check[checkImportSheet]
    Svc --> Save[saveImport]
    Save --> Tables[(category, product, product_price, supplier, receiving_batch, product_batch, stock_movement, audit_log)]
```

## Code map

| Layer | Location |
|---|---|
| Screens | `frontend/src/next/views/ProductImport.vue` (route `/products/import`); **Import products** button in `views/ProductList.vue` |
| Routes | `backend/adapter/http/router/inventory.go` (`/inventory/import/...`) |
| Controller | `backend/adapter/http/controller/product_import.go` (`ImportTemplate`, `PreviewImport`, `ImportProducts`, `readImportFile`) |
| Service | `backend/service/product_import_parse.go` (file to named rows), `backend/service/product_import.go` (template, row checks, save) |
| Repository | `backend/repository/product_import.go`; reuses `CreateProductTx`, price, supplier, receiving and movement methods from `repository/inventory*.go` |
| Types | `backend/internal/types/product_import.go` |
| Migrations | None |

## Actions

### Check a spreadsheet

| Step | Where | Detail |
|---|---|---|
| Starts | `ProductImport.vue` `pickFile` / `check` | Any change of file makes a new retry key and checks at once |
| Request | `POST /inventory/import/preview` | multipart, field `file` |
| Gate | CSRF, auth, `RequirePermissions(All, inventory:edit)`; the service checks the key again | |
| Controller | `readImportFile` | `MaxBytesReader` at 5 MB + 64 KB, reads at most 5 MB + 1 byte so the service can say "larger than 5 MB" |
| Service | `PreviewProductImport` | `parseImportFile`, then in a read transaction `importCatalog` (categories, product names and barcodes) and `checkImportSheet`. Writes nothing |
| Response | `ProductImportReport` | `rows` (line, name, category, status `new`/`skip`/`error`, `problems[{column, message}]`, `skip_reason`), `ignored_columns`, `new_categories`, `summary` |

### Import

| Step | Where | Detail |
|---|---|---|
| Starts | `ProductImport.vue` `startImport` → `confirm({ run: postImport })` | Shown only when `summary.error == 0` and `summary.new > 0` |
| Request | `POST /inventory/import` | multipart `file` + `idempotency_key` (one per chosen file) |
| Gate | as above | |
| Service | `ImportProducts` | Key required (≤100 chars). One transaction: `LockProductImportTx` (advisory lock 31031, so two imports can't both pass the duplicate check), `FindProductImportTx(key)`, re-read catalog, re-check. Any error row → `(zero, &report, nil)`, nothing saved. No new rows → 400. Else `saveImport` and audit `inventory`/`products_imported`. After commit, `UpdateProductCurrentExpiryAfterReceiving` for products with stock |
| Data | `saveImport` | Creates new categories (`CreateCategoryTx`); each product with `Base` price (qty 1) as default and its options; if any row has stock, one `receiving_batch` from supplier `Opening stock (import)` (`FindOrCreateSupplierTx`), `product_batch` rows (cost, quantity, expiry) and `IN_PURCHASE` movements |
| Response | 200 `ProductImportResult` (`created`, `skipped`, `new_categories`, `opening_stock`, `receiving_batch_id`); 400 `{error, code: "import_problems", report}` when rows fail the re-check; 409 `already_saved` | The page swaps in the new report on `import_problems` |

### Download the template

`GET /inventory/import/template.csv` sends `service.ProductImportTemplate` as an attachment. The known columns are read from the template's header, so the two can't drift apart.

## Permissions

| Key | Default roles | Checked in |
|---|---|---|
| `inventory:edit` | Admin, Manager (`000032_add_inventory_edit_permissions`) | Routes, `PreviewProductImport`, `ImportProducts`, the Products button and the page |

## Data model

| Table | Role in this feature | Notes |
|---|---|---|
| `category` | New categories named in the sheet | Matched case- and space-insensitively; the oldest of duplicate names wins |
| `product`, `product_price` | One product per `new` row, `Base` default price and up to 3 options | Kobo |
| `supplier` | `Opening stock (import)` | Found or created |
| `receiving_batch`, `product_batch`, `stock_movement` | Opening stock | `IN_PURCHASE`; shows in Received items history. `batch_no` is not filled (receiving doesn't either) |
| `audit_log` | One `products_imported` row per import; `entity_id` is the receiving batch (0 without stock) | `details`: `key`, `file_hash` (SHA-256), `file_name`, `result`. Also the retry record |

## Invariants and how they're enforced

- All or nothing — one transaction; any error row refuses the whole file.
- Existing products are never changed — rows matching an existing barcode or name are `skip`, and `saveImport` only creates.
- No duplicate products from concurrent imports — advisory lock held for the whole check-and-save.
- Prices positive and in range — `positivePriceKobo`. Quantities whole, 0 to 1,000,000; option quantity ≥ 1.
- Expiry not in the past — `importDate`, read only when the row has opening stock.
- Option names unique per product and never `Base`.
- Text limits: name, barcode, manufacturer 255; category and option name 40; file name 120 (cut).

## Concurrency and retries

- Same key, same file (by SHA-256) and same user (the audit row's `actor_id`): the first result is returned and nothing is saved again. Another user or another file under the key is 409 `already_saved`.
- The page makes a new key whenever a file is chosen. Browsers refuse to send a picked file that changed on disk, so the page asks for the file to be picked again after it's fixed (**Choose the fixed file**).
- A product added through Add item while an import is between its check and its commit isn't seen by that import, which can then create a second product of that name. Add item doesn't check for duplicates at all today (it takes no lock and there is no unique rule on names or barcodes); see Known gaps.
- A product added on Products between preview and import makes its row `skip` (or `error` for an in-sheet duplicate) on the re-check.

## Configuration

| Value | Where | Effect |
|---|---|---|
| 5 MB | `service.MaxProductImportBytes` | Largest file |
| 5,000 rows | `maxProductImportRows` | Most products per file |
| 300 rows | `MAX_CLEAN_ROWS` in `ProductImport.vue` | Rows without problems shown in the table (problem rows always all shown) |

## File reading

- `.xlsx` (zip signature) is read with `github.com/xuri/excelize/v2` (pinned at v2.10.1: v2.11 needs Go 1.26): first sheet, streamed with `Rows()` and stopped once past the row limit, raw cell values, so Excel dates arrive as serials and are converted with `excelize.ExcelDateToTime` using the workbook's 1900 or 1904 date system. Unzipping is capped at 64 MB in all (`xlsxUnzipLimit`), sheets over 16 MB going to a temporary file, so a small zip of a huge sheet is refused rather than inflated.
- `.xls` (OLE signature) is refused with a message to save as `.xlsx`.
- CSV must be UTF-8 (a BOM is stripped); `;` is used as the delimiter when the header (the first non-blank line) has more semicolons than commas, and then numbers may use a decimal comma (`1.250,50`). `numberText` reads prices and counts the same way: in `,` files commas are thousands separators only in groups of three (`1,250.50`); in `;` files a comma or point followed by exactly three digits alone (`1,250`, `1.250`) could be either and is a row problem, as is any other comma that doesn't fit. Nothing is guessed. Line numbers in problems are the file's real lines (`csv.Reader.FieldPos`), counting blank lines.
- Headers are lower-cased with spaces and hyphens turned into `_`; the first non-blank row is the header; a repeated column is refused.

## Tests

- `service/product_import_test.go`: CSV and xlsx reading, line numbers, delimiters, refusals, every row check, date formats, skips and in-sheet duplicates, the template checking clean.
- `service/product_import_integration_test.go` (`PHARMACY_TEST_DSN`): preview writes nothing; import creates products, prices, a category, stock through `inventory_view`, the receiving and its supplier, current expiry and the audit row; retry returns the same result; 409 with another file; a sheet that is all skips is 400; a sheet with a problem saves nothing; permission refusals.
- `adapter/http/router/product_import_test.go`: 403 without `inventory:edit`, template download, file and key passed through, the `import_problems` body, missing file.
- Not covered by tests: the Vue page (checked by hand against a running server).

## Known gaps

- Updating prices of existing products from a sheet — follow-up card.
- `POST /inventory/add-item` has no permission check, so a cashier can still add products one at a time — follow-up card.
- Batch numbers aren't stored for any delivery.
- Add item can create a product with the same name as one an import is saving (and as any existing product); a duplicate warning on Add item would close both — follow-up card.

## History

- T-031 (this feature): first version.
