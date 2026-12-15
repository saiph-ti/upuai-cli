---
name: upuai
description: Deploy, manage, and troubleshoot projects on Upuai Cloud using the upuai CLI. Route-first skill — read the routing table below and follow the matching section.
version: 1.5.0
when-to-use: When the user wants to deploy a project to Upuai, check status/logs, configure env vars or domains, manage databases, roll back, promote between environments, or use the upuai CLI for any task.
homepage: https://upuai.com.br
---

# Upuai Cloud — deploy via CLI

Upuai is a PaaS (peer of Railway, Render, Fly.io) hosted in Brazil. This skill teaches you to drive its CLI `upuai` (Go binary, repo `saiph-ti/upuai-cli`, distributed via Homebrew / Scoop).

## Routing

Read only the section(s) that match the user's intent.

| User intent | Read |
|-------------|------|
| First-time setup or "deploy this project" | [Setup](#setup) → [Deploy](#deploy) |
| "what's broken / logs / status / rollback" | [Troubleshoot](#troubleshoot) |
| "set env var / add domain / change build" | [Configure](#configure) |
| "connect to db / backup / restore" | [Database](#database) |
| "PostGIS / pgvector / Postgres extensions / db update" | [Database](#database) |
| "MySQL access denied / reset or rotate the database password" | [Database](#database) |
| "connect to MySQL from my machine / mysqldump / MySQL public access" | [Database](#database) |
| Promote staging → production | [Environments](#environments) |
| "project not found" / empty project list / user is in more than one org | [Workspaces](#workspaces) |
| Anything else | Read `https://upuai.com.br/llms-full.txt` |

## Non-interactive contract

Always invoke `upuai` in non-interactive mode. Without these, prompts will hang in agent environments.

1. **Auth**: always run `upuai whoami` first. If it returns the expected user, you're authenticated — the CLI reads `~/.upuai/credentials.json` and auto-refreshes the JWT on 401. If `whoami` fails, ask the user to run `upuai login` once on their own machine (browser OAuth or email OTP — both interactive), same pattern as `railway login`, `vercel login`, `fly auth login`. For **CI/automation**, the sanctioned headless path is a scoped token: a human runs `upuai token create --name <name> --scope deploy` (add `--project <id>` to scope it to one project, `--expires <days>` for a TTL), then sets the printed secret in `UPUAI_TOKEN` (opaque, long-lived, revocable). `--scope read` mints a read-only token (GET only, and neither `upuai ssh` nor bucket credentials). List with `upuai token list`, revoke with `upuai token revoke <id>`. Never stuff a user JWT into an env var — use `upuai token`.
2. **Skip confirmations**: pass `-y` / `--yes` on any command that mutates state (`init`, `deploy`, `down`, `delete`, `rollback`, `promote`, `db restore`, `db public enable`, `db update`, `db extensions disable`, `vars delete`, `domain delete`).
3. **JSON output for parsing**: pass `-o json` on `status`, `logs`, `list`, `vars list`, `domain list`, `env list`, and (when waiting) `deploy --wait -o json`.
4. **Pre-supply flags on `init`**: when `--yes` is set, `init` requires `--name <slug>`. Pass `--framework <name>` to skip auto-detect prompts. Pass `--repo <owner>/<repo>` (or `--image <ref>`) to create a deployable service in one step instead of an empty placeholder. The CLI errors out with a clear message if a flag is missing rather than hanging on a prompt.
5. **Block until terminal**: prefer `upuai deploy --wait` over polling `upuai status` yourself — the CLI already handles the polling, status transitions, timeout, and non-zero exit on failure.
   - **Image services**: `upuai deploy -s <service> --image <ref> --wait --yes` sets the image and deploys in one step (refused on git services — it would convert them). Every deploy re-pulls the image, so a mutable tag only needs `upuai deploy -s <service> --wait --yes`. Read the current image with `upuai config show -s <service> -o json | jq -r '.config.source.image'`.
6. **Know your workspace**: every session is scoped to ONE workspace, and the API returns a plain 404 for anything outside it. `upuai whoami -o json` reports `workspace` / `workspaceId` / `role`; **under `UPUAI_TOKEN`** it reports `machineToken: true` with `tokenName`, `scopes`, `workspace`/`workspaceId` and `tokenProjectId`/`tokenProjectName` when the token is restricted to one project (a token's workspace is fixed at creation; mint it inside the workspace you intend to deploy to). A linked directory pins its workspace and the CLI realigns the session before any command that touches the linked project or service, printing `→ workspace: <name>` to **stderr** (stdout stays clean for `-o json`). See [Workspaces](#workspaces).

Before running any command that touches user state, confirm the action with the user. Read flags from the user — do not invent project names, custom domains, or env-var values.

## Setup

Run once per machine. Skip if `upuai version` is **>= 0.10.0** and `upuai whoami` returns the expected user. Older versions lack the `--repo` flag on `init` and the `--wait` flag on `deploy` that this skill depends on — instruct the user to run `upuai upgrade` (or `brew upgrade upuai` / `scoop update upuai`) before continuing.

```bash
# macOS / Linux
brew tap saiph-ti/upuai-cli
brew install upuai

# Linux / macOS without Homebrew (servers, CI runners) — verifies the SHA-256
curl -fsSL https://raw.githubusercontent.com/saiph-ti/upuai-cli/main/install.sh | sh

# Windows (PowerShell)
scoop bucket add upuai https://github.com/saiph-ti/scoop-upuai-cli
scoop install upuai

# Verify
upuai version   # must be >= 0.10.0
```

Authenticate (only needed once per machine — the CLI persists credentials in `~/.upuai/credentials.json` and auto-refreshes them):

```bash
upuai whoami       # If this prints the user, you're already authenticated — skip the rest.
upuai login        # Otherwise: opens browser for GitHub OAuth (interactive — run on user's own machine).
upuai login --email # Alternative: email OTP (6-digit code via email).
```

Same pattern as `railway login` / `vercel login` / `fly auth login` — interactive only. After login, the CLI rotates tokens automatically; the user does not need to re-login until they `upuai logout` or move to a new machine.

## Deploy

### Mental model

A project on Upuai owns one or more **services**. Each service has a **type** that determines where its source lives:

| Type | Source | Created via |
|------|--------|-------------|
| `github` / `gitlab` | Repo pulled fresh on every deploy | `upuai init --repo owner/repo` or `upuai add --type github` |
| `docker_image` | Pre-built image from a registry | `upuai init --image nginx:1.27` or `upuai add --image …` |
| `docker` | Dockerfile-based, source uploaded | Dashboard / `upuai add --type docker` |
| `empty` | None — placeholder | `upuai init` without `--repo`/`--image` |
| `database`, `bucket`, `function` | Platform-managed | `upuai add --type database` (engine picker / `--engine postgres\|redis\|mysql\|mongo`) provisions a **managed** instance and auto-injects connection vars (`DATABASE_URL`/`REDIS_URL`/…); `bucket`/`function` similar |

`upuai deploy` triggers a build + rollout for the **linked service**. An `empty` service cannot be deployed — attach a source first (re-init with `--repo`, or `upuai add --type github`, or use the dashboard).

Every service-scoped command takes `-s/--service <name|slug|id>` to target another service — `deploy`, `up`, `redeploy`, `rollback`, `restart`, `scale`, `down`, `domain`, `config`, `logs`, `ps`, `variables`, `scheduler`, `run`, `shell`, `ssh`, `db`. Combine with `-p` for another project: `upuai redeploy -p api-prod -s web`.

### Happy path — single-service repo

This is two commands. Confirm with the user before running each — `--name`, `--repo`, and `--framework` should reflect the user's intent.

```bash
# 1. Create the project + a github-backed service in one shot.
upuai init \
  --name <project-slug> \
  --repo <owner>/<repo> \
  --branch main \
  --framework <name> \
  --yes

# 2. Trigger the deploy and block until it reaches a terminal status.
upuai deploy --wait --yes -o json
```

`--wait` polls every 3 seconds until status is `success` / `failed` / `cancelled` / `build_failed` / `superseded`. There is no client-side timeout by default: the wait ends when the platform ends the deployment (every deployment reaches a terminal status). Pass `--wait-timeout <seconds>` to cap it; when the cap is hit the command exits non-zero and the deployment keeps running. Exit code is non-zero on `failed` / `cancelled` / `build_failed`.

### Deploy from local source — `upuai up` (no git repo)

**`upuai deploy` deploys from a CONNECTED git repo** (github/gitlab — pulled fresh on every deploy). **`upuai up` deploys from your LOCAL working directory** — it packages the current directory into a tarball, uploads it to platform storage, and triggers a deploy from that source. No connected git repo required. **Introduced in CLI v0.11.0** (`upuai up` is no longer an alias of `deploy`).

**Git is the canonical, recommended path** (source of truth, reproducible/commit-pinned deploys, auto-deploy on push). Prefer `upuai deploy` (or connecting a repo so `git push` auto-deploys) whenever a github/gitlab service is linked. Use `upuai up` only as an **escape hatch**: no git repo connected, or a quick deploy of local code (uncommitted changes, scratch dirs).

```bash
upuai up --wait --yes -o json
```

- Honors `.gitignore` / `.upuaiignore`; always excludes `.git`, `node_modules`, `.env*`.
- Reads local `upuai.toml` exactly like the git path — release-phase / migrations apply identically.
- `--wait` blocks until the deployment reaches a terminal status (exits non-zero on failure); `--wait-timeout <seconds>` caps the wait (default: no cap).

### Variants

- **Docker image** (no build, just pull + run):
  ```bash
  upuai init --name <slug> --image <registry/image:tag> --framework Docker --yes
  upuai deploy --wait --yes -o json
  ```
- **Monorepo** (build a subdirectory):
  ```bash
  upuai init --name <slug> --repo <owner>/<repo> --root-dir apps/api --framework <name> --yes
  ```
- **Existing project, fresh checkout** (just link + deploy):
  ```bash
  upuai link <project-id> --service <service-name> --env production
  upuai deploy --wait --yes -o json
  ```
- **No-CLI fallback** — if `upuai init --repo` fails with a GitHub auth error, the user has not authorized the Upuai GitHub App yet. Direct them to `https://app.upuai.com.br/settings/account`, where GitHub installations are connected and managed; then re-run from this section.

### Flag reference (init)

- `--name <slug>` — kebab-case project slug. **Required when `--yes` is set.**
- `--repo <owner>/<repo>` — creates a repo-backed service. **GitHub and GitLab are both supported** — the provider is auto-detected from the URL/host. URLs (`https://github.com/owner/repo[.git]`, `git@github.com:owner/repo`, GitLab equivalents) are normalized to `owner/repo`. If you also pass `--type`, it must be `github` or `gitlab` to match the detected provider. Same auto-detect applies to `upuai add --repo <url>`.
- `--branch <name>` — git branch (default `main`).
- `--root-dir <path>` — subdirectory within the repo for monorepos (e.g. `apps/api`), or `.` to build from the repo root. The service's `upuai.toml` lives in this directory. For a Dockerfile service in a monorepo whose Dockerfile needs the lockfile or sibling packages, keep `--root-dir apps/api` and set the build context to the repo root with `upuai config set --builder dockerfile --docker-context ../..` (CLI v0.28.0+; or `dockerContext = "../.."` in `apps/api/upuai.toml`). A `<Dockerfile name>.dockerignore` next to the Dockerfile (e.g. `apps/api/Dockerfile.dockerignore`) replaces the root `.dockerignore` for that build. On a push, a service with a subdirectory redeploys when the push changes a file inside it or outside every sibling service's root dir (shared packages, lockfile); a repo-root service redeploys on every push.
- `--image <ref>` — creates a `docker_image`-type service; mutually exclusive with `--repo`.
- `-e <env>` — environment for the service. Leave it out: the service goes into `production`, the environment every project is born with. Another name is created when missing, and plans limited to one environment per project (the free trial) refuse it.
- `--framework <name>` — one of `Next.js`, `Vite`, `React`, `Node.js`, `Go`, `Django`, `Flask`, `Python`, `Rails`, `Docker`, `Static`. **Required when `--yes` is set and the CLI cannot auto-detect.** When in doubt, ask the user — a repo with both `Dockerfile` and `next.config.js` could go either way.

If `init` fails after creating the project (environment or service refused, e.g. a plan limit), it removes the project and says so — re-run it once the cause is fixed; there is nothing to clean up (v0.31.1+).

### Reading the result

In JSON mode (`-o json`), the final `Deployment` object holds:

```json
{
  "id": "deploy_…",
  "serviceId": "svc_…",
  "environmentId": "env_…",
  "status": "success",
  "url": "https://my-app.upuai.com.br",
  "builder": "railpack",
  "startedAt": "…",
  "finishedAt": "…"
}
```

If `status === "success"` and `url` responds 200, report it to the user. Otherwise jump to [Troubleshoot](#troubleshoot).

> The exact JSON shape can shift across CLI versions. Run `upuai status -o json | jq .` once to confirm field names before scripting on top of them; do not hardcode the schema based on this example.

## Troubleshoot

Decision tree for "it's not working":

0. **"Project not found" / `upuai list` is empty / a project you know exists 404s?** → you are almost certainly in the wrong workspace. `upuai workspace list` shows all of them and marks the active one; `upuai workspace switch <slug>` moves. With `UPUAI_TOKEN` set, both are refused: `upuai whoami` shows the token's workspace and project — mint a token inside the right workspace. The API cannot tell you "wrong workspace" directly — it returns 404 for anything outside the active one, by design. See [Workspaces](#workspaces).
1. **Did `deploy` even trigger?** → `upuai status -o json | jq '.environments[].services[].lastDeployment'`. If everything is `null`, the project isn't linked or has no deployments yet — run `upuai link <project-id> --service <name> --env <env>` (the `--service` / `--env` flags skip the interactive picker).
2. **Status `failed` or `build_failed`?** → `upuai logs -n 100 --build` shows the build output; `upuai logs -n 100 --deploy` shows the release-phase + rollout log; `upuai logs -n 100` shows runtime logs. Common causes:
   - **Build failure** (`build_failed`): missing `buildCommand` for the framework, missing dependency, wrong Node/Python version. Suggest `upuai.toml` with explicit `[build]` block — see [Configure](#configure).
   - **Release phase fail** (`failed` during release): if `releaseCommand` is set (e.g. `prisma migrate deploy`), it runs before the rollout. Check `--deploy` logs for the release-phase output.
   - **Runtime crash** (deployment is `success` but the service is `crashed` / restarting): wrong `startCommand`, missing env var, port mismatch. Check `upuai vars list -o json` and confirm the app listens on `process.env.PORT` (Upuai injects `PORT`).
3. **Status `success` but URL doesn't respond 200?**
   - Service may bind to wrong port → ensure app reads `process.env.PORT`.
   - Health check path may be wrong → set `healthCheckPath` in `upuai.toml`.
   - Custom domain not propagated yet — try the `*.upuai.com.br` URL from the deployment object first.
   - Service status `unhealthy` (dashboard "Down") → it was serving, then no instance answered its health check for 2 minutes (hung process, exhausted pool, or the app answering errors). With no response at all (timeout or connection refused) the platform restarts it on its own after 5 minutes, at most once every 30 minutes, and e-mails whoever receives deploy-failure notifications. An app answering errors is not restarted: read `upuai logs -n 100`, fix it, or `upuai restart --yes`.
4. **Recent change broke it?** → `upuai rollback --list` to see deployments, then `upuai rollback --to <id> --yes` to revert.
5. **Deeper inspection** → `upuai status -o json` exposes a full timeline (git clone / build / release / deploy stages) when the CLI is >= 0.4.0. Use it to pinpoint which stage failed before reaching for logs.

### Useful commands

```bash
upuai status -o json                # full state
upuai logs -n 200                   # last 200 log lines
upuai logs -n 50 -o json            # JSON-parseable
upuai redeploy --yes                # same commit, current config; reuses the image when build inputs are unchanged
upuai redeploy --rebuild --yes      # same commit, built again (CLI v0.28.0+)
upuai restart --yes                 # restart service (clears in-memory state)
upuai rollback --list               # list deployments for rollback
upuai rollback --to <deploy-id> --yes
upuai config show                   # inspect builder/commands/health/root-dir
upuai config set --shutdown-timeout 120  # drain WebSocket/in-flight work up to 2 min on deploy/scale down (1..300, 0 = default 30; applies from the next deploy; CLI v0.31.0+)
upuai config set --root-dir apps/api  # set monorepo build Root Directory on an existing github/gitlab service (`.` = repo root)
upuai service delete <name> --yes   # delete ONE service (deployments+volumes+buckets+domains) — NOT the whole project
upuai service remove -s <id> -e staging --yes  # remove ONE service from ONE environment, keep it in the others (CLI v0.32.0+)
```

`service delete` is the per-service counterpart to `upuai delete` (whole project) and `upuai down` (stop the deployment, keep the service). It resolves `<name>` by name/slug/id. The cluster teardown runs in the background — the command returns as soon as the request is accepted. The service can be restored from the project's deleted services for 30 days (variables, domains and build config come back); volumes are NOT restored, their disks are erased on delete.

`service remove` takes the service out of a single environment: its workload, domains, variables, deployments and image repository there are removed for good (no restore), and the other environments keep it. `-e` is required (never the linked or default environment). The API refuses the service's last environment (use `service delete`), managed databases and buckets, a volume attached in that environment, and an environment with a deploy in progress.

Service names are unique per project since 2026-12-15: `upuai add --name <taken>` is refused with the ID of the service that has it, even when that service only runs in another environment. Older projects may still hold two services with one name; from CLI v0.32.0 `-s <name>` then fails as ambiguous and lists the IDs — pass the ID (before, it silently picked the newest).

For database investigation see [Database](#database).

## Configure

### upuai.toml — config as code

The canonical way to express build/release/deploy behaviour. Lives in the service's root directory (the repo root unless `--root-dir` is set). Cached server-side per SHA. Doc + schema: `https://upuai.com.br/docs/upuai-toml` and `https://upuai.com.br/schemas/upuai-toml-v1.json`.

Minimal example — only set keys the user needs:

```toml
#:schema https://upuai.com.br/schemas/upuai-toml-v1.json

[build]
builder = "railpack"            # default; or "dockerfile"
buildCommand = "pnpm build"
dockerfilePath = "Dockerfile"   # only when builder = "dockerfile"; relative to the root directory
dockerContext = "../.."          # optional build context, relative to the root directory (monorepo: repo root)

[deploy]
startCommand = "node dist/server.js"
releaseCommand = "pnpm exec prisma migrate deploy"
releaseTimeoutSeconds = 300
healthCheckPath = "/health"
healthCheckTimeout = 300        # boot window, default 300, max 600
shutdownTimeoutSeconds = 30     # SIGTERM -> SIGKILL per replica, default 30, max 300

# Response headers and path redirects applied at the edge (Traefik), before the
# app — works for static sites and server apps alike. The platform already sends
# X-Content-Type-Options, X-Frame-Options and Referrer-Policy; add or override here.
[http.headers]
Strict-Transport-Security = "max-age=31536000"   # HSTS is opt-in (sticky in browsers; only add includeSubDomains if EVERY subdomain serves HTTPS)

[[http.redirects]]
from = "/precos"          # `:name` matches one path segment, `*` matches the rest
to = "/planos"
status = 301              # 301 (default) or 302
```

Precedence: dashboard UI values win over `upuai.toml`, which wins over Procfile `release:` (legacy). Don't set the same key in two places.

`[http]` applies to ALL hostnames of the service and `from` is always a path. A redirect between domains (www → apex, canonical host) is an attribute of the domain, not of the commit: `upuai domain update www.x.com --redirect-to x.com` — see Custom domains below.

### Environment variables

```bash
upuai vars list -o json                              # current vars (linked service)
upuai vars set DATABASE_URL=postgres://... --yes     # set one
upuai vars set KEY1=val1 KEY2=val2 --yes             # set multiple atomically
upuai vars set -s api API_KEY=xxx --yes              # target a specific service
upuai vars set STRIPE_KEY=sk_live_... --secret --yes # secret: masked in listings, never returned by the API
upuai vars set PUBLIC_ID=... --project-level --yes  # project layer, all environments (was --project before v0.31.1)
upuai vars set REDIS_URL=... --shared --yes         # environment layer, every service of the env
upuai vars list -p <project> -s api -e production    # another project, from any directory
upuai vars delete SECRET_KEY --yes
```

Use `--secret` for every credential (API keys, tokens, passwords). A variable that is already secret stays secret when you set a new value without the flag; `--secret=false` unmarks it.

Shared variables (project/environment layers) are **opt-in per service** — pick which ones a service receives:

```bash
upuai vars shared list -s api                              # shared vars + Enabled/Origin for this service
upuai vars shared enable DATABASE_URL REDIS_URL -s worker  # inject into this service
upuai vars shared disable DATABASE_URL -s site             # stop injecting
upuai vars shared enable PUBLIC_ID --origin project -s api # key defined in both layers
```

Vars take effect on the **next deploy** — trigger `upuai redeploy --yes` if the user expects them live immediately. A redeploy reuses the last image of that commit when nothing that goes into the build changed — build settings (builder, build and start commands, Dockerfile path and context) and build-time variables (scope `both` or `build`) — (multi-process Procfile services and `upuai up` deploys always build), so set variables the build never reads (ports, URLs the server reads at runtime, API keys of server code) with `--scope runtime`: changing them then redeploys in about a minute with no build. A variable with the default scope (`both`) or `build` is a build input — changing it builds again. Never write secrets to the user's chat / repo / logs.

### Custom domains

```bash
upuai domains list -o json                                   # includes `redirectTo` when set
upuai domains add myapp.com --yes                            # adds + returns DNS records to set (for BOTH sides of the apex/www pair)
upuai domains add www.myapp.com --redirect-to myapp.com --status 301 --yes   # www is the domain you add; apex is created as its pair and www redirects to it
upuai domains update www.myapp.com --redirect-to myapp.com   # set/change the canonical-host redirect (301 default, or --status 302)
upuai domains update www.myapp.com --no-redirect             # www serves the app again
upuai domains delete myapp.com --yes                         # hostname or id; deletes the apex/www pair together
```

Adding an apex (`myapp.com`) automatically adds `www.myapp.com` (and vice versa) — the pair counts as ONE domain of the plan quota. A pair created from now on already has the counterpart redirecting to the domain the user added (301, keeps path and query string). Pairs created before this existed serve the same content on both hosts: enable the redirect with `domains update <www> --redirect-to <apex>` (or the dashboard). Any domain of the service can redirect to any other one (e.g. the generated `*.apps.upuai.cloud` host → the custom domain); no chains, no wildcard as source. The redirect lives at the edge and needs no redeploy.

After `domains add`, instruct the user to set the DNS records (CNAME / A) returned by the API at their registrar — both hosts of the pair need records. Propagation can take minutes to hours. Note: `curl -I` (HEAD) shows `308` for permanent redirects; a GET (what browsers and search engines do) gets `301`.

### Scaling

```bash
upuai scale 3 --yes        # set replica count to 3
```

## Database

The CLI provides managed wrappers that talk to Upuai's public DB endpoint with TLS identity verification, for PostgreSQL (`psql` / `pg_dump` / `pg_restore`, `<svc>.db.upuai.cloud:5432`) and MySQL (`mysql` / `mysqldump`, `<svc>.db.upuai.cloud:<own port>`). The engine is detected from the API — the same commands work on both.

```bash
upuai db connect --print               # print connection string (script-friendly)
upuai db connect --output json         # access info as JSON {engine, host, port, username, password, database, ...}
upuai db connect --enable              # auto-enable public access if disabled
upuai db connect                       # interactive psql / mysql session (needs TTY — skip in agent flows)
upuai db backup --out backup.dump      # Postgres: pg_dump (--out required)
upuai db backup                        # MySQL: mysqldump → <service>-<UTC timestamp>.sql
upuai db restore backup.dump --yes     # Postgres: pg_restore (-f also works)
upuai db restore backup.sql --yes      # MySQL: streams the file into mysql
upuai db recovery-window               # Postgres: point-in-time restore window (paid plans, v0.31.0+)
upuai db recover --to 2026-11-23T09:30:00-03:00   # restore into a NEW database (source untouched)
upuai db public                        # is it published? from which origins? (= db public status)
upuai db public enable --allow 203.0.113.7 --allow 10.0.0.0/8
upuai db public enable --any --yes     # open to any IP (no prompt)
upuai db public disable                # unpublish (route + allowlist removed)
upuai tcp-proxy enable --allow 203.0.113.7   # web service: public raw TCP port proxy.upuai.cloud:<port> → service port (paid plans, v0.31.0+); off → on needs --allow or --any
upuai tcp-proxy enable --any           # open to any IP
upuai tcp-proxy enable --port 9000     # proxy on: another app port, allowlist kept
upuai tcp-proxy disable                # remove the port (stays reserved for the service)
upuai db extensions                    # managed Postgres extensions: enabled / available / unavailable
upuai db extensions enable postgis     # CREATE EXTENSION (instant, no restart)
upuai db extensions disable postgis --yes  # DROP EXTENSION ... RESTRICT (refused while in use)
upuai db extensions update postgis     # update to the version shipped by the image
upuai db version -o json               # {engine, version, updateAvailable}
upuai db update --yes --wait           # apply the maintenance update (restarts the DB ~1–2 min); --wait-timeout defaults to 900 s
upuai db credentials repair            # managed MySQL: check the login, re-apply the account if refused
upuai db credentials rotate --yes      # managed MySQL: new password (old one stops working at once)
```

**Extensions (PostGIS, pgvector, ...)**: the platform's current Postgres image ships them (PostGIS,
pgvector, pg_trgm, unaccent, citext, uuid-ossp, pgcrypto, pgrouting and more); enabling is a
`CREATE EXTENSION` in the `app` database and never restarts anything. Two equivalent ways — the
dashboard shows both, it reads the live database:
- `upuai db extensions enable <name>` (CLI v0.26.0+), or
- the app's own migration: `CREATE EXTENSION IF NOT EXISTS postgis;` works because the
  `DATABASE_URL` user owns the `app` database. Prefer this when the app depends on the
  extension — new environments and clones start from an empty database.

If `db extensions` shows the one you need as `unavailable`, the database runs an older image:
tell the user it restarts for ~1–2 min, run `upuai db update --yes --wait` (same major version,
data preserved), then enable it. Never build a custom Postgres image or run Postgres inside an
app container to get an extension. Not offered: extensions that need `shared_preload_libraries`
(pg_cron, pg_stat_statements, pgaudit). `disable` never cascades — when it is refused, the error
lists what depends on the extension. An older CLI prints the `upuai db` help (exit 0) instead of
running `db extensions` / `db version` / `db update` — run `upuai upgrade`.

**Managed MySQL credentials**: the platform creates the application account (`MYSQL_USER` /
`MYSQL_PASSWORD`, initial database `MYSQL_DATABASE`) and keeps the credential in use. The
variables on the database service mirror it and are **read-only** — editing or deleting them is
refused, and it would not change the database anyway. There is no root account. The rules:
- Wire a service with a reference, never a pasted URL: `upuai variables set
  'DATABASE_URL=${{<db-name>.DATABASE_URL}}' -s <service>`, then deploy. References resolve at
  deploy time.
- The account can create databases, users, tables, triggers and routines. For another database
  name, create it over SQL and build the URL from references:
  `mysql://${{db.MYSQL_USER}}:${{db.MYSQL_PASSWORD}}@${{db.HOST}}:3306/<your_database>`.
- `Access denied` on a managed MySQL: run `upuai db credentials repair -s <db>` and redeploy the
  services it lists. Do **not** delete and recreate the database, edit its variables, or replace it
  with a `mysql` Docker image — none of those is the fix, and the last one loses managed backups.
- New password: `upuai db credentials rotate -s <db> --yes` (owner/admin), then redeploy the
  listed services. `upuai ssh` into a managed MySQL is refused by design; run SQL from one of
  your app services with a client and `DATABASE_URL`. CLI v0.27.0+.

### Volumes

```bash
upuai volume list                                  # disks and mount points
upuai volume add --path /data --size 5 --yes       # create + mount (5 GB)
upuai volume remove data --yes                     # detach + delete (files are lost)
```

A volume is ReadWriteOnce: the service runs a SINGLE replica (a `scale` above 1 is refused
with `volumeSingleReplica`) and every deploy stops the old pod before starting the new one.
Mount paths are absolute and outside system directories. Daily block backup, kept 7 days.
CLI v0.24.0+.

`db public enable` with no flag keeps the current allowlist — a restricted database is never
opened by omission. With `--allow`, only those origins reach the database; anything else is
refused at the edge, before the database. Needs owner or admin (CLI v0.23.0+). Reading the
endpoint (`db public`, `db connect --print`) returns the password, so a machine token needs the
**deploy** scope — a read-scoped `UPUAI_TOKEN` gets a 403.

**MySQL public access** (CLI v0.29.0+): each MySQL gets its own port on
`<slug>.db.upuai.cloud` (23306–23505, kept across disable/enable); TLS is verified against the
server identity (`ssl-mode=VERIFY_IDENTITY`). Rules:
- A MySQL created before the feature **restarts once (~1 min)** the first time it is enabled, to
  load the certificate — tell the user first; pass `--yes` (non-interactive). The CLI waits up to
  3 min for it (`serverTlsReady`); on timeout it exits non-zero: check `upuai db public status`
  and retry. Never recreate the database to "fix" this.
- `db connect` / `db backup` / `db restore` need the MySQL client locally (`mysql`, `mysqldump`;
  macOS `brew install mysql-client`, Debian/Ubuntu `apt install default-mysql-client`). The
  password goes in a 0600 temp option file, never on the command line. In agent flows prefer
  `db backup` / `db restore` (non-interactive) or `db connect --print` for the details.
- `db backup` runs mysqldump with `--single-transaction --routines --events --triggers
  --set-gtid-purged=OFF --no-tablespaces`: a dump restorable into any MySQL. A pg_dump file is
  refused on MySQL (and a mysqldump file on Postgres).
- Redis and MongoDB have no public access (`PUBLIC_ACCESS_UNSUPPORTED_ENGINE`) — reach them from
  a service in the same environment.

For automated tasks, use `--print` / `--output json` to fetch the connection string, then run queries via your own `psql` / `mysql` invocation. Do not run `upuai db connect` without `--print` inside an agent — it opens an interactive subshell.

## Workspaces

A **workspace** is the top of the hierarchy: `workspace → project → environment → service`. A user can belong to several (a personal one plus each organization they were invited to), but a session is scoped to **one at a time** — the `tenantId` claim in the token.

This matters because the API is fail-closed: anything outside the active workspace answers **404, indistinguishable from "does not exist"**. An empty `upuai list` usually means "wrong workspace", not "no projects".

```bash
upuai workspace list                 # all your workspaces; ● marks the active one
upuai workspace current -o json      # {"workspaceId","workspaceName","role"}; under UPUAI_TOKEN: the token's workspace + machineToken
upuai workspace switch tai           # by slug, name or ID
upuai workspace switch               # interactive picker (needs a TTY)
```

**Linked directories pin their workspace.** `upuai init` / `upuai link` record it in `.upuai/config.json`, and any command that resolves the linked project or service realigns the session before calling the API — so entering a project of another workspace just works. The switch is announced on **stderr** (`→ workspace: TAI Tecnologia (was Gabriel Braga)`), never stdout, so `-o json` stays pipeable.

**The realignment follows the target, not the directory.** With `-p` naming another project, the directory stops being the target: its workspace pin does not move the session, and its `environmentId`/`serviceId` are not reused. So after the error below, `workspace switch` sticks and the retry works — the pin no longer cancels it out.

Cross-workspace by ID:
- `upuai link <project-id>` of another workspace **switches and links** — adopting the workspace is what linking means.
- `-p <project-id>` of another workspace does **not** switch (a per-command flag must not move the whole session); it errors telling you which workspace owns the project. Run the `workspace switch` it suggests, then repeat the command with the same `-p`.
- `-p <project-id>` on a command that needs a service, without `-s`, is **refused** — the linked service belongs to this directory's project, so applying it there would act on a target you did not name. Pass `-s <service>`.

Switching rotates the session tokens and is durable: the server pins the workspace to the refresh-token line, so it survives token rotation and later commands.

**Machine tokens do not list or switch workspaces.** A token from `upuai token create` is bound to the workspace it was minted in, and `workspace list` / `switch` are refused while `UPUAI_TOKEN` is set (`workspace current` and `whoami` describe the token); `UPUAI_TOKEN` pointing at the wrong workspace is a pipeline misconfiguration — mint a new token inside the target workspace. The CLI says so instead of failing with a generic 403.

## Environments

Environments live **inside** a project, which lives inside a workspace. Upuai supports `production`, `staging`, `development` by default; custom names allowed.

Without `-e`, a command uses the directory's linked environment (with `-p` naming another project, the environment of the same name there), else the `staging` default — and when the project has neither and only one environment (every project is born with `production` alone), that one (CLI v0.31.1+), so `upuai status -p <project>` works from anywhere. A name given with `-e`, or the directory's environment when the directory is the target, is never swapped for another (gone = error). From v0.31.1 `-e` also applies to service commands run in a linked directory without `-s` (before, the linked environment won: `vars set K=V -e staging` wrote to the linked one).

```bash
upuai env list                              # list environments
upuai env switch staging                    # change linked env for the directory
upuai env new preview                       # create a new env
upuai deploy -e production --yes            # deploy to a specific env (overrides linked)

# Promote a deployment between envs (default: staging → production)
upuai promote --yes
upuai promote --from development --to staging --yes
```

`promote` copies the build artifact, not the source — fast and consistent. Use it instead of redeploying when you want bit-for-bit parity.

## Frameworks the CLI auto-detects

Pass one of these to `--framework`:

| Framework | Detection signal |
|-----------|------------------|
| Next.js | `next.config.{js,mjs,ts}` |
| Vite | `vite.config.{ts,js}` |
| React | `public/index.html` |
| Node.js | `package.json` |
| Go | `go.mod` |
| Django | `manage.py` |
| Flask | `app.py`, `wsgi.py` |
| Python | `requirements.txt`, `pyproject.toml` |
| Rails | `Gemfile` + `config/routes.rb` |
| Docker | `Dockerfile` |
| Static | `index.html` |

## Reference

- CLI README + full command list: `https://github.com/saiph-ti/upuai-cli`
- CLI doc page: `https://upuai.com.br/docs/upuai-cli`
- `upuai.toml` reference: `https://upuai.com.br/docs/upuai-toml`
- Long-form context for LLMs: `https://upuai.com.br/llms-full.txt`
- Dashboard: `https://app.upuai.com.br`
- Status page (if a deploy looks platform-wide broken): `https://upuai.com.br/status`

## Honest limitations

- This skill makes you knowledgeable about the CLI; it does not give you cluster access. The CLI talks to Upuai's API on the user's behalf.
- `upuai login` is interactive (browser OAuth or email OTP), same pattern as `railway login` / `vercel login` / `fly auth login`. On agent runners without a browser, ask the user to log in once on their own machine. Credentials persist in `~/.upuai/credentials.json` and refresh automatically. For headless/CI there **is** a sanctioned path — a scoped machine token in `UPUAI_TOKEN` (see the [Non-interactive contract](#non-interactive-contract)); it is opaque, long-lived, revocable, and bound to the workspace it was minted in.
- `upuai add` (without `--type`/`--name`/`--repo`/`--image`), `upuai link` (without `--service`/`--env`), `upuai shell` (subshell), and `upuai db connect` (without `--print`) all need a TTY. Use the non-interactive flag variants noted in the relevant sections above.
- `upuai run` / `upuai shell` run **locally** with the service env vars injected (like `railway run`). `upuai ssh [-s svc] [-- cmd]` opens a session **inside the running production container** (like `railway ssh` / `fly ssh console`) — generic and stack-agnostic (`upuai ssh -- bin/rails console`, `-- python manage.py shell`, `-- node`, or no command for a shell). It runs in the live pod, so destructive commands affect the serving container. **`ssh` works non-interactively too**: a PTY is allocated only when stdin/stdout are terminals, so pipes and redirects return byte-exact output with separate stdout/stderr (`echo "SELECT 1" | upuai ssh -s db -- psql`, `upuai ssh -- cat log.txt > out.txt`). Force with `-t/--tty` or disable with `-T/--no-tty` (parity with `ssh -t/-T`). From an agent or CI shell, run commands that read no input with `-n`/`--no-stdin` (`upuai ssh -n -s api -- php artisan migrate --force`; it needs a command and never allocates a PTY): it never attaches stdin, so a stdin left open by the runner cannot keep the session waiting for input that never ends. For a task of up to 30 minutes (import, backfill) prefer a one-off job, which does not depend on your connection: `upuai scheduler create --name import-ibge --command "php artisan ibge:import" --once --timeout 1800 --yes` runs it once, now, in a fresh container of the deployed image, and never on its own (`upuai scheduler run <name>` repeats it with the image deployed at that moment, `upuai scheduler delete <name> --yes` removes it). A run is killed after `--timeout` seconds — default 300, maximum 1800 (30 min): pass `--timeout 1800` for anything slow, and split work that needs longer.
- `upuai variables set KEY=val --scope runtime|build` scopes a var to a single phase: `runtime` keeps it out of the build (e.g. `DATABASE_URL`, secrets — avoids baking into a layer / breaking `assets:precompile`); `build` keeps it out of the running container (e.g. a private registry/npm token). Default `both` = build + runtime (Railway/Vercel parity).
- Builds run on Upuai's cluster, not locally. Real-time progress isn't streamed by `upuai deploy --wait` itself; use `upuai logs --build` and `upuai logs --deploy` for live tail of those stages while a deploy is in flight.
