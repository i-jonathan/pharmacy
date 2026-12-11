# T-153 Sign out by POST with a CSRF check

Card: T-153 · Branch: fix/T-153-sign-out-post

## Goal
Only the app itself can sign a user out. Today any link or page can, because `/user/logout`
answers a plain GET, and following it ends that device's session (unsaved till work is lost).

## What I found
- `/user/logout` takes any method and is not behind the CSRF check for GET (safe methods pass) —
  `code` (`router/user.go:21`, `controller/user.go` `LogoutHandler`)
- The only caller is the menu's Sign out (`TopNav.vue` `completeLogout`, `window.location.assign`)
  — `code`
- The POS asks first when a sale is open (`pharmacy:logout-request`), then calls `completeLogout` —
  `code`
- The CSRF middleware already checks every POST in the stack, and `csrfFetch` sends the token —
  `code`

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| `POST /user/logout` only, checked by the CSRF middleware | card | yes |
| A GET to `/user/logout` (old bookmark, stale tab) signs nothing out and goes to `/app/` | `model` | yes |
| Sign out sends the POST with `csrfFetch`, then opens the sign-in page; if it fails, it says so and stays | card | yes |

## Decisions for you
None needed.

## Design
- Route `POST /logout` to `LogoutHandler`; `GET /logout` redirects to `/app/` (which sends a
  signed-out browser to sign in).
- `TopNav.vue`: `completeLogout` posts with `csrfFetch`, then `location.assign("/user/login")`.
- No migration, no permission change.

## Steps
1. Router and handler; router tests: POST without a token is 403 and keeps the session, POST with
   one ends it, GET redirects and ends nothing.
2. TopNav change; build.
3. Docs: CLAUDE.md line, the sign-in feature doc if one covers sign-out.

## Testing
Router tests above; curl against a local server.

## Changes while building
- The app's sign-out (it asks for JSON) gets 204 instead of a redirect, so the menu learns whether
  sign-out itself worked, not whether the sign-in page loaded afterwards. Other callers still get
  the redirect to sign in.
- Before the till holds or empties an open sale for sign-out, the menu checks the server answers;
  if not, it says so and leaves the sale alone. The saved till is cleared only after sign-out.
- The menu's error clears when the menu closes.
- README and the deployment doc's known gaps no longer describe sign-out as a GET link. The
  known-gaps sentence about a cookie copy working until 03:00 was also out of date (T-023 ends the
  session on the server) and is gone.

## Deploy notes
None beyond a normal deploy.

## Commits
Same style as T-031 (logical groups, committed freely); plan approved 2026-12-11 ("Do 1 and 3").

## Follow-up cards
None.

## Sources
- OWASP CSRF Prevention Cheat Sheet (state-changing GETs): https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html
