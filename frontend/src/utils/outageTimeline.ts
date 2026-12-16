import type { OutageChange, OutageError, PublicOutageService } from '../api';

// One vocabulary for both tracks: measured up/outage and official operational/incident.
export type SegmentKind = 'up' | 'down' | 'declared' | 'unknown';

export interface Segment {
  from: number;
  to: number;
  kind: SegmentKind;
}

export interface Span {
  from: number;
  to: number;
}

const KINDS: Record<string, SegmentKind> = {
  up: 'up',
  outage: 'down',
  operational: 'up',
  incident: 'declared',
};

// A state we do not know how to draw is unknown, never green.
const kindOf = (state: string): SegmentKind => KINDS[state] ?? 'unknown';

function append(out: Segment[], from: number, to: number, kind: SegmentKind) {
  if (to <= from) return;
  const last = out[out.length - 1];
  if (last && last.kind === kind && last.to === from) {
    last.to = to;
  } else {
    out.push({ from, to, kind });
  }
}

/** Turns a list of changes into contiguous segments over [since, until], with tracker gaps drawn unknown. */
export function toSegments(changes: OutageChange[], since: number, until: number, gaps: Span[]): Segment[] {
  const raw: Segment[] = [];
  // Before the first known change nothing was recorded.
  let kind: SegmentKind = 'unknown';
  let cursor = since;
  for (const change of changes) {
    const at = Date.parse(change.at);
    if (at <= since) {
      kind = kindOf(change.state);
      continue;
    }
    if (at >= until) break;
    append(raw, cursor, at, kind);
    cursor = at;
    kind = kindOf(change.state);
  }
  append(raw, cursor, until, kind);

  // While the tracker was down, whatever the last state says, nothing was seen.
  const out: Segment[] = [];
  for (const seg of raw) {
    let from = seg.from;
    for (const gap of gaps) {
      if (gap.to <= from || gap.from >= seg.to) continue;
      const gapStart = Math.max(from, gap.from);
      append(out, from, gapStart, seg.kind);
      from = Math.max(from, Math.min(seg.to, gap.to));
      append(out, gapStart, from, 'unknown');
    }
    append(out, from, seg.to, seg.kind);
  }
  return out;
}

// What the status page showed while we measured failures.
export type OfficialReading =
  | { kind: 'declared'; at: number; before: boolean }
  | { kind: 'silent' }
  | { kind: 'unread' }
  | { kind: 'no_page' };

export interface MeasuredFailure {
  slug: string;
  name: string;
  from: number;
  to: number;
  ongoing: boolean;
  official: OfficialReading;
  errors: OutageError[];
  incidents: string[];
}

/** Sums the errors of the measured outages overlapping [from, to), most frequent first. */
export function errorsDuring(changes: OutageChange[], from: number, to: number): OutageError[] {
  const out: OutageError[] = [];
  changes.forEach((change, i) => {
    if (change.state !== 'outage' || !change.errors) return;
    const start = Date.parse(change.at);
    const end = i + 1 < changes.length ? Date.parse(changes[i + 1].at) : Infinity;
    if (start >= to || end <= from) return;
    for (const e of change.errors) {
      const same = out.find((o) => o.reason === e.reason && o.status === e.status);
      if (same) same.count += e.count;
      else out.push({ ...e });
    }
  });
  return out.sort((a, b) => b.count - a.count);
}

/** Names the official incidents overlapping [from, to), as the status page titled them. */
export function titlesDuring(changes: OutageChange[], from: number, to: number): string[] {
  const out: string[] = [];
  changes.forEach((change, i) => {
    if (change.state !== 'incident' || !change.title) return;
    const start = Date.parse(change.at);
    const end = i + 1 < changes.length ? Date.parse(changes[i + 1].at) : Infinity;
    if (start < to && end > from && !out.includes(change.title)) out.push(change.title);
  });
  return out;
}

function officialDuring(official: Segment[] | null, from: number, to: number): OfficialReading {
  if (!official) return { kind: 'no_page' };
  const overlapping = official.filter((s) => s.from < to && s.to > from);
  const declared = overlapping.find((s) => s.kind === 'declared');
  if (declared) return { kind: 'declared', at: Math.max(declared.from, from), before: declared.from <= from };
  // Only a page we actually read can be said to show no incident.
  return overlapping.some((s) => s.kind === 'up') ? { kind: 'silent' } : { kind: 'unread' };
}

/** Lists every measured failure in the window, newest first, with the official side over the same minutes. */
export function measuredFailures(
  service: PublicOutageService,
  measured: Segment[],
  official: Segment[] | null,
  until: number,
): MeasuredFailure[] {
  return measured
    .filter((s) => s.kind === 'down')
    .map((s) => ({
      slug: service.slug,
      name: service.name,
      from: s.from,
      to: s.to,
      ongoing: s.to >= until,
      official: officialDuring(official, s.from, s.to),
      errors: errorsDuring(service.measured, s.from, s.to),
      incidents: titlesDuring(service.official, s.from, s.to),
    }))
    .reverse();
}
