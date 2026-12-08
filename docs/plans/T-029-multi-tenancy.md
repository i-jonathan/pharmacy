# T-029 Multi-tenancy architecture

Card: T-029 · Branch: chore/T-029-multi-tenancy-design

## Goal
Decide how one hosted deployment keeps many pharmacies' data apart, and split the work into
cards small enough to ship one at a time. This card ships a design record and new cards, no
code: T-030, T-032, T-033, T-034, T-161 and T-167 wait on these decisions.

**Decided: a database per pharmacy.** The first version of this design picked shared tables with
row-level security. Its review found five things that model would need (tenant-scoped foreign
keys, separate database roles, a `pg_dump` role that bypasses RLS, tests that avoid superusers, a
`NULLIF` trap), and the owner confirmed that pharmacies are separate companies with no
cross-pharmacy features. A branch shares data only with its own pharmacy. So the design moved to
one database per pharmacy (git history has the earlier version).

## What I found
- Every table is global today: 29 tables (`backend/db/migrations/*.up.sql`), none with a
  tenant or store column, and every query assumes one shop. `code`
- One store and one connection pool for the whole process (`repository/store.go:17`), shared
  by every service (`main.go:130-214`). `code`
- Every query already takes a `context.Context`: the 72 pool calls are `GetContext` (28),
  `SelectContext` (28), `ExecContext` (13), `QueryRowContext` (1) and `BeginTxx` (2), and
  services start transactions with `BeginTx(ctx)` (`repository/store.go`). Choosing a database
  from `ctx` therefore changes how the repository finds its connection, not the SQL. `code`
- In-memory state shared by the whole process, which must learn about tenants whatever the
  model:
  - the WebSocket hub groups clients by `stockTakingId` from the query string
    (`adapter/websocket/handler.go:30`). Ids repeat across pharmacies' databases, so the hub must
    key by `(tenant, stockTakingId)`. `code`
  - `AccessService` caches access by session id (`service/access.go:30`). Session ids repeat
    across databases too, so the cache must key by `(tenant, session id)`. `code`
  - the backup schedule dumps one database with the app's credentials
    (`internal/backup/backup.go:85-87`). `code`
- The session cookie holds `user_id`, `session_id` and `expires_at`, signed with one
  `SESSION_SECRET`. With a database per pharmacy, pharmacy B's database can hold a session row
  with the same ids as one of A's. A cookie copied from `a.<domain>` to `b.<domain>` would then
  pass the signature check and could match a B session. Hence separate cookie keys per pharmacy
  (see Design → Cookies per pharmacy). `code`
- Migrations are not in the program: they run with the `migrate` CLI (`Makefile:11-12`), the
  Docker image ships only `/main` (`Dockerfile:30`), and `internal/testdb` applies the SQL files
  with its own runner. Creating and upgrading pharmacy databases from the server needs them
  embedded. `code`
- No migration uses `CONCURRENTLY` or its own `BEGIN`/`COMMIT`. Postgres runs a multi-statement
  file sent as one query in a single transaction, so a failed migration rolls back whole.
  `code` / `model`
- Sign-in lockout (T-150, not built) is planned per username. Usernames repeat across pharmacies.
  `code` (board)
- `/ws`, `/healthz` and `/readyz` are routed before the middleware stack (`main.go:248-255`), and
  `/readyz` pings the one store's pool (`main.go:245`). `code`
- One `SESSION_SECRET` signs session cookies, and the CSRF key falls back to it. A token or cookie
  made for one pharmacy is therefore valid at another unless the keys differ per pharmacy. `code`
- Postgres allows 100 connections by default, and Go's `database/sql` caps each pool on its own,
  with nothing across pools. `model` (Postgres default `max_connections`; verify on the chosen
  host)
- The Docker image's `POSTGRES_USER` is a superuser and the app connects as it (`compose.yml`,
  `config/config.go:22`). That is fine on a shop's own machine. Hosted, the app should connect as
  an ordinary user, and only provisioning should be allowed to create databases. `code`
- The session end (03:00) and "today" on the dashboard use the server's clock (T-030 adds a
  time zone). `code`
- NDPA 2023: health data is sensitive personal data, and transfers out of Nigeria need an
  adequacy finding or an approved basis (ss. 41–43, GAID 2025 Art. 45). No explicit
  localisation mandate found. `web` (secondary sources)
- AWS names the three models silo (database per tenant), bridge (schema per tenant) and pool
  (shared tables). Pool is cheapest and most common for many small tenants. Silo gives the
  strongest isolation and is chosen for regulated data, and many products mix the two. `web`
- Why not shared tables here (from the review of the first version): RLS skips foreign key
  checks, `pg_dump` fails for a role subject to RLS, superusers skip RLS (so tests and on-prem
  would run without it), and a pooled connection reads an unset tenant back as `''`. Each is
  solvable, but together they touch all 215 table references and remain standing rules. `web` /
  `code`
- Owner (this conversation): pharmacies are separate companies, with no cross-pharmacy features
  planned. Branches of one pharmacy share data (T-051). `memory`

## Decisions (approved)

### 1. Isolation model: a database per pharmacy
| | Shared + RLS | Database per pharmacy |
|---|---|---|
| Code change | `tenant_id` in 215 table references, composite foreign keys, RLS on every table | the repository picks a pool from `ctx`; SQL unchanged |
| A forgotten filter | caught by RLS if the roles are right | can't leak: the other pharmacy's rows aren't there |
| Migrations | once | once per database (runner, versions) |
| Connections | one pool | one small pool per active pharmacy |
| Backup, export, erasure | filtered export and import | `pg_dump` / `DROP DATABASE` per pharmacy |
| Moving an on-prem shop in | renumber every id | restore its dump |
| Cross-pharmacy reports | one query | one query per database (none planned) |
| Fits | thousands of tenants, shared features | a few hundred separate companies, health data |

If the platform someday reaches thousands of pharmacies, the fix is PgBouncer and more Postgres
servers (each pharmacy's database can live on any of them). It is not a rewrite.

### 2. How a request finds its pharmacy: subdomain (`<shop>.<domain>`), custom domains later
The host names the pharmacy before sign-in, cookies stay host-only, and the session cookie carries
the tenant, which `Auth` checks against the host.

### 3. The current shop: its database stays as it is, and the same binary still runs on-prem
`TENANCY=single` (the default) is today's behaviour: one database from `.env` and no control
database. `TENANCY=multi` adds the control database and a database per pharmacy. Moving the shop
to hosting later means restoring its dump as one pharmacy's database.

### 4. Roles: per pharmacy for free
Each database has its own `roles` and `role_permissions`, seeded by the migrations as today.

### 5. A tenant is the business, not the branch
One pharmacy (company) = one subdomain = one database = one set of users. Branches (T-051) live
inside that database and share its products, prices, customers and suppliers.

### 6. Ids: keep integers
Ids only need to be unique inside one pharmacy's database, and moving a shop in is a restore.
T-047 can give `uuidv7()` ids (built into Postgres 18) to records a till creates offline.

### 7. Where the hosted version runs (open; T-174)
Choose provider and region, ideally with advice on NDPA, before sign-up (T-032) goes live.
T-161 and T-167 follow from it.

## Design (to be built by the cards below)
- **Control database** (multi mode only, `CONTROL_DATABASE_URL`). It holds `tenant (id, slug
  unique, name, status, db_name, db_host, schema_version, created_at)`, and later the operator's
  users and audit trail (T-034) and plans and billing (T-033). It holds no pharmacy data. It has
  its own migrations (a separate embedded folder), applied by `pharmacy migrate --control`.
- **Pharmacy names in the address** (T-168): the slug is lowercase letters, digits and hyphens,
  3–40 characters, and not a reserved name (`admin`, `www`, `api`, `app`, `static`, `mail`,
  `status`, `help`). It is fixed once created, because changing it breaks bookmarks, sign-ins
  and saved tills.
- **Wildcard DNS and certificate** (T-170, T-174): `*.<domain>` points at the server, with a
  wildcard TLS certificate. Let's Encrypt issues wildcards only through the DNS challenge, so the
  DNS provider needs an API. `model`
- **Pharmacy databases:** one per pharmacy, named `pharmacy_<id>`, built by the same migrations
  as today. They start on one Postgres server, and `db_host` lets a pharmacy move to another
  server later.
- **Migrations** (T-168, T-172). In the binary: the migrations are embedded (`embed.FS`) and applied by a
  Go runner, golang-migrate as a library. It reads and writes the same `schema_migrations` table
  as the CLI, so existing databases keep their version. `pharmacy migrate` replaces
  `make migrate-up` (kept as a wrapper), and the server knows the version it expects.
- **Provisioning** (T-168): a sign-up or operator action records the tenant as `provisioning`,
  then:
  1. creates the database as a provisioning user (the only one with `CREATEDB`), owned by the
     migration user
  2. sets default grants so the app user gets read and write rights on every table a later
     migration adds
  3. runs the embedded migrations
  4. creates the first Admin (`create-admin --tenant <slug>`)

  Only then is the tenant marked `active`. A failed provisioning is retried or cleaned up, never
  left half made.
- **Routing** (T-169): the repository keeps a pool per pharmacy, opened on first use, and
  `r.db(ctx)` / `BeginTx(ctx)` pick the pool for the tenant in `ctx`. In multi mode, no tenant in
  `ctx` is an error and nothing runs. Single mode goes through the same path with one fixed
  tenant, so tests cover the code hosted mode runs. Services don't change.
- **Connection limits** (T-169):
  - each pharmacy's pool holds at most 2–3 connections
  - a pool idle for about 10 minutes is closed entirely, not just its connections
  - one limit across all pools makes a request wait rather than exceed the server's
    `max_connections`, which is raised to suit (default 100)
  - PgBouncer goes in front once many pharmacies are busy at the same time
- **Requests** (T-170): middleware resolves the host to a tenant through the control database
  and puts it in `ctx` before `Auth` and CSRF. It also wraps `/ws`, which is routed before the
  stack.
  - An unknown host gets 404; a suspended or provisioning tenant gets a plain refusal page or
    JSON.
  - The tenant list is cached and the last known copy is kept, so a control-database blip doesn't
    stop the tills.
  - In multi mode, `/readyz` checks the control database instead of a pharmacy's.
- **Cookies per pharmacy** (T-170):
  - The session and CSRF keys for each pharmacy are derived from the secrets with HKDF and the
    tenant id. A cookie or token from pharmacy A then fails the check at B, whatever ids it
    holds.
  - The session also stores the tenant, as a second check.
  - In multi mode (always HTTPS), cookies use the `__Host-` prefix. A page on one subdomain then
    can't set cookies that the others receive (cookie tossing), which matters once T-030
    accepts uploads.
- **In-memory state** (T-171): the WebSocket hub keys clients by `(tenant, stockTakingId)` and
  checks the stock taking exists in that pharmacy's database before upgrading. The access cache
  keys by `(tenant, session id)`. Any future in-memory map keyed by an id includes the tenant.
  - **Every pharmacy** (T-172): `pharmacy migrate --all` migrates each pharmacy's database in
    turn and **stops at the first failure**. A failing migration is usually wrong in itself, and
    carrying on would spread it. A rerun resumes. The version is copied to the control database
    for the operator view only.
  - **Version check:** each pharmacy's own `schema_migrations` is the truth. A database *behind*
    the server's version, or marked dirty, is refused with "being updated" (503). A database
    *ahead* is served, because the old server keeps running while a deploy migrates.
  - **Deploy order:** migrate every database, then roll out the new server. Every migration must
    work with both the old and the new server ("expand, then contract"); a migration never uses
    `CONCURRENTLY` (it can't run in the file's transaction) without a card saying how.
- **Database users (hosted):** the app connects as an ordinary user (not a superuser), with
  rights on the pharmacy databases. Provisioning uses its own user with `CREATEDB`, and backups
  (T-161) use one that can read every database. On-prem keeps today's single login.
- **Data outside the database:**
  - uploads (T-030's logo, later ones) are stored under a folder or bucket prefix per pharmacy,
    and included in that pharmacy's backup, export and deletion
  - `app.log` lines name the pharmacy (T-163)
- **Anything keyed by a username or id across requests** includes the pharmacy, e.g. sign-in
  lockout (T-150) counts failures per (pharmacy, username), so nobody can lock out another
  pharmacy's "admin".
- **Moving an on-prem shop in** (T-175): restore its dump with `--no-owner` as the migration
  user, apply the grants, add the control-database row, migrate to the current version.
- **Background work:** the on-prem backup schedule is unchanged. In multi mode it is off and
  T-161 backs up each database daily, plus point-in-time recovery for the whole server. Session
  clean-up already runs inside a sign-in request, so it uses that pharmacy's database.
- **Restore and erasure** (T-161): point-in-time recovery restores the whole server. To bring one
  pharmacy back to a moment, restore a copy of the server elsewhere and copy that database back;
  daily dumps restore one pharmacy to the day. Dropping a pharmacy's database doesn't remove it
  from backups, so the privacy notice states how long backups are kept.
- **Sign-up abuse** (T-032): a database is created only after the email or phone is verified, or
  after the operator approves, and sign-ups are rate limited.
- **Cost per database:** each empty database is a few MB, and autovacuum visits each one. That is
  fine at a few hundred; watch disk use and autovacuum lag beyond that. `model`
- **Operator console** (T-034): reads the control database. Support access to a pharmacy opens
  its database for one request at a time, audited in the control database.
- **Hosted mode stays off until it is safe:** `TENANCY=multi` is refused until T-168 to T-172
  have shipped, and sign-up (T-032) depends on them.
- **Time of day per pharmacy:** the 03:00 session end, "today" on the dashboard and session
  clean-up follow T-030's time zone setting (all of Nigeria is one zone, so nothing breaks
  before then).
- **Tests:**
  - two pharmacy databases: a request for A never reads or writes B (the pool chosen from
    `ctx`), and no tenant in multi mode refuses
  - a cookie from A presented on B's host is signed out
  - hub and access cache with the same ids in two pharmacies
  - migration runner: it stops at the first failing database, and a rerun finishes the rest
  - a database behind the expected version, or dirty, is refused; one ahead is served
  - slug rules: reserved and badly formed names are refused
  - provisioning cleans up after a failure, and the app user can use a table added by a later
    migration
  - a cookie or CSRF token from A fails the signature check at B
  - the pool limit: past the overall limit a request waits, and an idle pool is closed
  - `/ws` without a known host is refused

## Steps (this card)
1. Commit this design record.
2. Update the follow-up cards and the cards that depend on them; correct T-029's body.
3. Open the PR with this file. Move T-029 to Done when it merges.

## Testing
No code changes in this card. Each follow-up card carries its own tests (see Design → Tests).

## Deploy notes
None for this card.

## Commits
One commit per design revision, after the owner confirms.

## Follow-up cards
| Card | Title | Priority | Depends |
|---|---|---|---|
| T-168 | Control database, migrations in the binary, provisioning a pharmacy's database | P0 | — |
| T-169 | Route each request to its pharmacy's database | P0 | T-168 |
| T-170 | Pharmacy from the subdomain; session tied to its pharmacy | P0 | T-169 |
| T-171 | Per-pharmacy live updates and caches | P0 | T-170 |
| T-172 | Migrate every pharmacy's database | P0 | T-168 |
| T-173 | Custom domains for a pharmacy (TLS per domain) | P2 | T-170 |
| T-174 | Choose hosting provider and region (NDPA; DNS with an API for wildcard certificates) | P0 | — (owner's decision) |
| T-175 | Import an on-prem shop into hosting | P2 | T-168, T-172 |

All are in the SaaS platform group.
- T-032 depends on T-031, T-170, T-171, T-172 and T-174
- T-033 depends on T-168
- T-034 depends on T-168 and T-170
- T-161 depends on T-026, T-168 and T-174
- T-167 depends on T-028 and T-174
- T-030 no longer waits on tenancy: its settings live in the pharmacy's own database

Notes from the reviews went onto the cards:
- T-168: migrations embedded, grants, control migrations, slug rules
- T-169: connection limits
- T-170: `/ws`, `/readyz`, cookie keys, wildcard certificate
- T-172: stop at the first failure, the version check, deploy order
- T-032: verify before creating a database
- T-161: restore and erasure
- T-150: lockout per pharmacy
- T-030: uploads per pharmacy
- T-163: the pharmacy in log lines

## Sources
- [AWS SaaS Lens: Silo, Pool and Bridge models](https://docs.aws.amazon.com/de_de/wellarchitected/latest/saas-lens/silo-pool-and-bridge-models.html): the three models, and mixing them.
- [AWS: SaaS partitioning models](https://docs.aws.amazon.com/whitepapers/latest/multi-tenant-saas-storage-strategies/saas-partitioning-models.html): database-per-tenant trade-offs.
- [AWS: Guidance for multi-tenant architectures](https://docs.aws.amazon.com/solutions/multi-tenant-architectures-on-aws/): silo strongest and costliest, pool least.
- [PostgreSQL: Row Security Policies](https://www.postgresql.org/docs/current/ddl-rowsecurity.html): why shared + RLS needed the extra rules (owner, BYPASSRLS, foreign keys).
- [Supabase KB: pg_dump and row-level security](https://supabase.com/docs/guides/troubleshooting/pg_dump-fails-with-query-would-be-affected-by-row-level-security-policy-1d5783): pg_dump fails for a role subject to RLS.
- [PostgreSQL 18 release announcement](https://www.postgresql.org/about/news/postgresql-18-released-3142/): built-in `uuidv7()`.
- [FPF: Nigeria's new Data Protection Act, explained](https://fpf.org/blog/nigerias-new-data-protection-act-explained/): sensitive data and cross-border transfer.
- [NDPC: GAID 2025](https://ndpc.gov.ng/wp-content/uploads/2025/07/NDP-ACT-GAID-2025-MARCH-20TH.pdf): Art. 45 and Schedule 5 on cross-border transfer.
