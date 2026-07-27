# Simplify Cloudreve Uploader

A small service that turns Cloudreve into a one-call image host: `POST` an image
with an API key, get a URL back. A separate web dashboard handles the initial
Cloudreve authorisation, the upload rules, the API keys, and a gallery of
everything that has been filed.

The Cloudreve session is established once through OAuth and then kept alive by
the backend, so the service runs unattended for as long as its refresh token
stays valid.

```
frontend/            React + TypeScript dashboard, served by nginx
backend/             Go + Gin API (single binary, SQLite, no CGO)
docker-compose.yml   Both, behind one domain
```

Deploying? Skip to [Deploying with Docker](#deploying-with-docker).

---

## What you need to provide

Both `.env.example` files list every value. The four that require a decision on
the Cloudreve side:

| Value | Where it comes from |
| --- | --- |
| `CLOUDREVE_BASE_URL` | Your Cloudreve site root, e.g. `https://drive.example.com` |
| `CLOUDREVE_CLIENT_ID` / `CLOUDREVE_CLIENT_SECRET` | Cloudreve admin panel → OAuth applications → create a client |
| `CLOUDREVE_REDIRECT_URI` | Register `<backend>/api/admin/cloudreve/callback` on that client. It must match exactly. |
| `CLOUDREVE_SCOPES` | Must be a **subset of the permissions ticked on that OAuth client**, or consent fails with "Invalid scope requested". Names are PascalCase and dotted (`Files.Write`), plus the standard `openid` / `profile` / `offline_access`. Must include `offline_access`, or Cloudreve issues no refresh token and the service stops working after the first hour. |

---

## Setup

**1. Backend configuration**

```bash
cp backend/.env.example backend/.env
```

Generate the two secrets it needs:

```bash
cd backend && go run ./cmd/hashpassword "your admin password"
```

```bash
openssl rand -base64 48
```

Put the first in `ADMIN_PASSWORD_HASH` and the second in `SESSION_SECRET`, then
fill in the Cloudreve values.

> **Wrap both in single quotes.** `.env` values are variable-expanded unless
> single-quoted, and a bcrypt hash starts with `$2a$10$` — unquoted, the `$2a`
> and `$10` are eaten and the hash is silently corrupted, so every login fails
> with a correct password. The backend now refuses to start on a malformed hash
> rather than letting this reach the login screen.
>
> ```
> ADMIN_PASSWORD_HASH='$2a$10$...'
> ```

**2. Run the backend**

```bash
cd backend && go run ./cmd/server
```

Or with live reload, using the checked-in `.air.toml`:

```bash
cd backend && air
```

**3. Run the frontend**

```bash
cp frontend/.env.example frontend/.env.local
```

```bash
cd frontend && npm install && npm run dev
```

**4. Connect Cloudreve**

Open http://localhost:5173, sign in with the admin credentials, and click
**Authorise Cloudreve** in the connection panel. That is the only time anyone
has to touch Cloudreve directly.

---

## Using the upload endpoint

Create a key under **Upload keys** in the dashboard, then:

```bash
curl -X POST http://localhost:8080/api/v1/upload -H "Authorization: Bearer scu_..." -F "file=@photo.png"
```

```json
{
  "url": "https://drive.example.com/f/AbC123",
  "id": "0f1c…",
  "file_name": "photo-9d4a.png",
  "uri": "cloudreve://my/myblog/Image/photo-9d4a.png",
  "mime_type": "image/png",
  "size_bytes": 284119,
  "created_at": "2026-07-27T11:04:22Z"
}
```

A raw binary body works too, for clients that cannot build a multipart request:

```bash
curl -X POST "http://localhost:8080/api/v1/upload?filename=photo.png" -H "Authorization: Bearer scu_..." -H "Content-Type: image/png" --data-binary @photo.png
```

The key may also be sent as `X-API-Key`. If no content type is supplied, the
body is sniffed.

### Uploading from an editor or extension

A client running in a browser context — an Obsidian plugin, a browser
extension — sends an `Origin` the API has to be told to accept, otherwise the
browser blocks the call before your code sees a response:

> Access to XMLHttpRequest … from origin `app://obsidian.md` has been blocked by
> CORS policy

Add the origin to `CORS_ALLOWED_ORIGINS` and restart:

```
CORS_ALLOWED_ORIGINS=http://localhost:5173,app://obsidian.md
```

Non-HTTP schemes such as `app://` and `chrome-extension://` are handled: their
scheme is declared to the CORS layer automatically, so no code change is needed
to add a client.

Command line tools like `curl` are unaffected — CORS is a browser rule, not a
server-side restriction on who may call the API.

If the origin is already allowed and the error instead says a specific request
*header* isn't permitted —

> Request header field access-control-allow-origin is not allowed by
> Access-Control-Allow-Headers in preflight response

— that's a different problem: some HTTP clients send unusual headers on their
preflight (Obsidian's has been observed sending `Access-Control-Allow-Origin`
as a *request* header, which is normally response-only), and every such header
has to be explicitly named on the server or the browser blocks the real request
regardless of the origin being correct. This is already handled for the case
above; if a different client hits a different header, it needs adding to
`AllowHeaders` in `backend/internal/httpapi/router.go`.

---

## API reference

The backend serves a browsable reference, rendered by
[Scalar](https://scalar.com) from an OpenAPI 3.1 document embedded in the
binary, so the docs ship with the service and cannot drift from it.

- **`/docs`** — the reference. Also linked from the dashboard's settings panel.
- **`/api/openapi.yaml`** — the raw document, for generating clients.

Both are public: they describe the interface and contain no credentials.

## API routes

### Public — API key auth

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/api/v1/upload` | Upload an image, return its URL |
| `GET` | `/api/v1/limits` | Current size limit and accepted types |
| `GET` | `/api/v1/health` | Liveness: is the process serving |
| `GET` | `/api/v1/ready` | Readiness: database reachable and Cloudreve connected |

`health` and `ready` need no key.

### Admin — session auth

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/api/admin/login` | Sign in, returns a session token |
| `GET` | `/api/admin/me` | Confirm the session is still valid |
| `GET` | `/api/admin/cloudreve/status` | Connection state and token expiry |
| `POST` | `/api/admin/cloudreve/authorize` | Start the OAuth flow, returns the consent URL |
| `GET` | `/api/admin/cloudreve/callback` | OAuth redirect target (no session; the `state` value authenticates it) |
| `POST` | `/api/admin/cloudreve/refresh` | Force a token refresh |
| `DELETE` | `/api/admin/cloudreve` | Disconnect |
| `GET` `PATCH` | `/api/admin/settings` | Read and change the upload rules |
| `GET` | `/api/admin/gallery` | Paginated gallery, supports `?q=` `?page=` `?page_size=` |
| `GET` | `/api/admin/gallery/stats` | Dashboard counters |
| `DELETE` | `/api/admin/gallery/:id` | Remove from the gallery; the file stays in Cloudreve |
| `POST` | `/api/admin/uploads` | Upload from the dashboard |
| `POST` | `/api/admin/uploads/:id/refresh-link` | Re-mint a direct link |
| `GET` `POST` | `/api/admin/api-keys` | List and create keys |
| `POST` | `/api/admin/api-keys/:id/revoke` | Stop a key working, keep it listed |
| `DELETE` | `/api/admin/api-keys/:id` | Delete a key and its history |

Failures share one envelope, so clients can branch on `code` rather than parse
prose:

```json
{ "code": "payload_too_large", "message": "…", "field": "file" }
```

---

## How it works

**Upload** follows the three-step Cloudreve v4 flow: `PUT /file/upload` opens a
session and returns a chunk size, chunks go to
`POST /file/upload/{session}/{index}` in order from 0, and
`PUT /file/source` mints the public link. A failed chunk deletes the session so
a retry with the same name can succeed.

**Authorising** stores the `state` and PKCE verifier in the database, not in
memory, so a restart between the consent redirect and the callback does not
discard a valid authorisation. Rows are single use and expire after ten minutes.
This matters in development, where `air` restarts on every save, and on any
deploy that lands mid-consent.

Cloudreve redirects to the **backend**, which is not where the dashboard runs,
so the callback immediately redirects on to `FRONTEND_URL` with the outcome in
the query string. The dashboard reads it, reports it, and cleans the URL. This
works whether the flow ran in a popup, which then closes itself, or in the same
tab, which is what happens when the browser blocks the popup — the case that
would otherwise strand you on an API host with no way back.

**Staying connected** is the job of `internal/tokens`. Two mechanisms overlap: a
background ticker renews the access token well before it expires, and the
request path renews lazily if it ever finds a stale one. A refresh is
serialised, so a burst of concurrent uploads produces exactly one upstream call,
and the rotated refresh token is persisted every time. An unexpected 401 from
Cloudreve triggers one forced refresh and one retry, which covers a token
revoked on the server side. When the refresh token itself nears expiry the logs
warn a week ahead.

**The gallery** is served from the local database rather than by listing the
remote directory. It stays fast, and it keeps working while Cloudreve is briefly
unreachable. Removing an image removes the record only — this service is
deliberately unable to delete anything from your storage.

### Layout

```
backend/
  cmd/server/            entry point and wiring
  cmd/hashpassword/      generates ADMIN_PASSWORD_HASH
  internal/
    config/              environment loading and validation
    store/               SQLite: tokens, settings, API keys, uploads
    cloudreve/           typed v4 API client (OAuth, upload, direct links)
    tokens/              keeps the grant alive
    naming/              safe filenames
    service/             upload pipeline, gallery, auth, settings, OAuth
    httpapi/             router, middleware, handlers, response shaping
    httpapi/             router, middleware, handlers, response shaping
      docs/              OpenAPI document and the Scalar reference page
frontend/src/
  lib/                   API client, session, formatting
  components/            dropzone, mosaic gallery, settings drawer, toasts
  pages/                 login, dashboard
```

The dashboard is images first: the upload area and the gallery are the whole
screen, and everything configuration-shaped — the Cloudreve connection, the
upload rules, the API keys, the link to the docs — lives in a panel behind the
**Settings** button. The dot on that button carries the connection state, so a
broken link is visible without opening anything.

---

## Tests

```bash
cd backend && go test ./...
```

Covers the chunking plan and session cleanup, the size and content-type gates,
filename sanitising against path traversal, and the token manager's refresh,
expiry and concurrency behaviour.

---

## Deploying with Docker

One domain, two containers. `web` is the only thing that listens: it serves the
dashboard and proxies `/api` and `/docs` to `backend`, which is never published.
Because everything arrives on one origin there is no CORS, and the OAuth
redirect URI is just a path on your domain.

```
                      ┌───────────────────────────────┐
  https://your.domain │  web (nginx)                  │
  ──────────────────► │   /        → dashboard        │
                      │   /api/*   → backend:8080     │
                      │   /docs    → backend:8080     │
                      └───────────────────────────────┘
                                     │  internal network only
                      ┌───────────────────────────────┐
                      │  backend (Go)  +  /data volume│
                      └───────────────────────────────┘
```

**1. Configure**

```bash
cp .env.example .env
```

Set `PUBLIC_URL` to your domain. Everything else is derived from it, including
`CLOUDREVE_REDIRECT_URI`. Generate the two secrets:

```bash
cd backend && go run ./cmd/hashpassword "your admin password"
```

```bash
openssl rand -base64 48
```

### The dollar-sign trap

A bcrypt hash starts `$2a$10$`, and a `$` is what every config layer wants to
expand. Pick the form that matches who reads your `.env`:

| Where the value is read | Write it as |
| --- | --- |
| Plain `docker compose` (`.env` beside the compose file) | `ADMIN_PASSWORD_HASH='$2a$10$…'` — single quotes, no expansion |
| A hosting panel that expands variables (Dokploy, Coolify, Portainer, Railway) | `ADMIN_PASSWORD_HASH=$$2a$$10$$…` — doubled, collapses back to one |
| Anywhere, if you would rather not think about it | `ADMIN_PASSWORD_HASH_FILE=/run/secrets/admin_hash` |

The backend accepts both the plain and the doubled form, and refuses to start on
a corrupted one rather than letting it surface as a login that always fails.
`SESSION_SECRET` and `CLOUDREVE_CLIENT_SECRET` support the same `_FILE` suffix.

If startup says the hash is *"N characters, but a bcrypt hash is exactly 60"*,
characters were stripped by expansion — no amount of re-reading recovers them,
so switch to one of the forms above.

**2. Register the redirect URI**

On the Cloudreve OAuth client, register exactly:

```
https://your.domain/api/admin/cloudreve/callback
```

**3. Start**

```bash
docker compose up -d --build
```

This publishes `HTTP_PORT` (8080 by default). Put a TLS-terminating proxy in
front of it — Caddy, Traefik, Dokploy, or Cloudflare Tunnel — serving
`PUBLIC_URL`. If that proxy is not on a Docker private range, add its address to
`TRUSTED_PROXIES`, or per-IP rate limiting on the login endpoint is either
useless or spoofable.

**4. Authorise**

Open your domain, sign in, then **Settings → Connection → Authorise Cloudreve**.

### Notes

- **State lives in the `uploader-data` volume**: the OAuth grant, the gallery
  and the API keys. Delete it and you re-authorise from scratch. Back it up.
- **Upload defaults in `.env` seed the settings on first boot only.** After
  that the dashboard is the source of truth and editing `.env` does nothing.
- **Raising `UPLOAD_MAX_SIZE_BYTES` past 64 MB** also needs
  `client_max_body_size` raised in `frontend/nginx.conf`, or nginx rejects the
  upload before the backend can explain why.
- **`VITE_API_BASE_URL` is baked in at image build time**, not read at runtime.
  It is empty on purpose, meaning "same origin". Changing it needs a rebuild.

## Deploying without Docker

Build both sides:

```bash
cd backend && go build -ldflags "-X main.version=$(git rev-parse --short HEAD)" -o server ./cmd/server
```

```bash
cd frontend && npm run build
```

`frontend/dist/` is static. Set `VITE_API_BASE_URL` **before** building, since
Vite inlines it.

On the backend, set `APP_ENV=production`, add the frontend's origin to
`CORS_ALLOWED_ORIGINS`, put `DATABASE_PATH` on a persistent volume, and set
`TRUSTED_PROXIES` to your reverse proxy's address — otherwise a client can spoof
`X-Forwarded-For` and defeat per-IP rate limiting on the login endpoint.
