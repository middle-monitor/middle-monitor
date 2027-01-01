import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const read = (file: string) => JSON.parse(readFileSync(new URL(`../${file}`, import.meta.url), "utf8"));

// The registry rejects an entry that does not match the npm package it points at.
describe("server.json", () => {
  const pkg = read("package.json");
  const server = read("server.json");

  it("claims the name the npm package declares", () => {
    expect(server.name).toBe(pkg.mcpName);
    expect(server.packages[0].identifier).toBe(pkg.name);
  });

  it("points at the version being released", () => {
    expect(server.version).toBe(pkg.version);
    expect(server.packages[0].version).toBe(pkg.version);
  });

  it("keeps the description within the registry limit", () => {
    expect(server.description.length).toBeLessThanOrEqual(100);
  });

  // Directories read the site's catalog, so a stale copy would advertise an old version.
  it("is the entry the site's AI catalog publishes", () => {
    const catalog = read("../../frontend/public/.well-known/ai-catalog.json");
    expect(catalog.entries[0].data).toEqual(server);
  });
});
