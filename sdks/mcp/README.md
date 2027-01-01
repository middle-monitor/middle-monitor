# @middle-monitor/mcp

A [Model Context Protocol](https://modelcontextprotocol.io) server that lets a
coding agent read your production telemetry: health, incidents, errors, logs,
traces and metrics, from the same Middle Monitor instance your dashboard shows.

Your agent wrote the code. This is how it reads what the code did in production.

Documentation: [middlemonitor.io/docs#mcp-setup](https://middlemonitor.io/docs#mcp-setup)

## Setup

Create an organization API key in the dashboard (Settings, then API keys), then
point your agent at this server.

The Middle Monitor API also serves these tools over HTTP, with nothing to run:

```bash
claude mcp add --transport http middle-monitor \
  https://api.middlemonitor.io/api/v1/mcp \
  --header "Authorization: Bearer mm_your_key"
```

To run it on your machine instead, with Claude Code:

```bash
claude mcp add middle-monitor \
  --env MM_API_KEY=mm_your_key \
  --env MM_ORG_SLUG=your-org \
  -- npx -y @middle-monitor/mcp
```

Any client that reads `mcp.json`:

```json
{
  "mcpServers": {
    "middle-monitor": {
      "command": "npx",
      "args": ["-y", "@middle-monitor/mcp"],
      "env": {
        "MM_API_KEY": "mm_your_key",
        "MM_ORG_SLUG": "your-org"
      }
    }
  }
}
```

| Variable | Required | Default |
| --- | --- | --- |
| `MM_API_KEY` | yes | — |
| `MM_ORG_SLUG` | yes | — |
| `MM_BASE_URL` | no | `https://api.middlemonitor.io` |

Self-hosted instances set `MM_BASE_URL` to their own api, for example
`http://localhost:8080`.

## Tools

| Tool | Answers |
| --- | --- |
| `get_health` | Is anything wrong right now? |
| `list_incidents` | What broke, when, and is it still broken? |
| `list_errors` | Which errors are the application throwing? |
| `get_error` | This error, plus what the host was doing when it fired. |
| `search_logs` | What do the logs say, by service, severity or trace id? |
| `search_traces` | Which requests are slow or failing, and where in the span tree? |
| `list_metric_names` | Which metrics does this organization report? |
| `query_metrics` | How did a metric move over time? |
| `explain_error` | Middle Monitor's own written explanation of an error. |

Timestamps accept an RFC 3339 instant or an offset from now (`-15m`, `-2h`,
`-7d`), so an agent can ask for "the last two hours" without computing a date.

Log and trace searches take a Datadog-style query: `status:error service:api
timeout`, or `q=trace_id:<id>` to pull every span of one trace.

## Read-only

The server issues `GET` requests only, plus the two cached `explain` endpoints,
which compute an explanation and store it. It refuses any other path in
`client.ts` before a request leaves the process.

Note that an organization API key itself carries write access to the Middle
Monitor API; that restriction lives in this server, not in the key. Treat the
key as a credential with write scope.

## Development

```bash
npm install
npm test
npm run build
```

The api serves the same tools on `/api/v1/mcp`, from `backend/api/mcp_tools.json`.
After a change in `src/tools.ts`, refresh that file with `npx vitest run -u` (a test
fails otherwise). A new tool also needs its path in `backend/api/mcp_tools.go`.

## Releasing

The package versions independently of the Middle Monitor images and Helm chart,
under its own tag namespace:

```bash
npm version patch          # or minor, major
git push origin main
git tag mcp-v0.1.1 && git push origin mcp-v0.1.1
```

The tag runs `.github/workflows/release-mcp.yml`, which refuses to publish when
the tag and `package.json` disagree, then publishes with npm provenance. It
needs an `NPM_TOKEN` repository secret with publish rights on the
`@middle-monitor` scope. An npm version cannot be replaced once published, so a
fix ships as a new version.

`server.json` is the entry in the official MCP registry. Bump both of its
`version` fields along with `package.json`, and copy it into
`frontend/public/.well-known/ai-catalog.json` (a test compares all three). Once the
version is live on npm, publish the entry from the Actions tab with
`.github/workflows/publish-mcp-registry.yml`, on `main`.

Published from the [middle-monitor monorepo](https://github.com/middle-monitor/middle-monitor),
under `sdks/mcp`. MIT, like the other Middle Monitor client libraries.
