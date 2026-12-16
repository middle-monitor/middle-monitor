import { useEffect, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { HiCheckCircle, HiXCircle, HiArrowRight } from 'react-icons/hi2';
import { toolsApi, type SiteCheckResult } from '../api';
import { SiteHeader } from '../components/SiteHeader';
import { useDocumentMeta } from '../seo/useDocumentMeta';
import trackedServices from '../seo/tracked-services.json';
import './IsItDownView.css';

const FAQ = ['1', '2', '3', '4'];

const hostOf = (url: string) => {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
};

export default function IsItDownView() {
  const { t } = useTranslation();
  useDocumentMeta('isitdown');
  const [params, setParams] = useSearchParams();
  const [input, setInput] = useState(params.get('url') ?? '');
  const [result, setResult] = useState<SiteCheckResult | null>(null);
  const [error, setError] = useState('');
  const [checking, setChecking] = useState(false);
  const autoRan = useRef(false);

  const run = async (url: string) => {
    if (!url.trim()) return;
    setChecking(true);
    setError('');
    setResult(null);
    try {
      const res = await toolsApi.check(url);
      setResult(res.data);
      // A result is a link worth sharing: "is it down for you too?"
      setParams({ url: url.trim() }, { replace: true });
    } catch (err: any) {
      const status = err.response?.status;
      setError(t(status === 429 ? 'isitdown.error_busy' : status === 400 ? 'isitdown.error_invalid' : 'isitdown.error_generic'));
    } finally {
      setChecking(false);
    }
  };

  useEffect(() => {
    if (autoRan.current) return;
    autoRan.current = true;
    const shared = params.get('url');
    if (shared) void run(shared);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div className='isd-page'>
      <SiteHeader active='home' />
      <main className='isd-main'>
        <h1 className='isd-title'>{t('isitdown.title')}</h1>
        <p className='isd-lead'>{t('isitdown.lead')}</p>

        <form
          className='isd-form'
          onSubmit={(e) => {
            e.preventDefault();
            void run(input);
          }}>
          <label htmlFor='isd-url' className='isd-sr'>
            {t('isitdown.label')}
          </label>
          <input
            id='isd-url'
            type='text'
            inputMode='url'
            autoComplete='url'
            spellCheck={false}
            value={input}
            onChange={(e) => setInput(e.target.value)}
            placeholder={t('isitdown.placeholder')}
            required
          />
          <button type='submit' disabled={checking} className='plausible-event-name=Tool+Check'>
            {checking ? t('isitdown.checking') : t('isitdown.submit')}
          </button>
        </form>

        {error && (
          <p className='isd-error' role='alert'>
            {error}
          </p>
        )}
        {result && <Result result={result} />}

        <section className='isd-services'>
          <h2>{t('isitdown_service.list_title')}</h2>
          <ul>
            {trackedServices.map((s) => (
              <li key={s.slug}>
                <Link to={`/is-it-down/${s.slug}`}>{s.name}</Link>
              </li>
            ))}
          </ul>
        </section>

        <section className='isd-faq'>
          <h2>{t('isitdown.faq_title')}</h2>
          {FAQ.map((n) => (
            <div key={n} className='isd-faq-item'>
              <h3>{t(`isitdown.q${n}`)}</h3>
              <p>{t(`isitdown.a${n}`)}</p>
            </div>
          ))}
        </section>
      </main>
    </div>
  );
}

function Result({ result }: { result: SiteCheckResult }) {
  const { t, i18n } = useTranslation();
  const host = hostOf(result.url);
  const reason = result.failure
    ? t(`isitdown.fail_${result.failure}`)
    : result.status_code && result.status_code >= 500
      ? t('isitdown.answered_5xx', { code: result.status_code })
      : t('isitdown.answered', { code: result.status_code, ms: result.response_ms });
  const Icon = result.up ? HiCheckCircle : HiXCircle;

  return (
    <section className={`isd-result ${result.up ? 'isd-up' : 'isd-down'}`} aria-live='polite'>
      <p className='isd-verdict'>
        <Icon aria-hidden='true' />
        <span>{t(result.up ? 'isitdown.result_up' : 'isitdown.result_down', { host })}</span>
      </p>
      <p className='isd-reason'>{reason}</p>
      <dl className='isd-details'>
        {result.status_code !== undefined && (
          <>
            <dt>{t('isitdown.detail_status')}</dt>
            <dd>{result.status_code}</dd>
          </>
        )}
        <dt>{t('isitdown.detail_time')}</dt>
        <dd>{result.response_ms} ms</dd>
        {result.final_url && (
          <>
            <dt>{t('isitdown.detail_redirect')}</dt>
            <dd className='isd-break'>{result.final_url}</dd>
          </>
        )}
        {result.tls && (
          <>
            <dt>{t('isitdown.detail_cert')}</dt>
            <dd className={result.tls.days_left < 14 ? 'isd-warn' : undefined}>
              {t('isitdown.cert_value', { issuer: result.tls.issuer, days: result.tls.days_left })}
            </dd>
          </>
        )}
        <dt>{t('isitdown.detail_checked')}</dt>
        <dd>{new Date(result.checked_at).toLocaleTimeString(i18n.language)}</dd>
      </dl>

      <div className='isd-cta'>
        <div>
          <h2>{t('isitdown.cta_title', { host })}</h2>
          <p>{t('isitdown.cta_body')}</p>
        </div>
        <Link
          to={`/get-started?monitor=${encodeURIComponent(result.url)}`}
          className='isd-cta-button plausible-event-name=Tool+Monitor'>
          {t('isitdown.cta_button')} <HiArrowRight aria-hidden='true' />
        </Link>
      </div>
    </section>
  );
}
