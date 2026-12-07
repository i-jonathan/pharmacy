# Backups

The server backs up the shop's database by itself, once a day, and copies each backup, encrypted,
to a second place (an external drive or a synced folder). This page is for whoever looks after the
shop's computer: how to set it up, how to tell it is working, and how to get the data back.

## What happens every day

- **When:** about 10 minutes after the server starts, and from then on whenever the day has no good
  backup yet. A shop computer that is switched off at night still gets one backup each day it is
  used. A failed attempt is tried again an hour later. **Back up now** in Administration → Backups
  makes one at any time.
- **The backup:** `pg_dump` writes a compressed copy of the whole database to the backup folder as
  `pharmacy-<date>-<time>.dump`. The server reads the whole file back with `pg_restore` before
  calling it good, so a half-written or damaged file is never counted as a backup. The shop can keep
  selling while it runs.
- **Back up now** starts a backup and returns at once; the panel shows it running and updates when
  it is done.
- **The copy:** the backup is then encrypted with the backup password and written to the copy folder
  as `pharmacy-<date>-<time>.dump.age`, flushed to the drive, then decrypted and read back whole,
  so a copy damaged on the way is caught on the day, not on the day it is needed. If the copy
  folder isn't there (the drive is unplugged), the backup is still made, Backups shows a red
  warning, and the next backup also copies every one the drive missed. An older backup that can't
  be copied doesn't stop the others: the run says *Copied, but older backups not copied: …*.
- **Checks on the tools:** `pg_dump` must be at least the database server's version, and
  `pg_restore` at least `pg_dump`'s (it reads every backup back).
- **A shop opening after a few days closed** sees an amber "last good backup is N days old" only
  until the day's first backup has had its chance (or while a backup is running); it turns red if
  that doesn't fix it. A backup cut short by the server stopping is amber the same way.
- **One clock:** every backup is dated by the server's clock (not the database's), and the
  schedule compares against the same clock.
- **A wrong clock:** backups dated after now (the clock was ahead, then corrected) are left out of
  the schedule, so backups carry on once a day as usual. Backups says to check the computer's date
  and time only while today has no good backup and none is on its way.
- **After a restart:** stopping the server stops a backup in progress and records it as failed
  ("The server stopped before this backup finished."). A dump cut short is removed; one
  already made when the stop cut its copy stays in the backups folder, but no run points to it. It doesn't
  delay the next one: that starts about 10 minutes after the server. The hour's wait before retrying counts only backups this server
  started. A backup that fails after today's good one shows amber (today is backed up, and the
  next one is tomorrow's), unless today's backup wasn't copied, which stays red.
- **Clearing old ones:** backups older than `BACKUP_KEEP_DAYS` (14 by default) are deleted from both
  folders, but the 3 newest are always kept, so weeks of failed backups never leave a folder empty.
  Only files named `pharmacy-<date>-<time>.dump` / `.dump.age` are ever deleted.

The backup on the computer itself is **not** encrypted: it sits next to the live database, which
isn't either, and it restores with one command. The copy is the one that travels, so the copy is
the one that is encrypted.

## Setting it up

Settings are read when the server starts, from the environment or the `.env` file beside the program
(see [deployment.md](deployment.md#settings)): after changing one, restart the server.

| Setting | What it is | Default |
|---|---|---|
| `BACKUP_COPY_DIR` | The second place, e.g. `E:\PharmacyBackups` on an external drive | none: no copy |
| `BACKUP_PASSWORD` | Encrypts the copy. **Required for a copy.** | none |
| `BACKUP_DIR` | Where backups are written on this computer | a `backups` folder next to the program |
| `BACKUP_KEEP_DAYS` | Days of backups to keep | 14 |
| `PG_BIN_DIR` | The folder with `pg_dump.exe` and `pg_restore.exe` | found by itself (below) |
| `BACKUP_ENABLED` | `false` turns the daily backup off | `true` |

For example:

```
BACKUP_COPY_DIR=E:\PharmacyBackups
BACKUP_PASSWORD='a long password you have written down'
```

- **Write paths without double quotes.** Inside double quotes, `\n` and `\t` in a Windows path turn
  into a line break and a tab (`"E:\new"` breaks). No quotes, or single quotes, are safe.
- **Put the password in single quotes** if it has spaces or a `#`: without quotes, everything from
  ` #` on is read as a comment.
- **Create the copy folder yourself.** The server never creates it: a missing folder usually means
  the drive isn't plugged in, and creating it would fill the computer's own disk instead.

**Finding `pg_dump`:** without `PG_BIN_DIR`, the server looks on `PATH`, then (on Windows) in the
newest `C:\Program Files\PostgreSQL\<version>\bin`, which is where the PostgreSQL installer puts it.
It must be at least the database server's version: `pg_dump` 16 can't back up a PostgreSQL 18
server, and Backups says so in those words.

**Check it:** open Administration → Backups, press **Back up now**, and check the run says *Copied*.
The panel also shows both folders and the `pg_dump` version in use.

## The password and the copy

- **Write the backup password down and keep it away from this computer** (with the owner, or in a
  password manager). If the computer dies and nobody has the password, the copy can't be opened,
  and the copy is the backup you need on exactly that day.
- A backup holds every customer's name, phone number and health readings. Under the NDPA these are
  sensitive personal data. The copy is encrypted, but a drive is still easy to lose: keep it
  somewhere safe. A synced cloud folder (Google Drive, Dropbox) is fine for the encrypted copy, never
  for the plain backups folder.
- Changing the password affects new copies only. Old copies keep the password they were made with,
  so keep the old one until those have been cleared (after `BACKUP_KEEP_DAYS`).

## Warnings

Admins see a red or amber dot on **Administration** in the sidebar while backups need attention,
and the reason at the top of Backups:

| Warning | What to do |
|---|---|
| The last backup failed: … | Read the reason. Most often `pg_dump` isn't found or is too old: install the PostgreSQL tools of the server's version, or set `PG_BIN_DIR`. |
| The last backup wasn't copied: … isn't there | Plug the drive in (as the same drive letter). The next backup catches up. |
| The last backup was copied, but older backups not copied: … | An older backup on this computer couldn't be copied (usually it is damaged). It clears once that backup ages out; the newer ones are fine. |
| The last good backup is N days old | The server hasn't been running, or every attempt failed: see the runs listed below the warning. |
| Backups are only on this computer | Set `BACKUP_COPY_DIR` and `BACKUP_PASSWORD`. |
| Automatic backups are turned off | `BACKUP_ENABLED=false` is set. |

## Restoring

You need the PostgreSQL tools (`pg_restore`, `createdb`), at least the version of the server that
made the backup. On Windows they are in `C:\Program Files\PostgreSQL\<version>\bin`; run the commands
below from **Command Prompt** (`cmd`), in that folder or with it on `PATH`.

> In Windows PowerShell 5 (the one built into Windows), `|` between programs corrupts binary data, so
> a backup piped from one program to another breaks. Use Command Prompt, or decrypt to a file first
> (the two-step way below).

### Check a backup (do this once after setting up, then now and then)

Restore into a scratch database and look at it, without touching the shop's data:

```
createdb -U postgres restore_check
pg_restore -U postgres --no-owner -d restore_check "C:\pharmacy\backups\pharmacy-20261206-101500.dump"
psql -U postgres -d restore_check -c "select count(*) from sales"
dropdb -U postgres restore_check
```

### Restore the shop's database on the same computer

1. **Stop the pharmacy server**, so nothing writes while the data is replaced.
2. Pick the backup: the newest `.dump` in the backup folder, or the last one before whatever went
   wrong.
3. Restore over the shop's database (`pharmacy` here; use the name in `POSTGRES_DB`):
   ```
   pg_restore -U postgres --clean --if-exists --no-owner -d pharmacy "C:\pharmacy\backups\pharmacy-20261206-101500.dump"
   ```
   `--clean --if-exists` drops each table before restoring it, so the database ends up exactly as it
   was at the backup.
4. Start the server. Everything after the backup's time is gone: re-enter that day's sales and
   receipts from paper or receipts.

### Restore on another computer, or from the copy

The copy (`.dump.age`) must be decrypted with the backup password. Either tool works:

- **age**, the standard tool the copy is made with. Install it with `winget install --id
  FiloSottile.age` (or from https://github.com/FiloSottile/age/releases).
- **The pharmacy program itself:** `pharmacy decrypt-backup`. It tries `BACKUP_PASSWORD` from the settings,
  and asks for one when that doesn't open the copy (a copy made before the password changed).

Straight into a new database, in one line (Command Prompt):

```
createdb -U postgres pharmacy
age -d "E:\PharmacyBackups\pharmacy-20261206-101500.dump.age" | pg_restore -U postgres --no-owner -d pharmacy
```

Or in two steps (any shell, PowerShell included):

```
age -d -o pharmacy.dump "E:\PharmacyBackups\pharmacy-20261206-101500.dump.age"
pg_restore -U postgres --no-owner -d pharmacy pharmacy.dump
```

With the pharmacy program instead of `age`: `pharmacy decrypt-backup -o pharmacy.dump
"E:\...\pharmacy-20261206-101500.dump.age"`.

Delete the decrypted `pharmacy.dump` once restored: it is not encrypted.

A restored database carries its migration history, so the server starts on it without running
migrations again, as long as it is the same version of the program (or a newer one, followed by
`make migrate-up` as usual). Its list of backups starts empty: backups leave out their own history
(the run being made would come back as "running"), and the next backup appears as usual.

## Running in Docker

The image has the PostgreSQL 18 client tools and writes backups to `/backups`, which `compose.yml`
keeps in the `backups` volume, so they survive the container being rebuilt. For the encrypted copy,
also mount the copy drive or folder into the container and set `BACKUP_COPY_DIR` to where it is
mounted. Set `TZ` (compose sets `Africa/Lagos`) so the backup day and file names follow the shop's
clock, not UTC. The tools must be at least the database server's version: compose pins the
`postgres` image to 18 to match, so upgrade the two together.

## For developers

- Code: `backend/internal/backup` (finding the tools, dump, copy, catch-up, pruning, age),
  `backend/service/backups.go` (runs, schedule, warnings), routes under `/admin/api/backups`, the
  panel `frontend/src/next/components/admin/BackupsManager.vue`, the sidebar marker
  `composables/useBackupWarning.js`. Each run is a row in `backup_run` (migration 54); "Back up now"
  is audited (`backup`/`run_requested`).
- `service/backups_integration_test.go` makes a real backup and restores both the plain backup and
  the decrypted copy into empty databases, comparing every table. It needs `pg_dump`/`pg_restore` at
  least as new as the test server, on `PATH` or in `PG_BIN_DIR`.
- A server run with `go run` writes its backups to `backend/backups/` (ignored by git). Set
  `BACKUP_ENABLED=false` in a dev `.env` to stop it.
