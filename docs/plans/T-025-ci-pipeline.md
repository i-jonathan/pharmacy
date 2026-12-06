# T-025 CI pipeline

Card: T-025 · Branch: chore/T-025-ci-pipeline

## Goal
Every pull request and every push to `main` runs the Go tests (including the Postgres integration
tests), the formatting checks, `go vet`, the frontend build and the Docker build on GitHub Actions.
A change that breaks one of these shows up as a red check before it is merged, not when it next
reaches the shop.

## What I found
- The repo has no `.github/` folder and no workflow yet (`code`). `AGENTS.md:35` and the
  `CLAUDE.md` Commands section both say there is no CI; both need updating once this lands.
- The repo is public on GitHub (`i-jonathan/pharmacy`), so Actions minutes cost nothing. `main`
  has no branch protection (`code`, `gh api`).
- **A fresh checkout does not compile as it stands** (`code`). Two embedded files are not in git:
  - `backend/config/config.go:22` embeds `.env`, which `backend/.gitignore:1` ignores. No test
    reads `Conf`'s secrets (grep of `*_test.go`), so CI can write an empty `.env`:
    `godotenv.Unmarshal("")` succeeds and every field has a default or may be empty.
  - `backend/main.go:30` embeds `template/static/dist/.vite/manifest.json`, built by Vite and
    ignored (`backend/.gitignore:6`). The frontend has to be built before `go vet`, `go test` of
    package `main`, or `docker build`. `docs/deployment.md:12` says the same for deploys.
- **The formatting checks fail today** (`code`, run locally on `origin/main`):
  - `gofmt -l backend` lists 4 files: `middleware/middleware.go`, `router/router.go`,
    `internal/types/dashboard.go`, `model/inventory.go`.
  - `golines --dry-run --max-len=100 backend` would rewrap 39 files.
  - `make check-go-lines` exits 0 even when golines would change files, so as written it cannot
    fail a build (`Makefile:33`).
- `go vet ./...` is clean, and `go test ./...` passes with `PHARMACY_TEST_DSN` set against the
  local Postgres (`code`, run locally).
- `make tailwind` on `origin/main` reproduces the tracked `backend/template/static/css/tailwind.css`
  exactly (`code`: clean `git status` afterwards). CI can therefore check that the committed CSS
  is current, which catches the "new class, forgot `make tailwind`" mistake in `CLAUDE.md`.
- Tailwind runs from the **root** `package.json`/`package-lock.json` (`npx tailwindcss`); Vite
  runs from `frontend/`. Both lockfiles need `npm ci`.
- Versions: `backend/go.mod` says `go 1.24.5` and the `Dockerfile` uses `golang:1.24-alpine`
  (local Go is 1.27.1). Vite 7 needs Node `^20.19.0 || >=22.12.0`
  (`frontend/node_modules/vite/package.json`). Local golines is 0.15.0 (latest is 0.16.1). Local
  Postgres is 18.6, and `compose.yml` uses `postgres:latest` (`code`).
- Latest action releases (`gh api …/releases/latest`): `actions/checkout` v7, `actions/setup-go`
  v7, `actions/setup-node` v7, `docker/setup-buildx-action` v4, `docker/build-push-action` v7
  (`web`).
- `.golangci.yml` configures gofmt and golines at 100 columns, but the Makefile calls golines
  directly. CI will use the Makefile targets so it runs the same commands as a local check.

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| Workflow: Go tests with a Postgres service, gofmt, golines, vet | card | yes |
| Workflow: frontend build, plus a check that `tailwind.css` is current | card + `code` | yes |
| Workflow: Docker build (no push) | card | yes |
| Empty `.env` and built `dist/` provided in CI so Go compiles | `code` | yes |
| Fix the 4 gofmt and 39 golines files so CI starts green | `code` | yes (see decision 1) |
| `make check-go-lines` fails when files need rewrapping | `code` | yes |
| `make check` target that runs the same checks locally | `model` | yes (small) |
| `go test -race` | `model` (unverified: needs a local run) | yes if it passes locally; otherwise follow-up |
| Update `AGENTS.md:35` and `CLAUDE.md` ("no CI") | `code` | yes |
| Require the CI check before merging (branch protection) | `model` | owner's hands: a settings change, after the first green run |
| Pin `compose.yml` Postgres to a major version instead of `latest` | `code` | follow-up |
| JS lint or tests | `CLAUDE.md` (none exist) | follow-up, not part of this card |

## Decisions for you
Approved 2026-12-06: 1a (reformat everything), `postgres:18`, golines v0.15.0, and the Docker build
only on pushes to `main`.

1. **Fixing the existing formatting.** CI is red on its first run unless the code is reformatted.
   - a) **Reformat everything in this PR, in a commit of its own (recommended).** `gofmt -w` plus
     `golines -w` on 43 files. The changes are only whitespace and line wraps, and you work alone,
     so nothing is open that could conflict.
   - b) Fix only the 4 gofmt files, and make the golines check report without failing.
2. **Postgres version in CI.** I recommend pinning `postgres:18`, the version you run locally and
   the one `latest` gives today. If the shop's server runs something else, tell me the version and
   I'll use that.
3. **golines version.** I recommend pinning v0.15.0, the version you have installed, so CI and your
   machine wrap lines the same way. Upgrading both to v0.16.1 can be its own change.

## Design
One workflow, `.github/workflows/ci.yml`, triggered on `pull_request` and on `push` to `main`. A
`concurrency` group per branch cancels the previous run when a new commit is pushed. Permissions are
`contents: read`.

Jobs:
1. **frontend**: Node 22, `npm ci` at the root and in `frontend/`, then `make tailwind` followed by
   `git diff --exit-code backend/template/static/css/tailwind.css` (fails with a message to run
   `make tailwind` and commit). Then `make build-frontend`, and upload `backend/template/static/dist`
   as an artifact.
2. **go** (needs frontend): Go from `backend/go.mod` with the module cache, download `dist`, write an
   empty `backend/config/.env`, then `make check-go-format`, `make check-go-lines` (pinned golines),
   `go vet ./...`, and `go test -race ./...` with a `postgres:18` service and
   `PHARMACY_TEST_DSN=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable`.
3. **docker** (needs frontend, runs in parallel with go, **only on pushes to `main`**, decided with
   the owner to save Actions minutes if the repo goes private): download `dist`, write an empty
   `.env`, `docker/build-push-action` with `push: false` and the GitHub Actions layer cache.

Makefile:
- `check-go-lines` fails when golines would change a file and lists those files.
- A new `check` target runs `check-go-format`, `check-go-lines`, `go vet` and `go test`.

No migrations, permissions, API or UI changes.

## Changes during implementation
- **Tailwind scanned the whole repo.** `input.css` used `@import "tailwindcss"` with automatic
  source detection, and its `@source "../../frontend/src/**/*.vue"` pointed at a folder that does
  not exist (`backend/template/frontend/src`). So class-like words in docs, Go and YAML added CSS:
  the word `contents` in `ci.yml` added `.contents`, which would have failed the freshness check on
  a docs-only change. `input.css` now uses `source(none)` and lists the templates, `static/js` and
  `frontend/src/**/*.{vue,js,ts}`. This drops nine rules no UI source uses on its own (`collapse`,
  `invisible`, `static`, `container`, `inline`, `lowercase`, `ring`, `blur`, `filter`). Each of
  these words appears only inside another name, such as `lg:invisible`, `backdrop-blur-sm` or
  `@toggle-collapse`, so no styling changes.
- **The tests do need the secrets.** The session and CSRF middleware tests read `SESSION_SECRET`
  and `CSRF_KEY` (`config/session.go:70`, `middleware/csrf.go:14`), so CI writes a `.env` with
  throwaway values instead of an empty one. The Docker job's `.env` stays empty: it only builds.
- `go test -race` passed locally, so it stays.

## Steps
1. Reformat: `gofmt -w` and `golines -w --max-len=100` on `backend/`. Test: `go build ./...` and
   `go test ./...` (with `PHARMACY_TEST_DSN`) still pass, and both checks now report nothing.
2. Makefile: make `check-go-lines` fail on differences and add `check`. Test: it fails on a file
   I deliberately make too long, then passes once that is reverted.
3. Run `go test -race ./...` locally with the DSN. If it fails, `-race` moves to a follow-up card.
4. Add `.github/workflows/ci.yml`. Test: run the frontend, empty `.env` and Docker steps locally
   in a clean `git worktree` of the branch, to show a fresh checkout builds the way the workflow
   expects.
5. Update `AGENTS.md` and `CLAUDE.md`.
6. After the push, the PR's own run is the end-to-end test. Fix anything it shows.

## Testing
- Local runs of each step as listed above, including a build from a clean worktree.
- The workflow is proven by its run on the PR. I'll link the run in the PR.
- Not tested: the `push` to `main` trigger and the Docker job, which first run when the PR is
  merged. The Docker build is tested locally from a clean worktree instead.

## Deploy notes
None. Nothing in the shop's build or deploy changes. After merging, you can make the `CI` check
required for `main` under GitHub → Settings → Branches.

## Commits
Logical groups, all confirmed together in one message after implementation and review (along with
the push and the PR): (1) the formatting only, (2) the Makefile, (3) the workflow and this plan,
(4) the docs.

## Follow-up cards
- Pin the Postgres version in `compose.yml` (P2, Reliability & operations).
- Make the CI check required on `main` (owner's hands, P1, Reliability & operations), unless you'd
  rather do it straight away without a card.

## Sources
- https://github.com/actions/checkout/releases, https://github.com/actions/setup-go/releases,
  https://github.com/actions/setup-node/releases: current major versions (v7).
- https://github.com/docker/build-push-action/releases, https://github.com/docker/setup-buildx-action/releases:
  current major versions (v7, v4).
- https://docs.github.com/en/actions/use-cases-and-examples/using-containerized-services/creating-postgresql-service-containers:
  Postgres as a job service with a health check.
