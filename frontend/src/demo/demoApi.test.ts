import { describe, expect, it } from 'vitest';
import { createDemoApi, demoStatusPage } from './demoApi';

// /status/demo is where a demo visitor lands from Status page > Open. It has to
// agree with the rest of the demo, or the vitrine contradicts itself.
describe('demoStatusPage', () => {
  it('publishes exactly the checks the settings view marks public', async () => {
    const checks = (await createDemoApi().statusPage.list()).data;
    const published = checks.filter((c) => c.public).map((c) => c.name).sort();

    expect(demoStatusPage().components.map((c) => c.name)).toEqual(published);
  });

  it('keeps a slow day green but still lists its latency incident', () => {
    // API health crossed its warning threshold yesterday and never failed: the
    // backend paints warnings green, and the incident is what tells the story.
    const page = demoStatusPage();
    const api = page.components.find((c) => c.name === 'API health')!;

    expect(api.days.every((d) => d.status === 'operational')).toBe(true);
    expect(api.uptime).toBe(100);
    expect(page.incidents).toContainEqual(
      expect.objectContaining({ component: 'API health', kind: 'degraded', severity: 'warning' }),
    );
  });

  it('covers the Pro window, ending today', () => {
    const page = demoStatusPage();
    const today = new Date().toISOString().slice(0, 10);

    for (const component of page.components) {
      expect(component.days).toHaveLength(page.window_days);
      expect(component.days[component.days.length - 1].date).toBe(today);
    }
  });
});
