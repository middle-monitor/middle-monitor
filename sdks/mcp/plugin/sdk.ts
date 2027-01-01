// Stands in for the MCP SDK in the Claude plugin build: a stdio server that
// answers initialize, ping, tools/list and tools/call.
import { createInterface } from "node:readline";

import type { Field } from "./zod.js";

const PROTOCOL_VERSIONS = ["2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"];

interface ToolConfig {
  title: string;
  description: string;
  inputSchema: Record<string, Field>;
}

interface Tool extends ToolConfig {
  name: string;
  handler: (args: Record<string, unknown>) => Promise<unknown>;
}

interface Request {
  id?: string | number;
  method: string;
  params?: Record<string, unknown>;
}

function describeTool({ name, title, description, inputSchema }: Tool) {
  const fields = Object.entries(inputSchema);
  const required = fields.filter(([, field]) => field.required).map(([key]) => key);
  return {
    name,
    title,
    description,
    inputSchema: {
      type: "object",
      properties: Object.fromEntries(fields.map(([key, field]) => [key, field.schema])),
      ...(required.length > 0 ? { required } : {}),
    },
  };
}

export class StdioServerTransport {}

export class McpServer {
  private readonly tools = new Map<string, Tool>();

  constructor(private readonly info: { name: string; version: string }) {}

  registerTool(name: string, config: ToolConfig, handler: Tool["handler"]): void {
    this.tools.set(name, { name, ...config, handler });
  }

  async connect(_transport: StdioServerTransport): Promise<void> {
    createInterface({ input: process.stdin }).on("line", (line) => {
      if (line.trim()) {
        void this.receive(line);
      }
    });
  }

  private async receive(line: string): Promise<void> {
    let request: Request;
    try {
      request = JSON.parse(line) as Request;
    } catch {
      this.send({ id: null, error: { code: -32700, message: "parse error" } });
      return;
    }
    // Notifications carry no id and expect no answer.
    if (request.id === undefined) {
      return;
    }
    const answer = await this.answer(request);
    this.send({ id: request.id, ...answer });
  }

  private async answer({ method, params = {} }: Request): Promise<Record<string, unknown>> {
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
        return this.call(String(params.name), (params.arguments ?? {}) as Record<string, unknown>);
      default:
        return { error: { code: -32601, message: `method not found: ${method}` } };
    }
  }

  private async call(name: string, input: Record<string, unknown>): Promise<Record<string, unknown>> {
    const tool = this.tools.get(name);
    if (!tool) {
      return { error: { code: -32602, message: `unknown tool: ${name}` } };
    }
    const args: Record<string, unknown> = {};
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

  private send(message: Record<string, unknown>): void {
    process.stdout.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
  }
}

function failure(text: string) {
  return { content: [{ type: "text", text }], isError: true };
}
