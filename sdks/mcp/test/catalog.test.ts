import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { expect, it } from "vitest";

import { MiddleMonitorClient } from "../src/client.js";
import { registerTools } from "../src/tools.js";

// The api serves these definitions on /api/v1/mcp, so both servers offer one
// set of tools. Refresh the file with `npx vitest run -u`.
it("publishes the tools the hosted endpoint serves", async () => {
  const server = new McpServer({ name: "catalog", version: "1.0.0" });
  registerTools(server, new MiddleMonitorClient({ baseUrl: "http://x.test", apiKey: "k", orgSlug: "o" }));
  const [a, b] = InMemoryTransport.createLinkedPair();
  const client = new Client({ name: "test", version: "1.0.0" });
  await Promise.all([server.connect(a), client.connect(b)]);

  const { tools } = await client.listTools();
  await expect(`${JSON.stringify(tools, null, 2)}\n`).toMatchFileSnapshot("../../../backend/api/mcp_tools.json");
});
