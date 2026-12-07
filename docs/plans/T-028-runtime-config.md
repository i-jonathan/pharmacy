# T-028 Runtime configuration

Card: T-028 · Branch: chore/T-028-runtime-config

## Goal
Settings and secrets are read when the server starts, from the environment or a `.env` file
beside the program, instead of being built into the binary. One build (and one Docker image)
then serves any shop, and changing a setting means a restart, not a rebuild. This is the first
step towards a second customer: today each shop needs its own build to get its own secrets.

## What I found
- Verified on the card: `backend/config/config.go:34` embeds `.env` (`//go:embed .env`) and
  `config.go:38-45` copies every key into the process environment with `os.Setenv` before
  `cleanenv.ReadEnv`. `code`
- Worse than the card says: because of that `os.Setenv`, the embedded file **overrides** real
  environment variables. `compose.yml` passes `env_file` and `TZ` to the server, but any key also
  in the embedded file is replaced by the built-in value. `code`
- `Conf` is a package-level var filled at init and panics on a parse error (`config.go:36-50`),
  so every package importing `config` (and every test binary) reads it. `code`
- Readers of `Conf`: `main.go` (port, backup settings, DB conn), `repository/store.go:18` (DSN),
  `config/session.go:70` (session key), `middleware/csrf.go:14` (CSRF key, falls back to
  `SESSION_SECRET`, panics if both empty), `decrypt_backup.go:23` (built-in password),
  healthcheck (port). `code`
- Nothing checks that a setting is present at start-up: an empty `SESSION_SECRET` with a
  `CSRF_KEY` set gives a cookie store with an empty key. `code` (`session.go:70`)
- The shop's embedded file has no `DB_HOST`, so a Docker server would try `localhost` rather
  than the `data` service. `code` (key list of `backend/config/.env`, values not read)
- There is no `.dockerignore`, so `COPY backend/ .` (Dockerfile) puts both `.env` files into the
  build stage; the final image gets the embedded one inside `/main`. `code`
- CI writes a `config/.env` with throwaway secrets so the package compiles and the session/CSRF
  tests have keys (`.github/workflows/ci.yml:89-94`, `:137-138`). `code`
- `godotenv.Load` never replaces a variable that is already set (`godotenv@v1.5.1/godotenv.go:198`),
  so "real environment wins over the file" comes for free. `cleanenv` supports `env-required`.
  `code` (module source)
- The shop runs on Windows (NSSM service, `docs/deployment.md:134`); backups already default to a
  folder beside the executable, with a `go run` special case (`service/backups.go:632-645`). `code`
- Docs that say "embedded, rebuild after a change": `docs/deployment.md:7`, `docs/backups.md:51`,
  `README.md:201-205`, `AGENTS.md:62`, `CLAUDE.md:48`, `docs/whats-new/README.md:34`. `code`
- Owner wants one confirmation for all commits and the push at the end. `memory`

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Read settings at start-up; real env beats the file | `code` | yes |
| Find the `.env` file without a rebuild: beside the program, overridable | `code` (backups do the same) | yes |
| Refuse to start, in plain words, when a required setting is missing or too short | `code` | yes |
| Log which settings file was used (path only, never values) | `model` | yes |
| `NAME_FILE` variants for secrets (Docker/Kubernetes secrets mount files) | `web` 12-factor / Docker secrets | yes (decision 2) |
| `.dockerignore` so no `.env` enters the image; compose gives the server its settings and `DB_HOST=data` | `code` | yes |
| CI and tests stop needing a `.env` file | `code` | yes |
| Docs updated (deployment, backups, README, AGENTS, CLAUDE) | `code` | yes |
| A real secrets manager (AWS/GCP/Vault) | `model` | follow-up: depends on where the hosted version runs (T-029) |
| An `.env.example` listing every setting | `code` (README says none exists) | yes, small |

## Decisions for you
1. **Where the file is looked for.** Recommend, in order: `PHARMACY_ENV_FILE` if set; else `.env`
   beside the executable; else `config/.env` in the working folder (so `make run` / `go run .`
   keeps working with your current dev file, untouched). Real environment variables beat all of
   them. A missing file is fine (Docker passes plain env); a file that can't be parsed stops start-up.
2. **Secrets manager.** Recommend `_FILE` variants now (`SESSION_SECRET_FILE`, `CSRF_KEY_FILE`,
   `POSTGRES_PASSWORD_FILE`, `BACKUP_PASSWORD_FILE`: read the secret from that file), which every
   orchestrator and most cloud secret stores can feed, and a follow-up card for a specific
   provider once T-029 decides hosting. Alternative: env vars only, nothing more.
3. **How strict at start-up.** Recommend: the server refuses to start without `POSTGRES_USER`,
   `POSTGRES_DB` and `SESSION_SECRET`, and with a `SESSION_SECRET` under 32 characters (the shop's
   current one is longer, so nobody is signed out). `CSRF_KEY` stays optional (falls back as today).
   Only the server checks these: `healthcheck` needs only the port and `decrypt-backup` only the
   optional password.

## Design
- `config.Load() (*Config, error)` replaces the init-time var: picks the file (decision 1), loads
  it with `godotenv.Load` (doesn't override), resolves `_FILE` variants, reads with `cleanenv`.
  `config.Conf` stays a `*Config` that `main` sets once from `Load`, so the readers don't change.
  `(*Config).ValidateForServer() error` holds decision 3's rules and names each missing setting
  and the file that was looked at.
- `main.go` calls `Load` first, exits 1 with the error on the console and in the log on failure;
  `run()` also calls `ValidateForServer`. A setting set both as `X` and `X_FILE` is an error.
- No migration, no API, permission or UI change.
- Tests set `config.Conf` themselves (a `TestMain` in `config` and `middleware`), so CI needs no
  `.env`. The two CI steps that write one are removed.
- Docker: `.dockerignore` with `**/.env`; compose's server gets `env_file: ./backend/config/.env`
  and `DB_HOST: data`.

## Steps
1. `config.Load` with file lookup and env precedence. Tests: env beats file; `PHARMACY_ENV_FILE`
   wins over the default places; no file is fine; a bad file is an error.
2. `_FILE` variants. Tests: read and trimmed of the trailing newline; both set is an error; an
   unreadable file is an error naming the setting, never the value.
3. `ValidateForServer`. Tests: each missing setting is named; short secret refused.
4. Wire into `main.go` and subcommands; drop `go:embed`; test `TestMain`s set `Conf`.
   Test: `go test ./...` passes with no `config/.env` present.
5. `.dockerignore`, `compose.yml`, CI steps, `.env.example`.
6. Docs: deployment (new "Settings" section incl. upgrading a shop), backups, README, AGENTS,
   CLAUDE.

## Testing
- Unit tests above (no database needed). Full `go test -race ./...` with `PHARMACY_TEST_DSN`.
- Manual: `make run` with the dev file; a built binary with `.env` beside it; a binary with no
  file and no env refuses with a clear message; `docker compose build server` and confirm no
  `.env` in the image (`docker run --rm --entrypoint sh` + `find / -name .env`).
- Not tested: the Windows service path itself (no Windows machine here); covered by the
  beside-the-executable test using a temp folder.

## Deploy notes
- **Upgrading the shop (required):** before starting the new version, copy the current
  `backend/config/.env` to `.env` beside the program (same values). Without it the server refuses
  to start and says which setting is missing. Keep `SESSION_SECRET` the same or everyone is
  signed out; keep `BACKUP_PASSWORD` the same or `decrypt-backup` can't open older copies
  without typing the old password.
- The file holds secrets: on Windows, limit it to the account the service runs as.
- No migrations, no permissions, no `make assets` change.

## Commits
Logical groups, one confirmation at the end (owner's standing preference): config loading +
tests; main/tests wiring; Docker/compose/CI; docs + plan.

## Follow-up cards
- Secrets manager integration for the hosted version (P1, SaaS platform; depends on T-029).

## Sources
Well-known references cited from memory, not re-read for this plan; nothing in the design depends
on a detail of them (the library behaviour it does depend on was checked in the module source).
- https://12factor.net/config — config in the environment, one build for every deploy.
- https://docs.docker.com/engine/swarm/secrets/ — secrets mounted as files (`/run/secrets/...`),
  the pattern behind `_FILE` variants (e.g. the official `postgres` image's `POSTGRES_PASSWORD_FILE`).
- https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html — keep
  secrets out of images and source; don't log them.

## Changes after review
`/code-review high` found these; all fixed except the last, which is documented:
- A binary built in `backend/` sits beside compose's Postgres-only `backend/.env`, which hid
  `config/.env`. Without `PHARMACY_ENV_FILE`, both default files are now read, the first winning
  for each setting (decision 1 refined).
- An environment `<NAME>_FILE` was refused when the settings file had `<NAME>`. The environment
  now wins whichever form it uses; both forms in the same place is refused.
- An empty environment variable blocked the file's value and, in cleanenv, a default
  (`DB_HOST=`). Empty now counts as unset.
- `decrypt-backup` stopped on any settings error; it now warns and asks for the password, since
  it is the restore path.
- The go-run check matched `/srv/app-prod` against a temp folder `/srv/app`; it now compares
  whole folders (case-insensitively on Windows).
- Upgrade notes now say a `SESSION_SECRET` under 32 characters must be replaced; README no
  longer says there is no `.env.example`.
- godotenv expands `$name` in unquoted and double-quoted values (true before T-028 too):
  documented single quotes for values with `$`.

Second `/code-review high` (after the PR opened), all fixed:
- A settings file that won't parse printed godotenv's message, which quotes the text it stopped
  at (a password); it now names the file only.
- `<KEY>` in one file and `<KEY>_FILE` in another was refused as "both set"; the first file
  giving either form now decides.
- Secrets from `_FILE` or a settings file were put in the process environment, which
  `pg_dump`/`pg_restore` inherit; they are now set on `Config` only.
- compose passes `backend/.env` then `backend/config/.env` to the server, so database settings
  kept only in the former still reach it.
- `create-admin` names missing database settings instead of failing to connect.
- The go-run check matches a `go-build<digits>` folder, not any path containing `/go-build`.
- The config tests clear every variable `Config` reads, so a developer's shell can't fail them.

Third `/code-review high`, all fixed:
- compose now lists `backend/.env` last, so the file the database was created from wins for
  `POSTGRES_*` over a copied `.env.example`.
- The DSN was built with `fmt.Sprintf`, so a password with `#`, `@`, `/`, `?`, `%` or a space
  broke the connection (before T-028 too, but the new docs suggest such a password);
  `Config.DatabaseURL` escapes it.
- A UTF-8 BOM (PowerShell 5, old Notepad) made a settings or secret file unreadable; dropped.
- A settings error from `Load` reached only the console; the server now writes it to `app.log`.
- A relative `_FILE` path in a settings file is read beside that file, not in the service's
  working folder.
