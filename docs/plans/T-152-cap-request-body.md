# T-152 Cap request body size on every JSON endpoint

Card: T-152 · Branch: fix/T-152-cap-request-body

## Goal
No request can make the server read an unbounded body. Today a signed-in user (or a page that
tricks their browser) can send a body of any size to most JSON endpoints, which the server reads
into memory before answering.

## What I found
- `decodeLimitedJSON` (16 KB) and `decodeJSONWithin` (own limit, 413 `request too large`) exist in
  `backend/adapter/http/controller/admin.go:165-185` — `code`
- They are used by admin user create/reset, customers, stock adjustments — `code`
- 19 other body reads have no limit: `json.NewDecoder(r.Body)` / `ParseForm` in
  `controller/inventory.go` (10), `admin.go` (4), `sales.go` (3), `stock_taking.go` (2) — `code`
- Sign-in reads a form body (`/user/login`), also unlimited — `code`
- The middleware stack is built in `backend/main.go` (`middleware.CreateStack`) — `code`
- Go's `ParseForm` already caps url-encoded bodies at 10 MB; JSON decoding has no cap — `web`
  (net/http docs)

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| One outer cap on every request body (`http.MaxBytesReader`) in the stack | card | yes |
| Per-endpoint caps for the big ones (sales, receiving, purchase orders, stock counts, import) | `code` | yes |
| Every JSON read goes through `decodeJSONWithin`, so a too-large body is a 413 JSON answer, not "invalid json" | `code` | yes |
| The SPA shows "That's too much at once" on 413 instead of a generic error | `model` | yes |

## Decisions for you
None needed. Limits I'll use: 1 MB outer cap for every request; 16 KB for small forms (sign-in,
settings, customers); 256 KB for a sale; 1 MB for receiving, purchase orders and stock counts;
5 MB for the product import upload (T-031). A 300-line receiving list is about 60 KB, so these
leave plenty of room.

## Design
- `middleware.LimitBody(max)` wraps `r.Body` with `http.MaxBytesReader` for every request except
  the product import route, which sets its own limit.
- Move the helpers into `controller/json.go`, replace each bare `json.NewDecoder(r.Body)` with
  `decodeJSONWithin` and a named limit constant per endpoint.
- No migration, no permission change.

## Steps
1. `LimitBody` middleware and test (413 above the cap, untouched below) — `middleware/limit_test.go`.
2. Shared limit constants and helper move — existing tests.
3. Replace each bare decode; router tests send an oversized body to one endpoint per controller
   and expect 413 JSON — `router/body_limit_test.go`.
4. SPA: 413 message in the shared request helper.

## Changes while building
- Step 4 is done on the server instead of in the SPA: most pages print the server's `error`
  text directly rather than going through one helper, so the 413 reply itself carries the
  friendly message ("That's too much to send at once…") and the code `too_large`.
- Sign-in already capped its body at 16 KB (`controller/user.go`); it now answers too large with
  the same 413 `too_large`, keeping "Invalid login request." for anything else.
- The outer cap skips `router.OwnBodyLimitPaths` (`/inventory/import`, `/inventory/import/preview`),
  kept beside the inventory routes, whose handler (T-031) allows a 5 MB spreadsheet. On `main`
  before T-031 merges, those paths do not exist. `requestStack` in `main.go` builds the stack, so
  a test checks the cap and the exemption as served.
- Holding a sale, holding a receiving draft and starting a stock count printed a fixed message;
  they now show the server's text, so the 413 message reaches the user.

## Testing
Unit and router tests above; manual sale and receiving in the running app.

## Deploy notes
None beyond a normal deploy.

## Commits
Same style as T-031 (logical groups, committed freely), confirmed 2026-12-11 with "Build both".

## Follow-up cards
None.

## Sources
- https://pkg.go.dev/net/http#MaxBytesReader
- OWASP REST Security Cheat Sheet (input size limits): https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html
