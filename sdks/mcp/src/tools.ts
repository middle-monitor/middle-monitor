import type { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { z } from "zod";

import type { ApiResult, MiddleMonitorClient } from "./client.js";
import { resolveOptionalInstant } from "./time.js";

const TIME_HINT = "RFC 3339 instant, or an offset from now like -15m, -2h, -7d.";

const LOG_FACETS =
  "service:, status:, severity:, host:, container:, pod:, namespace:, unit:. " +
  "Bare words match the message body, the trace id and the span id.";

const TRACE_FACETS =
  "service:, operation:, host:, status:, kind:, plus trace_id, span_id and duration_ms.";

const READS = { readOnlyHint: true, openWorldHint: false };

// Writes a cached explanation, and may ask a language model for it.
const EXPLAINS = { readOnlyHint: false, destructiveHint: false, openWorldHint: true };

function jsonResult(result: ApiResult) {
  const payload = result.total === undefined ? result.data : { total: result.total, items: result.data };
  return { content: [{ type: "text" as const, text: JSON.stringify(payload, null, 2) }] };
}

export function registerTools(server: McpServer, client: MiddleMonitorClient): void {
  server.registerTool(
    "get_health",
    {
      title: "Get health",
      description:
        "Current health of every monitored service and host in the organization. Start here: one call says whether anything is wrong.",
      annotations: READS,
      inputSchema: {},
    },
    async () => jsonResult(await client.get("/dashboard/health")),
  );

  server.registerTool(
    "list_incidents",
    {
      title: "List incidents",
      description:
        "Incidents raised by alert rules, newest first. Filter by status, severity or service to answer what broke and when.",
      annotations: READS,
      inputSchema: {
        status: z.string().optional().describe("open, acknowledged or resolved"),
        severity: z.string().optional().describe("critical, warning or info"),
        service: z.string().optional(),
        search: z.string().optional().describe("free text over the incident title"),
        since: z.string().optional().describe(TIME_HINT),
        until: z.string().optional().describe(TIME_HINT),
        limit: z.number().int().min(1).max(200).optional().describe("default 50"),
        offset: z.number().int().min(0).optional(),
      },
    },
    async ({ since, until, ...rest }) =>
      jsonResult(
        await client.get("/incidents", {
          ...rest,
          since: resolveOptionalInstant(since),
          until: resolveOptionalInstant(until),
        }),
      ),
  );

  server.registerTool(
    "list_errors",
    {
      title: "List application errors",
      description:
        "Application errors reported by the SDKs. Grouped by default, so one row is one distinct error with its count rather than every occurrence.",
      annotations: READS,
      inputSchema: {
        service: z.string().optional(),
        grouped: z.boolean().optional().describe("default true; set false for raw occurrences"),
        window: z.string().optional().describe("lookback such as 1h, 24h or 7d; default 24h"),
        since: z.string().optional().describe(TIME_HINT),
        until: z.string().optional().describe(TIME_HINT),
        limit: z.number().int().min(1).max(200).optional().describe("default 50"),
        offset: z.number().int().min(0).optional(),
      },
    },
    async ({ grouped = true, since, until, ...rest }) =>
      jsonResult(
        await client.get("/errors", {
          ...rest,
          grouped: grouped ? "1" : undefined,
          since: resolveOptionalInstant(since),
          until: resolveOptionalInstant(until),
        }),
      ),
  );

  server.registerTool(
    "get_error",
    {
      title: "Get one error with its infrastructure correlation",
      description:
        "One error in full, together with what the host was doing when it fired (cpu, memory, failing checks). Use it to tell an application fault from an infrastructure one.",
      annotations: READS,
      inputSchema: {
        id: z.number().int().describe("error id from list_errors"),
      },
    },
    async ({ id }) => {
      const [error, correlation] = await Promise.all([
        client.get(`/errors/${id}`),
        client.get(`/errors/${id}/correlation`),
      ]);
      return jsonResult({ data: { error: error.data, correlation: correlation.data } });
    },
  );

  server.registerTool(
    "search_logs",
    {
      title: "Search logs",
      description: `Full-text and faceted log search. Facets: ${LOG_FACETS}`,
      annotations: READS,
      inputSchema: {
        q: z.string().optional().describe("query, e.g. status:error service:api timeout"),
        service: z.string().optional(),
        severity: z.string().optional(),
        start: z.string().optional().describe(`${TIME_HINT} Default -24h.`),
        end: z.string().optional().describe(`${TIME_HINT} Default now.`),
        size: z.number().int().min(1).max(200).optional().describe("default 50"),
        from: z.number().int().min(0).optional(),
      },
    },
    async ({ start, end, ...rest }) =>
      jsonResult(
        await client.get("/logs", {
          ...rest,
          start: resolveOptionalInstant(start),
          end: resolveOptionalInstant(end),
        }),
      ),
  );

  server.registerTool(
    "search_traces",
    {
      title: "Search traces",
      description:
        `Span search. Facets: ${TRACE_FACETS} ` +
        "Pass q=trace_id:<id> to pull every span of one trace, or status:ERROR to find failing requests.",
      annotations: READS,
      inputSchema: {
        q: z.string().optional(),
        service: z.string().optional(),
        start: z.string().optional().describe(`${TIME_HINT} Default -1h.`),
        end: z.string().optional().describe(`${TIME_HINT} Default now.`),
        size: z.number().int().min(1).max(200).optional().describe("default 50"),
        from: z.number().int().min(0).optional(),
      },
    },
    async ({ start, end, ...rest }) =>
      jsonResult(
        await client.get("/traces", {
          ...rest,
          start: resolveOptionalInstant(start),
          end: resolveOptionalInstant(end),
        }),
      ),
  );

  server.registerTool(
    "list_metric_names",
    {
      title: "List metric names",
      description:
        "Metric names the organization actually reports. Call this before query_metrics: guessing a name returns an empty series.",
      annotations: READS,
      inputSchema: {
        prefix: z.string().optional(),
        start: z.string().optional().describe(TIME_HINT),
        end: z.string().optional().describe(TIME_HINT),
      },
    },
    async ({ start, end, ...rest }) =>
      jsonResult(
        await client.get("/metrics/series/names", {
          ...rest,
          start: resolveOptionalInstant(start),
          end: resolveOptionalInstant(end),
        }),
      ),
  );

  server.registerTool(
    "query_metrics",
    {
      title: "Query a metric series",
      description:
        "Time series for one metric, aggregated over a step. Use it to show a change over time, such as latency before and after a deploy.",
      annotations: READS,
      inputSchema: {
        metric: z.string().describe("name from list_metric_names"),
        aggregation: z.string().optional().describe("avg, sum, min, max or count"),
        group_by: z.string().optional().describe("label key to split the series on"),
        step: z.string().optional().describe("bucket width in seconds, such as 300"),
        host_id: z.string().optional(),
        host_group_id: z.string().optional(),
        start: z.string().optional().describe(TIME_HINT),
        end: z.string().optional().describe(TIME_HINT),
      },
    },
    async ({ start, end, ...rest }) =>
      jsonResult(
        await client.get("/metrics/series/query", {
          ...rest,
          start: resolveOptionalInstant(start),
          end: resolveOptionalInstant(end),
        }),
      ),
  );

  server.registerTool(
    "explain_error",
    {
      title: "Explain an error",
      description:
        "Middle Monitor's own written explanation of an error, from its stack, its correlated infrastructure signals and the surrounding events. Cached; pass force to recompute.",
      annotations: EXPLAINS,
      inputSchema: {
        id: z.number().int().describe("error id from list_errors"),
        force: z.boolean().optional().describe("recompute instead of returning the cached text"),
      },
    },
    async ({ id, force }) =>
      jsonResult(await client.explain(`/errors/${id}/explain`, { force: force ? "true" : undefined })),
  );
}
