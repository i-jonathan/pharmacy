# T-023 Re-check permissions on each request

Card: T-023 · Branch: feat/T-023-recheck-permissions

## Goal

When an admin takes a permission away, changes someone's role or resets their password, it
applies on that person's next request, not at their next sign-in or at 03:00. Signing out
actually ends the session on the server, so a copy of the cookie stops working. When a session
ends, every screen says "You've been signed out" with a way to sign in again, and what's on
the screen stays there. Today screens show "Server error (401)" or "Failed to load data" instead.

## What I found

- Verified on the card (`code`):
  - Permissions are stored in the cookie at sign-in (`controller/user.go:63-75`) and read back
    from it by `RequirePermissions` (`middleware/auth.go:65`) and `AddPermissionsToContext`
    (`middleware/auth.go:111`). `service.HasPermission` and the controllers read the copy placed
    in the request context (`service/helpers.go:16`, `controller/app.go:53`,
    `controller/dashboard.go:66`, `controller/stock_taking.go:121`).
  - Sign-out only deletes the cookie (`controller/user.go:87-102`). The server keeps no session
    state, so a copied cookie works until its `expires_at` (`config/session.go`, 03:00).
  - Only Stock Adjustments shows the server's message on a 401. Eight places put together their own
    "Server error (${status})" or "Failed to load data" (`views/ProductList.vue:495`,
    `HeldSales.vue:295`, `ReceiveItems.vue:554`, `components/admin/UsersManager.vue:212`, …).
    `StockTakingDashboard.vue:669` is the only screen that checks for 401 itself.
- The cookie also holds the role name and user name, which `controller/app.go:27-28` passes to
  the page. After a role change the page would show the old role name, so these come from the
  same fresh lookup as the permissions (`code`).
- The permissions the app uses to show or hide buttons are written into the page when it loads
  (`window.__PERMISSIONS__`, `template/next-dashboard.html:20`, `App.vue:52`). After a change,
  buttons may show or hide wrongly until the page is reloaded. The server is what enforces
  permissions, so this only affects what's displayed (`code`).
- Admin changes that affect access: `UpdateUserRole`, `AssignPermissionToRole`,
  `RemovePermissionFromRole`, `DeletePermission` and `ResetUserPassword` (`service/admin.go`,
  `router/admin.go:19-28`). None of them is audited today (T-035 covers that). There is no way to
  deactivate a user (T-064) (`code`).
- The `users` table has no column for sessions (`db/migrations/000001`, `000022`) (`code`).
- 61 `fetch` calls in 23 files. `lib/csrf.js` `csrfFetch` wraps `fetch` only for saves. All of
  them go through `window.fetch`, so one wrapper installed when the app starts sees every
  response (`code`).
- The badge counts are polled every 60 s by `composables/usePolledCounts.js:36`, which ignores
  failures (`code`).
- `/ws` checks the session only when the socket opens (`router/websocket.go:16`). An open socket
  stays open until 03:00 (`code`).
- `/user/logout` is a GET with no CSRF check. That is T-153 (Up Next). Once sign-out ends the
  session on the server, a forged sign-out link could sign a user out on every device, not just
  the one that opens it (`code`).
- OWASP: logout must end the session on the server (ASVS 3.3.1), and after a password change
  the app should offer to end the user's other sessions (ASVS 3.3.3) (`web`).

## Making it complete

| Gap | Source | In scope? |
|---|---|---|
| Permissions, role name and user name read fresh (cached in memory, cleared on admin changes, 60 s expiry as a backstop) | `code` | yes |
| A session ends on the server: sign-out, an admin's "Sign out everywhere" for a user, and a password reset | `code`, `web` ASVS 3.3.1/3.3.3 | yes |
| One app-wide "You've been signed out" notice; badge polling pauses while it shows | `code` | yes |
| The notice's "Continue" button also reloads `window.__PERMISSIONS__` | `code` | yes (small) |
| The 403 message stops saying "sign in again" (a new permission now works straight away) | `code` | yes |
| Close open `/ws` sockets when that user's sessions end | `code` | follow-up |
| Audit role changes, permission changes and password resets | `code` | follow-up (T-035 already covers this) |
| Deactivate a user (would also end their sessions) | `code` | follow-up (T-064 exists; add a note to it) |
| Sign-out by POST with CSRF | `code` | follow-up (T-153 exists; add a note that this ticket raises its priority) |

## Revision after review (approved 2026-11-29)

The review found that the per-user counter made sign-out end a user's sessions on **every**
device: shared till logins would sign each other out, and a forged GET to `/user/logout` (T-153)
would now hit every device instead of one. The owner chose per-device sessions instead:

- Migration 53 is `000053_user_sessions` (never pushed; rewritten in place): a `user_session`
  table, one row per sign-in (`user_id`, `expires_at` = the cookie's 03:00, `ended_at`), with the
  row id in the signed cookie (`session_id`). There is no `users.session_version`.
- `middleware.Auth` checks the row is open, unexpired and belongs to the cookie's user, in the
  same cached read as the permissions (cached per session for up to a minute).
- Sign-out ends its own row only. A password reset and "Sign out everywhere" end all the user's
  rows. Rows a week past their end are deleted at a later sign-in.
- **Deploy signs everyone out once**: a cookie without a `session_id` has no server-side session.
  The new signed-out notice keeps their screen.
- Also from the review: `GET /api/me` (user + permissions) so Continue reloads the page when a
  different person signed in; Stock Taking reopens its socket after Continue; Product List uses the
  shared permissions; a 401 to a request sent before the last sign-in no longer reopens the notice;
  sign-in starts from an empty session.

The sections below are the plan as first approved; where they mention `session_version`, the
revision above replaces it.

## Decisions for you

1. **How sign-out ends sessions on the server.** (Superseded: per-device sessions, see above.)
   - **(Recommended) A per-user session counter.** `users.session_version` is copied into the
     cookie at sign-in. Signing out, an admin's "sign out everywhere" and a password reset all
     add 1 to it, and a cookie with an older number counts as signed out. This is one column,
     and the check is part of the cached lookup, so it costs nothing extra. The catch: signing
     out on one device signs that user out on all their devices. Staff mostly use one till
     each, so I think that's fine, and arguably safer.
   - A `user_session` table with one row per sign-in, so each device signs out separately and
     you could later show a list of active sessions. It means more code, plus a row written at
     every sign-in and cleaned up after 03:00.
2. **Where "Sign in again" opens.** (Recommended) A new tab: the till and any half-filled form
   stay as they are, the user signs in in the new tab, comes back and presses "Continue", and
   their next save works. The alternative is to go to sign-in in the same tab, which loses
   whatever hasn't been saved.
3. **Keep this as one card or split it.** (Recommended) One card and one PR. Without the shared
   notice, someone whose session the server ends would see "Server error (401)" on most screens,
   so the two halves belong together.

## Design

**Migration `000053_user_session_version`**: `ALTER TABLE users ADD COLUMN session_version
integer NOT NULL DEFAULT 0`. Down: drop the column. Cookies issued before the deploy have no
version, which reads as 0 and matches the default, so nobody has to sign in again.

**Repository**: `FetchUserAccess(ctx, userID) (types.UserAccess, error)` returns username, role
name, session version and permission keys in one query, modelled on `fetchUserByNameQuery`.
`BumpSessionVersion(ctx, userID) (int, error)`. `fetchUserByNameQuery` also returns
`session_version` so sign-in can store it.

**Service: `AccessService`** (`service/access.go`, interface in `interfaces.go`):
- `Access(ctx, userID) (types.UserAccess, error)` keeps results in memory under a mutex, keyed
  by user, for up to 60 s (the clock is injectable for tests). It returns `ErrUserGone` when the
  user no longer exists.
- `Forget(userID)` and `ForgetAll()`.
- `EndSessions(ctx, userID)` adds 1 to the version, then forgets that user.
- One instance is made in `main.go` and shared by the middleware, the user controller (sign-in
  and sign-out) and `AdminService`. This works because the app runs as one process. If it ever
  runs as several, only the 60 s expiry would apply to admin changes; I'll note that in
  `docs/deployment.md`.

**Admin changes**: `UpdateUserRole` and `ResetUserPassword` call `Forget(user)`, and a password
reset also calls `EndSessions`. `Assign/RemovePermissionToRole` and `DeletePermission` call
`ForgetAll()`. A new route, `POST /admin/api/users/{id}/sign-out`, calls `EndSessions` and
writes an audit entry (`user`/`signed_out_everywhere`, target user id). The Users manager gets
a "Sign out everywhere" action behind the shared confirm dialog. Admin routes are already gated
by `admin:access`.

**Middleware**: `AuthMiddleware` becomes `Auth(access AccessService)`. After the cookie checks,
it loads the user's access. If the user is gone or the cookie's version is older, it answers
exactly as for a signed-out request (401 JSON for API calls, redirect to sign-in for page loads).
If the lookup fails because the database is down, it answers 503 and does not treat the user
as signed out. Otherwise it puts the user id, the permissions (under the existing
`PermissionsSessionKey` context key) and the names into the request context.
`RequirePermissions` reads the context instead of the cookie. `AddPermissionsToContext` is
removed, along with its uses in `main.go` and the routers. `controller/app.go` reads the names
from the context.

**Sign-in**: stores `user_id` and `session_version` only. Permissions, role and user name are
no longer written to the cookie. **Sign-out**: when the cookie names a user, it calls
`EndSessions` and then clears the cookie as today. If that fails, it still clears the cookie.

**403 message**: "You don't have permission to do this. Ask an admin if you need it."

**Frontend**:
- `lib/session.js`: a reactive `signedOut` flag, plus `installSessionWatch()`. Called once in
  the `next` entry, it wraps `window.fetch`: a same-origin response with status 401 sets
  `signedOut`.
- `components/SignedOutNotice.vue`, rendered once in `App.vue`: a dialog that can't be dismissed
  without signing back in. It reads "You've been signed out. Sign in again to carry on; what's
  on this screen is kept." It has "Sign in" (opens `/user/login` in a new tab) and "Continue"
  (calls `/api/permissions/me`; a 200 clears the flag and replaces the injected permissions, a
  401 says "Still signed out").
- `usePolledCounts.refresh` skips while `signedOut` is true.
- `StockTakingDashboard.vue` keeps its own reconnect logic. The shared notice covers its other
  calls.

## Steps

1. Migration 53 plus the repository's `FetchUserAccess`, `BumpSessionVersion` and the version on
   `fetchUserByNameQuery`. Test: `repository` integration test (`PHARMACY_TEST_DSN`).
2. `AccessService` with its cache. Unit tests: caches within 60 s, reloads after, `Forget` and
   `ForgetAll` force a reload, `EndSessions` bumps and forgets, a user who no longer exists
   comes back as `ErrUserGone`.
3. Middleware `Auth(access)` and `RequirePermissions` reading from the context; remove
   `AddPermissionsToContext`; wire it in `main.go` and the routers. Tests (`httptest`): a
   permission removed between two requests gives 403 on the second; an old version gives 401
   JSON or a redirect for a page load; a deleted user gives 401; a failed lookup gives 503; a
   cookie from before the deploy, with no version, still works.
4. Sign-in stores the version and sign-out bumps it. Test: a cookie copied before sign-out gets
   401 afterwards.
5. Admin service calls `Forget`/`ForgetAll`/`EndSessions`; add the `sign-out` route and its
   audit entry. Unit tests with the existing mocks, plus an integration test for the audit
   entry.
6. Frontend: `lib/session.js`, `SignedOutNotice.vue`, pausing the polls, and the Users manager
   action. `make assets` (and `make tailwind` if the notice uses new classes). Manual test in
   the browser.
7. Docs: `CLAUDE.md` gotchas (sessions and permissions), `docs/deployment.md` (one process), and
   the feature doc if one exists for users/permissions.

## Testing

- Unit tests: `go test ./service/ ./adapter/... ./config/`.
- Integration tests: `PHARMACY_TEST_DSN=… go test ./...` (migration, access query, audit entry).
- Manual, two browsers: cashier A signed in on the POS; as admin, remove a permission from
  Cashier, and A's next action is refused with no re-sign-in. Give it back and it works
  straight away. Reset A's password, and A's next action shows the notice with the cart still
  there. Sign in in the new tab, press Continue and the sale completes. Copy A's cookie, sign A
  out, and the copy gets 401 (checked with curl). Badge polling stops while the notice shows
  (Network tab).
- Not tested: `/ws` sockets staying open after sign-out (a follow-up), and running several
  server processes (not how it's deployed).

## Deploy notes

- Run migration 53. Everyone signs in once (see the revision above).
- `make assets`, then rebuild and restart.

## Commits

Logical groups, asked once after implementation and review (owner's standing preference):
migration + repository; access service + middleware + sign-in/out; admin changes + route;
frontend; docs.

## Follow-up cards

- T-154 "Close live stock-taking sockets when a session ends" (P2, Permissions & audit): an
  open `/ws` keeps working after sign-out until 03:00. Added.
- Note on T-153: sign-out now also ends that device's session on the server (one device only,
  after the revision). Added.
- T-155 "Notice when another person signs in on a shared till" (P1): pre-existing, found in the
  third review. Added.
- Note on T-064: deactivation should end all the user's sessions (`EndUserSessionsTx`). Added.

## Sources

- [OWASP ASVS 4.0.3 V3 Session management](https://github.com/OWASP/ASVS/blob/v4.0.3/4.0/en/0x12-V3-Session-management.md):
  3.3.1 logout invalidates the session; 3.3.3 option to end other sessions after a password change.
- [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html):
  server-side invalidation on logout (not read in full here).
- [OWASP code review: session management](https://wiki.owasp.org/index.php/Codereview-Session-Management):
  logout must invalidate the session on the server, not just in the browser.
