import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useState } from 'react';

import type { AppSummary, AppView, ChainView, CveView, SbomView } from './types';
import { PLUGIN } from './plugin';

// ConsolePlugin proxy alias "api" (authorization: UserToken): the backend sees the viewer's token.
const API = `/api/proxy/plugin/${PLUGIN}/api/api/dashboard`;

export const fetchApps = (): Promise<AppSummary[]> => consoleFetchJSON(`${API}/apps`);

export const fetchApp = (app: string): Promise<AppView> =>
  consoleFetchJSON(`${API}/apps/${encodeURIComponent(app)}`);

export const fetchChain = (app: string, sha?: string): Promise<ChainView> =>
  consoleFetchJSON(`${API}/apps/${encodeURIComponent(app)}/chain${sha ? `?sha=${encodeURIComponent(sha)}` : ''}`);

export const fetchSbom = (digest: string): Promise<SbomView> =>
  consoleFetchJSON(`${API}/sbom?digest=${encodeURIComponent(digest)}`);

export const fetchCve = (): Promise<CveView> => consoleFetchJSON(`${API}/cve`);

export const startCampaign = (body: { advisories: string[]; targets: string[]; stepMode: boolean }):
  Promise<{ name: string; requestedBy: string }> => consoleFetchJSON.post(`${API}/cve/campaigns`, body);

export const advanceCampaign = (name: string): Promise<{ advance: number }> =>
  consoleFetchJSON.post(`${API}/cve/campaigns/${encodeURIComponent(name)}/advance`, {});

/** Loads data, refreshes every `intervalMs`, and exposes a manual reload. */
export const usePolled = <T,>(load: (() => Promise<T>) | null, intervalMs = 30000) => {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);

  const reload = useCallback(() => {
    if (!load) return;
    setLoading(true);
    load()
      .then((d) => {
        setData(d);
        setError(undefined);
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [load]);

  useEffect(() => {
    reload();
    const t = setInterval(reload, intervalMs);
    return () => clearInterval(t);
  }, [reload, intervalMs]);

  return { data, error, loading, reload };
};
