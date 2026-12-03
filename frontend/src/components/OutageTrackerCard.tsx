import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HiOutlineSignal } from 'react-icons/hi2';
import { platformAdminApi, type OutageTrackerSnapshot } from '../api';

// Calibration view of the public outage tracker: everything the public page
// will not show yet (controls, bursts, silent minutes, the waitlist).
const subheading = { margin: '1.5rem 0 0.5rem', fontSize: '0.9375rem', fontWeight: 600 };

export function OutageTrackerCard() {
  const { t, i18n } = useTranslation();
  const [snap, setSnap] = useState<OutageTrackerSnapshot | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    platformAdminApi
      .outages()
      .then((res) => setSnap(res.data))
      .catch((err) => setError(err.response?.data?.error || t('platform_admin.outages_error')));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const when = (iso?: string) =>
    iso ? new Date(iso).toLocaleString(i18n.language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : '';

  const header = (
    <div className='card-title'>
      <HiOutlineSignal className='card-title-icon' />
      {t('platform_admin.outages_title')}
      <a href='/outages' target='_blank' rel='noopener noreferrer' style={{ marginLeft: 'auto', fontSize: '0.8125rem' }}>
        {t('platform_admin.outages_public_link')}
      </a>
    </div>
  );

  if (error || !snap) {
    return (
      <div className='card'>
        {header}
        {error ? <div className='error-message'>{error}</div> : <div className='loading-state'>{t('platform_admin.outages_loading')}</div>}
      </div>
    );
  }

  const targets = snap.targets.filter((x) => !x.control);
  const count = (list: typeof snap.targets, key: 'measured' | 'official', value: string) =>
    list.filter((x) => x[key] === value).length;
  // Services without a readable page are always unknown: the summary counts them, the list would only repeat them.
  const attention = snap.targets.filter((x) => x.measured !== 'up' || x.official === 'incident');

  return (
    <div className='card'>
      {header}
      <p>
        {t('platform_admin.outages_summary', {
          targets: targets.length,
          controls: snap.targets.length - targets.length,
          up: count(targets, 'measured', 'up'),
          down: count(targets, 'measured', 'outage'),
          unknown: count(targets, 'measured', 'unknown'),
          operational: count(targets, 'official', 'operational'),
          incident: count(targets, 'official', 'incident'),
          official_unknown: count(targets, 'official', 'unknown'),
        })}
      </p>
      <p>{t('platform_admin.outages_subscribers', snap.subscribers)}</p>

      <h3 style={subheading}>{t('platform_admin.outages_attention')}</h3>
      {attention.length === 0 ? (
        <p>{t('platform_admin.outages_attention_empty')}</p>
      ) : (
        <table className='table'>
          <thead>
            <tr>
              <th>{t('platform_admin.outages_col_target')}</th>
              <th>{t('platform_admin.outages_col_measured')}</th>
              <th>{t('platform_admin.outages_col_official')}</th>
            </tr>
          </thead>
          <tbody>
            {attention.map((x) => (
              <tr key={x.slug}>
                <td>
                  {x.name}
                  {x.control && ` (${t('platform_admin.outages_control')})`}
                </td>
                <td>{x.measured}</td>
                <td>{x.control ? '' : x.official}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h3 style={subheading}>{t('platform_admin.outages_events')}</h3>
      {snap.events.length === 0 ? (
        <p>{t('platform_admin.outages_events_empty')}</p>
      ) : (
        <table className='table'>
          <thead>
            <tr>
              <th>{t('platform_admin.outages_col_target')}</th>
              <th>{t('platform_admin.outages_col_started')}</th>
              <th>{t('platform_admin.outages_col_ended')}</th>
              <th>{t('platform_admin.outages_col_acknowledged')}</th>
              <th>{t('platform_admin.outages_col_silent')}</th>
            </tr>
          </thead>
          <tbody>
            {snap.events.map((e) => (
              <tr key={`${e.slug}-${e.started_at}`}>
                <td>{e.name}</td>
                <td>{when(e.started_at)}</td>
                <td>{e.ended_at ? when(e.ended_at) : t('platform_admin.outages_ongoing')}</td>
                <td>{e.acknowledged_at ? when(e.acknowledged_at) : t('platform_admin.outages_never')}</td>
                <td>{e.unacknowledged_minutes}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <h3 style={subheading}>{t('platform_admin.outages_bursts')}</h3>
      {snap.bursts.length === 0 ? (
        <p>{t('platform_admin.outages_bursts_empty')}</p>
      ) : (
        <table className='table'>
          <thead>
            <tr>
              <th>{t('platform_admin.outages_col_started')}</th>
              <th>{t('platform_admin.outages_col_ended')}</th>
              <th>{t('platform_admin.outages_col_targets')}</th>
            </tr>
          </thead>
          <tbody>
            {snap.bursts.map((b) => (
              <tr key={b.started_at}>
                <td>{when(b.started_at)}</td>
                <td>{b.ended_at ? when(b.ended_at) : t('platform_admin.outages_ongoing')}</td>
                <td>
                  {b.targets.length}: {b.targets.join(', ')}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
