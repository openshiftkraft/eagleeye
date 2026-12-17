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

/** Links built from the cluster-wide tool Secrets (only their public URLs). */
export type Tools = { rekorSearch?: string };
let tools: Promise<Tools> | undefined;
/** The tool links, read once per page load. */
export const useTools = (): Tools => {
  const [t, setT] = useState<Tools>({});
  useEffect(() => {
    let live = true;
    tools ??= (consoleFetchJSON(`/api/proxy/plugin/${PLUGIN}/api/api/tools`) as Promise<Tools>)
      .catch(() => { tools = undefined; return {}; });
    tools.then((v) => live && setT(v));
    return () => { live = false; };
  }, []);
  return t;
};
/** An image's entries (signature, attestation) in the transparency log's search page, by its digest. */
export const rekorUrl = (t: Tools, digest?: string | null) =>
  t.rekorSearch && digest ? `${t.rekorSearch}/?hash=${encodeURIComponent(digest)}` : undefined;

export const fetchCve = (): Promise<CveView> => consoleFetchJSON(`${API}/cve`);

export const startCampaign = (body: { advisories: string[]; targets: string[]; stepMode: boolean }):
  Promise<{ name: string; requestedBy: string; order?: string[] }> => consoleFetchJSON.post(`${API}/cve/campaigns`, body);

/** run: namespace/name of the run the campaign is read from (status.runs[0]) */
export const deleteCampaign = (run: string): Promise<{ run: string }> =>
  consoleFetchJSON.delete(`${API}/cve/campaigns/${run.split('/').map(encodeURIComponent).join('/')}`);
export const advanceCampaign = (name: string): Promise<{ advance: number }> =>
  consoleFetchJSON.post(`${API}/cve/campaigns/${encodeURIComponent(name)}/advance`, {});

export type RunDocument = { title: string; name: string; markdown: string };

/** The documents a flow run wrote for people (its flow's eagleeye.io/documents); run: namespace/name. */
export const fetchRunDocuments = (run: string): Promise<RunDocument[]> =>
  consoleFetchJSON(`/api/proxy/plugin/${PLUGIN}/api/api/flowruns/${run.split('/').map(encodeURIComponent).join('/')}/documents`);

/** A line of what a run reports as it happens (an agent: its prompt, text, tool calls...). */
export type LiveLine = {
  at?: string; kind?: string; text?: string; tool?: string; state?: string; exit?: number; seconds?: number; output?: string;
};
export type RunLive = { title?: string; lines: LiveLine[]; next: number; running: boolean };

/** What run (namespace/name) reported from line `from` on (its flow's eagleeye.io/live). */
export const fetchRunLive = (run: string, from: number): Promise<RunLive> =>
  consoleFetchJSON(`/api/proxy/plugin/${PLUGIN}/api/api/flowruns/${run.split('/').map(encodeURIComponent).join('/')}/live?from=${from}`);

const runPath = (run: string) => `/api/proxy/plugin/${PLUGIN}/api/api/flowruns/${run.split('/').map(encodeURIComponent).join('/')}`;

export type SandboxRule = {
  name: string; binary?: string; endpoints?: string[]; rationale?: string; status: string; hits?: number; at: string; decidedAt?: string;
};
export type RunSandbox = {
  sandbox?: { name: string; workspace: string; phase?: string; url?: string; proposalsUrl?: string; rules: SandboxRule[] };
  pending: number; approved: number; resumable: boolean;
};

/** The sandbox run (namespace/name)'s agent works in, and the rules it proposed (its flow's eagleeye.io/sandbox). */
export const fetchRunSandbox = (run: string): Promise<RunSandbox> => consoleFetchJSON(`${runPath(run)}/sandbox`);

/** Continues run (namespace/name) where it stopped, as the user (its flow's eagleeye.io/resume). */
export const resumeRun = (run: string): Promise<{ name: string; namespace: string }> =>
  consoleFetchJSON.post(`${runPath(run)}/resume`, {});

/** Loads data, refreshes every `intervalMs`, and exposes a manual reload. */
export const usePolled = <T,>(load: (() => Promise<T>) | null, intervalMs = 3000) => {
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
