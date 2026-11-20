import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';

import type { State } from '../types';

// internal/api/flows.go
const API = '/api/proxy/plugin/eagleeye-console/api/api';
const seg = encodeURIComponent;

export type Actor = { kind: string; who?: string };

export type FlowParam = { name: string; description?: string; default?: string; required?: boolean };

export type FlowStage = {
  pipeline: string;
  title: string;
  stage: number;
  startable: boolean;
  joinsOn?: string;
  params?: FlowParam[];
};

export type FlowStepDef = {
  id: string;
  name: string;
  description?: string;
  phase?: string;
  stage: number;
  pipeline: string;
  task: string;
  uses?: string;
  role?: string;
  after?: { step: string; label?: string }[];
  when?: string[];
  finally?: boolean;
  matrix?: string[];
  gate?: boolean;
  delegates?: { tool: string; ref?: string };
  wait?: { on?: string };
};

export type RunBrief = { name: string; state: State; actor?: Actor; startedAt?: string; url?: string };

export type FlowSummary = {
  namespace: string;
  name: string;
  title: string;
  source: string;
  stages: FlowStage[];
  steps: number;
  lastRun?: RunBrief;
};

/** Where a flow is defined: an object in the cluster (its YAML), a page in the conductor, a file in git. */
export type Definition = {
  title: string; kind: string; namespace?: string; name?: string;
  consoleUrl?: string; toolUrl?: string; gitUrl?: string; yaml: boolean;
};

export type FlowView = FlowSummary & { phases: string[]; graph: FlowStepDef[]; runs: RunBrief[]; definitions?: Definition[] };

export const fetchDefinition = (namespace: string, name: string, index: number): Promise<{ title: string; yaml: string }> =>
  consoleFetchJSON(`${API}/flows/${seg(namespace)}/${seg(name)}/definitions/${index}`);

export type FlowRecord = { role?: string; title?: string; url?: string; actor?: Actor; ids?: Record<string, string> };

export type StepView = {
  name: string;
  step: string;
  title: string;
  phase?: string;
  attempt?: number;
  state: State;
  reason?: string;
  startedAt?: string;
  finishedAt?: string;
  conductor?: { kind: string; ref: string; url?: string };
  inputs?: Record<string, string>;
  outputs?: Record<string, string>;
  ids?: Record<string, string>;
  records?: FlowRecord[];
  archive?: { kind: string; name: string; url?: string };
  links?: { kind: string; url: string; label?: string }[];
  children?: StepView[];
};

export type FlowRunView = RunBrief & {
  namespace: string;
  flow: string;
  inputs?: Record<string, string>;
  ids?: Record<string, string>;
  executions: { pipeline: string; state: State; url?: string; startedAt?: string }[];
  steps: StepView[];
};

export const fetchFlows = (): Promise<FlowSummary[]> => consoleFetchJSON(`${API}/flows`);

export const fetchFlow = (namespace: string, name: string): Promise<FlowView> =>
  consoleFetchJSON(`${API}/flows/${seg(namespace)}/${seg(name)}`);

export const fetchFlowRun = (namespace: string, name: string): Promise<FlowRunView> =>
  consoleFetchJSON(`${API}/flowruns/${seg(namespace)}/${seg(name)}`);

export const flowPath = (namespace: string, name: string, run?: string) =>
  `/eagleeye/flows/${seg(namespace)}/${seg(name)}${run ? `?run=${seg(run)}` : ''}`;
