# T-027 Health check endpoints, graceful shutdown & server timeouts

Card: T-027 · Branch: feat/T-027-health-graceful-shutdown

## Goal
Restarting or redeploying the server (`docker compose up -d --build`, Ctrl+C, a Windows service
stop) must never cut a sale, receipt or count off half way. A proxy, Docker or an uptime pinger
also needs a URL that says whether the app is up and whether it can reach its database. Today
neither exists.

## What I found
- Verified on the card: no health endpoint (none in the code); the server is a bare
  `http.Server{Addr, Handler}` with `log.Fatal(server.ListenAndServe())`: `backend/main.go:178-183` `code`
- No timeouts: `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/`IdleTimeout` all zero (same lines).
  A client that opens a connection and trickles headers holds it forever (slowloris). `code`
- No signal handling anywhere (`grep signal.Notify`: none). Docker's `stop` sends SIGTERM and the
  process dies at once, with requests in flight. `code`
- Every save runs in one transaction (`runInTx`, `service/helpers.go`), so a killed process today
  rolls back rather than half-saves; the harm is the cashier's request failing and an unknown
  outcome (they retry; retry keys make that safe). Graceful shutdown turns that into "finishes". `code`
- Backups: the scheduler takes a context (`backupService.Start(ctx)`, `service/backups.go:514`),
  given `context.Background()` in `main.go`. A scheduled backup's `work` uses that ctx, so
  cancelling it would also fail `finish`'s database write (`service/backups.go:174`) and leave the
  run `running` until the next start-up marks it `interruptedRun` (`:515`). A manual backup runs
  on `context.WithoutCancel` (`:104`) and can't be stopped at all. The partial dump file is
  removed on any exit from the dump (`internal/backup/backup.go:68`). `code`
- `/ws` sockets are hijacked; `Shutdown` neither closes nor waits for them, and suggests
  `RegisterOnShutdown` to notify them (`go doc net/http.Server.Shutdown`). `code`/`web`
- gorilla/websocket clears the deadlines set by the HTTP server on upgrade
  (`gorilla/websocket@v1.5.3/server.go:250`), so a `WriteTimeout` will not cut the live
  stock-taking socket. `code`
- `ListenAndServe` returns `ErrServerClosed` as soon as `Shutdown` starts; `main` must wait for
  `Shutdown` to return (`go doc`). `code`/`web`
- No file uploads (`grep ParseMultipartForm/FormFile`: none) and no streaming responses, so a
  modest `ReadTimeout` and a generous `WriteTimeout` are safe. `code`
- `Logging` writes one line per request to `app.log` (`adapter/http/middleware/logging.go:34`); a
  pinger every minute would add 1,440 lines a day. `code`
- Docker: `compose.yml` has no `healthcheck` or `stop_grace_period` (Docker's default grace is
  10 s, then SIGKILL). The image is alpine (busybox `wget` available). `code`
- `docs/deployment.md:120` lists "No health-check endpoint or graceful shutdown yet (T-027)". `code`
- Windows: Ctrl+C arrives as `os.Interrupt`; `syscall.SIGTERM` compiles there but isn't sent.
  Listening for both covers both. NSSM's stop sends Ctrl+C first but waits only 1.5 s by default
  before escalating to TerminateProcess ([nssm.cc/usage](https://nssm.cc/usage)), so the docs say to
  raise `AppStopMethodConsole`. `web`

## Making it complete
| Gap | Source | In scope? |
|---|---|---|
| `GET /healthz`: liveness, no DB, 200 | `code` | yes |
| `GET /readyz`: DB ping (2 s), 200 / 503; 503 once shutting down | `code` | yes |
| Server timeouts | `code` | yes |
| Graceful shutdown on SIGINT/SIGTERM: stop listening, finish in-flight requests (20 s), close DB | `code`/`web` | yes |
| Close live-count sockets with "going away" on shutdown (dashboard already reconnects) | `code`/`web` | yes |
| Backups stop cleanly: running backup cancelled and recorded as stopped (not left `running`) | `code` | yes |
| Health pings not written to `app.log` | `code` | yes |
| Docker `HEALTHCHECK` + `stop_grace_period: 30s` | `code` | yes |
| Docs: deployment.md section | `code` | yes |
| Structured logs, error tracking, uptime pinger / metrics | card split | follow-up (T-163, T-164, T-165) |

## Decisions for you
Owner's answers (2026-12-06): 1 (a) stop and record; 2 status only; 3 timeouts as proposed.

1. **A backup running when the server stops.** (a) Stop it and record the run as failed, "The
   server stopped before this backup finished." (recommended: the schedule retries it 10 minutes
   after start-up, and waiting could take minutes, past Docker's kill); (b) wait for it, up to the
   grace period, then kill.
2. **What the health answers reveal.** Recommended: no details beyond `{"status":"ok"}` /
   `{"status":"unavailable"}`, and the database error goes to the log only, since the endpoints
   are open to anyone who can reach the server. (Alternative: include the error text.)
3. **Timeouts.** Recommended: header 10 s, read 30 s, write 2 min (room for a big PDF or report
   on a slow machine), idle 2 min. Shutdown waits 20 s for requests.

## Design
- `adapter/http/router/health.go`: `HealthHandler(pinger, draining)`, serving `/healthz` and
  `/readyz` (GET/HEAD only), JSON, `Cache-Control: no-store`. `pinger` is a small interface
  (`PingContext(ctx) error`) met by `*sqlx.DB`; `draining` is an `*atomic.Bool`. Mounted in
  `finalHandler` before the middleware stack, like `/ws`: no auth, no CSRF, not logged.
- `main.go`: the `http.Server` gets the timeouts; `serve(ctx, srv, grace)` runs `ListenAndServe`
  in a goroutine, waits for the signal context (`signal.NotifyContext(os.Interrupt,
  syscall.SIGTERM)`) or a listen error, then sets `draining`, calls `Shutdown` with a 20 s
  deadline, then stops backups and closes the DB. Exit code 0 on a clean stop, 1 on a listen error.
- `srv.RegisterOnShutdown(wsHub.CloseAll)`: each socket gets a 1001 "going away" close frame.
- Backups: `Start(ctx)` keeps its ctx for the schedule; new `Stop(ctx)` cancels the schedule and a
  running backup (manual too: its work ctx gets a cancel the service holds), then waits (bounded
  by ctx) for `work` to save its outcome. `finish` writes on `context.WithoutCancel`, and a run
  cut by the stop is saved as failed with `interruptedRun`.
- `main.go healthcheck` subcommand: GETs `http://127.0.0.1:<PHARMACY_PORT>/healthz` (port from the
  embedded config, so it can't drift from the Dockerfile), exit 0/1. Dockerfile `HEALTHCHECK CMD
  ["/main", "healthcheck"]`.
- No migrations, permissions, audit entries or UI changes.

## Steps
1. Health handler + tests (`router/health_test.go`: ok, DB down 503 with no error text, draining
   503, POST 405, `/healthz` ignores the DB).
2. `serve` + timeouts + signal handling in `main.go`, test (`main_test.go`: a slow request started
   before cancel completes with 200, new connections are refused, `serve` returns).
3. Hub `CloseAll` + test (client receives close 1001).
4. Backup `Stop` + tests (`backups_test.go`: stop during a running backup records it failed with
   `interruptedRun`; stop with none running returns at once; `finish` saves despite a cancelled ctx).
5. `healthcheck` subcommand, Dockerfile `HEALTHCHECK`, compose `stop_grace_period`.
6. `docs/deployment.md`: health URLs, what stopping does, nginx/Docker notes; drop the "not yet" line.

## Testing
- `go test -race ./...` with `PHARMACY_TEST_DSN`; `make check`.
- Manual: `make run`, curl both endpoints; stop Postgres and see `/readyz` 503; start a slow request
  and Ctrl+C, see it finish; with a stock-taking page open, stop the server and see it reconnect;
  `docker compose up -d --build` then `docker ps` shows `healthy`, and `docker compose stop` exits
  well inside 30 s.
- Not tested automatically: real OS signals (the test cancels the context instead).

## Deploy notes
Rebuild the image (`make assets` first, as always). No migrations or permissions. Optional: point
the proxy or a pinger at `/healthz`.

## Commits
Style: logical groups (owner, 2026-12-06). Planned points:
1. Health endpoints (step 1)
2. Graceful shutdown, timeouts and socket close (steps 2-3)
3. Backup stop (step 4)
4. Docker healthcheck, compose and docs (steps 5-6), plus this plan

## Follow-up cards
Already on the board from the split: T-163 structured logging, T-164 error tracking, T-165 uptime
monitoring & metrics.

## Sources
- `go doc net/http.Server.Shutdown` / `RegisterOnShutdown`: Shutdown semantics, hijacked conns.
- `go doc os/signal.NotifyContext`.
- gorilla/websocket v1.5.3 `server.go:250`: deadlines cleared on upgrade.
- [Docker: HEALTHCHECK](https://docs.docker.com/reference/dockerfile/#healthcheck) and
  [compose `stop_grace_period`](https://docs.docker.com/reference/compose-file/services/#stop_grace_period).

## Review (2026-12-06)
`/code-review high` findings, all fixed:
- A scheduled backup cut by the signal context (before `Stop` runs) was saved with the raw
  "context canceled" error; `work` now treats its caller's context ending as a stop too (test added).
- `Hub.Run`'s broadcast deleted clients under the read lock, which `CloseAll` now iterates
  concurrently; it takes the write lock.
- Pre-existing: the image ran as `appuser` in `/`, so `app.log` couldn't be created and the server
  never started; `WORKDIR /app`. Checked by building the image: healthy, `docker stop` exits 0.
- `RegisterOnShutdown` hooks aren't waited for, so `CloseAll` is called directly after `serve`.
- `app.log` is left open so late lines aren't lost; Sources list in deployment.md kept as one list.

## Second review (2026-12-07)
- Fixed: a stop during the encrypted copy saved the run as OK with a failed copy, so nothing
  retried it that day; it is now saved as stopped (`stoppedResult`, test added). A cut catch-up
  is noted as "the server stopped first".
- Fixed: `/readyz` can't be seen answering 503 while stopping (`Shutdown` closes the listener at
  once); the docs and comment now say so instead of adding a delay to every stop.
- Fixed: `CloseAll` closes sockets concurrently under one 1 s deadline.
- Fixed (pre-existing): the server listens before the backup start-up marks unfinished runs, so a
  second copy with the port taken exits without touching the running one's backup.
- Left, pre-existing: live-count broadcasts dropped when the hub is busy (unbuffered channel,
  non-blocking send); proposed as a card. `app.log` inside the container is lost on recreate;
  noted for T-163 (logs to stdout).

## Third review (2026-12-07)
- Fixed: a stop no longer replaces a real failure. Whether a run was stopped is decided in `make`
  where a step failed (its context cancelled, not timed out), not after the backup is done.
- Fixed: `/readyz` shares one database ping per second between callers.
- Fixed: the stop needs 30 s (20 + 1 + 5); docs and the `serve.go` comment now say so.
- Fixed in part: a port already in use is also printed to the console; the other start-up
  messages that go only to `app.log` are noted on T-163.
- Left: a socket upgraded in the instant before a stop, not yet registered with the hub, gets no
  going-away frame; the page reconnects either way.

## Fourth review (2026-12-07)
- Fixed: the schedule no longer gets the signal's context, so a scheduled backup runs on through
  the drain and ends at `Stop`, as a manual one does.
- Docs: a dump already made when the stop cut its copy stays in the backups folder; a second
  Ctrl+C exits at once only outside Docker (process 1 ignores it).
- Left: a step failing on its own in the same instant as a stop is recorded as stopped (needs the
  step's error to be checked for cancellation, and how a killed pg_dump reports it is unverified).
