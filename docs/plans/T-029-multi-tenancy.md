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
  pass the signature check and could match a B session. The cookie must carry the tenant, and
  `Auth` must compare it with the host. `code`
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
  users and audit trail (T-034) and plans and billing (T-033). It holds no pharmacy data.
- **Pharmacy databases:** one per pharmacy, named `pharmacy_<id>`, built by the same migrations
  as today. They start on one Postgres server, and `db_host` lets a pharmacy move to another
  server later.
- **Provisioning** (T-168): a sign-up or operator action records the tenant as `provisioning`,
  creates the database as a provisioning user (the only one with `CREATEDB`), runs the
  migrations, and creates the first Admin (`create-admin --tenant <slug>`). Only then does it mark
  the tenant `active`. A failed provisioning is retried or cleaned up, never left half made.
- **Routing** (T-169): the repository keeps a pool per pharmacy, opened on first use, and
  `r.db(ctx)` / `BeginTx(ctx)` pick the pool for the tenant in `ctx`. Each pool is small (a few
  connections), closes idle ones after a few minutes, and the total stays under the server's
  connection limit. In multi mode, no tenant in `ctx` is an error and nothing runs. Single mode
  has one pool and ignores the tenant. Services don't change.
- **Requests** (T-170): middleware resolves the host to a tenant through the control database
  (cached briefly) before `Auth` and CSRF, and puts it in `ctx`. An unknown host gets 404; a
  suspended or provisioning tenant gets a plain refusal page or JSON. The session cookie carries
  the tenant, and `Auth` signs out a cookie whose tenant differs from the host's.
- **In-memory state** (T-171): the WebSocket hub keys clients by `(tenant, stockTakingId)` and
  checks the stock taking exists in that pharmacy's database before upgrading. The access cache
  keys by `(tenant, session id)`. Any future in-memory map keyed by an id includes the tenant.
- **Migrations** (T-172): `pharmacy migrate --all` migrates each pharmacy's database in turn,
  records each one's version in the control database, and can be run again to resume after a
  failure. A pharmacy whose database is behind the version the server expects is refused with "being
  updated" (503) instead of being served with the wrong schema. Deploys run the migrations first,
  so a migration must work with both the old and the new server ("expand, then contract").
- **Database users (hosted):** the app connects as an ordinary user (not a superuser), with
  rights on the pharmacy databases. Provisioning uses its own user with `CREATEDB`, and backups
  (T-161) use one that can read every database. On-prem keeps today's single login.
- **Background work:** the on-prem backup schedule is unchanged. In multi mode it is off and
  T-161 backs up each database (plus point-in-time recovery for the server). Session clean-up
  already runs inside a sign-in request, so it uses that pharmacy's database.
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
  - migration runner: one database failing leaves the others migrated, and a rerun finishes it
  - a database behind the expected version is refused
  - provisioning cleans up after a failure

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
| T-168 | Control database and provisioning a pharmacy's database | P0 | — |
| T-169 | Route each request to its pharmacy's database | P0 | T-168 |
| T-170 | Pharmacy from the subdomain; session tied to its pharmacy | P0 | T-169 |
| T-171 | Per-pharmacy live updates and caches | P0 | T-170 |
| T-172 | Migrate every pharmacy's database | P0 | T-168 |
| T-173 | Custom domains for a pharmacy (TLS per domain) | P2 | T-170 |
| T-174 | Choose hosting provider and region (NDPA) | P0 | — (owner's decision) |

All are in the SaaS platform group. T-032 depends on T-031, T-170, T-171, T-172 and T-174; T-033
on T-168; T-034 on T-168 and T-170; T-161 on T-026, T-168 and T-174; T-167 on T-028 and T-174.
T-030 no longer waits on tenancy: its settings live in the pharmacy's own database.

## Sources
- [AWS SaaS Lens: Silo, Pool and Bridge models](https://docs.aws.amazon.com/de_de/wellarchitected/latest/saas-lens/silo-pool-and-bridge-models.html): the three models, and mixing them.
- [AWS: SaaS partitioning models](https://docs.aws.amazon.com/whitepapers/latest/multi-tenant-saas-storage-strategies/saas-partitioning-models.html): database-per-tenant trade-offs.
- [AWS: Guidance for multi-tenant architectures](https://docs.aws.amazon.com/solutions/multi-tenant-architectures-on-aws/): silo strongest and costliest, pool least.
- [PostgreSQL: Row Security Policies](https://www.postgresql.org/docs/current/ddl-rowsecurity.html): why shared + RLS needed the extra rules (owner, BYPASSRLS, foreign keys).
- [Supabase KB: pg_dump and row-level security](https://supabase.com/docs/guides/troubleshooting/pg_dump-fails-with-query-would-be-affected-by-row-level-security-policy-1d5783): pg_dump fails for a role subject to RLS.
- [PostgreSQL 18 release announcement](https://www.postgresql.org/about/news/postgresql-18-released-3142/): built-in `uuidv7()`.
- [FPF: Nigeria's new Data Protection Act, explained](https://fpf.org/blog/nigerias-new-data-protection-act-explained/): sensitive data and cross-border transfer.
- [NDPC: GAID 2025](https://ndpc.gov.ng/wp-content/uploads/2025/07/NDP-ACT-GAID-2025-MARCH-20TH.pdf): Art. 45 and Schedule 5 on cross-border transfer.
