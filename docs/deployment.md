# Deployment

How to run the server for a shop, beyond the local setup in the [README](../README.md#quick-start).
Each item is marked **Required** (the app breaks without it) or **Advised**.

The server listens on plain HTTP on port 8000 (`0.0.0.0:8000`; see `compose.yml`). It has no TLS of its
own, so HTTPS comes from a reverse proxy in front of it. Its settings are read when it starts (see
[Settings](#settings)), so a settings change means a restart, not a rebuild.

## Settings

The server reads its settings when it starts; none are built into the program, so one build (or
one Docker image) serves every shop. `backend/config/.env.example` lists every setting.

- **Where they come from:** environment variables first (an empty one counts as unset). Settings
  files fill in what they leave unset: only the file named by `PHARMACY_ENV_FILE` when it is set;
  otherwise `.env` beside the program (e.g. `C:\Pharmacy\.env` next to `C:\Pharmacy\pharmacy.exe`)
  and then `config/.env` in the working folder (`go run .` from `backend/`), the first file
  winning for each setting. `app.log` records which files were read, never the values.
- **Quoting:** a value with a `$`, a space or a `#` goes in single quotes
  (`POSTGRES_PASSWORD='pa$s #1'`): unquoted or in double quotes, `$name` is replaced by another
  setting's value and ` #` starts a comment. Windows paths go without double quotes
  ([backups.md](backups.md#setting-it-up)).
- **Required:** `POSTGRES_USER`, `POSTGRES_DB` and `SESSION_SECRET` (at least 32 characters; make
  one with `openssl rand -base64 33`). Without them the server refuses to start and says, on the
  console and in `app.log`, which are missing and which file it read. Changing `SESSION_SECRET`
  signs everyone out.
- **Secrets as files:** `SESSION_SECRET`, `CSRF_KEY`, `POSTGRES_PASSWORD` and `BACKUP_PASSWORD`
  can instead be read from a file named by `<NAME>_FILE` (Docker and Kubernetes secrets), without
  its final line break. The environment still wins: a `<NAME>_FILE` in the environment beats a
  `<NAME>` in the settings file, and otherwise the first file giving either form decides.
  Setting both in the same place is refused. Secrets read from a file (either kind) are not put
  in the environment, so `pg_dump` and `pg_restore` don't inherit them. A relative `_FILE` path in
  a settings file is read beside that file (a Windows service starts in `C:\Windows\System32`);
  give `PHARMACY_ENV_FILE` as a full path for the same reason.
- **A settings file with a mistake** (an unclosed quote, a bad name) stops start-up with the
  file's name only: the details could show a password. Any settings error that stops the server
  is written to `app.log` too, as a service has no console. A UTF-8 byte order mark (Windows
  PowerShell 5, older Notepad) is fine.
- **Protect the file:** it holds the database password and the cookie and backup secrets. On
  Windows, let only the account the service runs as (and administrators) read it; elsewhere
  `chmod 600`.
- **Docker:** `compose.yml` passes `backend/config/.env` and then `backend/.env` (the file the
  database was created from, so it wins for `POSTGRES_*`) to the server, and sets `DB_HOST: data`.
  `.dockerignore` keeps every `.env` out of the image.
- **Upgrading from a build with settings built in (before T-028):** before starting the new
  version, copy the `backend/config/.env` it was built from to `.env` beside the program, with
  the same values. Keep `SESSION_SECRET` (or everyone is signed out) and `BACKUP_PASSWORD` (or
  `decrypt-backup` asks for the old one to open older copies). A `SESSION_SECRET` under 32
  characters is now refused: replace it (everyone signs in again once), ideally after closing
  time.

## Before building

- **Required:** `make assets` before `go build` or `docker compose build server`. The frontend is
  embedded in the binary, and `backend/template/static/dist/` is not tracked in git, so a build without
  it has no screens.
- **Required:** run the migrations (`make migrate-up DB_URL=...`) before starting a new version.

## Behind a reverse proxy (nginx)

```nginx
server {
    listen 443 ssl;
    server_name shop.example.com;
    # ssl_certificate / ssl_certificate_key ...

    location / {
        proxy_pass http://127.0.0.1:8000;
        proxy_set_header Host $host;                       # Required
        proxy_set_header X-Forwarded-Proto $scheme;        # Required with HTTPS
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }

    # Live stock-taking updates (WebSocket)
    location /ws {
        proxy_pass http://127.0.0.1:8000;
        proxy_http_version 1.1;                            # Required before nginx 1.29.7
        proxy_set_header Upgrade $http_upgrade;            # Required
        proxy_set_header Connection "upgrade";             # Required
        proxy_set_header Host $host;                       # Required
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 1h;                             # Advised
    }
}
```

What each line is for:

- **`Host $host` (Required).** By default nginx sends the `proxy_pass` address as `Host`
  (`127.0.0.1:8000` here), not the address the browser used. The app compares the browser's `Origin`
  with `Host` in two places:
  - every save (CSRF check, `gorilla/csrf`); without it, every save is refused with 403
    `csrf_failed`.
  - the live stock-taking socket (`/ws`, gorilla/websocket's same-origin check); without it, the
    handshake gets 403 and the count screen says "Live updates aren't connecting".
- **`X-Forwarded-Proto $scheme` (Required when the proxy serves HTTPS).** The app sees plain HTTP from
  the proxy. It reads this header (`config.RequestIsHTTPS` in `backend/config/session.go`) to learn
  the browser used HTTPS. Without it the CSRF check compares the browser's `https://` origin with
  `http://` and refuses every save, and the session and CSRF cookies are not marked `Secure`. It also
  decides whether the app sends `Strict-Transport-Security` (one year, no subdomains), which tells
  browsers to use HTTPS only for that address from then on. Once a shop has been reached over
  HTTPS, its browsers refuse plain `http://` for that name for a year, on every port, so don't
  switch an HTTPS address back to plain HTTP, and don't also use the app's direct address
  (`http://name:8000`) under the same name: the browser would try HTTPS on port 8000 and fail.
  Behind an HTTPS proxy, publish port 8000 on `127.0.0.1` only.
- **Security headers.** The app sets its own Content-Security-Policy, `X-Frame-Options`,
  `X-Content-Type-Options`, `Referrer-Policy` and `Permissions-Policy` on every response
  (`middleware.SecurityHeaders`). Don't add a second CSP at the proxy: browsers apply both, and the
  proxy's can't know the per-request nonce the pages' inline scripts carry.
- **`Upgrade` / `Connection` (Required on `/ws`).** WebSocket needs the HTTP/1.1 upgrade, which nginx
  doesn't pass on by itself. `proxy_http_version 1.1` is nginx's default only from 1.29.7.
- **`proxy_read_timeout` (Advised on `/ws`).** nginx closes a proxied WebSocket that has sent nothing
  for 60 s by default, and the server sends no keep-alive pings. A quiet count would then reconnect
  every minute. Nothing is lost (the page re-reads the count after each reconnect), but it's needless
  churn. Make it longer than a quiet spell is likely to last.
- **`X-Forwarded-For` (Advised).** With `TRUST_PROXY_HEADERS=true` the sign-in limits read the
  client's address from it (see [Sign-in limits](#sign-in-limits)); keep the
  `$proxy_add_x_forwarded_for` form, which puts the address nginx saw last.

Other proxies (Caddy, Traefik, a cloud load balancer) need the same things: keep the browser's
`Host`, send `X-Forwarded-Proto`, allow WebSocket upgrades on `/ws`, and don't cut idle sockets after
a minute.

## Keep the app port private

- **Advised:** behind a proxy, publish the app port only to the machine itself, so nobody reaches
  the app around the proxy (and its HTTPS). In `compose.yml`, `ports: - 127.0.0.1:8000:8000` instead of
  `8000:8000`. Likewise the database's `5432:5432` is only needed for running migrations and tools from
  the host; `127.0.0.1:5432:5432` keeps it off the network.

## Sessions and cookies

- A session ends at the next 03:00 (server time) after sign-in. The browser drops the cookie then,
  and the server refuses it too, so a copied cookie stops working at the same moment.
- Over HTTPS (TLS, or `https` in `X-Forwarded-Proto` from the proxy) the session and CSRF cookies
  are marked `Secure`. Over plain HTTP they aren't, so a shop that runs the app only on its own
  network without HTTPS still works. Both are `HttpOnly` and `SameSite=Lax`.
- **Required once a name is served over HTTPS:** redirect HTTP to HTTPS at the proxy for that name.
  A browser that has the `Secure` cookies from `https://shop` refuses the plain ones from
  `http://shop`, so on that name it can't sign in or save over plain HTTP.
- Deploying T-024 signs everyone out once: sessions saved before it don't carry their end time. The
  CSRF key changes too (`pharmacy/csrf/v2`). Open app screens are unaffected (they fetch a new
  token before every save), but a sign-in page that was already open sends the token it loaded
  with, and refuses the right password as "Invalid username or password" until it is reloaded.
  **Reload any open sign-in page after deploying.**
- Every sign-in is a row in `user_session`, and every request checks its row is still open; the
  permissions, role and name are read from the database with it (kept in memory for up to a
  minute), not from the cookie, so an admin's change applies on the user's next request. Signing
  out ends that device's session on the server, so a copy of its cookie stops working; an admin's
  "Sign out everywhere" and a password reset end all of the user's sessions.
- **Deploying T-023 signs everyone out once**: cookies from before it have no server-side session.
  Open screens show "You've been signed out" and keep what's on them; staff sign in again in a new
  tab and press Continue.
- **Run one server process.** The in-memory copy is cleared at once by an admin's change only in
  the process that made it. With more than one process behind the proxy, the others keep the old
  permissions, and still accept a signed-out cookie, for up to a minute.

## Sign-in limits

Wrong passwords are counted in the database (T-150), so a restart doesn't reset them:

- **5 wrong passwords for one username in 15 minutes** lock that username for 15 minutes, even
  against the right password. The username is counted as typed, trimmed and in any case, so
  unknown usernames lock too and the answers don't show which names exist. The lock is in the
  user's audit history (`locked_out`, no actor). An admin can end it early with **Unlock** on the
  Users page (audited `unlocked`); signing in clears the count.
- **30 wrong passwords from one client address in 15 minutes** pause that address for 15
  minutes, for every username. Pauses are logged, not audited; the Users page shows them, with
  **Lift pause**.
- Attempts on the same username or address take turns inside the server, so a burst of parallel
  guesses gets no more than the limit. Only a wrong password counts; the right one never adds to
  the count. (This is one more reason to run one server process.)
- A locked sign-in gets `429` with code `locked_out`, `retry_after_seconds` and a `Retry-After`
  header; the sign-in page says "Too many attempts. Try again in N minutes."

**Which address is counted.** Without a proxy (the shop's own network) it is the connection's
address, whatever headers the client sends. Behind a proxy every request arrives from the proxy:

- `TRUST_PROXY_HEADERS=false` (the default): a proxy on the same machine or a private network
  (the connection comes from a loopback or private address, such as `127.0.0.1` or Docker's
  `172.17.0.1`, and carries `X-Forwarded-For` or `X-Real-IP`) has no known client address, and
  only the per-username limit applies. A device on the shop's network can do the same by sending
  those headers; it still meets the username limit. A proxy on a public address makes every till
  share the proxy's address and one count of 30.
- `TRUST_PROXY_HEADERS=true`: the address is the last `X-Forwarded-For` entry, the one your proxy
  added. Turn it on behind a proxy that isn't on the same machine (or the app in Docker), and only
  when the app port is reachable through the proxy alone
  ([Keep the app port private](#keep-the-app-port-private)); otherwise a client can name any
  address.

If every till reaches the app from one address (one office router, or a proxy without the
setting), 30 mistyped passwords across the staff pause everyone, admins included. An admin who is
already signed in, or signs in from another network, can lift it on the Users page; otherwise it
ends by itself after 15 minutes.

## Backups

- **Advised:** set `BACKUP_COPY_DIR` and `BACKUP_PASSWORD` in the settings, then restart,
  so each daily backup is also copied, encrypted, off the machine's own disk. Without them backups
  are made but stay on this computer, and Administration → Backups warns about it.
- **Required for backups:** the PostgreSQL command-line tools (`pg_dump`, `pg_restore`) at least
  as new as the database server, on `PATH`, in `C:\Program Files\PostgreSQL\<version>\bin`, or
  in `PG_BIN_DIR`.
- After deploying, press **Back up now** once and check it says *Copied*, then do the "check a
  backup" restore. Setup, warnings and restoring: [backups.md](backups.md).

## Health checks and stopping

- `GET /healthz` answers 200 `{"status":"ok"}` while the server runs; it never asks the database.
  `GET /readyz` also pings the database (2 s) and answers 503 `{"status":"unavailable"}` when it
  can't reach it. Once stopping, the server takes no new connections, so a pinger sees it as
  down. Neither needs a sign-in, says why it failed (that goes to `app.log`), or is written to
  the log. Point an uptime pinger at `/readyz` through the proxy.
- The Docker image checks `/healthz` every 30 seconds (`/main healthcheck`, on the server's own
  port), so `docker ps` shows the server as healthy or unhealthy. Nothing restarts it on that.
- **Stopping** (Ctrl+C, `docker compose stop`, or a service manager's stop) is graceful: the server
  stops taking connections, lets requests in progress (a sale being saved) finish for up to
  20 seconds, tells open stock-taking pages it is restarting (they reconnect), stops a running
  backup and records it as failed ("The server stopped before this backup finished."; the next
  one is made about 10 minutes after start-up), then exits. Outside Docker, a second Ctrl+C
  exits at once (in the container the server is process 1, which ignores it; Docker kills it
  after `stop_grace_period`).
- **Required:** whatever stops the server must give it 30 seconds before killing it (up to
  20 for requests, 1 to close live-count sockets, 5 for a running backup to record its end).
  `compose.yml` sets `stop_grace_period: 30s` (Docker's default is 10). On Windows, run it under a
  service manager that sends Ctrl+C first. NSSM does, but waits only 1.5 seconds by default before
  it moves on and finally kills the process; raise that wait with
  `nssm set <service> AppStopMethodConsole 30000`.
- Timeouts: a client gets 10 s to send its headers and 30 s for the whole request; a response may
  take up to 2 minutes; an idle connection is closed after 2 minutes. The `/ws` socket is not
  subject to them.

## Known gaps

- Sign-out removes the cookie from the browser, but a copy of it keeps working until 03:00
  (T-023). Sign-out is a plain link, so another site can sign a user out (T-153).

## Sources

- [nginx: WebSocket proxying](https://nginx.org/en/docs/http/websocket.html): `Upgrade`/`Connection`
  headers, and the 60-second idle close and `proxy_read_timeout`.
- [nginx: proxy module](https://nginx.org/en/docs/http/ngx_http_proxy_module.html): default
  `proxy_set_header Host $proxy_host`, `proxy_read_timeout` 60s, `proxy_http_version` 1.1 from 1.29.7.
- [NSSM usage](https://nssm.cc/usage): a stop sends Ctrl+C first, then WM_CLOSE, WM_QUIT and
  TerminateProcess, waiting 1500 ms after each by default (`AppStopMethodConsole` and the others).
- [Go `http.Server.Shutdown`](https://pkg.go.dev/net/http#Server.Shutdown): closes listeners, waits
  for active connections, leaves hijacked ones (WebSockets) to the caller.
