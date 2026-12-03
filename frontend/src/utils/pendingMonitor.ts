/** Validates the ?monitor= value carried from /is-it-down: an http(s) URL with a dotted host, or null. */
export function pendingMonitorFrom(value: string | null): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    return (url.protocol === 'http:' || url.protocol === 'https:') && url.hostname.includes('.') ? url.toString() : null;
  } catch {
    return null;
  }
}

