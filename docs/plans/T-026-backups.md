# T-026 Automated backups & restore

Card: T-026 · Branch: feat/T-026-backups

## Goal
The shop's data is backed up every day without anyone remembering to. Each backup is also copied to a
second place (an external drive or a synced folder), and the admin is warned when backups stop. There
is a written restore procedure that is tested. Today a failed disk on the shop's one machine loses every
sale, stock figure and customer record.

## What I found
- Verified on the card: "nothing in the repo or the compose setup makes backups". There is no backup
  code, no scheduled job, and nothing in `compose.yml` (`code`: grep, `compose.yml`). `docs/deployment.md`
  lists "no automated backups (T-026)" under Known gaps.
- How the shop runs it (from you, 2026-12-06): **a Windows machine with Postgres installed natively,
  the Go binary run directly (no Docker), and little or no internet.** So:
  - backups must work offline;
  - the "copy" goes to a folder path, such as an external drive or a synced folder;
  - `pg_dump` is on Windows, where it usually isn't on `PATH`.
- The server has no background jobs yet. `main.go` starts the HTTP server and the WebSocket hub only
  (`backend/main.go:44-158`) (`code`). Its log goes to `app.log` in the working directory
  (`main.go:50`).
- Settings come from the `.env` embedded at build time (`backend/config/config.go:22`), so changing a
  backup setting means a rebuild until T-028 (runtime configuration) lands (`code`).
- The Administration panel is a slide-over with module cards (Permissions, Users, Categories), behind
  `admin:access` (`frontend/src/next/components/AdminPanel.vue`, `main.go` `/admin/` route) (`code`).
  A Backups module fits there.
- Audit entries go through `appendAudit` in the same transaction (`backend/service/helpers.go:117`).
  `AuditEntry.NoActor` exists for entries with no signed-in user (CLAUDE.md) (`code`).
- `pg_dump` (`web`, PostgreSQL docs):
  - It takes a consistent snapshot and doesn't block other users while it runs, so the shop can keep
    selling during a backup.
  - The custom format (`-Fc`) is compressed and is restored with `pg_restore`.
  - It refuses to dump a server of a newer major version than its own, so the `pg_dump` used must be
    at least the server's version.
- NDPA 2023 (`web`): health data is *sensitive personal data*, and the Act requires appropriate
  security measures (section 39; commentators cite encryption and access control). Backups hold the
  health readings and customer phone numbers, so a copy on a USB drive or in a cloud-synced folder is
  a copy of sensitive data. See decision 2.
- `model` (unverified, checked during implementation): the EnterpriseDB Windows installer puts
  `pg_dump.exe` in `C:\Program Files\PostgreSQL\<major>\bin`, which is not on `PATH` by default.

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Daily compressed backup made by the server itself, also when the machine is off at night | card, `model` | yes |
| Keep backups for N days, never deleting the newest few even if backups have been failing | card, `model` | yes |
| Copy each backup to a configured folder; catch up the copy when the drive is plugged back in | card | yes |
| Check each new backup is readable (`pg_restore --list`) before calling it good | `model` | yes |
| Record every run (time, size, outcome, copy outcome, error) | card (status) | yes |
| Backups panel in Administration: last good backup, last copy, recent runs, "Back up now" | card | yes |
| Warning when the last backup failed or is overdue, visible without opening the panel | card | yes (sidebar marker for admins) |
| Find `pg_dump` on Windows; refuse clearly when it is older than the server | `web`, `model` | yes |
| Written, tested restore procedure for Windows | card | yes |
| Encrypt the copy that leaves the machine (age, password) | `web` (NDPA), owner | yes |
| Restore on another device or straight into Postgres | owner | yes (`age -d … \| pg_restore`, `decrypt-backup`) |
| Share a backup on demand | card | split out: T-160 |
| Hosted: point-in-time recovery, off-site, per-tenant export | card | split out: T-161 |
| Upload to Google Drive / S3 directly | `model` | follow-up, only if the folder copy isn't enough |
| Change backup settings without a rebuild | `code` | T-028 |

## Decisions for you
**Approved 2026-12-06:**
1. Run about 10 minutes after start-up, then once per trading day.
2. Encryption: local backups stay plain `.dump` files on the shop PC; the copy that leaves it is
   encrypted with age (`filippo.io/age` v1.4.0, password mode) using `BACKUP_PASSWORD`. Go goes to
   1.25 for it.
3. Keep 14 days, always the 3 newest.

The options as they were put:
1. **When the daily backup runs.** The shop PC is probably off at night, so a fixed 02:00 job would
   rarely run.
   - **Recommended:** about 10 minutes after the server starts, and then whenever the day (server time)
     has no good backup yet; a failed attempt is retried an hour later. Since the server runs whenever
     the shop is open, this makes one backup each trading day. "Back up now" is always there too.
   - Alternative: a fixed time of day set in config, skipped when the PC is off.
2. **Encryption.** The copy may sit on a USB drive or in a Google Drive folder.
   - **Recommended for this card:** no encryption. The restore stays a plain `pg_restore`, and a lost
     password can't make every backup useless. The Backups panel and the restore doc will say
     plainly that the copy holds customer and health data, and advise an encrypted drive (BitLocker To
     Go on Windows) or a folder only the owner can open. Encryption becomes a follow-up card (P1), with
     a password kept outside the machine.
   - Alternative: encrypt every backup now with a password set in config. That adds a
     `restore`/`decrypt` command to the binary, and a lost password means no backups.
3. **How many days to keep.** I recommend 14 days of daily backups, always keeping at least the 3
   newest. On a small shop database (tens of MB compressed) that is well under 1 GB. It is configurable.

## Design
**Config** (embedded `.env`, like every other setting; all optional):
- `BACKUP_DIR`: where backups are written. Default: a `backups` folder beside the executable.
- `BACKUP_COPY_DIR`: the second place. Empty means no copy, and the panel says so.
- `BACKUP_PASSWORD`: the password the copy is encrypted with. A copy folder without a password makes
  no copy, and the panel warns about it.
- `BACKUP_KEEP_DAYS`: default 14.
- `PG_BIN_DIR`: the folder holding `pg_dump`/`pg_restore`. If unset, use `PATH`; then, on Windows, the
  highest `C:\Program Files\PostgreSQL\<n>\bin`.
- `BACKUP_ENABLED`: default true. Tests and dev can turn it off.

**Making a backup** (`service/backups.go`, one at a time behind a mutex; a second request while one
runs gets 409 `code: "backup_running"`):
1. Insert a `backup_run` row (`running`, trigger `scheduled`/`manual`, who asked).
2. Run `pg_dump -Fc` with the database settings from config (password through `PGPASSWORD` in the
   child's environment only, never on the command line) into `<BACKUP_DIR>/pharmacy-<YYYYMMDD-HHMMSS>.dump.partial`.
   A time limit stops a hung dump.
3. Check it: `pg_restore --list` must read the file. Then rename it to `.dump`, so a half-written
   file never looks like a backup.
4. Copy it to `BACKUP_COPY_DIR`, encrypted with age in password mode as it is written
   (`pharmacy-<…>.dump.age`, written to `.partial` then renamed). The copy is checked by decrypting it
   and passing it to `pg_restore --list`. Also copy any recent backup the copy folder is missing, so an
   unplugged drive catches up when plugged back in.
5. Retention in both folders: delete `pharmacy-*.dump` / `pharmacy-*.dump.age` files older than `BACKUP_KEEP_DAYS`, but never
   the 3 newest, and only after the new backup succeeded. Other files are never touched.
6. Update the row: `ok` or `failed`, size, file name, copy outcome (`copied` / `no_copy_dir` /
   `copy_failed` + message), error text in plain words (e.g. "pg_dump 16 can't back up a Postgres 18
   server: install the PostgreSQL 18 tools"), finished time.
- A run that never finished (the server stopped mid-backup) is marked failed at the next start.

**Schedule:** a goroutine started from `main.go`. It checks every 10 minutes and starts a backup when
the server has been up for 10 minutes, today has no `ok` run, and no attempt has been made in the last
hour.

**Data model:** migration `000054_backup_runs`:
- table `backup_run`: id, trigger, requested_by (nullable user), started_at, finished_at, status,
  file_name, size_bytes, copy_status, copy_error, error.
- index on `started_at`.
- Down drops the table.

**API** (under `/admin/api`, so behind `admin:access` like the rest of Administration):
- `GET /admin/api/backups`: the status summary (last ok run, last copy, overdue/failed flags, folders
  in use, `pg_dump` found and its version) and the last 20 runs.
- `POST /admin/api/backups`: "Back up now". Needs CSRF, runs synchronously (a few seconds), returns
  the run. Writes an audit entry (`backup`/`run_requested`).
- `GET /api/backup-status` (any signed-in user with `admin:access`, else 403): `{warning: bool,
  message}` for the sidebar marker. It is polled with the existing `usePolledCounts`.

**Permissions:** no new key. Everything sits behind `admin:access`, like the rest of Administration.

**UI:**
- A **Backups** module card in Administration. It shows: the last good backup (time, size, how long
  ago); where it was written and where it was copied; a red or amber notice when the last run failed,
  the copy failed, there is no copy folder, or there has been no good backup for 2 days; a list of
  recent runs; and a **Back up now** button. It also carries a short note on what the backups contain
  and how to keep the copy safe.
- A warning dot on the sidebar's Administration entry, shown to users with `admin:access` while there
  is a warning.

**Decrypting:** `pharmacy decrypt-backup <file.dump.age>` writes the plain dump to stdout, asking
for the password (or reading `BACKUP_PASSWORD` from the built-in config). The standard `age -d` tool
does the same, so a restore never depends on this binary.

**Restore:** `docs/backups.md` covers three cases: on the same PC, on another device, and straight
into a new database (`age -d <file> | pg_restore --no-owner -d <db>`). It gives the Windows restore steps (stop the server, `createdb`,
`pg_restore --clean --if-exists --no-owner -d <db> <file>`, start the server), plus how to check a
backup by restoring it into a scratch database. The steps are tested by an integration test (below).

## Changes during implementation
- The warning endpoint is `GET /admin/api/backups/warning`, not `/api/backup-status`: it then sits
  behind `admin:access` with the rest of Administration and needs no permission check of its own.
- `pg_dump` creates its file readable by every user on the machine; the backup is made owner-only
  (0600) before it is kept, since it holds health data.
- Under `go run` the executable lives in a temporary folder, so backups then go to `backups/` in the
  working folder (`backend/backups/`, git-ignored) instead of beside the executable.
- Taking age v1.4.0 raised `golang.org/x/crypto` (0.40 → 0.55), `x/term` and `x/text` (Go's minimum
  version selection), and added `filippo.io/hpke` as an indirect dependency.
- `.env` parsing (godotenv) turns `\n`/`\t` inside double quotes into a line break and a tab, so
  `docs/backups.md` says to write Windows paths unquoted or in single quotes; checked with the real
  parser.
- The official `age` CLI (v1.4.0, built from source) decrypts a copy the server made, so restoring
  never depends on this program.

**Code review (`/code-review high`), all ten findings fixed:**
- Backups and copies are read back **whole** (`pg_restore --file <devnull>`), not with `--list`,
  which reads only the table of contents: checked by hand that `--list` passes a truncated dump and
  one with bytes zeroed in the middle, and the full read fails both. The copy is `fsync`ed before it
  is renamed, so a drive pulled out at once holds the whole file.
- **Back up now** answers 202 at once and the backup runs in the background (the panel polls), so
  a long catch-up can't meet a reverse proxy's 60-second timeout and look like a failure.
- `pg_dump`'s error text is made valid UTF-8 and cut on a character boundary (Windows stderr can be
  in a code page, which Postgres would refuse), and an outcome that can't be saved is saved as a
  plain failure, so no run stays "running".
- Catch-up carries on past an older backup that can't be copied; today's copy still counts, the
  failure is noted on the run (amber warning), and the copy folder is still pruned.
- An old `pg_dump` on `PATH` no longer hides a newer PostgreSQL install: every candidate is tried,
  newest install after PATH, and the first new enough for the server is used.
- `decrypt-backup` asks for a password when the built-in one doesn't open a copy (a copy from before
  the password changed).
- The Docker image gets `postgresql18-client` and a `/backups` folder the app user can write.
- RunNow reads its own run by id; the restore integration test skips when no new-enough tools are
  found (fails in CI, where `PG_BIN_DIR` is set); the controller reuses `respondServiceError`.

**Second review (`/code-review`, after committing), all seven fixed:**
- A backup of 2 GB or more was recorded as failed: `NULLIF($4, 0)` typed the size as int4. Now
  `$4::bigint`, with an integration test that fails without the cast.
- In Docker, backups lived in the container and were lost on rebuild: `compose.yml` now keeps
  `/backups` in a `backups` volume.
- A restored database showed the backup it came from as failed (the dump held its own run as
  "running"): dumps now leave out `backup_run`'s data.
- The overdue error showed red for the first minutes after a long weekend: it is amber until the
  first scheduled attempt has had its chance.
- A double click on Back up now could show "already being made": the button stays busy until the
  status reloads.
- The Docker image ran on UTC: it gets `tzdata`, and compose sets `TZ: Africa/Lagos`.
- pg_restore's version is checked too (at least pg_dump's), since it reads every backup back.

**Third review (`/code-review`), all nine fixed:**
- compose's `postgres:latest` is now 19, which the image's pg_dump 18 can't back up: compose pins
  `postgres:18` (what T-159 asked for).
- A clock set back after backups dated ahead would stop backups silently: such dates count as
  stale, and the panel says to check the clock.
- The overdue error ignored a backup in progress, and a run cut short by a shutdown was red at every
  start: both are amber while the next backup is on its way.
- `BACKUP_KEEP_DAYS` below 1 falls back to 14 (it would have pruned everything but 3 at once).
- The Copy card said "Up to date" when older backups weren't copied: it says "Partly copied".
- The panel's tool check ran pg_dump/pg_restore on every 2-second poll: kept a minute.
- The half-written dump was readable by others: it is created 0600 before pg_dump writes, and the
  image's `/backups` is 0700.
- `go run` with `GOTMPDIR` set put backups in the build folder: `/go-build` paths are recognised.

**Fourth review (`/code-review`, on the open PR), all seven fixed:**
- After a clock that was ahead is corrected, `max(started_at)` kept the run dated ahead as the
  last attempt, so a backup would start every 10 minutes until the clock caught up: runs dated
  after now are now left out of the schedule's times (in SQL), with a test.
- A run cut short by a restart held the next backup up for an hour (the retry delay): attempts
  from before the server started don't count.
- A failure after today's good backup stayed red all day, though today is backed up: amber.
- "The last backup failed" stayed red while Back up now was fixing it: amber while a backup runs
  or is about to start.
- A cancelled panel request could cache a false tools error for a minute: the check runs on its own
  context.
- The Copy card said "Behind" when no password was set: it says so.
- The What's New demo server would back up the demo database into the dev backups folder: its
  command sets `BACKUP_ENABLED=false`.

**Fifth review (`/code-review`), all eight fixed by simplifying instead of patching again.** Most
findings came from mixing the server's clock with the database's, and from deciding the retry
delay and "starting up" from stored runs:
- Runs are stamped with the server's clock, and every query takes the server's now. Runs dated
  after it are left out of the last good and latest finished run, and the list is ordered by id,
  so runs dated ahead can't hide today's failure or crowd the list.
- The retry delay and "starting up" come from what this server tried (in memory), so runs from
  before a restart or under another clock can't make it retry every 10 minutes. "Starting up" ends
  when the first attempt finishes, rather than promising a backup that has already failed.
- A red "today's backup wasn't copied" beats "today's earlier backup is fine" after a later
  failure.
- The clock notice comes after failures, and only while today has no good backup and none is on
  its way, so it can't hide a real failure or nag every morning after the clock is fixed.
- A tools check cut off by its timeout isn't cached, and the Copy card says "Not copied yet"
  when the folder was set after the last backup.


0. Raise Go to 1.25 (`go.mod`, Dockerfile) and add `filippo.io/age` v1.4.0. Test: `make check`.
1. Migration `000054_backup_runs` (up/down) and the repository functions for `backup_run`. Test:
   migrations test (up, down, up).
2. Finding `pg_dump`/`pg_restore` and checking their version against the server. Unit tests with a
   fake bin folder and fake `PATH`.
3. The backup service: dump, check, rename, copy, catch-up copy, retention and the run record. Unit
   tests with a fake command runner (failed dump, failed check, unplugged copy folder, retention
   keeping the 3 newest, never touching other files).
4. Integration test (`PHARMACY_TEST_DSN`): back up a test database with the real `pg_dump`, then
   restore both the plain backup and the encrypted copy (decrypted and piped into `pg_restore`) into
   new databases, and compare the row counts of every table.
4b. `decrypt-backup` subcommand. Test: round trip through the subcommand.
5. Scheduler goroutine and its startup in `main.go` (marks unfinished runs failed). Unit test of the
   "should a backup run now" rule.
6. Controller and routes, with the audit entry on "Back up now" and 409 while one runs. Router tests:
   403 without `admin:access`, 409 when busy.
7. Backups module in Administration and the sidebar marker. Manual check in the running app.
8. `docs/backups.md` (setup, the copy folder, restore, what's in a backup and how to keep it safe),
   plus updates to `docs/deployment.md` and CLAUDE.md.
9. CI: install the PostgreSQL 18 client tools in the Go job so step 4 runs there.

## Testing
- Unit tests for steps 2, 3, 5 and 6, and the integration test in step 4, which runs locally with
  `PHARMACY_TEST_DSN` and in CI.
- Manual checks:
  - **Back up now** in the running app.
  - Point the copy folder at a missing path: the warning appears; then create the folder: the next run
    catches up the copy.
  - Restore a backup into a scratch database following `docs/backups.md` word for word.
- Not tested here: the Windows machine itself (path detection is unit-tested with fake folders). The
  first real check is on the shop PC: see Deploy notes.

## Deploy notes
- Run migration `000054`.
- On the shop PC, before building:
  - In `backend/config/.env`, set `BACKUP_COPY_DIR` (e.g. `E:\PharmacyBackups`) and, if needed,
    `PG_BIN_DIR` (e.g. `C:\Program Files\PostgreSQL\18\bin`).
  - Rebuild with `make assets`.
- After starting:
  - Open Administration → Backups, press **Back up now** and check it says OK and copied.
  - Do the "check a backup" restore from `docs/backups.md` once.

## Commits
Logical groups, all confirmed together in one message after implementation and review, along with the
push and the PR:
0. Go 1.25 and the age dependency
1. Migration and repository
2. Backup service, tool finding, scheduler, with tests
3. API and admin UI
4. Docs, CI and this plan

## Follow-up cards
- Upload backups straight to cloud storage (Google Drive / S3) when the shop has internet (P2,
  Reliability & operations).

## Sources
- https://github.com/FiloSottile/age: age v1.4.0 (2026-12-01), BSD-3, passphrase mode (`-p`),
  pre-built Windows/macOS/Linux binaries and `winget install --id FiloSottile.age`; the Go module needs
  Go 1.25 from v1.3.2.
- https://www.postgresql.org/docs/current/backup-dump.html: pg_dump takes a consistent snapshot without
  blocking other users; the custom format is compressed and restored with pg_restore.
- https://www.postgresql.org/docs/current/app-pgdump.html: pg_dump refuses servers of a newer major
  version; parallel dumps need the directory format.
- https://fpf.org/blog/nigerias-new-data-protection-act-explained/ and
  https://kpmg.com/ng/en/home/insights/2023/09/the-nigeria-data-protection-act--2023.html: health data
  is sensitive personal data under the NDPA 2023, and controllers must apply security measures such as
  encryption and access control.
