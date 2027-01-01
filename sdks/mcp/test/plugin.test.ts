import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

import { MiddleMonitorClient } from "../src/client.js";
import { registerTools } from "../src/tools.js";

const path = (relative: string) => fileURLToPath(new URL(relative, import.meta.url));
const serverFile = path("../../../plugins/claude/server.mjs");

// The plugin swaps the MCP SDK for a small stand-in, so it is driven here by the
// real SDK client: that is what Claude speaks to it.
describe("claude plugin server", () => {
  const requests: string[] = [];
  const api = createServer((req, res) => {
    requests.push(`${req.method} ${req.url} ${req.headers.authorization}`);
    res.writeHead(req.url?.includes("/errors/404") ? 404 : 200);
    res.end(JSON.stringify({ ok: true }));
  });
  const client = new Client({ name: "test", version: "1.0.0" });

  beforeAll(async () => {
    await new Promise<void>((resolve) => api.listen(0, "127.0.0.1", resolve));
    const { port } = api.address() as AddressInfo;
    await client.connect(
      new StdioClientTransport({
        command: process.execPath,
        args: [serverFile],
        env: { MM_API_KEY: "key", MM_ORG_SLUG: "acme", MM_BASE_URL: `http://127.0.0.1:${port}` },
        stderr: "ignore",
      }),
    );
  });

  afterAll(async () => {
    await client.close();
    api.close();
  });

  it("is rebuilt whenever the tools change", () => {
    const fresh = join(mkdtempSync(join(tmpdir(), "mm-plugin-")), "server.mjs");
    execFileSync(process.execPath, [path("../plugin/build.mjs"), fresh]);
    expect(readFileSync(serverFile, "utf8")).toBe(readFileSync(fresh, "utf8"));
  });

  it("offers the same tools and arguments as the npm package", async () => {
    const npm = new McpServer({ name: "npm", version: "1.0.0" });
    registerTools(npm, new MiddleMonitorClient({ baseUrl: "http://x.test", apiKey: "k", orgSlug: "o" }));
    const [a, b] = InMemoryTransport.createLinkedPair();
    const npmClient = new Client({ name: "test", version: "1.0.0" });
    await Promise.all([npm.connect(a), npmClient.connect(b)]);

    const shape = (tools: Awaited<ReturnType<Client["listTools"]>>["tools"]) =>
      tools.map(({ name, title, description, inputSchema }) => ({
        name,
        title,
        description,
        required: inputSchema.required ?? [],
        arguments: Object.entries(inputSchema.properties ?? {}).map(([key, value]) => {
          const { type, description: text } = value as { type: string; description?: string };
          return { key, type, text };
        }),
      }));
    expect(shape((await client.listTools()).tools)).toEqual(shape((await npmClient.listTools()).tools));
  });

  it("queries the configured organization with its key", async () => {
    const result = await client.callTool({ name: "list_incidents", arguments: { status: "open" } });

    expect(result.isError).toBeFalsy();
    expect(requests.at(-1)).toBe("GET /api/v1/organizations/acme/incidents?status=open Bearer key");
  });

  it("rejects a malformed id before it reaches a url", async () => {
    const before = requests.length;
    const result = await client.callTool({ name: "get_error", arguments: { id: "1/../../admin" } });

    expect(result.isError).toBe(true);
    expect(requests.length).toBe(before);
  });

  it("reports an api failure to the agent instead of dying", async () => {
    const failed = await client.callTool({ name: "get_error", arguments: { id: 404 } });
    expect(failed.isError).toBe(true);
    expect((await client.callTool({ name: "get_health", arguments: {} })).isError).toBeFalsy();
  });
});
