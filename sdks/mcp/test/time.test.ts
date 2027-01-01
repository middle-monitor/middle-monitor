import { describe, expect, it } from "vitest";

import { TimeRangeInvalidError } from "../src/errors.js";
import { resolveInstant } from "../src/time.js";

const now = new Date("2026-12-21T12:00:00.000Z");

describe("resolveInstant", () => {
  // The api only accepts RFC 3339, while an agent reliably produces "-2h".
  it("turns a relative offset into an absolute instant", () => {
    expect(resolveInstant("-2h", now)).toBe("2026-12-21T10:00:00.000Z");
    expect(resolveInstant("-30m", now)).toBe("2026-12-21T11:30:00.000Z");
    expect(resolveInstant("-7d", now)).toBe("2026-12-14T12:00:00.000Z");
  });

  it("passes an absolute instant through", () => {
    expect(resolveInstant("2026-12-01T08:30:00Z", now)).toBe("2026-12-01T08:30:00.000Z");
  });

  it("rejects a value the api would silently ignore", () => {
    expect(() => resolveInstant("last tuesday", now)).toThrow(TimeRangeInvalidError);
  });
});
