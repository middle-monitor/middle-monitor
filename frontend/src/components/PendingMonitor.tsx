import { useEffect, useRef } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import type { Service } from '../api';
import { useAuth } from '../contexts/AuthContext';
import { isDemoMode } from '../demo/demoMode';
import { useOrgApi, useOrgQueryScope } from '../hooks/useOrgApi';
import { invalidateServiceWrite } from '../queryClient';
import { slugifyName } from '../utils/slugify';
import { pendingMonitorFrom } from '../utils/pendingMonitor';

const PENDING_MONITOR_KEY = 'mm_pending_monitor';

/** Keeps the URL a visitor chose on /is-it-down until their account can create checks. */
export function rememberPendingMonitor(url: string, email: string) {
  // Blocked storage only loses the convenience: the account itself is created.
  try {
    localStorage.setItem(PENDING_MONITOR_KEY, JSON.stringify({ url, email: email.trim().toLowerCase() }));
  } catch {
    /* storage unavailable */
  }
}

// A GitHub sign-up learns its email from GitHub, after the URL was kept: the URL
// goes to whoever finished that sign-in in this browser.
export function claimPendingMonitor(email: string) {
  try {
    const pending = JSON.parse(localStorage.getItem(PENDING_MONITOR_KEY) ?? 'null');
    if (pending?.url && pending.email === '') rememberPendingMonitor(pending.url, email);
  } catch {
    /* storage unavailable */
  }
}

// The URL belongs to the account that chose it, not to whoever logs in next on this browser.
function takePendingMonitor(email: string | undefined): string | null {
  let pending: { url?: string; email?: string } | null = null;
  try {
    pending = JSON.parse(localStorage.getItem(PENDING_MONITOR_KEY) ?? 'null');
  } catch {
    pending = null;
  }
  if (!pending || !email || pending.email !== email.toLowerCase()) return null;
  // Taken before the calls: a failure must not retry on every page load.
  localStorage.removeItem(PENDING_MONITOR_KEY);
  return pendingMonitorFrom(pending.url ?? null);
}

// Creates the check a new account came for, once its email is verified: the
// api refuses writes before that, and the dashboard renders under the gate.
export function PendingMonitor() {
  const { user } = useAuth();
  const orgApi = useOrgApi();
  const scope = useOrgQueryScope();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const { orgSlug } = useParams();
  const started = useRef(false);
  const verified = !!user?.email_verified;

  useEffect(() => {
    if (started.current || !verified || isDemoMode()) return;
    const url = takePendingMonitor(user?.email);
    if (!url) return;
    started.current = true;
    void (async () => {
      let hostId: number | undefined;
      try {
        const hostname = new URL(url).hostname;
        const host = (await orgApi.hosts.create({ name: hostname, host: hostname, service: hostname })).data;
        hostId = host.id;
        await orgApi.services.create({
          name: slugifyName(hostname.replace(/\./g, '-')),
          display_name: hostname,
          type: 'http',
          host_id: host.id,
          service: host.service,
          host: url,
          service_interval: 60,
          max_attempts: 3,
        } as Omit<Service, 'id' | 'created_at'>);
        invalidateServiceWrite(queryClient, scope);
        navigate(`/organizations/${orgSlug}/services`);
      } catch (err) {
        console.error('first check not created', err);
        // A host without its check would only confuse a brand new account.
        if (hostId !== undefined) await orgApi.hosts.delete(hostId).catch(() => undefined);
      }
    })();
  }, [verified, user?.email, orgApi, scope, queryClient, navigate, orgSlug]);

  return null;
}
