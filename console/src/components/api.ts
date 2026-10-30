import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useState } from 'react';

import type {
  AgentSummary,
  AgentView,
  AppSummary,
  AppView,
  ChainSummary,
  ChainView,
  ImpactSummary,
  ImpactView,
  ReleaseSummary,
  ReleaseView,
  RunSummary,
  RunView,
  SBOMView,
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

export const fetchChains = (): Promise<ChainSummary[]> => consoleFetchJSON(`${API}/chains`);
export const fetchChain = (namespace: string, name: string): Promise<ChainView> =>
  consoleFetchJSON(one('chains', namespace, name));

export const fetchReleases = (): Promise<ReleaseSummary[]> => consoleFetchJSON(`${API}/releases`);
export const fetchRelease = (namespace: string, app: string): Promise<ReleaseView> =>
  consoleFetchJSON(one('releases', namespace, app));

export const fetchAgents = (): Promise<AgentSummary[]> => consoleFetchJSON(`${API}/agents`);
export const fetchAgent = (namespace: string, name: string): Promise<AgentView> =>
  consoleFetchJSON(one('agents', namespace, name));

export const fetchSbom = (namespace: string, name: string): Promise<SBOMView> =>
  consoleFetchJSON(one('sboms', namespace, name));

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
