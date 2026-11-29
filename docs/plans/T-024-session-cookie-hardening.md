# T-024 Session cookie hardening and 03:00 cutoff

Card: T-024 · Branch: fix/T-024-session-cookie-hardening

## Goal
A session should stop working at 03:00 on the server as well as in the browser, and the session and
CSRF cookies should only be sent over HTTPS when the shop is served over HTTPS. Right now a copied
session cookie works for 30 days, and `/ws` and every route trust it.

## What I found
- Verified on the card: the server accepts a session cookie for 30 days. `sessions.NewCookieStore`
  sets the codec max age to `86400 * 30` (`gorilla/sessions@v1.4.0/store.go:58,64`), and
  `config/session.go:23-29` only changes `Options.MaxAge`, which is the browser cookie's lifetime.
  The server never checks it. `code`
- Verified on the card: `int(expiry.Sub(now).Seconds())` truncates (`config/session.go:26`). With
  less than 1 s left it gives `MaxAge` 0, which writes a cookie with no expiry. `code`
- Verified on the card: the session cookie has no `Secure` (`config/session.go:24-29`), and its
  `SameSite` is `SameSiteDefaultMode`, which writes a bare `SameSite`. Browsers then use their own
  default. `code`
- **Wrong on the card: "call `s.MaxAge(...)`".** securecookie refuses a cookie when its *save
  time* is older than `maxAge` (`securecookie@v1.1.2/securecookie.go:339`:
  `t1 < t2-s.maxAge`). The store is built on every request (`NewSessionStore()` is called at
  `middleware/auth.go:20,63,113`, `controller/user.go:27,65,100` and `controller/app.go:26`), so
  `maxAge` would be "seconds until the next 03:00, counted from now". That rejects valid
  sessions. Example: sign in at 10:00, open a page at 02:00 the next night. The cookie is 16 h old,
  `maxAge` is 1 h, and you are signed out an hour early. Per-request `maxAge` cannot express "ends
  at 03:00 after the save", so the expiry has to be stored in the session itself. `code`
- **Partly wrong on the card: "set `Expires` too".** gorilla already derives `Expires` from
  `MaxAge` whenever `MaxAge > 0` (`sessions@v1.4.0/sessions.go:182-184`), and `sessions.Options`
  has no `Expires` field. Rounding `MaxAge` up to at least 1 is enough. `code`
- A session is only re-saved at sign-in, sign-out and the signed-out redirect
  (`controller/user.go:91,113`, `middleware/auth.go:38`). So a signed-in cookie's save time is
  its sign-in time, and an expiry stored at sign-in holds for the life of the cookie. `code`
- The CSRF cookie is also not Secure (`middleware/csrf.go:46`, `csrf.Secure(false)`). It is
  already `SameSite=Lax` by default (`csrf@v1.7.3/options.go:155-157`) and lasts 12 h
  (`csrf.go:38`, default). `csrf.go:55-58` already decides "is this request HTTPS?" from `r.TLS`
  or `X-Forwarded-Proto`. Plain HTTP must keep working: the server has no TLS of its own, and
  HTTPS comes from a proxy (`docs/deployment.md`). `code`
- `/ws` closes the socket at `config.SessionExpiry(now)` measured when it connects
  (`adapter/websocket/handler.go:15`). That equals the stored expiry for any valid session, so it
  needs no change. `code`
- Sign-out deletes the cookie in the browser only (`controller/user.go:111`). A copy of the cookie
  still works until 03:00, because cookie sessions keep no server state. OWASP says sign-out must end
  the session on the server. That is T-023's "add a way to end a user's sessions", not this card.
  `code` + `web`
- OWASP ASVS 3.4.1 and 3.4.3 want `Secure` and `SameSite` on session cookies, and absolute timeouts
  enforced on the server. MDN's example session cookie is `Secure; HttpOnly; SameSite=Lax`. `web`
- Strict `SameSite` would make the app look signed out when opened from a link in another app or
  site (WhatsApp, email). Lax still blocks cross-site POSTs, and CSRF tokens cover saves anyway.
  `model` (unverified, recommendation only)

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Server refuses a session after its 03:00 expiry (stored in the session) | `code` | yes |
| Codec max age tightened from 30 days to 25 h as a backstop | `code` | yes |
| `MaxAge` rounded up, never 0 | `code` | yes |
| Session cookie `Secure` on HTTPS requests, `SameSite=Lax` | `code`, `web` | yes |
| CSRF cookie `Secure` on HTTPS requests | `code` | yes |
| One shared "load the session" helper instead of 7 copies of `store.Get` + fallback | `code` | yes (needed so every reader enforces the expiry) |
| `docs/deployment.md` "Known gaps" entry about Secure cookies | `code` | yes (remove it) |
| Sign-out ends the session on the server / end a user's sessions | `web`, `code` | follow-up: already T-023 |
| `__Host-` cookie name prefix on HTTPS | `web` (MDN) | no: the name would differ between HTTP and HTTPS. Not worth it here |

## Decisions for you
1. **Everyone signed in at deploy is signed out once.** Today's cookies carry no stored expiry, and
   some may be up to 30 days old.
   - (a) Treat a session without a stored expiry as ended *(recommended)*. Staff sign in once after
     the deploy, and no old copied cookie keeps working.
   - (b) Accept them until the 24 h backstop. Nobody notices, but a cookie copied yesterday still
     works today.
2. **When cookies are marked Secure.**
   - (a) Per request, from the HTTPS check the CSRF code already does (`r.TLS` or
     `X-Forwarded-Proto: https`) *(recommended)*. Plain HTTP on the shop LAN and `make run` keep
     working. Behind a proxy it depends on `X-Forwarded-Proto`, which `docs/deployment.md` already
     marks Required.
   - (b) A config setting that forces Secure. Easy to forget, and the setting is embedded at build
     time, so one image can't serve both.

## Design
- `config/session.go`
  - `newSessionStore(r *http.Request)` (unexported; `NewSessionStore()` is removed): codecs
    `MaxAge(25 h)`, so no saved session lives past 25 h on the server (24 h, or 25 on the night
    clocks go back). Options: `Path "/"`, `HttpOnly`, `SameSite Lax`,
    `Secure: RequestIsHTTPS(r)`, and `MaxAge: cookieMaxAge(now, SessionExpiry(now))` rounded up,
    minimum 1.
  - `RequestIsHTTPS(r)`: moved from `csrf.go` (`r.TLS != nil` or `X-Forwarded-Proto` `https`) so
    both use one check.
  - `LoadSession(r) *sessions.Session`: gets `"session"`, or a new one when
    decoding fails. When the stored `expires_at` (unix seconds) is missing or not after now, it
    returns a new, empty session in its place. Every reader uses it.
  - `StartSession(session)`: sets `expires_at` = `SessionExpiry(now).Unix()`, using the
    package clock `sessionNow` that tests move. Called before every save: at sign-in, and on the
    signed-out redirect that remembers `next` (otherwise sign-in would find that session ended and
    lose the page).
  - `SessionExpiry` moves to the next *calendar* day's 03:00 rather than adding 24 h, so a
    daylight-saving change can't make it 02:00 or 04:00 (added after review, approved 2026-11-27).
- Callers switched to `LoadSession`: `AuthMiddleware`, `RequirePermissions`,
  `AddPermissionsToContext`, `GetLoginPage`, `HandleLogin`, `LogoutHandler`, `ServeV2`. Sign-out
  keeps working on an ended session (it just clears the cookie).
- `middleware/csrf.go`: two `csrf.Protect` handlers built once, Secure and not, picked per request
  by `RequestIsHTTPS`. The plaintext one keeps `csrf.PlaintextHTTPRequest`.
- No migration, API, permission, audit or UI changes. An ended session already gets 401 JSON or the
  sign-in redirect.

## Steps
1. `config/session.go`: `cookieMaxAge` rounding, `RequestIsHTTPS`, store options, the 25 h codec
   max age. Tests in `config/session_test.go`: rounding (0.4 s left → 1; exactly n s → n); the
   cookie written over HTTPS has `Secure` and `SameSite=Lax`, over plain HTTP no `Secure`, with
   `X-Forwarded-Proto: https` it has `Secure`.
2. `LoadSession`/`StartSession` and the expiry rule. Tests: a session with `expires_at` in the past
   loads empty; one without `expires_at` loads empty; one in the future loads with its values.
   The codec max age itself is not tested: securecookie's clock can't be moved from outside the
   package, and backdating a cookie would mean forging its signed format by hand.
3. Switch all seven callers. Tests in `middleware/auth_test.go`: `AuthMiddleware` with an expired
   session cookie gives 401 for an API call and the redirect for a page. `RequirePermissions` with
   an expired session refuses even though the cookie carries the permission. A valid session still
   passes.
4. CSRF Secure per request. Test: the CSRF cookie set over HTTPS (`X-Forwarded-Proto: https`) has
   `Secure`, and over HTTP it doesn't. The existing CSRF refusal test still passes.
   Also from review: sign-out with an unreadable cookie redirects and clears it instead of a 500
   (`controller/user_test.go`), and the daylight-saving expiry test.
   From the second review: `/user/logout` comes off `AuthMiddleware` (otherwise an ended session
   was sent to sign in with `next=/user/logout` and signed straight out again; this also closes
   T-110), tested through the router (`router/user_test.go`). `StartSession` sets the cookie's
   Max-Age from the same clock reading as the stored end. The signed-out redirect logs a failed
   save.
4b. `RequestIsHTTPS` counts the request as HTTPS when any entry of a comma-separated
   `X-Forwarded-Proto` is `https` (the old CSRF check was this lenient; final review).
4c. CSRF key label `pharmacy/csrf/v1` → `v2`, so existing non-Secure CSRF cookies are replaced at
   once instead of living out their 12 h (final review). Not fixed: a request that straddles 03:00
   by milliseconds can pass `AuthMiddleware` and then be refused 403 by `RequirePermissions`; a
   per-request verdict would need state that a session marker can't carry safely.
5. `docs/deployment.md`: replace the Known-gaps entry with a short note on when cookies are Secure
   and the one-time sign-out at deploy. Update the `CLAUDE.md` `/ws` gotcha line if needed.

## Testing
- `cd backend && go test ./config/ ./adapter/... ./service/`, plus `make check-go-format` and
  `make check-go-lines`.
- Manual: `make run`, sign in over plain HTTP (cookie not Secure, app works), check `Set-Cookie` in
  devtools (`SameSite=Lax`, `Max-Age` until 03:00). Send a request with
  `X-Forwarded-Proto: https` via curl and confirm both cookies come back `Secure`. Then sign in with
  a cookie saved before this change and confirm you're sent to sign in (decision 1a). The expiry
  itself can't be faked in the running app (the cookie is signed), so it's covered by unit tests.
- Not tested: real browser behaviour across midnight (covered by the expiry unit tests).

## Deploy notes
- Everyone signed in is signed out once (decision 1a) and signs in again.
- Behind HTTPS the proxy must send `X-Forwarded-Proto` (already Required). Without it, cookies are
  not Secure, and saves already fail the CSRF check.
- No migrations, no `make assets` needed (backend only).

## Commits
Owner chose logical groups (2026-11-27). Decisions 1a (sign out once) and 2a (Secure per request)
approved with the plan.

1. Session store options, expiry stored in the session, `LoadSession`/`StartSession` (steps 1-2),
   with this plan.
2. Every session reader switched to `LoadSession` (step 3).
3. CSRF cookie Secure per request, and docs (steps 4-5).

## Follow-up cards
- T-153 Sign out by POST with a CSRF check (P2, Security hardening, added): today any site can sign a user out
  with a link to `/user/logout`, and `SameSite=Lax` still sends the cookie on that navigation. Found
  in the second review; needs TopNav to submit a form.

Otherwise none new. Sign-out ending the session on the server is already T-023. I'll add a line to T-023
saying that sign-out leaves a copied cookie valid until 03:00.

## Sources
- [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html): absolute timeout enforced server side; invalidate on the server at sign-out.
- [OWASP ASVS 4.0.3 V3 Session management](https://github.com/OWASP/ASVS/blob/v4.0.3/4.0/en/0x12-V3-Session-management.md): 3.4.1 Secure, 3.4.3 SameSite on session cookies.
- [MDN: Secure cookie configuration](https://developer.mozilla.org/en-US/docs/Web/Security/Practical_implementation_guides/Cookies): `Secure; HttpOnly; SameSite=Lax` session cookie, `__Host-` prefix.
- gorilla/securecookie v1.1.2 `securecookie.go:339`, gorilla/sessions v1.4.0 `store.go:58`, `sessions.go:182`, gorilla/csrf v1.7.3 `options.go:155`: library behaviour the design relies on.
