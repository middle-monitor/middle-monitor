import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { HiArrowRight } from 'react-icons/hi2';
import { outagesApi, type PublicOutages } from '../api';
import { SiteHeader } from '../components/SiteHeader';
import { useDocumentMeta, type SeoPage } from '../seo/useDocumentMeta';
import trackedServices from '../seo/tracked-services.json';
import { buildBoard, FailureItem, ServiceRow, useTimeFormat } from './OutagesView';
import './OutagesView.css';
import './ServiceDownView.css';

export type TrackedService = (typeof trackedServices)[number];

const REFRESH_MS = 60_000;

const hostOf = (url: string) => new URL(url).hostname;

export default function ServiceDownView({ service }: { service: TrackedService }) {
  const { t } = useTranslation();
  useDocumentMeta(`down-${service.slug}` as SeoPage);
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
  const row = board?.rows.find((r) => r.service.slug === service.slug);
  const failures = board?.failures.filter((f) => f.slug === service.slug) ?? [];
  const { time, zone } = useTimeFormat();
  const vars = { name: service.name, host: hostOf(service.url) };

  return (
    <div className='outages-page'>
      <SiteHeader active='outages' />
      <main className='outages-main'>
        <section className='outages-hero'>
          <h1 className='outages-title'>{t('isitdown_service.title', vars)}</h1>
          <p className='outages-lead'>{t('isitdown_service.lead', vars)}</p>
        </section>

        {!row && (
          <p className='outages-status-line' role='status'>
            {failed ? t('outages.load_error') : t('outages.loading')}
          </p>
        )}
        {row && board && (
          <section className='outages-board'>
            {failed && (
              <p className='outages-status-line' role='status'>
                {t('outages.stale', { time: time(board.until) })}
              </p>
            )}
            <div className='outages-group-head'>
              <h2>{t('isitdown_service.now_title')}</h2>
              <span className='outages-window' aria-hidden='true'>
                <span>{t('outages.window_start')}</span>
                <span>{t('outages.window_end')}</span>
              </span>
            </div>
            <ServiceRow row={row} since={board.since} until={board.until} time={time} />
          </section>
        )}

        {board && (
          <section className='outages-failures'>
            <h2>{t('isitdown_service.failures_title', vars)}</h2>
            {failures.length === 0 ? (
              <p className='outages-status-line'>{t('isitdown_service.failures_empty', vars)}</p>
            ) : (
              <ol>
                {failures.map((f) => (
                  <FailureItem key={f.from} failure={f} time={time} />
                ))}
              </ol>
            )}
            <p className='outages-timezone'>{t('outages.timezone', { zone })}</p>
          </section>
        )}

        <section className='sdv-cta'>
          <div>
            <h2>{t('isitdown_service.cta_title')}</h2>
            <p>{t('isitdown_service.cta_body')}</p>
          </div>
          <Link to='/get-started' className='sdv-cta-button plausible-event-name=Signup+Start'>
            {t('isitdown_service.cta_button')} <HiArrowRight aria-hidden='true' />
          </Link>
        </section>

        <section className='outages-details'>
          <div>
            <h2>{t('isitdown_service.method_title')}</h2>
            <p>{t('isitdown_service.method_measured', { ...vars, url: service.url })}</p>
            <p>
              {service.status_page
                ? t(service.component ? 'isitdown_service.method_official' : 'isitdown_service.method_official_global', {
                    ...vars,
                    component: service.component,
                  })
                : t('isitdown_service.method_no_page', vars)}{' '}
              {service.status_page && (
                <a href={service.status_page} target='_blank' rel='noopener noreferrer'>
                  {hostOf(service.status_page)}
                </a>
              )}
            </p>
          </div>
          <div>
            <h2>{t('isitdown_service.more_title')}</h2>
            <ul className='outages-rules'>
              <li>
                <Link to='/outages'>{t('isitdown_service.more_outages')}</Link>
              </li>
              <li>
                <Link to='/is-it-down'>{t('isitdown_service.more_checker')}</Link>
              </li>
            </ul>
          </div>
        </section>
      </main>
    </div>
  );
}
