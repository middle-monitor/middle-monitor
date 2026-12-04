import { useEffect, useRef } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { useAuth } from '../contexts/AuthContext';
import { claimPendingMonitor } from '../components/PendingMonitor';

/** Where the API sends the browser back after GitHub, with a one-time code. */
export default function GitHubCallbackView() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const { completeGitHubLogin } = useAuth();
  const started = useRef(false);

  useEffect(() => {
    // The code works once: a second effect run would turn a success into an error.
    if (started.current) return;
    started.current = true;
    const failed = () => navigate('/login?github_error=failed', { replace: true });
    const code = params.get('code');
    if (!code) {
      failed();
      return;
    }
    void (async () => {
      try {
        const result = await completeGitHubLogin(code);
        if (!result) return failed();
        if (result.status === 'mfa_required') {
          navigate('/login', { replace: true, state: { mfaToken: result.mfaToken } });
          return;
        }
        if (result.created) {
          (window as { plausible?: (event: string) => void }).plausible?.('Signup Complete');
        }
        claimPendingMonitor(result.email);
        navigate(`/organizations/${result.organization.slug}`, { replace: true });
      } catch {
        failed();
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div className='loading-screen'>
      <div className='loading-spinner' />
      <p>{t('auth.github.signing_in')}</p>
    </div>
  );
}
