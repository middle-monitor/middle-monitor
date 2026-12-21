#!/usr/bin/env node
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";

import { MiddleMonitorClient } from "./client.js";
import { loadConfig } from "./config.js";
import { MiddleMonitorError } from "./errors.js";
import { registerTools } from "./tools.js";

async function main(): Promise<void> {
  const config = loadConfig();
  const server = new McpServer({ name: "middle-monitor", version: "0.1.0" });
  registerTools(server, new MiddleMonitorClient(config));

  // stdout carries the protocol: diagnostics go to stderr only.
  await server.connect(new StdioServerTransport());
  process.stderr.write(`middle-monitor mcp ready org=${config.orgSlug} api=${config.baseUrl}\n`);
}

main().catch((err: unknown) => {
  const message = err instanceof MiddleMonitorError ? err.message : String(err);
  process.stderr.write(`middle-monitor mcp failed: ${message}\n`);
  process.exit(1);
});
