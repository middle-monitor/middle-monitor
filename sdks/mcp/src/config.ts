import { BaseUrlInvalidError, ConfigMissingError } from "./errors.js";

export interface Config {
  baseUrl: string;
  apiKey: string;
  orgSlug: string;
}

const DEFAULT_BASE_URL = "https://api.middlemonitor.io";

export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  const apiKey = env.MM_API_KEY?.trim();
  if (!apiKey) {
    throw new ConfigMissingError("MM_API_KEY");
  }
  const orgSlug = env.MM_ORG_SLUG?.trim();
  if (!orgSlug) {
    throw new ConfigMissingError("MM_ORG_SLUG");
  }

  const raw = env.MM_BASE_URL?.trim() || DEFAULT_BASE_URL;
  let parsed: URL;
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
