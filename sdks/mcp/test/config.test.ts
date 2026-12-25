import { describe, expect, it } from "vitest";

import { loadConfig } from "../src/config.js";
import { BaseUrlInvalidError, ConfigMissingError } from "../src/errors.js";

const minimal = { MM_API_KEY: "k", MM_ORG_SLUG: "acme" } as NodeJS.ProcessEnv;

describe("loadConfig", () => {
  it("defaults to the hosted api so a self-hosted url is the only extra setting", () => {
    expect(loadConfig(minimal).baseUrl).toBe("https://api.middlemonitor.io");
    expect(loadConfig({ ...minimal, MM_BASE_URL: "http://localhost:8080/" }).baseUrl).toBe(
      "http://localhost:8080",
    );
  });

  it("names the variable that is missing", () => {
    expect(() => loadConfig({ MM_ORG_SLUG: "acme" })).toThrow(ConfigMissingError);
    expect(() => loadConfig({ MM_API_KEY: "k" })).toThrow(/MM_ORG_SLUG/);
  });

  it("rejects a base url that would send the api key somewhere unexpected", () => {
    expect(() => loadConfig({ ...minimal, MM_BASE_URL: "not a url" })).toThrow(BaseUrlInvalidError);
    expect(() => loadConfig({ ...minimal, MM_BASE_URL: "file:///etc/passwd" })).toThrow(
      BaseUrlInvalidError,
    );
  });
});
