#!/usr/bin/env node
// Generated from sdks/mcp by `npm run build:plugin`. Do not edit.

// plugin/sdk.ts
import { createInterface } from "node:readline";
var PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];
function describeTool({ name, title, description, inputSchema }) {
  const fields = Object.entries(inputSchema);
  const required = fields.filter(([, field]) => field.required).map(([key]) => key);
  return {
    name,
    title,
    description,
    inputSchema: {
      type: "object",
      properties: Object.fromEntries(fields.map(([key, field]) => [key, field.schema])),
      ...required.length > 0 ? { required } : {}
    }
  };
}
var StdioServerTransport = class {
};
var McpServer = class {
  constructor(info) {
    this.info = info;
  }
  info;
  tools = /* @__PURE__ */ new Map();
  registerTool(name, config, handler) {
    this.tools.set(name, { name, ...config, handler });
  }
  async connect(_transport) {
    createInterface({ input: process.stdin }).on("line", (line) => {
      if (line.trim()) {
        void this.receive(line);
      }
    });
  }
  async receive(line) {
    let request;
    try {
      request = JSON.parse(line);
    } catch {
      this.send({ id: null, error: { code: -32700, message: "parse error" } });
      return;
    }
    if (request.id === void 0) {
      return;
    }
    const answer = await this.answer(request);
    this.send({ id: request.id, ...answer });
  }
  async answer({ method, params = {} }) {
    switch (method) {
      case "initialize": {
        const asked = String(params.protocolVersion);
        const protocolVersion = PROTOCOL_VERSIONS.includes(asked) ? asked : PROTOCOL_VERSIONS[0];
        return { result: { protocolVersion, capabilities: { tools: {} }, serverInfo: this.info } };
      }
      case "ping":
        return { result: {} };
      case "tools/list":
        return { result: { tools: [...this.tools.values()].map(describeTool) } };
      case "tools/call":
        return this.call(String(params.name), params.arguments ?? {});
      default:
        return { error: { code: -32601, message: `method not found: ${method}` } };
    }
  }
  async call(name, input) {
    const tool = this.tools.get(name);
    if (!tool) {
      return { error: { code: -32602, message: `unknown tool: ${name}` } };
    }
    const args = {};
    for (const [key, field] of Object.entries(tool.inputSchema)) {
      const problem = field.problem(input[key]);
      if (problem) {
        return { result: failure(`${key} ${problem}`) };
      }
      args[key] = input[key];
    }
    try {
      return { result: await tool.handler(args) };
    } catch (err) {
      return { result: failure(err instanceof Error ? err.message : String(err)) };
    }
  }
  send(message) {
    process.stdout.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}
`);
  }
};
function failure(text) {
  return { content: [{ type: "text", text }], isError: true };
}

// src/errors.ts
var MiddleMonitorError = class extends Error {
  constructor(message) {
    super(message);
    this.name = new.target.name;
  }
};
var ConfigMissingError = class extends MiddleMonitorError {
  constructor(variable) {
    super(`missing required environment variable ${variable}`);
  }
};
var BaseUrlInvalidError = class extends MiddleMonitorError {
  constructor(value) {
    super(`MM_BASE_URL is not a valid url: ${value}`);
  }
};
var WriteNotAllowedError = class extends MiddleMonitorError {
  constructor(method, path) {
    super(`refusing ${method} ${path}: this server only reads`);
  }
};
var ApiError = class extends MiddleMonitorError {
  constructor(method, path, status, body) {
    super(`api ${method} ${path}: ${status} ${body.slice(0, 200)}`);
    this.method = method;
    this.path = path;
    this.status = status;
    this.body = body;
  }
  method;
  path;
  status;
  body;
};
var TimeRangeInvalidError = class extends MiddleMonitorError {
  constructor(value) {
    super(`not a timestamp or a relative offset like -2h: ${value}`);
  }
};

// src/client.ts
var EXPLAIN_PATHS = [
  /^\/errors\/\d+\/explain$/,
  /^\/services\/results\/\d+\/explain$/
];
var MiddleMonitorClient = class {
  constructor(config, fetchImpl = fetch) {
    this.config = config;
    this.fetchImpl = fetchImpl;
  }
  config;
  fetchImpl;
  async get(path, params = {}) {
    return this.request("GET", path, params);
  }
  async explain(path, params = {}) {
    if (!EXPLAIN_PATHS.some((allowed) => allowed.test(path))) {
      throw new WriteNotAllowedError("POST", path);
    }
    return this.request("POST", path, params);
  }
  async request(method, path, params) {
    const url = new URL(
      `/api/v1/organizations/${encodeURIComponent(this.config.orgSlug)}${path}`,
      this.config.baseUrl
    );
    for (const [key, value] of Object.entries(params)) {
      if (value !== void 0) {
        url.searchParams.set(key, String(value));
      }
    }
    const response = await this.fetchImpl(url.toString(), {
      method,
      headers: {
        Authorization: `Bearer ${this.config.apiKey}`,
        Accept: "application/json"
      }
    });
    const body = await response.text();
    if (!response.ok) {
      throw new ApiError(method, path, response.status, body);
    }
    const total = response.headers.get("X-Total-Count");
    return {
      data: body ? JSON.parse(body) : null,
      total: total === null ? void 0 : Number(total)
    };
  }
};

// src/config.ts
var DEFAULT_BASE_URL = "https://api.middlemonitor.io";
function loadConfig(env = process.env) {
  const apiKey = env.MM_API_KEY?.trim();
  if (!apiKey) {
    throw new ConfigMissingError("MM_API_KEY");
  }
  const orgSlug = env.MM_ORG_SLUG?.trim();
  if (!orgSlug) {
    throw new ConfigMissingError("MM_ORG_SLUG");
  }
  const raw = env.MM_BASE_URL?.trim() || DEFAULT_BASE_URL;
  let parsed;
  try {
    parsed = new URL(raw);
  } catch {
    throw new BaseUrlInvalidError(raw);
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new BaseUrlInvalidError(raw);
  }
  return { baseUrl: parsed.origin, apiKey, orgSlug };
}

// plugin/zod.ts
var Field = class _Field {
  constructor(schema, required = true) {
    this.schema = schema;
    this.required = required;
  }
  schema;
  required;
  with(extra) {
    return new _Field({ ...this.schema, ...extra }, this.required);
  }
  optional = () => new _Field(this.schema, false);
  describe = (description) => this.with({ description });
  int = () => this.with({ type: "integer" });
  min = (minimum) => this.with({ minimum });
  max = (maximum) => this.with({ maximum });
  problem(value) {
    if (value === void 0) {
      return this.required ? "is required" : void 0;
    }
    const { type, minimum, maximum } = this.schema;
    const valid = type === "integer" ? Number.isSafeInteger(value) : typeof value === type;
    if (!valid) {
      return `must be a ${type}`;
    }
    if (minimum !== void 0 && value < minimum) {
      return `must be at least ${minimum}`;
    }
    if (maximum !== void 0 && value > maximum) {
      return `must be at most ${maximum}`;
    }
    return void 0;
  }
};
var z = {
  string: () => new Field({ type: "string" }),
  number: () => new Field({ type: "number" }),
  boolean: () => new Field({ type: "boolean" })
};

// src/time.ts
var RELATIVE = /^-(\d+)(s|m|h|d)$/;
var UNIT_SECONDS = { s: 1, m: 60, h: 3600, d: 86400 };
function resolveInstant(value, now = /* @__PURE__ */ new Date()) {
  const trimmed = value.trim();
  if (trimmed === "now") {
    return now.toISOString();
  }
  const relative = RELATIVE.exec(trimmed);
  if (relative) {
    const amount = Number(relative[1]) * UNIT_SECONDS[relative[2]];
    return new Date(now.getTime() - amount * 1e3).toISOString();
  }
  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) {
    throw new TimeRangeInvalidError(value);
  }
  return parsed.toISOString();
}
function resolveOptionalInstant(value, now = /* @__PURE__ */ new Date()) {
  return value === void 0 ? void 0 : resolveInstant(value, now);
}

// src/tools.ts
var TIME_HINT = "RFC 3339 instant, or an offset from now like -15m, -2h, -7d.";
var LOG_FACETS = "service:, status:, severity:, host:, container:, pod:, namespace:, unit:. Bare words match the message body, the trace id and the span id.";
var TRACE_FACETS = "service:, operation:, host:, status:, kind:, plus trace_id, span_id and duration_ms.";
function jsonResult(result) {
  const payload = result.total === void 0 ? result.data : { total: result.total, items: result.data };
  return { content: [{ type: "text", text: JSON.stringify(payload, null, 2) }] };
}
function registerTools(server, client) {
  server.registerTool(
    "get_health",
    {
      title: "Get health",
      description: "Current health of every monitored service and host in the organization. Start here: one call says whether anything is wrong.",
      inputSchema: {}
    },
    async () => jsonResult(await client.get("/dashboard/health"))
  );
  server.registerTool(
    "list_incidents",
    {
      title: "List incidents",
      description: "Incidents raised by alert rules, newest first. Filter by status, severity or service to answer what broke and when.",
      inputSchema: {
        status: z.string().optional().describe("open, acknowledged or resolved"),
        severity: z.string().optional().describe("critical, warning or info"),
        service: z.string().optional(),
        search: z.string().optional().describe("free text over the incident title"),
        since: z.string().optional().describe(TIME_HINT),
        until: z.string().optional().describe(TIME_HINT),
        limit: z.number().int().min(1).max(200).optional().describe("default 50"),
        offset: z.number().int().min(0).optional()
      }
    },
    async ({ since, until, ...rest }) => jsonResult(
      await client.get("/incidents", {
        ...rest,
        since: resolveOptionalInstant(since),
        until: resolveOptionalInstant(until)
      })
    )
  );
  server.registerTool(
    "list_errors",
    {
      title: "List application errors",
      description: "Application errors reported by the SDKs. Grouped by default, so one row is one distinct error with its count rather than every occurrence.",
      inputSchema: {
        service: z.string().optional(),
        grouped: z.boolean().optional().describe("default true; set false for raw occurrences"),
        window: z.string().optional().describe("lookback such as 1h, 24h or 7d; default 24h"),
        since: z.string().optional().describe(TIME_HINT),
        until: z.string().optional().describe(TIME_HINT),
        limit: z.number().int().min(1).max(200).optional().describe("default 50"),
        offset: z.number().int().min(0).optional()
      }
    },
    async ({ grouped = true, since, until, ...rest }) => jsonResult(
      await client.get("/errors", {
        ...rest,
        grouped: grouped ? "1" : void 0,
        since: resolveOptionalInstant(since),
        until: resolveOptionalInstant(until)
      })
    )
  );
  server.registerTool(
    "get_error",
    {
      title: "Get one error with its infrastructure correlation",
      description: "One error in full, together with what the host was doing when it fired (cpu, memory, failing checks). Use it to tell an application fault from an infrastructure one.",
      inputSchema: {
        id: z.number().int().describe("error id from list_errors")
      }
    },
    async ({ id }) => {
      const [error, correlation] = await Promise.all([
        client.get(`/errors/${id}`),
        client.get(`/errors/${id}/correlation`)
      ]);
      return jsonResult({ data: { error: error.data, correlation: correlation.data } });
    }
  );
  server.registerTool(
    "search_logs",
    {
      title: "Search logs",
      description: `Full-text and faceted log search. Facets: ${LOG_FACETS}`,
      inputSchema: {
        q: z.string().optional().describe("query, e.g. status:error service:api timeout"),
        service: z.string().optional(),
        severity: z.string().optional(),
        start: z.string().optional().describe(`${TIME_HINT} Default -24h.`),
        end: z.string().optional().describe(`${TIME_HINT} Default now.`),
        size: z.number().int().min(1).max(200).optional().describe("default 50"),
        from: z.number().int().min(0).optional()
      }
    },
    async ({ start, end, ...rest }) => jsonResult(
      await client.get("/logs", {
        ...rest,
        start: resolveOptionalInstant(start),
        end: resolveOptionalInstant(end)
      })
    )
  );
  server.registerTool(
    "search_traces",
    {
      title: "Search traces",
      description: `Span search. Facets: ${TRACE_FACETS} Pass q=trace_id:<id> to pull every span of one trace, or status:ERROR to find failing requests.`,
      inputSchema: {
        q: z.string().optional(),
        service: z.string().optional(),
        start: z.string().optional().describe(`${TIME_HINT} Default -1h.`),
        end: z.string().optional().describe(`${TIME_HINT} Default now.`),
        size: z.number().int().min(1).max(200).optional().describe("default 50"),
        from: z.number().int().min(0).optional()
      }
    },
    async ({ start, end, ...rest }) => jsonResult(
      await client.get("/traces", {
        ...rest,
        start: resolveOptionalInstant(start),
        end: resolveOptionalInstant(end)
      })
    )
  );
  server.registerTool(
    "list_metric_names",
    {
      title: "List metric names",
      description: "Metric names the organization actually reports. Call this before query_metrics: guessing a name returns an empty series.",
      inputSchema: {
        prefix: z.string().optional(),
        start: z.string().optional().describe(TIME_HINT),
        end: z.string().optional().describe(TIME_HINT)
      }
    },
    async ({ start, end, ...rest }) => jsonResult(
      await client.get("/metrics/series/names", {
        ...rest,
        start: resolveOptionalInstant(start),
        end: resolveOptionalInstant(end)
      })
    )
  );
  server.registerTool(
    "query_metrics",
    {
      title: "Query a metric series",
      description: "Time series for one metric, aggregated over a step. Use it to show a change over time, such as latency before and after a deploy.",
      inputSchema: {
        metric: z.string().describe("name from list_metric_names"),
        aggregation: z.string().optional().describe("avg, sum, min, max or count"),
        group_by: z.string().optional().describe("label key to split the series on"),
        step: z.string().optional().describe("bucket width such as 1m or 5m"),
        host_id: z.string().optional(),
        host_group_id: z.string().optional(),
        start: z.string().optional().describe(TIME_HINT),
        end: z.string().optional().describe(TIME_HINT)
      }
    },
    async ({ start, end, ...rest }) => jsonResult(
      await client.get("/metrics/series/query", {
        ...rest,
        start: resolveOptionalInstant(start),
        end: resolveOptionalInstant(end)
      })
    )
  );
  server.registerTool(
    "explain_error",
    {
      title: "Explain an error",
      description: "Middle Monitor's own written explanation of an error, from its stack, its correlated infrastructure signals and the surrounding events. Cached; pass force to recompute.",
      inputSchema: {
        id: z.number().int().describe("error id from list_errors"),
        force: z.boolean().optional().describe("recompute instead of returning the cached text")
      }
    },
    async ({ id, force }) => jsonResult(await client.explain(`/errors/${id}/explain`, { force: force ? "true" : void 0 }))
  );
}

// src/index.ts
async function main() {
  const config = loadConfig();
  const server = new McpServer({ name: "middle-monitor", version: "0.1.0" });
  registerTools(server, new MiddleMonitorClient(config));
  await server.connect(new StdioServerTransport());
  process.stderr.write(`middle-monitor mcp ready org=${config.orgSlug} api=${config.baseUrl}
`);
}
main().catch((err) => {
  const message = err instanceof MiddleMonitorError ? err.message : String(err);
  process.stderr.write(`middle-monitor mcp failed: ${message}
`);
  process.exit(1);
});
