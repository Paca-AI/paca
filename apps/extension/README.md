# Paca Browser Extension

Comment directly on an element of a running [Paca environment](../../docs/ai-agent/environment-management.md)
preview, right on the page itself, and turn a comment into a real Paca task
in one click.

## How it works

- A Paca environment's forwarded port serves your dev server directly, with
  no Paca proxy in the request path (see the port-forwarding docs linked
  above). This extension detects when you're on one of those forwarded
  pages and shows a small toolbar at the bottom of the screen.
- Detection and authentication both rely on one fact: cookies are scoped by
  hostname, not by port. As long as your Paca instance's `PORT_FORWARD_HOST`
  points at the *same hostname* your Paca app itself is served from (just a
  different port for each forwarded environment), the browser already
  attaches your Paca login session to a page on that same host automatically
  — this extension never reads, stores, or handles any login token itself.
- A lightweight, non-sensitive cookie (`paca_port`) that `services/api` sets
  alongside its auth cookies at login and on every session refresh (see
  `auth_handler.go`'s `portCookieName`) — but, unlike the auth cookies,
  deliberately *not* `HttpOnly`, since the extension reads it directly via
  `document.cookie`. Its value is the port the Paca app is actually
  reachable on (it can be anything, not just 443/80 — a local dev server on
  `:3000`, say), which the same-hostname trick above makes visible on a
  forwarded preview page too. The content script always takes the port
  from this cookie rather than trusting an earlier snapshot.
- A sibling cookie, `paca_scheme`, records whether the Paca app answers on
  `http` or `https` — needed because a forwarded preview's own scheme (a
  project's dev server might run its own local HTTPS, or might not) has no
  necessary relationship to the Paca app's. The content script uses this
  instead of assuming its own page's scheme, exactly the same "always read
  fresh from the cookie" reasoning as `paca_port` above.
- The cookies only say where Paca *claims* to be. Any page can write them
  with `document.cookie` — a random website, or whatever a forwarded preview
  serves — so the extension does nothing until you have approved that exact
  origin (scheme, host and port) in its popup. The popup is extension UI,
  which no page can reach. If your instance moves to another address, approve
  the new one.
- The on-page toolbar is a *closed* shadow root and element picking ignores
  synthetic events, so the previewed app cannot press the extension's buttons
  to post comments or capture screenshots. That app can still hide or restyle
  the toolbar as a whole, and (being on an allowed hostname, see below) call
  the annotation endpoints itself with your session.
- Two pairs of auth cookies exist, and which one the browser actually
  attaches depends on that scheme comparison. `access_token`/`refresh_token`
  (the same pair the main web app uses) ride along when the forwarded
  preview happens to share the Paca app's scheme — modern browsers only
  treat that as a "same-site" request, eligible for their
  `SameSite=Lax`/`Strict` cookies, when the schemes actually match, not just
  the hostname. When they don't match, a second, narrower pair
  (`annotation_access_token`/`annotation_refresh_token`, `SameSite=None`)
  takes over instead — usable *only* against the small set of endpoints this
  extension actually calls (session rotation, port-forward resolution, and
  page-annotation CRUD; see `middleware.AnnotationExtensionPathPattern`),
  never as a substitute for a real login session anywhere else. Either way,
  the extension itself still never reads, stores, or chooses between them —
  the browser decides which cookies a given request qualifies for, and
  `credentials: "include"` just sends whatever applies.
- Everything else — listing comments, creating one, resolving, turning one
  into a task — is a normal authenticated call the content script makes
  directly to your Paca instance's API.

## Install

Not on the Chrome Web Store — the extension needs `<all_urls>` host
permissions to work against any self-hosted Paca instance (its hostname
isn't known in advance), which doesn't fit the Store's review model. Instead
each [release](https://github.com/Paca-AI/paca/releases) ships a pre-built
zip; install it as an unpacked extension:

1. Download and unzip
   [`paca-extension.zip`](https://github.com/Paca-AI/paca/releases/latest/download/paca-extension.zip)
   — this always points at the newest release. You get a `paca-extension/`
   folder. To check the zip first, see
   [Verifying release downloads](../../docs/deployment/README.md#verifying-release-downloads).
2. In Chrome, open `chrome://extensions`, enable Developer Mode (top-right
   toggle), and click "Load unpacked", pointing at that `paca-extension/`
   folder. Chrome will show an install-time prompt for reading/changing
   data on all sites — that's the `<all_urls>` permission above; the
   content script itself stays inert everywhere except where the
   `paca_port` cookie above points at an instance you have approved.
3. Log into your Paca instance in a normal tab, click the extension's icon,
   check that the address shown is the one you open Paca on, and click
   **Trust this instance**. This is needed once. Forwarded environment
   previews on the same hostname then show the toolbar on their own.
4. Make sure your deployment's `PORT_FORWARD_HOST` (Helm) / `PORT_FORWARD_HOST`
   (Compose) points at that *same hostname* the Paca app itself is served
   from (just a different port per environment). If it points somewhere
   else entirely (a different domain/IP), the extension will stay dormant on
   a forwarded preview — it has no way to authenticate there.

To upgrade, download the zip again over the same folder path and click the
reload icon on the extension's card in `chrome://extensions` (Chrome
doesn't auto-update unpacked extensions).

### Building from source instead

Skip the download above and build straight from a checkout — useful for
development, or to run an unreleased change:

```bash
npm install && npm run build   # outputs an unpacked extension to dist/
```

Then "Load unpacked" against `dist/` in place of the downloaded
`paca-extension/` folder; steps 3–4 above are unchanged.

If a forwarded preview doesn't show the toolbar and you expected it to,
open DevTools' console on that page and filter for `[Paca]` — the content
script logs exactly which check it failed (no cookie, an instance you have
not approved, or the `port-forwards/resolve` API call itself, with the underlying error) instead
of failing silently.

## Development

Each of the four build targets (the two content scripts, the background
service worker, and the options page) has its own `vite.config.*.ts` — see
those files' own doc comments for why: MV3 content scripts always run as
classic scripts, never ES modules, so each one is built as a
self-contained IIFE rather than sharing one bundler config with the
ES-module background worker and the plain (script-free) HTML options page.

```bash
npm run build   # tsc -b, then all 4 Vite builds, then copy manifest.json
npm run lint
npx playwright-core install chromium   # once, for the tests
npm test        # runs the built dist/ in a real Chromium
```
