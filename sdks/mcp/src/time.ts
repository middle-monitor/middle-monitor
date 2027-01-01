import { TimeRangeInvalidError } from "./errors.js";

const RELATIVE = /^-(\d+)(s|m|h|d)$/;

const UNIT_SECONDS: Record<string, number> = { s: 1, m: 60, h: 3600, d: 86400 };

// Agents reach for "-2h" far more reliably than for an RFC 3339 instant, and
// the api only accepts the latter.
export function resolveInstant(value: string, now: Date = new Date()): string {
  const trimmed = value.trim();
  if (trimmed === "now") {
    return now.toISOString();
  }

  const relative = RELATIVE.exec(trimmed);
  if (relative) {
    const amount = Number(relative[1]) * UNIT_SECONDS[relative[2]];
    return new Date(now.getTime() - amount * 1000).toISOString();
  }

  const parsed = new Date(trimmed);
  if (Number.isNaN(parsed.getTime())) {
    throw new TimeRangeInvalidError(value);
  }
  return parsed.toISOString();
}

export function resolveOptionalInstant(
  value: string | undefined,
  now: Date = new Date(),
): string | undefined {
  return value === undefined ? undefined : resolveInstant(value, now);
}
