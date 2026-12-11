# T-151 Security headers

Card: T-151 · Branch: fix/T-151-security-headers

## Goal
Every response tells the browser to refuse the common attacks a header can stop: being framed by
another site, guessing content types, leaking addresses in the Referer, running injected scripts,
and dropping to plain HTTP once HTTPS has been used.

## What I found
- No security headers are set anywhere; the stack in `backend/main.go` is CSRF, Logging,
  StoreSettings — `code`
- Inline scripts that a strict Content-Security-Policy would block:
  `template/next-dashboard.html:19` (permissions, user, store, CSRF token as globals) and
  `template/error.html:87` (theme), plus an inline `onclick` on the error page's Go back button —
  `code`
- Receipts print through a same-origin `iframe` (`frontend/src/next/lib/receipt.js:145`,
  `views/SalesHistory.vue:437`), so `frame-ancestors 'none'` would break printing; `'self'` is
  needed — `code`
- The stock-taking live view uses a same-origin WebSocket (`/ws`) — `code`
- Vue binds `style` attributes at run time, so `style-src` needs `'unsafe-inline'` for
  attributes — `model` (unverified, checked in the running app before shipping)
- HSTS only makes sense behind HTTPS; most shops run on `http://` on a local PC — `code`
  (`docs/deployment.md`)

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, `X-Frame-Options: SAMEORIGIN` + `frame-ancestors 'self'` | card, OWASP | yes |
| CSP: `default-src 'self'; script-src 'self' 'nonce-…'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self' ws: wss:; object-src 'none'; base-uri 'self'; form-action 'self'` | card | yes |
| Per-request nonce for the two inline scripts; the error page's `onclick` moves into its script | `code` | yes |
| HSTS only when the request came over HTTPS (TLS or `X-Forwarded-Proto: https` from the proxy) | card | yes |
| `Permissions-Policy` turning off camera, microphone, geolocation | `model` | yes |
| CSP violation reporting endpoint | `model` | follow-up |

## Decisions for you
1. **HSTS length.** Decided 2026-12-11 ("Build both"): as recommended. I recommend `max-age=31536000` without `includeSubDomains` for now, because
   a hosted pharmacy's subdomains (T-170) aren't decided; T-170 can add it.

## Design
- `middleware.SecurityHeaders` first in the stack, so error pages and static files get the headers.
- The nonce is made per request, put in the request context, and passed to templates as `.Nonce`.
- No migration, no permission change.

## Steps
1. Middleware and tests for each header, HSTS on and off — `middleware/security_headers_test.go`.
2. Nonce in templates, error page script — template render test.
3. Manual check of every screen, printing a receipt and a health slip, stock-taking live updates,
   and the browser console for CSP errors.

## Changes while building
- `connect-src` names this host's `ws://` and `wss://` instead of any `ws:`/`wss:` host, so a page
  can't open a socket elsewhere; the host goes in only if it is a plain name and port.
- Added `font-src 'self' data:`, `Permissions-Policy` also turns off `payment`.
- The nonce lives in the request context (`types.CSPNonce`), next to the store settings.
- Step 3 (the manual check in a browser) could not be done here: installing a headless browser on
  this machine was refused. The headers and nonces were checked with curl against a local server,
  and template tests check every inline script has the nonce and no page has an inline handler.
  The bundle has no `eval` or `new Function`.

## Testing
Unit tests above; manual check in Chrome and Firefox with the console open.

## Deploy notes
Behind a reverse proxy, keep sending `X-Forwarded-Proto` (already required).

## Commits
Same style as T-031 (logical groups, committed freely), confirmed 2026-12-11 with "Build both".

## Follow-up cards
- CSP violation reports — P2, Security hardening

## Sources
- OWASP HTTP Headers Cheat Sheet: https://cheatsheetseries.owasp.org/cheatsheets/HTTP_Headers_Cheat_Sheet.html
- OWASP CSP Cheat Sheet: https://cheatsheetseries.owasp.org/cheatsheets/Content_Security_Policy_Cheat_Sheet.html
- MDN frame-ancestors: https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Content-Security-Policy/frame-ancestors
