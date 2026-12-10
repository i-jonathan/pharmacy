# T-030 Store settings: name and receipt details

Card: T-030 · Branch: feat/T-030-store-settings

## Goal
An admin sets the pharmacy's name, address, phone and receipt footer once, and every screen,
page title, receipt and health slip uses them instead of the hard-coded "Primocrest Pharmacy".
Needed before a second pharmacy can use the app under its own name.

## What I found
- Verified: the name is hard-coded in `frontend/src/next/lib/receipt.js:15`,
  `lib/healthSlip.js:16`, `components/Sidebar.vue:11`, `views/NotFoundPage.vue:53`,
  `src/login/LoginPage.vue:76,90,129`, `backend/template/next-dashboard.html:7`,
  `login-v2.html:7`, `error.html:9,33,80`. `code`
- Stale on the card: the receipt was in `usePos.js`; it is now `lib/receipt.js`, used by
  `usePos.js:368` and `SalesHistory.vue:1016,1042`. Card corrected during the split. `code`
- The receipt prints only the name in its header and "Thank you" as its footer
  (`receipt.js:95,108`); the health slip prints the name only (`healthSlip.js:20`). `code`
- No settings store exists yet; T-093 will reuse this one. `code`
- Page templates get their data from `appController.ServeV2` (`controller/app.go:29`),
  `userController.GetLoginPage` (`controller/user.go:49`, passed to the Vue login app as
  `data-*` attributes, `login/main.js`) and `HTTPError.Render(w, tmpl)` (`httperror/error.go:45`,
  7 callers, no request in hand). `code`
- Admin modules are listed by `adminService.GetModules` (`service/admin.go:45`) and switched in
  `AdminPanel.vue:46-50`; everything under `/admin/` already needs `admin:access`
  (`main.go:216`). Audit and transactions: `appendAudit`, `runInTx` (`service/helpers.go`). `code`
- T-029 decided settings live in each pharmacy's own database, and any in-memory map is keyed
  by tenant later (T-171). `code` (`docs/plans/T-029-multi-tenancy.md`)
- Retail and pharmacy POS products (Z Register, Lightspeed, Odoo, NCR, Phppointofsale) all have
  the same shape: business name, a header with address and phone, and a free-text footer. `web`
- No PCN or FIRS rule found requiring a premises licence number or TIN on a customer receipt;
  PCN requires the premises certificate to be displayed at the premises. Not added; a free-text
  address/footer line can carry it if a shop wants. `web`

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Settings table, one row, seeded with today's name so nothing changes on upgrade | `code` | yes |
| Admin "Store" module to edit them, version check, audited | `code` | yes |
| Name in sidebar, sign-in page, page titles, error and not-found pages | `code` | yes |
| Receipt header (name, address, phone) and footer; health slip header | `code`, `web` | yes |
| Open tills see a change on their next page load (the admin's own screen at once) | `model` | yes (stated, not pushed live) |
| Logo, colour, time zone | card split | follow-up (T-177, T-178, T-179) |
| Licence number / TIN field on the receipt | `web` (no rule found) | no; footer text covers it |

## Decisions for you
1. **Is "Primocrest" the shop's name or the software's?** Decided: it is the shop's own name;
   the software has no name yet. So every "Primocrest Pharmacy" becomes the store name, with no
   product mark or "Powered by" line. The seed keeps today's text for this shop.
2. **Who edits it?** Recommendation: anyone with `admin:access` (the whole Administration area
   already requires it), no new permission key.

## Design
**Migration `000055_store_settings`**
```sql
CREATE TABLE store_settings (
    id              SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    name            TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    address         TEXT NOT NULL DEFAULT '' CHECK (char_length(address) <= 200),
    phone           TEXT NOT NULL DEFAULT '' CHECK (char_length(phone) <= 40),
    receipt_footer  TEXT NOT NULL DEFAULT 'Thank you' CHECK (char_length(receipt_footer) <= 200),
    version         INTEGER NOT NULL DEFAULT 1,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by_id   INTEGER REFERENCES users(id)
);
INSERT INTO store_settings (name) VALUES ('Primocrest Pharmacy');
```
Down: drop the table.

**Backend**
- `types.StoreSettings`; repository `FetchStoreSettings`, `FetchStoreSettingsForUpdateTx`,
  `UpdateStoreSettingsTx`.
- `service.StoreSettingsService`: `Get(ctx)` from an in-memory copy (loaded on first use,
  replaced on save; if the read fails it keeps the last copy, and with none uses the name
  "Pharmacy" rather than failing a page). `Update(ctx, userID, req)`: trims, validates (name
  required ≤ 80; address ≤ 200 and ≤ 3 lines; phone ≤ 40, one line; footer ≤ 200 and ≤ 3 lines;
  no control characters except line breaks), locks the row, 409 `code: "changed"` when `version`
  moved, no-op when nothing changed, else saves and writes audit `store_settings`/`updated` with
  from/to of the changed fields (shop details, not personal data).
- A middleware in the `main.go` stack puts the settings in the request context; `ServeV2`,
  `GetLoginPage` and `HTTPError.Render` read the name from there (`Render` gains the request:
  7 call sites). Tenant-ready: T-171 keys the copy by tenant.
- Routes: `GET /admin/api/store-settings`, `PUT /admin/api/store-settings`.

**Templates**: titles become `{{.Title}} | {{.StoreName}}`; `error.html` shows the name;
the shell injects `window.__STORE__ = {name, address, phone, receipt_footer}`; the login page
gets `data-store-name`.

**Frontend**
- `composables/useStoreSettings.js`: a shared reactive copy started from `window.__STORE__`,
  replaced after a save.
- `Sidebar.vue`, `NotFoundPage.vue`, `LoginPage.vue` show the name (the two-tone "Primocrest
  *Pharmacy*" mark becomes the name in one weight).
- `receipt.js`, `healthSlip.js`: header name, address (line breaks kept), "Tel: phone"; receipt
  footer from the setting (nothing printed when empty). All escaped.
- `components/admin/StoreSettingsManager.vue`: form with a live receipt-header preview, Save,
  `readError` for 400/409; on `changed` it reloads the values and says someone else saved.

## Steps
1. Migration + repository + types; integration test (seed row, update, version). 
2. Service with validation, version check, audit, cache; unit tests (mock repo) for each refusal,
   no-op, audit details, cache refresh after save, fallback on read error.
3. Middleware + templates + `Render(w, r, tmpl)` + admin routes/controller; test that the shell,
   login and error pages render the stored name.
4. Frontend composable, sidebar/login/404, receipt and health slip.
5. Admin Store module; `make assets`; manual check in the running app.
6. Feature doc `docs/features/store-settings/` (document-feature skill); CLAUDE.md migration line.

## Testing
- `go test ./service/ -run StoreSettings`, integration with `PHARMACY_TEST_DSN`, `make check`.
- Manual: change name/address/phone/footer as admin; sidebar updates at once; reload: title,
  sign-in page (signed out), 404 page, error page; print a sale receipt, a reprint and a health
  slip; 409 by saving from two tabs; a non-admin can't reach the API (403).
- Not tested: printing on a physical roll (layout reuses existing classes).

## Deploy notes
Migration 55. `make assets`. No new permissions, nobody signs in again.

## Commits
Owner's standing rule: logical groups, all proposed together once after implementation and
review (migration + backend; frontend; docs).

## Follow-up cards
Already on the board from the split: T-177 logo (P2), T-178 colour palette (P2, widened from one
primary colour), T-179 time zone. Added after the owner's note: T-180 Receipt settings (P2); the
Store screen is split into "Store details" and "Receipt" parts now so T-180 extends the second.

## Sources
- [Z Register: Receipt Settings Overview](https://help.zsoftware.com.au/hc/en-us/articles/360004156932-Receipt-Settings-Overview): pharmacy POS with name, header (address, phone) and footer.
- [Lightspeed X-Series receipt header](https://x-series-support.lightspeedhq.com/hc/articles/25534014632987): name, address, phone in the header.
- [Odoo POS receipts](https://www.odoo.com/documentation/19.0/applications/sales/point_of_sale/use/receipts.html): header and footer text.
- [NCR Voyix: store information](https://docs.ncrvoyix.com/restaurant/silver-essentials/implementing/settings/defining_store_information): store name/address/phone plus a receipt message.
- [PCN: Guidelines for Inspection of Pharmaceutical Premises (Jan 2025)](https://pcn.gov.ng/wp-content/uploads/2025/05/Guidelines-for-Inspection-of-Pharmaceutical-Premises-January-2025.pdf): certificate displayed at the premises; nothing on receipts.
