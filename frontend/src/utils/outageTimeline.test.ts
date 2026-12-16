import { describe, expect, it } from 'vitest';
import type { PublicOutageService } from '../api';
import { errorsDuring, measuredFailures, titlesDuring, toSegments } from './outageTimeline';

// Minutes from a fixed origin keep the cases readable.
const T0 = Date.parse('2026-12-10T00:00:00Z');
const at = (min: number) => T0 + min * 60_000;
const iso = (min: number) => new Date(at(min)).toISOString();

const service: PublicOutageService = {
  slug: 'github',
  name: 'GitHub',
  category: 'code',
  has_official_page: true,
  measured: [],
  official: [],
};

describe('toSegments', () => {
  it('opens with the last state before the window and drops older changes', () => {
    const segs = toSegments(
      [
        { at: iso(-500), state: 'outage' },
        { at: iso(-100), state: 'up' },
        { at: iso(30), state: 'outage' },
      ],
      at(0),
      at(60),
      [],
    );
    expect(segs).toEqual([
      { from: at(0), to: at(30), kind: 'up' },
      { from: at(30), to: at(60), kind: 'down' },
    ]);
  });

  // A green bar must mean we measured the service up, never that nothing was recorded.
  it('draws the time before any recorded change as unknown', () => {
    const segs = toSegments([{ at: iso(20), state: 'up' }], at(0), at(60), []);
    expect(segs[0]).toEqual({ from: at(0), to: at(20), kind: 'unknown' });
  });

  it('draws tracker gaps as unknown whatever the last state says', () => {
    const segs = toSegments([{ at: iso(-10), state: 'up' }], at(0), at(60), [
      { from: at(10), to: at(20) },
      { from: at(50), to: at(90) },
    ]);
    expect(segs).toEqual([
      { from: at(0), to: at(10), kind: 'up' },
      { from: at(10), to: at(20), kind: 'unknown' },
      { from: at(20), to: at(50), kind: 'up' },
      { from: at(50), to: at(60), kind: 'unknown' },
    ]);
  });

  // A recorded gap and the open one can overlap: the bar must not draw twice.
  it('merges overlapping gaps into one unknown stretch', () => {
    const segs = toSegments([{ at: iso(-10), state: 'up' }], at(0), at(60), [
      { from: at(10), to: at(30) },
      { from: at(20), to: at(40) },
    ]);
    expect(segs).toEqual([
      { from: at(0), to: at(10), kind: 'up' },
      { from: at(10), to: at(40), kind: 'unknown' },
      { from: at(40), to: at(60), kind: 'up' },
    ]);
  });

  it('never turns a state it does not know into green', () => {
    const segs = toSegments([{ at: iso(-1), state: 'degraded' }], at(0), at(10), []);
    expect(segs).toEqual([{ from: at(0), to: at(10), kind: 'unknown' }]);
  });
});

describe('measuredFailures', () => {
  const measured = toSegments(
    [
      { at: iso(-1), state: 'up' },
      { at: iso(10), state: 'outage' },
      { at: iso(40), state: 'up' },
    ],
    at(0),
    at(60),
    [],
  );

  it('dates the declaration inside the failure', () => {
    const official = toSegments(
      [
        { at: iso(-1), state: 'operational' },
        { at: iso(25), state: 'incident' },
      ],
      at(0),
      at(60),
      [],
    );
    const [failure] = measuredFailures(service, measured, official, at(60));
    expect(failure.official).toEqual({ kind: 'declared', at: at(25), before: false });
    expect(failure.ongoing).toBe(false);
  });

  it('keeps an incident declared before the failure started', () => {
    const official = toSegments([{ at: iso(-5), state: 'incident' }], at(0), at(60), []);
    const [failure] = measuredFailures(service, measured, official, at(60));
    expect(failure.official).toEqual({ kind: 'declared', at: at(10), before: true });
  });

  it('says silent only when the page was read as operational', () => {
    const read = toSegments([{ at: iso(-1), state: 'operational' }], at(0), at(60), []);
    const unread = toSegments([{ at: iso(-1), state: 'unknown' }], at(0), at(60), []);
    expect(measuredFailures(service, measured, read, at(60))[0].official).toEqual({ kind: 'silent' });
    expect(measuredFailures(service, measured, unread, at(60))[0].official).toEqual({ kind: 'unread' });
    expect(measuredFailures(service, measured, null, at(60))[0].official).toEqual({ kind: 'no_page' });
  });

  it('marks a failure still running at the end of the window as ongoing', () => {
    const now = toSegments([{ at: iso(50), state: 'outage' }], at(0), at(60), []);
    expect(measuredFailures(service, now, null, at(60))[0].ongoing).toBe(true);
  });
});

// The hover text explains a red stretch with what our checks got back: it must
// cover that stretch only, even when a tracker gap splits it.
describe('errorsDuring', () => {
  const changes = [
    { at: iso(0), state: 'up' },
    { at: iso(10), state: 'outage', errors: [{ reason: 'http_status', status: 503, count: 4 }] },
    { at: iso(20), state: 'up' },
    {
      at: iso(40),
      state: 'outage',
      errors: [
        { reason: 'timeout', count: 1 },
        { reason: 'http_status', status: 503, count: 2 },
      ],
    },
  ];

  it('keeps the errors of the outage the stretch belongs to', () => {
    expect(errorsDuring(changes, at(10), at(20))).toEqual([{ reason: 'http_status', status: 503, count: 4 }]);
  });

  it('gives nothing for a stretch outside any outage', () => {
    expect(errorsDuring(changes, at(25), at(35))).toEqual([]);
  });

  it('merges the same reason across outages, most frequent first', () => {
    expect(errorsDuring(changes, at(0), at(60))).toEqual([
      { reason: 'http_status', status: 503, count: 6 },
      { reason: 'timeout', count: 1 },
    ]);
  });

  it('feeds each measured failure of the list', () => {
    const measured = toSegments(changes, at(0), at(60), []);
    const failures = measuredFailures({ ...service, measured: changes }, measured, null, at(60));
    expect(failures.map((f) => f.errors)).toEqual([
      [
        { reason: 'http_status', status: 503, count: 2 },
        { reason: 'timeout', count: 1 },
      ],
      [{ reason: 'http_status', status: 503, count: 4 }],
    ]);
  });
});

// The title sits next to our measured outage: an incident the page closed
// before we saw anything fail must not be offered as the explanation.
describe('titlesDuring', () => {
  const official = [
    { at: iso(0), state: 'operational' },
    { at: iso(5), state: 'incident', title: 'Webhooks delayed' },
    { at: iso(8), state: 'operational' },
    { at: iso(12), state: 'incident', title: 'Elevated API errors' },
    { at: iso(30), state: 'unknown' },
    { at: iso(40), state: 'incident', title: 'Elevated API errors' },
  ];

  it('names only the incidents overlapping the failure', () => {
    expect(titlesDuring(official, at(10), at(20))).toEqual(['Elevated API errors']);
  });

  it('names nothing while the page showed no incident', () => {
    expect(titlesDuring(official, at(8), at(12))).toEqual([]);
  });

  it('names a reopened incident once', () => {
    expect(titlesDuring(official, at(10), at(50))).toEqual(['Elevated API errors']);
  });

  it('feeds each measured failure of the list', () => {
    const measured = [
      { at: iso(0), state: 'up' },
      { at: iso(10), state: 'outage' },
      { at: iso(20), state: 'up' },
    ];
    const segments = toSegments(measured, at(0), at(60), []);
    const failures = measuredFailures({ ...service, measured, official }, segments, null, at(60));
    expect(failures.map((f) => f.incidents)).toEqual([['Elevated API errors']]);
  });
});
