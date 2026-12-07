# T-029 Multi-tenancy architecture

Card: T-029 · Branch: chore/T-029-multi-tenancy-design

## Goal
Decide how one hosted deployment keeps many pharmacies' data apart, and split the work into
cards small enough to ship one at a time. This card ships a design record and new cards, no
code: five P0 cards (T-030, T-032, T-033, T-034, T-161) and T-167 wait on these decisions.

## What I found
- Verified on the card: every table is global. 29 tables
  (`backend/db/migrations/*.up.sql`), none with a tenant or store column. `code`
- One connection pool for the whole process (`repository/store.go:17`, `sqlx.Connect` on one
  DSN). `code`
- 72 repository queries run on the pool outside any transaction (`r.Data.*`), 91 inside a
  service-owned transaction (`tx.*`), about 215 table references in SQL across 14 files. Any
  design that tags a connection with a tenant must also cover those 72. `code`
- Globally unique values that would clash between pharmacies: `users.username`,
  `roles.name`, `sales.receipt_number`, `customer_phone_unique`, `supplier_name_unique_idx`,
  and the retry-key indexes (`sales_idempotency_key_unique`,
  `receiving_batch_idempotency_key_unique`, `stock_adjustment_idempotency_key_unique`,
  `health_check_idempotency_key_unique`), plus `purchase_order_source_unique_idx`. `code`
- In-memory state shared by the whole process:
  - the WebSocket hub (`adapter/websocket/hub.go`) groups clients by `stockTakingId`, taken from
    the query string (`handler.go:30`). Today any signed-in user can subscribe to any stock
    taking id. That is harmless in one shop, but with shared ids it would leak another
    pharmacy's live counts. `code`
  - `AccessService` caches access per session id (`service/access.go:30`). Session ids are
    global identities, so the cache stays correct as long as it also checks the tenant. `code`
  - The backup schedule (`service/backups.go`) dumps the whole database (T-161 covers the
    hosted version). `code`
- The session cookie holds `user_id`, `session_id` and `expires_at` (CLAUDE.md, Sessions). It is
  host-only, so a cookie for `a.example.com` is never sent to `b.example.com`. `code` / `model`
  (browser cookie rules, unverified here)
- The session end (03:00), "today" for backups and the dashboard use the server's local time
  zone. Pharmacies in one hosted deployment could be in different zones. Per-store time zone
  is already on T-030. `code` / `memory` (card)
- Postgres RLS: table owners and roles with `BYPASSRLS` (and superusers) skip policies unless
  the table is `FORCE ROW LEVEL SECURITY`, and `FORCE` still cannot constrain a superuser or a
  `BYPASSRLS` role. `web`
- With a connection pool, the tenant must be set per transaction (`SET LOCAL` /
  `set_config(..., true)`), never with a plain `SET`, or it carries over to the next borrower.
  `current_setting('app.tenant_id', true)` returns NULL when unset, so a forgotten setting
  shows no rows instead of every row. `web` (blogs, consistent; Postgres docs for `set_config`)
- NDPA 2023: health data is sensitive personal data, and transfers out of Nigeria need an
  adequacy finding or an approved basis (ss. 41–43, GAID 2025 Art. 45). I found no explicit
  localisation mandate. This affects *where* hosting runs, not the isolation model. `web`
  (secondary sources, primary text not read)
- Related cards: T-051 (multi-store and multi-branch: one business, several stores) sits
  *inside* a tenant. T-047 (offline) and T-094 (desktop) assume a hosted server with local
  caching. T-019 left hub scoping to this card. `code` (board)

## Decisions for you

### 1. Isolation model. **Recommend: shared schema, `tenant_id` on every row, Postgres RLS as the backstop**
| | Shared + RLS | Schema per tenant | Database per tenant |
|---|---|---|---|
| Migrations | once | once per tenant | once per tenant |
| Connections | one pool | one pool, `search_path` per tx | one pool per tenant |
| Leak risk | a query missing its filter, caught by RLS | wrong `search_path` on a pooled conn | lowest |
| Per-tenant backup or restore | filtered export (T-161) | `pg_dump -n` | `pg_dump` (today's code) |
| Cost at 100s of small shops | lowest | moderate | highest |

Small pharmacies, one developer and a few hundred tenants at most point to shared + RLS. Two
layers check the tenant: every query filters on `tenant_id` explicitly, and RLS policies refuse
rows from another tenant if a filter is forgotten. The app connects as a role that owns no tables
and has no `BYPASSRLS`. Migrations run as the owner, and tables are `FORCE ROW LEVEL SECURITY`
anyway. The cost is that per-tenant restore is harder than `pg_dump` (T-161 has to build an
export and import).

### 2. How a request finds its pharmacy. **Recommend: subdomain (`<shop>.<domain>`), custom domains later**
The host names the tenant before sign-in, so usernames only need to be unique within a pharmacy
and cookies stay host-only. The session stores `tenant_id`, and every request checks it matches
the host. The alternative is one domain with the tenant picked at sign-in: simpler DNS, but
usernames become global and one browser can hold only one pharmacy's session. Custom domains
(TLS per domain) go on a follow-up card.

### 3. The current shop. **Recommend: it becomes tenant 1, and the same binary still runs on-prem**
A migration creates `tenant` row 1 and fills `tenant_id = 1` everywhere. On-prem installs run
with `TENANCY=single`: no subdomain needed, every request is tenant 1, backups as today. Hosted
runs with `TENANCY=multi`. One codebase serves both, so the shop keeps working throughout.

### 4. Roles. **Recommend: the permission catalogue stays global; roles and role permissions are per tenant**
Each new tenant is seeded with the default roles (Cashier, Manager, Admin). A pharmacy that
changes its Manager role (T-099) then can't change another pharmacy's. `permissions` stays a
shared, read-only catalogue.

### 5. A tenant is the business, not the branch. **Recommend: tenant = the pharmacy business; branches live inside it (T-051)**
T-051 describes one business owning stores and branches that share products, prices, customers
and suppliers, with stock, sales and stock takes per branch and an owner view across them. If
each branch were a tenant, RLS would keep apart exactly the data branches must share. So a
tenant is the business, with one subdomain and one set of users and roles. A branch is chosen
after sign-in (per user or per till) and becomes a `branch_id` on the tables that hold stock and
sales, under the same tenant. T-051 builds that; this card only fixes the meaning of "tenant".

### 6. Ids. **Recommend: keep integer ids; no UUID conversion now**
RLS already stops one pharmacy seeing another's rows by guessing ids, so UUIDs would add little
safety. Converting would touch every table and foreign key, about 76 id fields in Go types,
every `{id}` route and the SPA. Integer ids cost us in two places:
- **Moving an on-prem shop into the hosted database:** its ids would clash. The current shop
  avoids this by becoming the hosted database's tenant 1 (keeping its ids). A later shop that
  moves would need an import that renumbers.
- **Records created offline (T-047):** sales already carry client retry keys and receipt
  numbers, so they don't need ids from the till. Anything else created offline and referenced
  offline (e.g. a new customer attached to an offline sale) would need a client id. Postgres 18,
  which we run, has `uuidv7()` built in, so T-047 can give those tables UUIDs when it gets there.

Switch to UUIDs now only if you expect several on-prem shops to move into hosting, or servers
to merge data. Then it's cheaper before more tables exist. High-volume tables shared by all
tenants (`stock_movement`, `audit_log`, `sales_item`) move to `bigint` in the tenant migration.

### 7. Where the hosted version runs (open: not needed to approve this design)
NDPA restricts health data leaving Nigeria unless the destination is adequate or another basis
applies. I can't settle the legal side. Choose the provider and region before T-032 (sign-up)
goes live, ideally with advice. T-167 (secrets) and T-161 (hosted backups) follow from that
choice.

## Design (to be built by the cards below)
- **Data:** `tenant (id, slug unique, name, status, created_at)`. `tenant_id integer not null
  references tenant` on every tenant-owned table (all except `permissions`, `tenant` and the
  migration table), backfilled to 1. An index leads with `tenant_id` where a table is searched,
  and the unique indexes listed above become `(tenant_id, …)`. Child tables (`sales_item`,
  `purchase_order_item`, …) carry `tenant_id` too, so RLS doesn't need joins.
- **RLS:** a policy on every tenant-owned table, `USING (tenant_id =
  current_setting('app.tenant_id', true)::int)` with the same `WITH CHECK`, `ENABLE` + `FORCE`.
  A separate app login role with DML grants only. The owner role runs migrations, and
  `create-admin` takes `--tenant`.
- **Repository:** every query runs in a transaction that starts with `SELECT
  set_config('app.tenant_id', $1, true)`. The 72 pool queries move to a helper (`r.read(ctx,
  fn)`) that does the same. `BeginTx` takes the tenant from `ctx`, and with no tenant in `ctx`
  it errors and runs nothing. Explicit `tenant_id = $n` filters are added as well (two layers).
- **Requests:** middleware resolves the host to a tenant (cached, then refreshed) before `Auth`
  and CSRF, and puts it in `ctx`. An unknown host gets 404 and a suspended tenant 403/a page.
  `Auth` refuses a session whose `tenant_id` differs from the host's. `/ws` resolves the tenant
  as well, the hub keys clients by `(tenant_id, stockTakingId)`, and the handler checks that the
  stock taking belongs to the tenant before upgrading.
- **Background work:** on-prem backups unchanged. In multi mode the in-process `pg_dump`
  schedule is off and hosted backups come from T-161. Anything that runs without a request
  (backup schedule, session clean-up) sets the tenant explicitly or runs as a maintenance role,
  and is listed in its card.
- **Platform operator (you):** the app role can't see across tenants, by design. The
  super-admin console (T-034) runs as a separate database role with `BYPASSRLS`, on its own
  host (e.g. `admin.<domain>`), with its own sign-in and every action audited. Support
  impersonation sets one tenant at a time, the same way the app does.
- **Tests:** an integration test seeds two tenants and, for every repository method, shows
  tenant A can't read or change B's rows. Another test shows a query with no tenant set returns
  nothing.

## Steps (this card)
1. Commit this design record.
2. On approval: add the follow-up cards below, make T-030/T-032/T-033/T-034/T-161 depend on
   the right ones, and correct T-029's body to point at them.
3. Open the PR with this file. Move T-029 to Done when it merges.

## Testing
No code changes in this card. Each follow-up card carries its own tests (see Design → Tests).

## Deploy notes
None for this card.

## Commits
One commit (the plan file), after the owner confirms.

## Follow-up cards
Added on approval. T-030 now depends on T-169, T-032 on T-031/T-170/T-172/T-174, T-033 on T-168,
T-034 on T-169/T-170, T-161 on T-026/T-169/T-174, T-167 on T-028/T-174.

| Card | Title | Priority | Group | Depends |
|---|---|---|---|---|
| T-168 | Tenant table and `tenant_id` on every table (shop becomes tenant 1, unique indexes per tenant) | P0 | SaaS platform | — |
| T-169 | Tenant context in the repository: every query in a tenant transaction, RLS policies, app role without table ownership, two-tenant leak tests | P0 | SaaS platform | T-168 |
| T-170 | Tenant from the subdomain: host → tenant middleware, `TENANCY=single/multi`, session tied to its tenant | P0 | SaaS platform | T-169 |
| T-171 | Per-tenant live updates and caches: WebSocket hub keyed by tenant, stock taking checked before upgrade, access cache checks tenant | P0 | SaaS platform | T-170 |
| T-172 | Per-tenant roles: seed default roles per tenant, `create-admin --tenant` | P0 | SaaS platform | T-169 |
| T-173 | Custom domains for a tenant (TLS per domain) | P2 | SaaS platform | T-170 |
| T-174 | Choose hosting provider and region (NDPA cross-border rules for health data) | P0 | SaaS platform | — (owner's decision) |

## Sources
- [PostgreSQL: Row Security Policies](https://www.postgresql.org/docs/current/ddl-rowsecurity.html): owner, `BYPASSRLS` and `FORCE` behaviour.
- [PostgreSQL wiki: RLS Options](https://wiki.postgresql.org/wiki/RLS_Options): combinations of owner, BYPASSRLS and FORCE.
- [Encore: Postgres RLS for multi-tenant apps](https://encore.dev/articles/postgres-row-level-security-multi-tenant): per-transaction tenant setting with pooling.
- [DEV: PostgreSQL RLS in Go](https://dev.to/__8fa66572/postgresql-rls-in-go-architecting-secure-multi-tenancy-4ifm): the same pattern in Go.
- [FPF: Nigeria's new Data Protection Act, explained](https://fpf.org/blog/nigerias-new-data-protection-act-explained/): sensitive data and cross-border transfer.
- [Mondaq: cross-border transfer in the healthcare sector (Nigeria)](https://mondaq.com/nigeria/privacy/1485276/cross-border-data-transfer-in-the-healthcare-sector-legal-considerations-and-best-practices): transfer conditions for health data.
- [PostgreSQL 18 release announcement](https://www.postgresql.org/about/news/postgresql-18-released-3142/): built-in `uuidv7()`.
- [NDPC: GAID 2025](https://ndpc.gov.ng/wp-content/uploads/2025/07/NDP-ACT-GAID-2025-MARCH-20TH.pdf): Art. 45 and Schedule 5 on cross-border transfer.
