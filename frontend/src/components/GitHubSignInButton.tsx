import { useTranslation } from 'react-i18next';
import { SiGithub } from 'react-icons/si';
import { GITHUB_SIGN_IN_URL } from '../api';
import { rememberPendingMonitor } from './PendingMonitor';

// Self-hosted instances ship without an OAuth app.
const ENABLED = import.meta.env.VITE_SELF_HOSTED !== 'true';

/** Starts a GitHub sign-in or sign-up; the API brings the browser back to /auth/github. */
export function GitHubSignInButton({ monitor }: { monitor?: string | null }) {
  const { t } = useTranslation();
  if (!ENABLED) return null;
  return (
    <>
      <a
        href={GITHUB_SIGN_IN_URL}
        className='auth-github-button plausible-event-name=GitHub+Sign+In'
        // The email is only known after GitHub: claimPendingMonitor fills it in.
        onClick={() => monitor && rememberPendingMonitor(monitor, '')}>
        <SiGithub aria-hidden='true' />
        {t('auth.github.continue')}
      </a>
      <div className='auth-divider'>
        <span>{t('auth.github.or')}</span>
      </div>
    </>
  );
}
