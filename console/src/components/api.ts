import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useState } from 'react';

import type {
  AppSummary,
  AppView,
  ImpactSummary,
  ImpactView,
  RunSummary,
  RunView,
  TicketRow,
} from './types';

// ConsolePlugin proxy alias "api" (authorization: UserToken): the backend reads as the viewer.
const API = '/api/proxy/plugin/eagleeye-console/api/api';

const one = (kind: string, namespace: string, name: string) =>
  `${API}/${kind}/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`;

export const fetchRuns = (): Promise<RunSummary[]> => consoleFetchJSON(`${API}/runs`);

export const fetchRun = (namespace: string, name: string): Promise<RunView> =>
  consoleFetchJSON(one('runs', namespace, name));

export const fetchImpacts = (): Promise<ImpactSummary[]> => consoleFetchJSON(`${API}/impact`);
export const fetchImpact = (namespace: string, name: string): Promise<ImpactView> =>
  consoleFetchJSON(one('impact', namespace, name));

export const fetchApps = (): Promise<AppSummary[]> => consoleFetchJSON(`${API}/apps`);
export const fetchApp = (namespace: string, name: string): Promise<AppView> =>
  consoleFetchJSON(one('apps', namespace, name));

export const fetchTickets = (): Promise<TicketRow[]> => consoleFetchJSON(`${API}/tickets`);

/** Loads data, refreshes every `intervalMs`, and exposes a manual reload. */
export const usePolled = <T,>(load: (() => Promise<T>) | null, intervalMs = 15000) => {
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
