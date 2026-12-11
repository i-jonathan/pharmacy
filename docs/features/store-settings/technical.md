# Store settings: technical

## Purpose

The details of the shop running the app (name, address, phone, receipt footer), edited by admins, used as its branding on every screen, page and printed slip. Staff guide: [guide.md](./guide.md)

## Overview

```mermaid
flowchart LR
    Form[StoreSettingsManager.vue] -->|PUT /admin/api/store-settings| Route[router/admin.go]
    Route --> Service[storeSettingsService.Update]
    Service --> Table[(store_settings)]
    Service --> Audit[(audit_log)]
    Table --> Cache[storeSettingsService.Get]
    Cache --> MW[middleware.StoreSettings]
    MW --> Pages[next-dashboard / login-v2 / error.html]
    Pages --> SPA[useStoreSettings]
    SPA --> Slips[receipt.js / healthSlip.js]
```

## Code map

| Layer | Location |
|---|---|
| Screens | `frontend/src/next/components/admin/StoreSettingsManager.vue` (Administration → Store, listed in `AdminPanel.vue`); `composables/useStoreSettings.js`; name shown in `components/Sidebar.vue`, `views/NotFoundPage.vue`, `src/login/LoginPage.vue` (prop `storeName` from `login/main.js`) |
| Slips | `frontend/src/next/lib/receipt.js` `storeHeaderHtml`, footer in `buildReceiptHtml`; `lib/healthSlip.js` uses `storeHeaderHtml` |
| Page templates | `backend/template/next-dashboard.html` (`<title>`, `window.__STORE__`), `login-v2.html` (`<title>`, `data-store-name`), `error.html` (`<title>`, brand, footer) |
| Middleware | `backend/adapter/http/middleware/store_settings.go` `StoreSettings` (last in the `main.go` stack, after `Logging`, so a read shows in the request's logged time) |
| Routes | `backend/adapter/http/router/admin.go` (`GET`/`PUT /api/store-settings`) |
| Controller | `backend/adapter/http/controller/store_settings.go`; page data in `controller/app.go` `ServeV2`, `controller/user.go` `GetLoginPage`, `httperror/error.go` `Render` |
| Service | `backend/service/store_settings.go` |
| Repository | `backend/repository/store_settings.go` |
| Types | `backend/internal/types/store_settings.go` (`StoreSettings`, `StoreSettingsRequest`, `WithStoreSettings`, `StoreSettingsFrom`, `DefaultStoreName`) |
| Migrations | `backend/db/migrations/000055_store_settings` |

## Actions

### Show the store name on a page

| Step | Where | Detail |
|---|---|---|
| Starts | any request through the main stack | `middleware.StoreSettings(storeSettings.Get)` puts the settings in the context (`types.WithStoreSettings`) |
| Service | `storeSettingsService.Get` | In-memory copy, read again after a minute (`storeSettingsTTL`), one read at a time (others get the copy meanwhile), read once at start-up from `main.go`, and before any copy exists requests wait on the read under way (`readDone`) rather than start their own; cut off after `storeSettingsReadTimeout` (2 s) and detached from the request's cancellation (`context.WithoutCancel`). Never fails: on a read error it logs, serves the last copy (or `types.StandInStoreSettings()`, `{Name: "Pharmacy", ReceiptFooter: "Thank you"}`, when it never read one) and tries again after `storeSettingsRetry` (10 s). A row read replaces the copy whatever its `version` (a restored database shows within a minute), unless a save was made through this server while it was being read (`saves` counter), so a read that started first can't undo a save |
| Pages | `ServeV2`, `GetLoginPage`, `HTTPError.Render(w, r, tmpl)` | Read `types.StoreSettingsFrom(ctx)` (default name outside the stack). The shell injects all four fields as `window.__STORE__` through `toJSON` (`<`, `>`, `&` escaped) |
| Screen | `useStoreSettings` | A shared ref started from `window.__STORE__`; `currentStore()` for the slip builders |

`/ws`, `/healthz` and `/readyz` are outside the stack and don't read the settings.

### Change the store details

| Step | Where | Detail |
|---|---|---|
| Starts | `StoreSettingsManager.vue` `load` | `GET /admin/api/store-settings` → `storeSettingsService.Load` (a fresh read that fails with 500, so the form never edits the fallback) |
| Request | `save` | `PUT /admin/api/store-settings`, body `{name, address, phone, receipt_footer, version}` (version as loaded), `csrfFetch` |
| Gate | `middleware.Auth` → `RequirePermissions(admin:access)` (`main.go` `/admin/` mount) → CSRF | No other key |
| Controller | `storeSettingsController.Update` | User id from the session context (401 without); body capped at 16 KB through `decodeLimitedJSON` (413 `code: "too_large"` above it) |
| Service | `storeSettingsService.Update` | A missing or 0 `version` is 400. `cleanStoreSettings`: tabs → spaces, any line ending → LF, each line trimmed, blank lines dropped; name 1-80 characters on one line with at least one visible character (`hasVisibleCharacter`: not only zero-width or format characters), address ≤ 200 and ≤ 3 lines, phone ≤ 40 on one line, footer ≤ 200 and ≤ 3 lines, no control characters but line breaks and no direction overrides or isolates (`isDirectionControl`, U+202A-202E, U+2066-2069; emoji joiners are fine) (400 with the field's name). Then in `runInTx`: `FetchStoreSettingsForUpdateTx` (`FOR UPDATE`), version differs → 409 `code: "changed"`; nothing changed → returns the row, writes nothing; else `UpdateStoreSettingsTx` (version + 1, `updated_at`, `updated_by_id`) and `appendAudit` `store_settings`/`updated`, entity id 1, details `{field: {from, to}}` for changed fields only (shop details, values kept). After commit the cache is replaced |
| Response | the saved row | `apply` replaces the form and calls `setStoreSettings`, so the sidebar updates at once. On `changed` the page reads the stored row: boxes this admin didn't edit take the stored values, edited boxes keep the typing (and the message names any box both admins changed), and `loaded` takes the new version, so the next Save carries only this admin's edits over the other's; if that read fails, Save stays disabled and the admin is told to reload. "Saved." clears as soon as the form is edited again |

## Permissions

| Key | Default roles | Checked in |
|---|---|---|
| `admin:access` | Admin | `main.go` `/admin/` mount; the Administration entry in the sidebar |

Reading the details needs nothing: the name is on the sign-in and error pages, which are shown signed out.

## Data model

| Table | Role in this feature | Notes |
|---|---|---|
| `store_settings` | The one row of details | `id` fixed at 1 (`CHECK (id = 1)`); length checks repeat the service's limits; seeded with `Primocrest Pharmacy` and footer `Thank you`; `version` for edits; `updated_by_id` → `users` |
| `audit_log` | One `updated` entry per real change | Append-only |

## Invariants and how they're enforced

- There is exactly one row: primary key with `CHECK (id = 1)`, seeded by the migration.
- A page always gets a name: `Get` falls back to the last copy or `DefaultStoreName`; `StoreSettingsFrom` does the same outside the middleware.
- Text can't break a page or a slip: `html/template` escapes it in the pages, `toJSON` escapes it in the script, `escapeHtml` escapes every line in the slips.

## Concurrency and retries

- Two admins: the row is locked `FOR UPDATE` and the page's `version` must match, so the later save gets 409 `changed` instead of overwriting.
- A save whose answer was lost: resending it gets 409 `changed` (the version moved); the form keeps the typing and takes the new version, so the next Save matches.
- The in-memory copy belongs to one server process (`docs/deployment.md`); a change made straight in the database shows within a minute. Under multi-tenancy (T-029) the copy is keyed by pharmacy (T-171).
- Open screens keep the details they loaded until the page is reloaded (in-app navigation doesn't), and a reprint uses today's details, not those on the original. Live refresh — T-180.

## Configuration

| Value | Where | Effect |
|---|---|---|
| Field limits | `service/store_settings.go` `storeNameMax`, `storeAddressMax`, `storePhoneMax`, `storeFooterMax`, `storeMultiLineMax`; `maxlength` in `StoreSettingsManager.vue`; table checks | 80 / 200 / 40 / 200 characters, 3 lines |
| Cache lifetime | `storeSettingsTTL`, `storeSettingsRetry`, `storeSettingsReadTimeout` | 1 minute (changes made outside this server), 10 s after a failed read, 2 s per read |
| Stand-in | `types.DefaultStoreName`, `types.DefaultReceiptFooter` | `Pharmacy`, `Thank you` |

## Tests

- `service/store_settings_test.go`: trimming, each refusal, character (not byte) lengths, stale version, no-op edit, audit details, tidying of blank lines and tabs, cache and its refresh, stand-in and retry wait on read errors, a read that started before a save not replacing it, a lower-version row (restore) being kept, a cancelled request still reading, one read at a time, a missing version.
- `service/store_settings_integration_test.go` (`PHARMACY_TEST_DSN`): seed row, save, `updated_by_id`, audit entry, 409, the one-row and length checks.
- `adapter/http/router/store_settings_test.go`: the routes, 401, 409 body, error page name through the middleware and without it.
- `templates_test.go`: the three real templates show the name escaped, and none still names Primocrest.
- Not covered by tests: the Vue form and the slip markup (checked by hand).

## Known gaps

- No logo — T-177.
- No brand colour palette — T-178.
- Receipt options beyond the footer (what prints, extra header lines, paper width, health slip footer) — T-180.
- Time zone is the server's — T-179.
- The sign-in page tagline ("Good care starts with a well-run pharmacy.") is fixed text.

## History

- T-030 (this feature): added the settings and replaced every hard-coded "Primocrest Pharmacy".
