# Phoenix

**Game server management, reborn.** Phoenix is a modern rewrite of the
[Pterodactyl Panel](https://github.com/pterodactyl/panel): faster, lighter,
nicer to look at, and simple to install, while staying compatible with what
you already run.

> **Status: early development.** 
![Dashboard](docs/screenshots/dashboard.png)

| Console | Files | Schedules |
|---|---|---|
| ![Console](docs/screenshots/console.png) | ![Files](docs/screenshots/files.png) | ![Schedules](docs/screenshots/schedules.png) |
| **Account** | **Admin: server** | **Admin: node** |
| ![Account](docs/screenshots/account.png) | ![Admin server](docs/screenshots/admin-server.png) | ![Admin node](docs/screenshots/admin-node.png) |
| **Admin: egg editor** | **Admin: settings** | **Admin: mounts** |
| ![Egg editor](docs/screenshots/admin-egg.png) | ![Settings](docs/screenshots/admin-settings.png) | ![Mounts](docs/screenshots/admin-mounts.png) |

## Install

On a Debian, Ubuntu or RHEL-compatible server, as root:

```bash
curl -sSL https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.sh | bash -s -- --install --from-source
```

The installer asks a few questions and sets up everything: MariaDB (or your
own database), the configuration in `/etc/phoenix/.env`, an administrator, a
`phoenix` systemd service, and HTTPS with a free Let's Encrypt certificate:
through nginx by default, or served by Phoenix itself on ports 80 and 443
with `--no-nginx`. Only a panel reached by IP address stays on plain http,
since Let's Encrypt cannot certify an IP. Every question has a flag for
unattended installs (`install.sh --help`).

**Coming from Pterodactyl?** Run the same command on the panel's server. The
installer finds `/var/www/pterodactyl/.env` and offers to reuse it: Phoenix
uses the same database, so users, servers, nodes and API keys keep working
and Wings needs no changes. Phoenix does not change Pterodactyl's data, so
you can switch back.

To update, run the installer again. It keeps the previous version and a
database backup (in `/var/backups/phoenix`) and goes back to them on its own
if Phoenix does not start afterwards; `install.sh --rollback` does the same
by hand. `install.sh --uninstall` removes the
service and binary but keeps your database and configuration.

**Game servers on the same machine?** The installer can also install Docker
and Wings and connect them to the panel: it creates a location, a node and
its ports (25565-25575 by default), writes `/etc/pterodactyl/config.yml` and
starts the `wings` service, so the node shows online straight away. Say yes
when it asks, or run it again later and choose **Wings** (`--install-wings`;
`--remove-wings` takes it off again). Wings uses port 8443 when the panel
already has 8080, and the panel's Let's Encrypt certificate when the panel
uses https. If Wings is already there (for example from Pterodactyl), the
installer checks that it belongs to a node of this panel and points it at
Phoenix's address.

Until the first release is published, add `--from-source` (needs Go and
Node.js 22).

**Public demo.** The installer's **Public demo** option (`--demo`, or
`-Demo` on Windows) installs Phoenix with a shared, read-only `demo` account
whose sign-in details are shown on the login page. The demo account can look
around but cannot change anything: every change is refused, the console only
shows output, SFTP is refused and it is never an administrator. Add it to a
server in the admin area to show that server. This option only works on the
official Phoenix demo server: the installer checks this server's public
address against a salted, slow hash stored in the source, so the address
itself is not published. `phoenix demo:disable` turns demo mode off.

### Windows

The panel also runs natively on Windows 10/11 and Windows Server 2019 or
newer (x64 or ARM64). Wings, the daemon on your game server nodes, still
needs Linux with Docker. In an elevated PowerShell:

```powershell
irm https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.ps1 -OutFile install.ps1
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

The installer sets up MariaDB (or uses your own MySQL/MariaDB server), the
configuration in `C:\ProgramData\Phoenix\.env`, an administrator, a
`Phoenix` Windows service (running as LocalService, restarted on failure)
and a Windows Firewall rule. For HTTPS you can pick:

- **LetsEncrypt**: Phoenix serves ports 80 and 443 itself and gets and renews
  a Let's Encrypt certificate (no IIS or nginx needed).
- **Certificate**: Phoenix serves your own PEM certificate and key, and loads
  them again when they are renewed (for example by win-acme).
- **Proxy**: Phoenix listens on `127.0.0.1` behind IIS, Caddy or nginx.
- **None**: plain http on a port of your choice.

Every question has a parameter for unattended installs (see
`Get-Help .\install.ps1 -Full`), for example:

```powershell
.\install.ps1 -Domain panel.example.com -Https LetsEncrypt -LetsEncryptEmail you@example.com
```

Run it again to update; `-Uninstall` removes the service and binary but keeps
the database and `C:\ProgramData\Phoenix`. Until the first release with
Windows builds is published, build `phoenix.exe` (`make web` then
`GOOS=windows go build -o phoenix.exe ./cmd/phoenix`) and pass
`-BinaryPath .\phoenix.exe`.

The service can also be managed with the binary itself:
`phoenix -env C:\ProgramData\Phoenix\.env service:install`, plus
`service:start`, `service:stop`, `service:status` and `service:uninstall`.

### Built-in HTTPS

On any system Phoenix can serve HTTPS without a reverse proxy. Set these in
the `.env` file:

| Key | Meaning |
| --- | --- |
| `PHOENIX_TLS_ACME=true` | get a Let's Encrypt certificate for the host in `APP_URL` |
| `PHOENIX_ACME_EMAIL` | contact address for Let's Encrypt |
| `PHOENIX_ACME_CACHE` | folder for certificates (default `certs` next to `.env`) |
| `PHOENIX_TLS_CERT`, `PHOENIX_TLS_KEY` | or: your own PEM certificate and key |
| `PHOENIX_HTTP_LISTEN` | e.g. `:80`: redirects to HTTPS and answers Let's Encrypt checks |

With these set, `PHOENIX_LISTEN` is usually `:443`, and an `http://`
`APP_URL` is treated as `https://`.

### Panel address and Wings

Wings' `remote:`, the Auto-deploy `wings configure` command, e-mail links and
SSO callbacks are all built from `APP_URL`, so give it as `https://` once the
panel has a certificate. Wings must use the https address: behind a redirect
from http, its POSTs to the panel arrive as GETs and fail. Phoenix logs a
warning at start when `APP_URL` is still http, and when an admin or Wings
reaches the panel over https while `APP_URL` says http, the generated command
and the Wings configuration use https anyway. `localhost` and loopback
addresses are left on http for development.

### Command line

Pterodactyl's Artisan commands have Phoenix equivalents (the `p:` prefix
works too):

```bash
phoenix -env /etc/phoenix/.env user:make            # create a user
phoenix -env /etc/phoenix/.env user:disable2fa      # turn off 2FA for a user
phoenix -env /etc/phoenix/.env environment:setup    # URL, timezone, listen address
phoenix -env /etc/phoenix/.env environment:database # MySQL connection
phoenix -env /etc/phoenix/.env environment:mail     # SMTP
phoenix -env /etc/phoenix/.env node:make           # create a node
phoenix -env /etc/phoenix/.env allocation:make     # add ports to a node
phoenix -env /etc/phoenix/.env node:configuration --format yaml 1 # Wings config.yml
phoenix -env /etc/phoenix/.env db:seed              # add or update the default eggs
phoenix help                                        # everything else
```

A new database gets Pterodactyl's default nests and eggs (Minecraft, Source
Engine, Voice Servers, Rust) automatically. New nodes can be set up with the
**Auto-deploy** button on the node page, which gives a one-line
`wings configure` command. The admin overview says when a new Phoenix
release is out (set `PHOENIX_UPDATE_CHECK=false` to turn that check off).

Housekeeping that Pterodactyl runs from cron (marking stuck backups as
failed after `BACKUP_PRUNE_AGE` minutes, deleting activity older than
`APP_ACTIVITY_PRUNE_DAYS` days) runs inside Phoenix, so no cron job or queue
worker is needed.

## Live co-editing

Several people can edit the same file at once in the file editor and see
each other's cursors and names, like Google Docs. Everyone who opens a file
joins its live session automatically; the bar above the editor shows who is
there, and **Save content** writes the shared text to the server as before
and tells the others it was saved. Undo only takes back your own changes.
Subusers without permission to change files follow along read-only.

The browsers sync the file over a websocket to the panel
(`/api/client/servers/{server}/files/collab`), so a reverse proxy in front
of Phoenix must pass websocket upgrades on (the installer's nginx
configuration does; Caddy does by default; IIS needs the WebSocket Protocol
feature). Without them the editor still works, one person at a time.
Unsaved changes live in the panel's memory and are kept for a minute after
the last person leaves the file.

![Live co-editing](docs/screenshots/co-editing.png)

## Mods from Modrinth

Minecraft servers get a **Mods** page that searches
[Modrinth](https://modrinth.com) (the only source) for plugins (Paper,
Purpur), mods and modpacks (Fabric, Forge, NeoForge), filtered by the
server's type and Minecraft version from the version switcher.

- **Server files only.** Client-only projects are hidden from search and
  refused on install. Required dependencies come along; client-only ones
  are skipped. Modpacks install only the files the pack marks as running on
  servers, plus `overrides/` and `server-overrides/` (never
  `client-overrides/`).
- **Warning first.** Every install shows a warning about third-party code
  and the exact files to be downloaded and left out, and needs a ticked
  confirmation (the API refuses installs without it).
- Wings downloads the files, optionally after a backup. Downloads must come
  from Modrinth's CDN (modpacks: the hosts the `.mrpack` format allows).

Admins turn it off under **Admin → Settings → Versions**.

![Mod browser](docs/screenshots/mods.png)

## Domains

Users connect domains they own under **Account → Domains**, in one of two
ways:

- **Any DNS provider:** Phoenix shows a TXT record to add, checks it, and
  from then on shows exactly which records each server link needs and checks
  that they are in place.
- **Cloudflare:** paste an API token (Zone:Read and DNS:Edit) and Phoenix
  creates and updates the records itself. The DNS records of the domain can
  also be edited from the panel.

On a server's **Domains** tab they then link a host name (or the domain
itself) to the server:

- as a **game address**: an A, AAAA or CNAME record for the server's
  allocation, plus an optional Minecraft (`_minecraft._tcp`) or TeamSpeak SRV
  record so players can join without typing the port;
- as a **website**, such as a Dynmap or BlueMap live map: the host name points
  at the panel, which passes the requests on to one of the server's ports.
  With the built-in HTTPS and Let's Encrypt (`PHOENIX_TLS_ACME=true` and
  `PHOENIX_HTTP_LISTEN=:80`) users can turn on **HTTPS** and the panel gets a
  certificate for the host name automatically.

Every five minutes Phoenix updates the records when a server's address
changes, checks the records of manual domains, and removes the records of
deleted servers. Under **Admin → Domains** administrators see every domain,
set the limits, the address websites point at, and can offer panel domains
(on Cloudflare) that server owners take subdomains of.

| Server domains | Your domains |
|---|---|
| ![Domains](docs/screenshots/domains.png) | ![Your domains](docs/screenshots/account-domains.png) |

## Monitoring

Set `PHOENIX_METRICS_TOKEN` in the `.env` to serve Prometheus metrics at
`/metrics`: requests and their durations, users, servers by status, node
health and latency, and each server's latest CPU, memory, disk and network
sample. Prometheus sends the token as a bearer token:

```yaml
scrape_configs:
  - job_name: phoenix
    scheme: https
    authorization: { credentials: <PHOENIX_METRICS_TOKEN> }
    static_configs: [{ targets: [panel.example.com] }]
```

Webhooks (Admin → Phoenix settings, or a server's Alerts tab) send crashes,
high usage, nodes going offline, power actions, backups, subuser changes and
reinstalls to Discord or as JSON. JSON requests are signed:
`X-Phoenix-Signature` is `sha256=` and the HMAC-SHA256 of
`<X-Phoenix-Timestamp>.<body>` with the webhook's signing secret.

## Security headers

Phoenix sends a Content-Security-Policy that only runs its own scripts and
only connects to itself, its Wings nodes and the origins approved extensions
ask for, and HSTS when `APP_URL` is https. `PHOENIX_CSP=false` and
`PHOENIX_HSTS=false` turn them off. Rate limits and failed sign-in counters
are kept in the database, so they survive restarts and are shared by every
Phoenix instance (`PHOENIX_RATE_LIMIT_STORE=memory` keeps them in memory).

## Goals

- **Drop-in compatible.** Uses your existing Pterodactyl MySQL/MariaDB
  database unchanged, your existing eggs, the Application and Client APIs,
  and talks to Wings the way the panel does today. You can switch back.
- **Fast and light.** One static Go binary with the web UI built in. No PHP,
  no queue workers, no Redis requirement.
- **Clean, modern UI.** React + TypeScript + Tailwind.
- **Features Pterodactyl lacks**, added after the compatibility core is done.
- **Easy install.** A one-command install script and migration from an
  existing Pterodactyl panel.
- **Any language.** English by default; adding a language is just adding JSON
  files.

## Roadmap

1. **Foundation** (this milestone): project layout, Pterodactyl-compatible
   database models and migrations, Laravel-compatible encryption, web UI
   shell with i18n, CI.
2. **Compatibility core**: sign in with existing accounts (bcrypt + TOTP),
   users, locations, nodes, allocations, nests and eggs (import/export), servers,
   the Application API (`/api/application`), the Client API (`/api/client`),
   and the Wings protocol (`/api/remote`, JWT websockets).
3. **New UI and features**: the full client and admin UI, including panel
   settings, database hosts, mounts, the egg editor, server transfers and
   application API keys.
4. **Installer and migration** from an existing Pterodactyl panel.

Steps 1 to 4 are in place. Next: testing against real Wings nodes and the
first tagged release.

## Stack

| Part      | Choice                                       | Why |
|-----------|----------------------------------------------|-----|
| Backend   | Go, [chi](https://github.com/go-chi/chi), [sqlx](https://github.com/jmoiron/sqlx) | A single static binary makes installs trivial; low memory use; strong concurrency for console websockets. Wings is written in Go too. |
| Database  | MySQL 8 / MariaDB 10.11+                      | Same database as Pterodactyl, same schema. |
| Frontend  | React 19, TypeScript, Vite, Tailwind CSS 4   | Fast builds, typed code, easy theming. |
| i18n      | [i18next](https://www.i18next.com/) + react-i18next | Mature, pluralisation, right-to-left support, typed keys. |

## How compatibility works

- **Schema.** `internal/database/migrations/0001_pterodactyl_baseline.sql`
  is the upstream Pterodactyl schema. On an **empty** database Phoenix
  creates it (including Laravel's `migrations` rows, so Pterodactyl could
  also run on it). On an **existing Pterodactyl** database Phoenix detects the
  install and records the baseline as applied **without changing anything**.
  Phoenix tracks its own migrations in a separate `phoenix_migrations` table
  and never edits Laravel's `migrations` table. Any future Phoenix tables use
  a `phoenix_` prefix.
- **Models.** `internal/models` has a struct for every Pterodactyl table,
  with identical column names. A test checks every model against the schema.
- **Encryption.** Pterodactyl encrypts node tokens, database passwords, API
  key tokens and TOTP secrets with Laravel's `APP_KEY`.
  `internal/crypto/laravel` reads and writes that exact format, so Phoenix
  just needs the same `APP_KEY`.
- **Configuration.** Phoenix reads the same `.env` keys as Pterodactyl
  (`APP_KEY`, `APP_URL`, `DB_*`), so an existing `.env` works as is.
- **API errors** use Pterodactyl's `{"errors":[{"code","status","detail"}]}`
  format.

## Development

Requirements: Go 1.26+, Node.js 22+, and a MySQL or MariaDB server.

```bash
cp .env.example .env          # then fill in DB_* (and APP_KEY for an existing install)

# Backend on :8080 (creates or adopts the schema on start)
make dev

# Frontend with hot reload on :5173, proxying /api to :8080
cd web && npm install && npm run dev
```

Build a single binary with the UI embedded:

```bash
make build
./bin/phoenix serve           # or: ./bin/phoenix migrate
```

### Tests

```bash
make test
```

Database tests run when `PHOENIX_TEST_DSN` points at a **disposable**
database (all its tables are dropped):

```bash
PHOENIX_TEST_DSN='user:pass@tcp(127.0.0.1:3306)/phoenix_test?multiStatements=true&parseTime=true' go test ./...
```

CI runs them against MariaDB 10.11, MariaDB 11.4 and MySQL 8.0.

## Extensions

Phoenix can be extended like Blueprint extends Pterodactyl: an extension
adds pages, admin settings and components in named places of the UI,
built with Phoenix's own UI kit. Install them from *Admin → Extensions*.
See [docs/extensions.md](docs/extensions.md) and the example in
[examples/extensions/hello](examples/extensions/hello).

## Adding a language

1. Copy `web/src/locales/en/` to `web/src/locales/<code>/`, for example
   `de` or `pt-BR`.
2. Translate the values in the JSON files (keep the keys).
3. Run `npm run i18n:check` in `web/` to see anything still missing.

That's it: the language appears in the switcher automatically, with its
native name. Missing keys fall back to English, and right-to-left languages
flip the layout.

## Project layout

```
cmd/phoenix/            entry point: serve, migrate and the management commands
internal/admin/         admin-only endpoints (settings, database hosts, mounts, eggs)
internal/maintenance/   backup and activity pruning
internal/config/        .env loading (Pterodactyl-compatible keys)
internal/crypto/laravel Laravel APP_KEY encrypter
internal/extensions/    extension loader, manifest and endpoints
internal/database/      connection and migrator, migrations/*.sql
internal/models/        structs for every Pterodactyl table
internal/server/        HTTP routes
internal/webui/         embeds the built frontend
web/                    React + TypeScript frontend
```

## Donations

Phoenix is free and open source. If it saves you time, you can support its
development by donating at **[cash.app/$IrisAkela](https://cash.app/$IrisAkela)**.
Starring the repository, reporting bugs and sending pull requests help too.

Every page shows a footer reading `© 2026 - <current year> <panel name>`. The
panel name follows the name set in the admin area and always links to this
repository, so people can find the source code. Next to it, a permanent
**Support Phoenix** link points to the donation page above.

## License

MIT, see [LICENSE](LICENSE). The baseline schema is derived from the
Pterodactyl Panel (MIT), see [NOTICE](NOTICE). Phoenix is not affiliated with
the Pterodactyl project.
