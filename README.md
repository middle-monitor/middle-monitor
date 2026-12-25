<p align="center">
  <img src="frontend/public/icon-192.png" width="72" alt="Middle Monitor logo">
</p>

<h1 align="center">Middle Monitor</h1>

<p align="center">
  When something breaks, you get the cause. Not five dashboards to cross-check.
</p>

<p align="center">
  <a href="https://github.com/middle-monitor/middle-monitor/actions/workflows/ci.yml"><img src="https://github.com/middle-monitor/middle-monitor/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE.md"><img src="https://img.shields.io/badge/license-FSL--1.1--ALv2-blue" alt="License: FSL-1.1-ALv2"></a>
  <a href="https://github.com/middle-monitor/middle-monitor/tags"><img src="https://img.shields.io/github/v/tag/middle-monitor/middle-monitor?label=release" alt="Latest release"></a>
  <a href="https://github.com/middle-monitor/middle-monitor/stargazers"><img src="https://img.shields.io/github/stars/middle-monitor/middle-monitor?style=flat" alt="GitHub stars"></a>
</p>

<p align="center">
  <a href="https://middlemonitor.io/demo"><b>Live demo</b></a> (no sign-up) ·
  <a href="sdks/mcp">MCP server</a> ·
  <a href="https://middlemonitor.io/docs">Docs</a> ·
  <a href="#self-hosting">Self-hosting</a> ·
  <a href="https://middlemonitor.io">Website</a>
</p>

![Middle Monitor overview](docs/images/overview.png)

Uptime checks, host metrics, application errors, traces, logs and profiles in
one place, with alerts that explain what probably went wrong. This repository is
the full product: run it yourself, or use the hosted version at
[middlemonitor.io](https://middlemonitor.io).

## What it does

- **MCP server**: point Claude Code, Cursor or any MCP client at your own production and
  let it read health, incidents, errors, logs, traces and metrics itself, read-only
  ([docs](https://middlemonitor.io/docs#mcp-setup)).
- **Checks**: HTTP, ping, SQL, TLS certificates and SNMP, run on a schedule from the backend.
- **Nagios plugins**: the agent's collector mode runs your existing Nagios-compatible plugins,
  including check_nrpe for machines only a satellite can reach ([docs](https://middlemonitor.io/docs#zone-collector)).
- **Hosts**: a small agent reports CPU, memory, disk and network, and can scrape
  Prometheus endpoints (static, Nomad or DNS SRV discovery).
- **Applications**: SDKs (or any OTLP exporter) send errors, traces, logs and Go profiles.
- **Alerts and incidents**: threshold rules, maintenance windows, notifications by email,
  Slack, webhook, WhatsApp and Jira Service Management.
- **Root cause**: each failure is correlated with what happened around it (host
  saturation, neighbouring services, traffic spikes) and summarized in one sentence.
  Rules-based by default; can use any OpenAI-compatible model.
- **Status page**: a public uptime page for the instance (`SELF_MONITOR_ORG_SLUG`).

<p align="center">
  <img src="docs/images/explain.png" width="560" alt="A failing call explained: the timeout, the host CPU spike before it, and the dependent service that failed with it">
</p>

How it compares with Datadog, Sentry, New Relic, Grafana, Nagios, Pingdom and others:
[middlemonitor.io/alternatives](https://middlemonitor.io/alternatives).

## Self-hosting

![Services and their latency history](docs/images/services.png)

Requires Docker with Compose and about 3 GB of RAM (OpenSearch is the largest part).

```bash
git clone https://github.com/middle-monitor/middle-monitor.git
cd middle-monitor/deploy/self-hosted
cp .env.example .env   # fill in JWT_SECRET, DB_PASSWORD and SEED_ADMIN_*
docker compose up -d
```

Prebuilt images (amd64 and arm64) are pulled from `ghcr.io/middle-monitor`;
`MM_VERSION` in `.env` pins a release, and `docker compose up -d --build` builds
from your checkout instead.

Open <http://localhost:8000>: the instance opens on the login page. Sign in with
the `SEED_ADMIN_*` account, which is required (compose refuses to start without
it) and is also the platform admin unless `PLATFORM_ADMIN_EMAILS` names someone
else. Without SMTP configured, signups cannot confirm their email; invite the
rest of the team once SMTP is set. The instance tells crawlers to stay away.

Billing is off unless `BILLING_ENABLED=true`: every organization is unlimited,
and per-organization caps or retention can be set from the platform admin page
(`PLATFORM_ADMIN_EMAILS`).

### Kubernetes

A Helm chart is published with each release:

```bash
helm install mm oci://ghcr.io/middle-monitor/charts/middle-monitor \
  --set publicUrl=https://monitor.example.com --set ingress.host=monitor.example.com \
  --set seedAdmin.email=you@example.com --set seedAdmin.password='a strong password'
```

It bundles single-instance PostgreSQL, Kafka and OpenSearch for evaluation and
takes your own for production. See [deploy/helm/middle-monitor](deploy/helm/middle-monitor/README.md).

## Architecture

```text
agents, SDKs, OTLP ──> receiver ──> Kafka ──> worker ──> PostgreSQL / OpenSearch
browser ──> frontend (React) ──> api ──────────────────> PostgreSQL / OpenSearch
```

| Directory   | Contents |
|-------------|----------|
| `backend/`  | Go services: `api` (dashboard API, migrations), `receiver` (ingestion), `worker` (checks, alerting, retention), `payments` (Stripe, hosted only) |
| `frontend/` | React + Vite dashboard, public site and documentation |
| `agent/`    | Host agent, served as binaries by the API |
| `deploy/self-hosted/` | Docker Compose stack with a Caddy entry point |
| `deploy/helm/` | Helm chart for Kubernetes |
| `sdks/mcp/` | MCP server, so a coding agent can read the telemetry |

## SDKs and integrations

The SDKs each live in their own repository; the MCP server lives here:

| SDK | Install |
| --- | --- |
| [Go](https://github.com/middle-monitor/sdk-go) | `go get github.com/middle-monitor/sdk-go` |
| [Node.js / TypeScript](https://github.com/middle-monitor/sdk-typescript) | `npm install @middle-monitor/sdk` |
| [Browser](https://github.com/middle-monitor/sdk-web) | `npm install @middle-monitor/web` |
| [Python](https://github.com/middle-monitor/sdk-python) | `pip install middle-monitor-sdk` |
| [Rust](https://github.com/middle-monitor/sdk-rust) | see the repository README |
| [Terraform provider](https://github.com/middle-monitor/terraform-provider-middmonitor) | `middle-monitor/middmonitor` |
| [MCP server](sdks/mcp) | `npx -y @middle-monitor/mcp` |

## Development

```bash
# backend (needs PostgreSQL; see backend/README.md)
cd backend && go test ./...

# frontend, proxies /api to localhost:8080
cd frontend && npm ci && npm run dev

# agent
cd agent && go test ./...
```

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request, and
[SECURITY.md](SECURITY.md) to report a vulnerability.

## Project status

Middle Monitor went public in October 2026. If you are deciding whether to
depend on it, these hold whatever happens to the project:

- Each release becomes Apache 2.0 two years after it is published; the grant
  in [LICENSE.md](LICENSE.md) is irrevocable.
- middlemonitor.io is built from this repository, so a self-hosted instance
  does everything the hosted service does.
- The SDKs and the Terraform provider are MIT and wrap OpenTelemetry: moving
  to another backend is an OTLP exporter setting.
- Releases are public and immutable: fixes ship as new versions.

More in the docs: [Project status & continuity](https://middlemonitor.io/docs#continuity).

## License

[FSL-1.1-ALv2](LICENSE.md): you can use, modify and self-host Middle Monitor for
any purpose except offering it as a competing commercial service. Each release
becomes Apache 2.0 two years after it is published. The SDKs and the Terraform
provider are under their own permissive licenses.
