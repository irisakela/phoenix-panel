# Extensions

Phoenix has an extension system modelled on
[Blueprint](https://blueprint.zip) for Pterodactyl. Blueprint extensions
themselves do not run on Phoenix: they are Laravel/PHP code plus React 16
components written against Pterodactyl's internal files, and Blueprint
installs them by patching the panel's source and rebuilding it. Phoenix
keeps the same ideas (a manifest, named places in the UI to add to, extra
pages, admin settings) but loads extensions at runtime and gives them
Phoenix's own UI kit, so they look like the rest of the panel and need no
rebuild.

> Extensions run JavaScript in every visitor's browser with that visitor's
> access, like Blueprint extensions do. Only install extensions you trust.

## Installing

- **Admin page**: *Admin → Extensions → Upload extension*, then pick a
  `.phx` file. Phoenix shows what the extension can do (run code in the
  browser, contact which outside sites) and installs it only when you
  press *Install*. Reload the page to load the extension's interface.
- **By hand**: copy the extension's folder into the extensions folder and
  press *Rescan folder* (or restart Phoenix). The folder name must equal the
  extension's identifier.

The extensions folder is `extensions/` next to the `.env` file, or
`PHOENIX_EXTENSIONS_DIR`. Uploading a package whose identifier is already
installed updates it and keeps its settings and on/off state. Removing an
extension deletes its folder and its saved settings.

## Package layout

A `.phx` file is a zip archive of the extension's folder:

```
hello/
  extension.yml   the manifest
  web/            served at /extensions/hello/ (script, CSS, images, …)
  …               anything else stays private on the server
```

`extension.yml` may sit at the root of the archive or inside one top-level
folder. Build one with `cd hello && zip -r ../hello.phx .`.

## extension.yml

```yaml
info:
  name: Hello Phoenix          # required
  identifier: hello            # required: a-z, 0-9 and _, 2-64 chars
  version: 1.0.0               # required
  description: What it does.
  target: 0.1.0                # Phoenix version it was written for (shown, not enforced)
  author: You
  website: https://example.com
  icon: icon.svg               # file in web/

web:
  script: index.js             # ES module in web/ (see below)
  css: style.css               # stylesheet in web/, loaded on every page

settings:                      # edited on the extension's admin page
  - key: banner
    label: Banner text
    description: Shown above the server list.
    type: string               # string | text | number | boolean | select
    default: Hello!
    public: true               # sent to the browser; otherwise admin-only
  - key: tone
    type: select
    options: [ember, calm]

permissions:
  network:                     # outside origins the script may contact
    - https://api.example.com
    - wss://live.example.com
```

The panel sends a Content-Security-Policy that blocks scripts from other
sites and connections to anything except the panel, its Wings nodes and the
origins that enabled extensions list under `permissions.network`
(`https://` or `wss://` origins only, no paths or wildcards). An extension
that asks for origins nobody approved does not run: the upload dialog
approves them, and an extension copied in by hand, or an update that adds an
origin, shows *Review and approve* on its card. Images may still come from
any https site. `PHOENIX_CSP=false` turns the policy off for debugging.

Settings are stored in the `settings` table as
`settings::phoenix:extensions:<identifier>:settings`. Public settings
reach the script as `phoenix.extension.settings`; the others never leave
the admin API.

| Blueprint `conf.yml`          | Phoenix `extension.yml`                         |
| ----------------------------- | ----------------------------------------------- |
| `info.*`                      | `info.*` (same names)                           |
| `admin.view` (Blade)          | `admin` component returned by the script        |
| `admin.css` / `dashboard.css` | `web.css`                                       |
| `dashboard.components`        | `slots` and `routes` returned by the script     |
| `data.public`                 | `web/`                                          |
| `$blueprint->dbGet/dbSet`     | `settings` declared in the manifest             |
| `requests.*`, `database.*`    | not supported yet (no server-side code)         |

## The script

`web.script` is an ES module. Its default export is called once with the
Phoenix SDK and returns what the extension adds:

```js
export default function (phoenix) {
  const { React, ui, hooks } = phoenix
  const h = React.createElement

  function Banner() {
    const { user } = hooks.useUser()
    return h(ui.Card, { title: 'Hi' }, `Hello ${user?.username}`)
  }

  return {
    slots: { 'dashboard.before': Banner },
    routes: {
      dashboard: [{ path: '', name: 'Hello', component: Banner }],
    },
    admin: () => h('p', null, 'Shown on Admin → Extensions → Hello'),
  }
}
```

Use the `React` the SDK passes in; do not bundle your own. Plain
`React.createElement` works without a build step. With a bundler, compile
JSX with the automatic runtime and map `react/jsx-runtime` to
`phoenix.jsx` (or use the classic runtime with `phoenix.React`).

Phoenix's Tailwind build only contains the classes Phoenix uses, so bring
your own CSS in `web.css` for anything the UI kit does not cover, and prefix
your class names with your identifier.

### The SDK

| Field                 | What it is                                                                                    |
| --------------------- | --------------------------------------------------------------------------------------------- |
| `React`, `jsx`        | Phoenix's React and `react/jsx-runtime`                                                        |
| `ui`                  | `Button`, `Card`, `Input`, `Textarea`, `Select`, `Toggle`, `Field`, `Badge`, `Table`, `Td`, `Modal`, `ConfirmButton`, `PageHeader`, `Tabs`, `Pager`, `Empty`, `ErrorText`, `SuccessText`, `Loading`, `Spinner`, `Meter`, `Copyable` |
| `api`                 | `get/post/put/patch/del`, `request`, `useQuery(url)`, `useAction()`, `qs`, `HttpError`; requests carry the session and CSRF token |
| `hooks`               | `useUser()`, `useServer()` (null outside server pages), `useTranslation()`                     |
| `router`              | `Link`, `NavLink`, `useParams`, `useNavigate`, `useLocation`, `useSearchParams`                |
| `format`              | `bytes`, `mib`, `dateTime`, `relative`, `uptime`                                               |
| `i18n`                | the i18next instance (`i18n.addResourceBundle(lng, ns, …)`)                                    |
| `extension`           | `identifier`, `name`, `version`, public `settings`, `asset(path)` for files in `web/`          |
| `sdkVersion`          | `1`; bumped on incompatible changes                                                            |

### Pages

| Area        | URL                                     | Link                               |
| ----------- | --------------------------------------- | ---------------------------------- |
| `dashboard` | `/ext/<identifier>/<path>`              | sidebar                            |
| `account`   | `/account/ext/<identifier>/<path>`      | account tab                        |
| `server`    | `/server/<id>/ext/<identifier>/<path>`  | server tab                         |

A route is `{ path, name?, component, adminOnly?, permission? }`. Routes
without `name` get no link. `permission` (server pages) is a subuser
permission such as `file.read`. The longest matching `path` wins, so a
route can read deeper segments from `useParams()['*']`.

### Slots

Every slot can hold components from any number of extensions. A component
that throws is hidden and logged, without breaking the page.

| Slot                                           | Where                                  | Props                               |
| ---------------------------------------------- | -------------------------------------- | ----------------------------------- |
| `navigation.before` / `.items` / `.after`      | sidebar                                |                                     |
| `auth.before` / `auth.after`                   | around the login and password cards    |                                     |
| `dashboard.before` / `dashboard.after`         | server list                            |                                     |
| `dashboard.serverCard`                         | bottom of each server card             | `server`                            |
| `server.header`                                | next to the server name                | `server`, `permissions`, `can()`    |
| `server.tabs.before`                           | above the server tabs                  | same                                |
| `server.console.powerButtons`                  | after the power buttons                | same                                |
| `server.<page>.before` / `.after`              | console, files, databases, schedules, users, backups, network, startup, settings, activity | same |
| `account.<page>.before` / `.after`             | overview, api, ssh, activity           |                                     |
| `admin.overview.before` / `.after`             | admin overview                         |                                     |

## Endpoints

| Endpoint                                        | Who        | What                                         |
| ----------------------------------------------- | ---------- | -------------------------------------------- |
| `GET /api/phoenix/extensions`                   | anyone     | enabled extensions and their public settings |
| `GET /extensions/<identifier>/<file>`           | anyone     | files in `web/` of an enabled extension      |
| `GET /api/phoenix/admin/extensions`             | root admin | all extensions, settings, broken folders     |
| `POST /api/phoenix/admin/extensions`            | root admin | install or update (multipart `file`, ≤64 MiB)|
| `POST /api/phoenix/admin/extensions/reload`     | root admin | rescan the folder                            |
| `PATCH /api/phoenix/admin/extensions/<id>`      | root admin | `{ "enabled": bool, "settings": {…} }`       |
| `DELETE /api/phoenix/admin/extensions/<id>`     | root admin | remove                                       |

## Not yet supported

Server-side code (Blueprint's controllers, routers, migrations, console
commands and install scripts). The planned approach is to run an
extension's backend as its own process that Phoenix proxies to under
`/api/client/extensions/<identifier>`, so it cannot crash or take over the
panel.

See [`examples/extensions/hello`](../examples/extensions/hello) for a
complete example.
