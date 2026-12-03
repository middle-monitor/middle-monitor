import { describe, expect, it } from 'vitest';
import { pendingMonitorFrom } from './pendingMonitor';

// The ?monitor= value comes from a link anyone can craft: only a public
// http(s) site may become the new account's first check.
describe('pendingMonitorFrom', () => {
  it('keeps an http(s) URL from the checker', () => {
    expect(pendingMonitorFrom('https://example.com/health')).toBe('https://example.com/health');
  });

  it('refuses anything that is not a website', () => {
    for (const value of [null, '', 'example.com', 'javascript:alert(1)', 'ftp://example.com', 'http://localhost']) {
      expect(pendingMonitorFrom(value)).toBeNull();
    }
  });
});
