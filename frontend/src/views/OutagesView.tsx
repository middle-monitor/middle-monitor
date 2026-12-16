import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { HiCheckCircle, HiExclamationCircle, HiEnvelope } from 'react-icons/hi2';
import { outagesApi, type OutageError, type PublicOutages, type PublicOutageService } from '../api';
import { SiteHeader } from '../components/SiteHeader';
import { useDocumentMeta } from '../seo/useDocumentMeta';
import { errorsDuring, measuredFailures, titlesDuring, toSegments, type MeasuredFailure, type Segment, type Span } from '../utils/outageTimeline';
import './OutagesView.css';

// Same order as outages_targets.yaml: the services people check first come first.
const CATEGORY_ORDER = ['code', 'cloud', 'ai', 'payments', 'collaboration', 'devtools'];
const REFRESH_MS = 60_000;
// The api serves its last snapshot when a refresh fails: past this age, say so.
const STALE_AFTER_MS = 5 * 60_000;
const MAX_FAILURES = 30;

export default function OutagesView() {
  const { t } = useTranslation();
  useDocumentMeta('outages');
  const [data, setData] = useState<PublicOutages | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let alive = true;
    const load = () =>
      outagesApi
        .status()
        .then((res) => {
          if (!alive) return;
          setData(res.data);
          setFailed(false);
        })
        .catch(() => alive && setFailed(true));
    load();
    const timer = window.setInterval(load, REFRESH_MS);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, []);

  const board = useMemo(() => (data ? buildBoard(data) : null), [data]);

  return (
    <div className='outages-page'>
      <SiteHeader active='outages' />
      <main className='outages-main'>
        <section className='outages-hero'>
          <h1 className='outages-title'>{t('outages.title')}</h1>
          <p className='outages-lead'>{t('outages.lead')}</p>
          {board && <NowSummary rows={board.rows} />}
        </section>

        {!board && (
          <p className='outages-status-line' role='status'>
            {failed ? t('outages.load_error') : t('outages.loading')}
          </p>
        )}
        {board && data && <Board board={board} data={data} failed={failed} />}

        <section className='outages-signup-section'>
          <h2>{t('outages.signup_title')}</h2>
          <OutagesSignup />
        </section>

        <section className='outages-details'>
          <div>
            <h2>{t('outages.measure_title')}</h2>
            <p>{t('outages.measure_body')}</p>
            <p className='outages-examples'>{t('outages.measure_examples')}</p>
          </div>
          <div>
            <h2>{t('outages.decide_title')}</h2>
            <ul className='outages-rules'>
              <li>{t('outages.decide_run')}</li>
              <li>{t('outages.decide_component')}</li>
              <li>{t('outages.decide_sites')}</li>
              <li>{t('outages.decide_unknown')}</li>
            </ul>
          </div>
        </section>

        <p className='outages-credit'>
          {t('outages.credit_prefix')} <a href='/'>Middle Monitor</a>
          {t('outages.credit_suffix')}
        </p>
      </main>
    </div>
  );
}

export interface BoardRow {
  service: PublicOutageService;
  measured: Segment[];
  official: Segment[] | null;
  now: { measured: Segment['kind']; official: Segment['kind'] | null };
}

interface BoardData {
  since: number;
  until: number;
  rows: BoardRow[];
  failures: MeasuredFailure[];
}

export function buildBoard(data: PublicOutages): BoardData {
  const since = Date.parse(data.since);
  const until = Date.parse(data.generated_at);
  const gaps: Span[] = data.gaps.map((g) => ({ from: Date.parse(g.from), to: Date.parse(g.to) }));
  const rows = data.services.map((service) => {
    const measured = toSegments(service.measured, since, until, gaps);
    const official = service.has_official_page ? toSegments(service.official, since, until, gaps) : null;
    const last = (segs: Segment[]) => segs[segs.length - 1]?.kind ?? 'unknown';
    return { service, measured, official, now: { measured: last(measured), official: official && last(official) } };
  });
  const failures = rows
    .flatMap((r) => measuredFailures(r.service, r.measured, r.official, until))
    .sort((a, b) => b.from - a.from)
    .slice(0, MAX_FAILURES);
  return { since, until, rows, failures };
}

function NowSummary({ rows }: { rows: BoardRow[] }) {
  const { t } = useTranslation();
  const failing = rows.filter((r) => r.now.measured === 'down').length;
  const declared = rows.filter((r) => r.now.official === 'declared').length;
  return (
    <p className='outages-now'>
      {t('outages.now_failing', { count: failing, total: rows.length })}{' '}
      {t('outages.now_declared', { count: declared })}
    </p>
  );
}

export function useTimeFormat() {
  const { i18n } = useTranslation();
  return useMemo(() => {
    const fmt = new Intl.DateTimeFormat(i18n.language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
    const zone =
      new Intl.DateTimeFormat(i18n.language, { timeZoneName: 'short' })
        .formatToParts(new Date())
        .find((p) => p.type === 'timeZoneName')?.value ?? '';
    return { time: (ms: number) => fmt.format(ms), zone };
  }, [i18n.language]);
}

function Board({ board, data, failed }: { board: BoardData; data: PublicOutages; failed: boolean }) {
  const { t } = useTranslation();
  const { time, zone } = useTimeFormat();
  const groups = CATEGORY_ORDER.map((c) => [c, board.rows.filter((r) => r.service.category === c)] as const);
  const others = board.rows.filter((r) => !CATEGORY_ORDER.includes(r.service.category));
  if (others.length) groups.push(['other', others] as const);
  // A failed refresh keeps the last board on screen: it must not pass for live.
  const stale = failed || Date.now() - board.until > STALE_AFTER_MS;

  return (
    <>
      {stale && (
        <p className='outages-status-line' role='status'>
          {t('outages.stale', { time: time(Date.parse(data.generated_at)) })}
        </p>
      )}
      <section className='outages-failures'>
        <h2>{t('outages.failures_title')}</h2>
        {board.failures.length === 0 ? (
          <p className='outages-status-line'>{t('outages.failures_empty')}</p>
        ) : (
          <ol>
            {board.failures.map((f) => (
              <FailureItem key={`${f.slug}-${f.from}`} failure={f} time={time} />
            ))}
          </ol>
        )}
        <p className='outages-timezone'>{t('outages.timezone', { zone })}</p>
      </section>
      <section className='outages-board'>
        <ul className='outages-legend'>
          <li><span className='outages-swatch outages-seg-up' />{t('outages.legend_up')}</li>
          <li><span className='outages-swatch outages-seg-down' />{t('outages.legend_down')}</li>
          <li><span className='outages-swatch outages-seg-declared' />{t('outages.legend_declared')}</li>
          <li><span className='outages-swatch outages-seg-unknown' />{t('outages.legend_unknown')}</li>
          <li><span className='outages-swatch outages-seg-none' />{t('outages.legend_no_page')}</li>
        </ul>
        {groups
          .filter(([, rows]) => rows.length > 0)
          .map(([category, rows]) => (
            <div key={category} className='outages-group'>
              <div className='outages-group-head'>
                <h2>{t(`outages.category.${category}`)}</h2>
                <span className='outages-window' aria-hidden='true'>
                  <span>{t('outages.window_start')}</span>
                  <span>{t('outages.window_end')}</span>
                </span>
              </div>
              {rows.map((row) => (
                <ServiceRow key={row.service.slug} row={row} since={board.since} until={board.until} time={time} />
              ))}
            </div>
          ))}
      </section>

    </>
  );
}

const MEASURED_LABEL = { up: 'measured_up', down: 'measured_down', declared: 'measured_unknown', unknown: 'measured_unknown' };
const OFFICIAL_LABEL = { up: 'official_up', down: 'official_unknown', declared: 'official_declared', unknown: 'official_unknown' };

export function ServiceRow({ row, since, until, time }: { row: BoardRow; since: number; until: number; time: (ms: number) => string }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const measuredNow = t(`outages.${MEASURED_LABEL[row.now.measured]}`);
  const officialNow = row.now.official ? t(`outages.${OFFICIAL_LABEL[row.now.official]}`) : t('outages.official_none');
  return (
    <div className='outages-row'>
      <Link to={`/is-it-down/${row.service.slug}`} className='outages-row-name'>
        {row.service.name}
      </Link>
      <div className='outages-row-now'>
        <span className={`outages-now-measured outages-now-${row.now.measured}`}>{measuredNow}</span>
        <span className={`outages-now-official outages-now-${row.now.official ?? 'none'}`}>{officialNow}</span>
      </div>
      <div
        className='outages-row-tracks'
        role='img'
        aria-label={t('outages.row_label', { name: row.service.name, measured: measuredNow, official: officialNow })}>
        <Track
          segments={row.measured}
          since={since}
          until={until}
          time={time}
          label={t('outages.track_measured')}
          detailOf={(s) => (s.kind === 'down' ? errorText(errorsDuring(row.service.measured, s.from, s.to)) : '')}
        />
        {row.official ? (
          <Track
            segments={row.official}
            since={since}
            until={until}
            time={time}
            label={t('outages.track_official')}
            detailOf={(s) => (s.kind === 'declared' ? titlesDuring(row.service.official, s.from, s.to).join('; ') : '')}
          />
        ) : (
          <div className='outages-track-bar outages-seg-none' title={t('outages.legend_no_page')} />
        )}
      </div>
    </div>
  );
}

function useErrorText() {
  const { t } = useTranslation();
  return (errors: OutageError[]) =>
    errors
      .map((e) => t('outages.error_checks', { count: e.count, reason: t(`outages.error_reason.${e.reason}`, { status: e.status }) }))
      .join(', ');
}

function Track(props: {
  segments: Segment[];
  since: number;
  until: number;
  time: (ms: number) => string;
  label: string;
  detailOf?: (s: Segment) => string;
}) {
  const { segments, since, until, time, label, detailOf } = props;
  const span = until - since;
  const titleOf = (s: Segment) => {
    const detail = detailOf ? detailOf(s) : '';
    return `${label}: ${time(s.from)} - ${time(s.to)}${detail ? `\n${detail}` : ''}`;
  };
  return (
    <div className='outages-track-bar'>
      {segments
        .filter((s) => s.kind !== 'up')
        .map((s) => (
          <span
            key={s.from}
            className={`outages-seg outages-seg-${s.kind}`}
            style={{ left: `${((s.from - since) / span) * 100}%`, width: `${((s.to - s.from) / span) * 100}%` }}
            title={titleOf(s)}
          />
        ))}
    </div>
  );
}

export function FailureItem({ failure, time }: { failure: MeasuredFailure; time: (ms: number) => string }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const minutes = Math.max(1, Math.round((failure.to - failure.from) / 60_000));
  const when = failure.ongoing
    ? t('outages.failure_ongoing', { from: time(failure.from) })
    : t('outages.failure_span', { from: time(failure.from), to: time(failure.to) });
  const official = failure.official;
  const officialText =
    official.kind === 'declared'
      ? official.before
        ? t('outages.failure_declared_before')
        : t('outages.failure_declared', { time: time(official.at) })
      : t(`outages.failure_${official.kind}`);
  return (
    <li className='outages-failure'>
      <span className='outages-failure-name'>{failure.name}</span>
      <span className='outages-failure-when'>
        {when} <span className='outages-failure-minutes'>{t('outages.failure_minutes', { count: minutes })}</span>
        {failure.errors.length > 0 && <span className='outages-failure-errors'>{errorText(failure.errors)}</span>}
      </span>
      <span className={`outages-failure-official outages-failure-${official.kind}`}>
        {officialText}
        {failure.incidents.length > 0 && (
          <span className='outages-failure-incident'>
            {t('outages.failure_incident_title', { title: failure.incidents.join('; ') })}
          </span>
        )}
      </span>
    </li>
  );
}

type Notice = { tone: 'ok' | 'error' | 'progress'; text: string } | null;
type PendingLink = { kind: 'confirm' | 'unsubscribe'; token: string } | null;

// Email links land here with ?confirm= or ?unsubscribe=. Nothing runs until the
// visitor clicks: mail scanners open links, and must neither confirm on the
// owner's behalf nor unsubscribe them for good. The token leaves the address
// bar at once so a refresh or a shared URL cannot replay it.
function usePendingLink(): [PendingLink, () => void] {
  const [params, setParams] = useSearchParams();
  const [link, setLink] = useState<PendingLink>(null);
  const read = useRef(false);

  useEffect(() => {
    if (read.current) return;
    read.current = true;
    const confirm = params.get('confirm');
    const unsubscribe = params.get('unsubscribe');
    if (!confirm && !unsubscribe) return;
    setLink(confirm ? { kind: 'confirm', token: confirm } : { kind: 'unsubscribe', token: unsubscribe as string });
    setParams({}, { replace: true });
  }, [params, setParams]);

  return [link, () => setLink(null)];
}

function OutagesSignup() {
  const { t } = useTranslation();
  const [email, setEmail] = useState('');
  const [sending, setSending] = useState(false);
  const [notice, setNotice] = useState<Notice>(null);
  const [link, clearLink] = usePendingLink();

  const runLink = async () => {
    if (!link) return;
    const confirm = link.kind === 'confirm';
    clearLink();
    setNotice({ tone: 'progress', text: t(confirm ? 'outages.confirming' : 'outages.unsubscribing') });
    try {
      await (confirm ? outagesApi.confirm(link.token) : outagesApi.unsubscribe(link.token));
      setNotice({ tone: 'ok', text: t(confirm ? 'outages.confirmed' : 'outages.unsubscribed') });
    } catch {
      setNotice({ tone: 'error', text: t('outages.link_invalid') });
    }
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSending(true);
    try {
      await outagesApi.subscribe(email);
      setNotice({ tone: 'ok', text: t('outages.pending', { email }) });
      setEmail('');
    } catch (err: any) {
      setNotice({ tone: 'error', text: t(err.response?.status === 400 ? 'outages.email_invalid' : 'outages.error_generic') });
    } finally {
      setSending(false);
    }
  };

  if (link) {
    const confirm = link.kind === 'confirm';
    return (
      <div className='outages-signup outages-link-action'>
        <p>{t(confirm ? 'outages.confirm_prompt' : 'outages.unsubscribe_prompt')}</p>
        <button type='button' onClick={runLink} className={confirm ? 'outages-button-primary' : 'outages-button-quiet'}>
          {t(confirm ? 'outages.confirm_button' : 'outages.unsubscribe_button')}
        </button>
      </div>
    );
  }

  const NoticeIcon = notice?.tone === 'error' ? HiExclamationCircle : notice?.tone === 'ok' ? HiCheckCircle : HiEnvelope;

  return (
    <div className='outages-signup'>
      <form className='outages-form' onSubmit={submit}>
        <label htmlFor='outages-email' className='outages-sr'>
          {t('outages.email_label')}
        </label>
        <input
          id='outages-email'
          type='email'
          autoComplete='email'
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder={t('outages.email_placeholder')}
        />
        <button type='submit' disabled={sending} className='plausible-event-name=Outages+Signup'>
          {sending ? t('outages.submitting') : t('outages.submit')}
        </button>
      </form>
      {notice ? (
        <p className={`outages-notice outages-notice-${notice.tone}`} role='status'>
          <NoticeIcon aria-hidden='true' />
          <span>{notice.text}</span>
        </p>
      ) : (
        <p className='outages-hint'>{t('outages.form_hint')}</p>
      )}
    </div>
  );
}
