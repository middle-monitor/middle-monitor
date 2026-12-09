import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import {
  HiFire,
  HiArrowRight,
  HiLink,
  HiArrowDownTray,
  HiCheckCircle,
  HiExclamationCircle,
  HiEnvelope,
} from 'react-icons/hi2';
import { roastApi, type Roast, type RoastScorePart } from '../api';
import { SiteHeader } from '../components/SiteHeader';
import { useDocumentMeta } from '../seo/useDocumentMeta';
import { renderRoastCard } from '../utils/roastCard';
import './RoastView.css';

const hostOf = (url: string) => {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
};

const scoreTone = (score: number) => (score >= 80 ? 'good' : score >= 50 ? 'meh' : 'bad');

export default function RoastView() {
  const { t } = useTranslation();
  useDocumentMeta('roast');
  const { id } = useParams();
  const navigate = useNavigate();
  const [input, setInput] = useState('');
  const [polite, setPolite] = useState(false);
  const [roast, setRoast] = useState<Roast | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  // A shared link (/roast/:id) opens that roast; the weekly one is written on first read.
  useEffect(() => {
    if (!id || roast?.id === id) return;
    setBusy(true);
    setError('');
    roastApi
      .get(id)
      .then((res) => setRoast(res.data))
      .catch(() => setError(t('roast.error_not_found')))
      .finally(() => setBusy(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  const run = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!input.trim()) return;
    setBusy(true);
    setError('');
    try {
      const res = await roastApi.create(input.trim(), polite);
      setRoast(res.data);
      navigate(`/roast/${res.data.id}`, { replace: false });
    } catch (err: any) {
      const status = err.response?.status;
      setError(t(status === 429 ? 'roast.error_busy' : status === 400 ? 'roast.error_invalid' : 'roast.error_generic'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className='roast-page'>
      <SiteHeader active='home' />
      <main className='roast-main'>
        <p className='roast-eyebrow'>
          <HiFire aria-hidden='true' /> {t('roast.eyebrow')}
        </p>
        <h1 className='roast-title'>{t('roast.title')}</h1>
        <p className='roast-lead'>{t('roast.lead')}</p>

        <PendingLinkAction />

        <form className='roast-form' onSubmit={run}>
          <label htmlFor='roast-url' className='roast-sr'>
            {t('roast.label')}
          </label>
          <input
            id='roast-url'
            type='text'
            inputMode='url'
            autoComplete='url'
            spellCheck={false}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={t('roast.placeholder')}
            required
          />
          <button type='submit' disabled={busy} className='plausible-event-name=Roast+Create'>
            {busy ? t('roast.roasting') : t('roast.submit')}
          </button>
        </form>
        <label className='roast-polite'>
          <input type='checkbox' checked={polite} onChange={(e) => setPolite(e.target.checked)} />
          <span>{t('roast.polite')}</span>
          <span className='roast-muted'>{t('roast.polite_hint')}</span>
        </label>

        {error && (
          <p className='roast-error' role='alert'>
            {error}
          </p>
        )}
        {roast && !busy && <RoastResult roast={roast} />}
      </main>
    </div>
  );
}

function RoastResult({ roast }: { roast: Roast }) {
  const { t } = useTranslation();
  const host = hostOf(roast.url);
  const tone = scoreTone(roast.score);

  return (
    <section className='roast-result' aria-live='polite'>
      <div className='roast-card'>
        <div className='roast-card-head'>
          <div>
            <p className='roast-kind'>{t(roast.kind === 'week' ? 'roast.kind_week' : 'roast.kind_instant')}</p>
            <h2 className='roast-host'>{host}</h2>
          </div>
          <div className={`roast-score roast-score-${tone}`} style={{ '--roast-pct': `${roast.score}%` } as React.CSSProperties}>
            <span className='roast-score-value'>{roast.score}</span>
            <span className='roast-score-max'>/ 100</span>
          </div>
        </div>
        <blockquote className='roast-text'>{roast.roast}</blockquote>
      </div>

      {/* The 7-day watch is the conversion: keep it above the fold, before share and grid. */}
      {roast.kind === 'instant' && <WatchForm roast={roast} host={host} />}

      <ShareBar roast={roast} host={host} />

      <details className='roast-grid' open>
        <summary>{t('roast.grid_title')}</summary>
        <ul>
          {roast.parts.map((p) => (
            <li key={p.key}>
              <span>{t(`roast.part_${p.key}`)}</span>
              <span className='roast-muted'>{partValue(p, roast, t)}</span>
              <span className={`roast-points${p.points === p.max ? ' roast-points-full' : ''}`}>
                {p.points}/{p.max}
              </span>
            </li>
          ))}
        </ul>
        <p className='roast-muted roast-note'>{t('roast.score_note')}</p>
      </details>

      <div className='roast-cta'>
        <div>
          <h2>{t('roast.cta_title', { host })}</h2>
          <p>{t('roast.cta_body')}</p>
        </div>
        <Link
          to={`/get-started?monitor=${encodeURIComponent(roast.url)}`}
          className='roast-cta-button plausible-event-name=Roast+Monitor'>
          {t('roast.cta_button')} <HiArrowRight aria-hidden='true' />
        </Link>
      </div>
    </section>
  );
}

// The measured value behind each line of the grid, so a lost point is explained.
function partValue(p: RoastScorePart, roast: Roast, t: TFunction): string {
  const f = roast.facts;
  const w = roast.week;
  // Without an answer there is nothing to read: say so rather than "missing".
  if (f && !f.up && p.key !== 'up' && p.key !== 'ipv6') return t('roast.value_unmeasured');
  switch (p.key) {
    case 'up':
      return f?.status_code ? `HTTP ${f.status_code}` : f?.failure ? t(`roast.failure_${f.failure}`) : '';
    case 'response_time':
      return f?.up ? `${f.response_ms} ms` : '';
    case 'tls':
      return f?.tls ? t('roast.value_tls', { days: f.tls.days_left }) : t('roast.value_none');
    case 'security_headers': {
      const h = f?.headers;
      if (!h) return '';
      const missing = [!h.hsts && 'HSTS', !h.csp && 'CSP', !h.frame_protection && 'frame', !h.nosniff && 'nosniff', !h.referrer_policy && 'referrer'].filter(Boolean);
      return missing.length ? t('roast.value_missing', { list: missing.join(', ') }) : t('roast.value_all');
    }
    case 'status_page':
      return f?.status_page ? hostOf(f.status_page) : t('roast.value_none');
    case 'http2':
      return f?.protocol ?? '';
    case 'https_redirect':
    case 'ipv6':
    case 'compression': {
      const ok = p.key === 'https_redirect' ? f?.https_redirect : p.key === 'ipv6' ? f?.ipv6 : f?.compressed;
      return t(ok ? 'roast.value_yes' : 'roast.value_no');
    }
    case 'uptime':
      return w ? t('roast.value_uptime', { pct: w.uptime_pct.toFixed(2), samples: w.samples }) : '';
    case 'p95_latency':
      return w && w.samples > w.failures ? `${w.p95_ms} ms` : '';
    case 'incidents':
      return w ? t('roast.value_incidents', { count: w.incidents, minutes: w.longest_incident_min }) : '';
  }
  return '';
}

function ShareBar({ roast, host }: { roast: Roast; host: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const url = `${window.location.origin}/roast/${roast.id}`;
  const text = t(roast.kind === 'week' ? 'roast.share_text_week' : 'roast.share_text', { score: roast.score, host });

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };

  const download = async () => {
    const blob = await renderRoastCard(roast, host, t('roast.title'));
    if (!blob) return;
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `uptime-roast-${host}.png`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  return (
    <div className='roast-share'>
      <span className='roast-muted'>{t('roast.share_title')}</span>
      <button type='button' onClick={copy} className='plausible-event-name=Roast+Share+Link'>
        {copied ? <HiCheckCircle aria-hidden='true' /> : <HiLink aria-hidden='true' />}
        {t(copied ? 'roast.share_copied' : 'roast.share_copy')}
      </button>
      <a
        href={`https://twitter.com/intent/tweet?text=${encodeURIComponent(text)}&url=${encodeURIComponent(url)}`}
        target='_blank'
        rel='noopener noreferrer'
        className='plausible-event-name=Roast+Share+X'>
        {t('roast.share_x')}
      </a>
      <a
        href={`https://www.linkedin.com/sharing/share-offsite/?url=${encodeURIComponent(url)}`}
        target='_blank'
        rel='noopener noreferrer'
        className='plausible-event-name=Roast+Share+LinkedIn'>
        {t('roast.share_linkedin')}
      </a>
      <button type='button' onClick={download} className='plausible-event-name=Roast+Share+Image'>
        <HiArrowDownTray aria-hidden='true' /> {t('roast.share_download')}
      </button>
    </div>
  );
}

type Notice = { tone: 'ok' | 'error' | 'progress'; text: string } | null;

function NoticeLine({ notice }: { notice: NonNullable<Notice> }) {
  const Icon = notice.tone === 'error' ? HiExclamationCircle : notice.tone === 'ok' ? HiCheckCircle : HiEnvelope;
  return (
    <p className={`roast-notice roast-notice-${notice.tone}`} role='status'>
      <Icon aria-hidden='true' />
      <span>{notice.text}</span>
    </p>
  );
}

function WatchForm({ roast, host }: { roast: Roast; host: string }) {
  const { t } = useTranslation();
  const [email, setEmail] = useState('');
  const [sending, setSending] = useState(false);
  const [notice, setNotice] = useState<Notice>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSending(true);
    try {
      await roastApi.watch(roast.id, email);
      setNotice({ tone: 'ok', text: t('roast.watch_pending', { email }) });
      setEmail('');
    } catch (err: any) {
      const status = err.response?.status;
      setNotice({
        tone: 'error',
        text: t(status === 400 ? 'roast.email_invalid' : status === 503 ? 'roast.watch_full' : 'roast.error_generic'),
      });
    } finally {
      setSending(false);
    }
  };

  return (
    <div className='roast-watch'>
      <h2>{t('roast.watch_title')}</h2>
      <p>{t('roast.watch_body', { host })}</p>
      <form className='roast-form roast-form-small' onSubmit={submit}>
        <label htmlFor='roast-email' className='roast-sr'>
          {t('roast.email_label')}
        </label>
        <input
          id='roast-email'
          type='email'
          autoComplete='email'
          required
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          placeholder={t('roast.email_placeholder')}
        />
        <button type='submit' disabled={sending} className='plausible-event-name=Roast+Watch'>
          {sending ? t('roast.watch_sending') : t('roast.watch_submit')}
        </button>
      </form>
      {notice && <NoticeLine notice={notice} />}
    </div>
  );
}

type PendingLink = { kind: 'confirm' | 'unsubscribe'; token: string } | null;

// Email links land with ?confirm= or ?unsubscribe=. Nothing runs until the
// visitor clicks: mail scanners open links and must not act for the owner.
// The token leaves the address bar at once so a refresh cannot replay it.
function PendingLinkAction() {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const [link, setLink] = useState<PendingLink>(null);
  const [notice, setNotice] = useState<Notice>(null);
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

  const runLink = async () => {
    if (!link) return;
    const confirm = link.kind === 'confirm';
    setLink(null);
    setNotice({ tone: 'progress', text: t(confirm ? 'roast.confirming' : 'roast.unsubscribing') });
    try {
      await (confirm ? roastApi.confirm(link.token) : roastApi.unsubscribe(link.token));
      setNotice({ tone: 'ok', text: t(confirm ? 'roast.confirmed' : 'roast.unsubscribed') });
    } catch {
      setNotice({ tone: 'error', text: t('roast.link_invalid') });
    }
  };

  if (link) {
    const confirm = link.kind === 'confirm';
    return (
      <div className='roast-link-action'>
        <p>{t(confirm ? 'roast.confirm_prompt' : 'roast.unsubscribe_prompt')}</p>
        <button type='button' onClick={runLink} className={confirm ? 'roast-button-primary' : 'roast-button-quiet'}>
          {t(confirm ? 'roast.confirm_button' : 'roast.unsubscribe_button')}
        </button>
      </div>
    );
  }
  return notice ? <NoticeLine notice={notice} /> : null;
}
