import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HiOutlineEnvelope } from 'react-icons/hi2';
import { authApi } from '../api';
import { useAuth } from '../contexts/AuthContext';
import './EmailVerificationBanner.css';

type ResendState = 'idle' | 'sending' | 'sent' | 'error';

// The dashboard is usable before the email is confirmed; only sending (alerts,
// invites, channels) waits for it, so this asks instead of blocking.
const REFRESH_MS = 30_000;

/**
 * Asks an unverified user to confirm their email. It refreshes the session now
 * and then: once the address is confirmed (here or on another device), the new
 * token carries email_verified=true and the banner goes away.
 */
export function EmailVerificationBanner() {
  const { t } = useTranslation();
  const { user, refreshSession } = useAuth();
  const [resendState, setResendState] = useState<ResendState>('idle');

  // An absent flag (legacy tokens) counts as verified.
  const verified = user?.email_verified !== false;

  useEffect(() => {
    if (verified) return;
    const id = window.setInterval(() => {
      refreshSession().catch(() => {
        /* refresh token may be expired; the user can re-login */
      });
    }, REFRESH_MS);
    return () => window.clearInterval(id);
  }, [verified, refreshSession]);

  if (verified) return null;

  const handleResend = async () => {
    setResendState('sending');
    try {
      await authApi.resendVerification();
      setResendState('sent');
    } catch {
      setResendState('error');
    }
  };

  return (
    <div className='email-banner' role='status'>
      <HiOutlineEnvelope className='email-banner-icon' aria-hidden='true' />
      <span className='email-banner-text'>
        {resendState === 'sent'
          ? t('auth.verify.resent')
          : resendState === 'error'
            ? t('auth.verify.resend_error')
            : t('auth.verify.banner_message', { email: user?.email ?? '' })}
      </span>
      <button className='email-banner-cta' onClick={handleResend} disabled={resendState === 'sending'}>
        {resendState === 'sending' ? t('auth.verify.resending') : t('auth.verify.resend')}
      </button>
    </div>
  );
}
