import { describe, expect, it } from "vitest";

import { MiddleMonitorClient } from "../src/client.js";
import { ApiError, WriteNotAllowedError } from "../src/errors.js";

const config = { baseUrl: "https://api.example.test", apiKey: "secret", orgSlug: "acme" };

function stubFetch(response: Partial<Response> & { body?: string }) {
  const calls: Array<{ url: string; init?: RequestInit }> = [];
  const impl = (async (url: string | URL, init?: RequestInit) => {
    calls.push({ url: String(url), init });
    return {
      ok: response.ok ?? true,
      status: response.status ?? 200,
      headers: new Headers(response.headers as HeadersInit),
      text: async () => response.body ?? "{}",
    } as Response;
  }) as unknown as typeof fetch;
  return { impl, calls };
}

describe("MiddleMonitorClient", () => {
  it("scopes every path to the configured organization", async () => {
    const { impl, calls } = stubFetch({ body: "[]" });
    await new MiddleMonitorClient(config, impl).get("/incidents");

    expect(calls[0].url).toBe("https://api.example.test/api/v1/organizations/acme/incidents");
  });

  it("authenticates with the api key as a bearer token", async () => {
    const { impl, calls } = stubFetch({ body: "{}" });
    await new MiddleMonitorClient(config, impl).get("/dashboard/health");

    const headers = calls[0].init?.headers as Record<string, string>;
    expect(headers.Authorization).toBe("Bearer secret");
  });

  it("drops undefined parameters so the api keeps its own defaults", async () => {
    const { impl, calls } = stubFetch({ body: "{}" });
    await new MiddleMonitorClient(config, impl).get("/logs", { q: "timeout", service: undefined });

    expect(calls[0].url).toContain("q=timeout");
    expect(calls[0].url).not.toContain("service");
  });

  // An org api key carries write access, so nothing but the declared read paths
  // may ever be requested: this is the whole read-only guarantee.
  it("refuses a write to any path that is not a cached explain", async () => {
    const { impl, calls } = stubFetch({ body: "{}" });
    const client = new MiddleMonitorClient(config, impl);

    await expect(client.explain("/incidents/4/status")).rejects.toBeInstanceOf(WriteNotAllowedError);
    expect(calls).toHaveLength(0);
  });

  it("allows the explain endpoints it declares", async () => {
    const { impl, calls } = stubFetch({ body: "{}" });
    await new MiddleMonitorClient(config, impl).explain("/errors/7/explain");

    expect(calls[0].init?.method).toBe("POST");
  });

  it("reports the total from the pagination header", async () => {
    const { impl } = stubFetch({ body: "[]", headers: { "X-Total-Count": "412" } });
    const result = await new MiddleMonitorClient(config, impl).get("/errors");

    expect(result.total).toBe(412);
  });

  it("surfaces an api failure with its status instead of returning empty data", async () => {
    const { impl } = stubFetch({ ok: false, status: 403, body: '{"error":"forbidden"}' });

    await expect(new MiddleMonitorClient(config, impl).get("/errors")).rejects.toBeInstanceOf(ApiError);
  });
});
