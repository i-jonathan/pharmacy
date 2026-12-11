# T-150 Login rate limiting and lockout

Card: T-150 · Branch: feat/T-150-login-lockout

## Goal
Guessing passwords stops working: after a few wrong passwords for a user, sign-in for that user
pauses, and a flood of failures from one address pauses that address. Each lockout is audited.

## What I found
- Sign-in checks the password with Argon2id and has no limit or delay — `code`
  (`service/user.go` `AuthenticateUser`)
- An unknown username answers at once, a known one after hashing, so timing shows which usernames
  exist — `code`
- Behind a proxy the app sees only the proxy's address; it doesn't read `X-Forwarded-For` today —
  `code` (`docs/deployment.md`)
- Usernames will repeat across pharmacies once hosted (T-029, T-170); there is no pharmacy id yet
  — `code`, card

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Count failures per username (lower-cased) in the database, so a restart doesn't reset them | card | yes |
| Lock that username after N failures in a window; a clear message with the minutes left | card | yes |
| Pause an address after M failures in the window (decision 2) | card | yes |
| Audit each lockout (`user`/`locked_out`) and each admin unlock | card | yes |
| Admin can unlock a user early from Users | `model` | yes |
| Same time for unknown and known usernames (hash a dummy) | `code` | yes |
| Count per (pharmacy, username) once pharmacies exist | card | T-170 adds the column |

## Decisions for you
1. **Limits.** I recommend 5 wrong passwords for one username in 15 minutes locks it for 15
   minutes, and 30 from one address in 15 minutes pauses that address for 15 minutes.
2. **Address behind a proxy.** To tell clients apart behind nginx, the app has to trust the
   proxy's `X-Forwarded-For`. I recommend a new setting, `TRUST_PROXY_HEADERS` (off by default),
   that makes it read the address the proxy added; with it off, only the username lock applies
   behind a proxy, so one shop's tills never lock each other out.

## Design
- Migration 000056 (or next free): `login_failure(id, username, client_addr, failed_at)` with
  indexes; rows older than a day are removed on each sign-in.
- `service/login_limit.go`: check before the password, record after a failure, clear the
  username's failures on success.
- 429 `code: "locked_out"` with `retry_after_seconds`; the sign-in page shows "Too many attempts.
  Try again in N minutes."
- Users page: an Unlock button for an admin when a user is locked.

## Steps
1. Migration, repository, service with a fake clock; tests for each limit and the reset.
2. Dummy hash for unknown users; timing-neutral test (same code path, not a stopwatch).
3. Controller and sign-in page message; router tests.
4. Unlock endpoint and button; audit; tests.
5. Setting and deployment docs.

## Testing
Unit and integration tests; sign-in tried with curl against a local server.

## Changes while building
- Decisions taken as recommended (approved 2026-12-11, "Do 1 and 3"): 5 per username and 30 per
  address in 15 minutes, 15-minute lock; `TRUST_PROXY_HEADERS` off by default.
- Locks live in their own table (`login_lock`, keyed `user:<name>` or `addr:<address>`), so a lock
  lasts its full 15 minutes; the failures that led to it are cleared when it is set.
- The wrong password that reaches a limit already gets the 429, not a last 401.
- With `TRUST_PROXY_HEADERS` off, the address is the connection's whatever headers it carries; only
  a same-machine or private-network proxy (loopback or private connection with `X-Forwarded-For`
  or `X-Real-IP`) counts as no known address. With it on, the last `X-Forwarded-For` entry is used (`config.ClientAddr`).
  (Review: skipping the limit for any request with those headers let a client turn it off.)
- Attempts on the same username or address take turns in the server (a keyed mutex), so parallel
  guesses stop at the limit (review). A first try recorded each attempt before checking the
  password under database advisory locks; the second review found that let a right password be
  the one that paused an address, left a failure behind on a 500, and could deadlock on hash
  collisions, so only wrong passwords are recorded now. The wrong password that reaches a limit is
  audited and answered 429.
- With `TRUST_PROXY_HEADERS` off, a proxy on a private address (Docker's bridge) is treated like a
  same-machine proxy, so tills behind it don't share one address count (second review).
- Unlock on a user who isn't locked still forgets their wrong passwords before answering 409.
- Address pauses are listed on the Users page with **Lift pause** (`GET`/`DELETE
  /admin/api/sign-in-pauses`), and Unlock on a user who isn't locked is a 409 that points there
  (review: a shared address could pause everyone with no way to see or end it).
- The unknown-user hash is a fixed Argon2id hash in the code, so it can't fail at run time.
- A lock is audited against every user whose name matches in any case. Address pauses are logged,
  not audited, as they belong to no user.
- A database error during sign-in is now 500 "Unable to sign in right now" instead of the
  wrong-password message, and doesn't count as a failure.

## Deploy notes
Migration; new optional setting `TRUST_PROXY_HEADERS`.

## Commits
Same style as T-031 (logical groups, committed freely).

## Follow-up cards
None.

## Sources
- OWASP Authentication Cheat Sheet (login throttling): https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html
- OWASP Credential Stuffing Prevention: https://cheatsheetseries.owasp.org/cheatsheets/Credential_Stuffing_Prevention_Cheat_Sheet.html
