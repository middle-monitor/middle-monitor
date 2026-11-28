import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HiOutlineRocketLaunch, HiXMark } from 'react-icons/hi2';
import './ProductHuntBanner.css';

const POST_URL =
  'https://www.producthunt.com/posts/middle-monitor-2?utm_source=site-banner&utm_medium=banner&utm_campaign=launch';
// Product Hunt launch day, 00:00 to 24:00 Pacific.
const LAUNCH_START = Date.parse('2026-11-29T08:00:00Z');
const LAUNCH_END = Date.parse('2026-11-30T08:00:00Z');
const DISMISS_KEY = 'mm-ph-banner-dismissed';

// Decided client-side so the prerendered HTML never carries the banner.
function isLaunchDay(): boolean {
  const now = Date.now();
  return now >= LAUNCH_START && now < LAUNCH_END;
}

export function ProductHuntBanner() {
  const { t } = useTranslation();
  const [dismissed, setDismissed] = useState(
    () => localStorage.getItem(DISMISS_KEY) === '1',
  );

  if (dismissed || !isLaunchDay()) return null;

  const handleDismiss = () => {
    localStorage.setItem(DISMISS_KEY, '1');
    setDismissed(true);
  };

  return (
    <div className='ph-banner'>
      <a
        href={POST_URL}
        target='_blank'
        rel='noopener noreferrer'
        className='ph-banner-link plausible-event-name=Product+Hunt'>
        <HiOutlineRocketLaunch className='ph-banner-icon' />
        <span>{t('launch.ph_banner')}</span>
        <span className='ph-banner-cta'>{t('launch.ph_cta')}</span>
      </a>
      <button
        type='button'
        className='ph-banner-close'
        onClick={handleDismiss}
        aria-label={t('launch.ph_dismiss')}>
        <HiXMark />
      </button>
    </div>
  );
}
