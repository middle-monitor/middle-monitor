import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { HiCheckCircle, HiExclamationCircle, HiEnvelope } from 'react-icons/hi2';
import { outagesApi } from '../api';
import { SiteHeader } from '../components/SiteHeader';
import { useDocumentMeta } from '../seo/useDocumentMeta';
import './OutagesView.css';

// The hero illustration spans 14:00 to 15:00. Minutes are offsets from 14:00.
const SPAN_MINUTES = 60;
const TICKS = ['14:00', '14:15', '14:30', '14:45', '15:00'];
const MEASURED = [
  { from: 0, to: 2, kind: 'up' },
  { from: 2, to: 49, kind: 'down' },
  { from: 49, to: 60, kind: 'up' },
] as const;
const OFFICIAL = [
  { from: 0, to: 31, kind: 'up' },
  { from: 31, to: 52, kind: 'declared' },
  { from: 52, to: 60, kind: 'up' },
] as const;
const GAP = { from: 2, to: 31 };

const pct = (minutes: number) => `${(minutes / SPAN_MINUTES) * 100}%`;

export default function OutagesView() {
  const { t } = useTranslation();
  useDocumentMeta('outages');

  return (
    <div className='outages-page'>
      <SiteHeader active='outages' />
      <main className='outages-main'>
        <section className='outages-hero'>
          <h1 className='outages-title'>{t('outages.title')}</h1>
          <p className='outages-lead'>{t('outages.lead')}</p>
          <OutageFigure />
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

function OutageFigure() {
  const { t } = useTranslation();
  const track = (name: string, segments: readonly { from: number; to: number; kind: string }[], modifier: string) => (
    <div className={`outages-track outages-track-${modifier}`}>
      <span className='outages-track-name'>{name}</span>
      <div className='outages-bar'>
        {segments.map((s) => (
          <span
            key={s.from}
            className={`outages-seg outages-seg-${s.kind}`}
            style={{ left: pct(s.from), width: pct(s.to - s.from) }}
          />
        ))}
      </div>
    </div>
  );

  return (
    <figure className='outages-figure'>
      <div role='img' aria-label={t('outages.figure_label')}>
        <div className='outages-ticks' aria-hidden='true'>
          {TICKS.map((tick, i) => (
            <span key={tick} style={{ left: pct((i * SPAN_MINUTES) / (TICKS.length - 1)) }}>
              {tick}
            </span>
          ))}
        </div>
        {track(t('outages.track_measured'), MEASURED, 'measured')}
        {track(t('outages.track_official'), OFFICIAL, 'official')}
        <div className='outages-gap-row' aria-hidden='true'>
          <div className='outages-gap' style={{ left: pct(GAP.from), width: pct(GAP.to - GAP.from) }}>
            <span>{t('outages.gap')}</span>
          </div>
        </div>
      </div>
      <figcaption>
        <ul className='outages-legend'>
          <li><span className='outages-swatch outages-seg-up' />{t('outages.legend_up')}</li>
          <li><span className='outages-swatch outages-seg-down' />{t('outages.legend_down')}</li>
          <li><span className='outages-swatch outages-seg-declared' />{t('outages.legend_declared')}</li>
        </ul>
        <span className='outages-caption'>{t('outages.figure_caption')}</span>
      </figcaption>
    </figure>
  );
}

type Notice = { tone: 'ok' | 'error' | 'progress'; text: string } | null;

// Email links land here with ?confirm= or ?unsubscribe=; the token is dropped
// from the address bar once used so a refresh or a shared URL does not replay it.
function useLinkAction(setNotice: (n: Notice) => void) {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const handled = useRef(false);

  useEffect(() => {
    const confirm = params.get('confirm');
    const unsubscribe = params.get('unsubscribe');
    if (handled.current || (!confirm && !unsubscribe)) return;
    handled.current = true;
    setParams({}, { replace: true });

    const run = confirm
      ? { call: outagesApi.confirm(confirm), progress: 'outages.confirming', done: 'outages.confirmed' }
      : { call: outagesApi.unsubscribe(unsubscribe as string), progress: 'outages.unsubscribing', done: 'outages.unsubscribed' };
    setNotice({ tone: 'progress', text: t(run.progress) });
    run.call
      .then(() => setNotice({ tone: 'ok', text: t(run.done) }))
      .catch(() => setNotice({ tone: 'error', text: t('outages.link_invalid') }));
  }, [params, setParams, setNotice, t]);
}

function OutagesSignup() {
  const { t } = useTranslation();
  const [email, setEmail] = useState('');
  const [sending, setSending] = useState(false);
  const [notice, setNotice] = useState<Notice>(null);
  useLinkAction(setNotice);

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
