import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useState } from 'react';

import type { RunSummary, RunView } from './types';

// ConsolePlugin proxy alias "api" (authorization: UserToken): the backend reads as the viewer.
const API = '/api/proxy/plugin/eagleeye-console/api/api';

export const fetchRuns = (): Promise<RunSummary[]> => consoleFetchJSON(`${API}/runs`);

export const fetchRun = (namespace: string, name: string): Promise<RunView> =>
  consoleFetchJSON(`${API}/runs/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`);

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
