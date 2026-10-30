import { consoleFetch, consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';

const API = '/api/proxy/plugin/eagleeye-console/api/api';

export type Binding = { engine: string; ref?: Record<string, string> };

export type FlowStep = {
  id: string;
  name: string;
  description?: string;
  phase?: string;
  run?: Binding;
  observe?: { engine: string; object: string; match?: string };
  gate?: Binding & { kind: string; when?: string };
  forEach?: string;
  state?: Partial<Record<'running' | 'waiting' | 'done' | 'failed' | 'skipped', string>>;
  record?: { role?: string; title?: string; url?: string; actor?: string; fields?: Record<string, string> };
  next?: { to: string; when?: string; label?: string }[];
};

export type WorkflowSpec = {
  title?: string;
  description?: string;
  engines: Record<string, { type: string; displayName?: string; config?: Record<string, string> }>;
  inputs?: { name: string; title?: string; required?: boolean; default?: string }[];
  environments?: { name: string; deploy?: Binding }[];
  start?: string;
  steps?: FlowStep[];
};

export type FlowCheck = {
  valid: boolean;
  errors: string[];
  warnings: string[];
  name?: string;
  spec?: WorkflowSpec;
};

export type WorkflowTemplate = {
  namespace: string;
  name: string;
  title?: string;
  description?: string;
  steps: number;
  engines: string[];
};

export const checkWorkflow = (yaml: string): Promise<FlowCheck> =>
  consoleFetch(`${API}/workflows/check`, { method: 'POST', body: yaml, headers: { 'Content-Type': 'application/yaml' } }).then(
    (r: Response) => r.json(),
  );

export const fetchWorkflowTemplates = (): Promise<WorkflowTemplate[]> => consoleFetchJSON(`${API}/workflows/templates`);

export const fetchTemplateYAML = (namespace: string, name: string): Promise<string> =>
  consoleFetch(`${API}/workflows/templates/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`).then(
    (r: Response) => r.text(),
  );

/** Saves the YAML as a template; resolves to the check (invalid YAML is refused, not saved). */
export const saveTemplate = (namespace: string, name: string, yaml: string): Promise<FlowCheck> =>
  consoleFetch(
    `${API}/workflows/templates/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`,
    { method: 'PUT', body: yaml, headers: { 'Content-Type': 'application/yaml' } },
    // a refused (422) workflow still answers with its check
  ).then((r: Response) => r.json()) as Promise<FlowCheck>;

export type EngineType = {
  name: string;
  title: string;
  refKeys: string[];
  objects: string[];
  canStart: boolean;
  hasGates: boolean;
  canDeploy: boolean;
};

export const fetchEngineTypes = (): Promise<EngineType[]> => consoleFetchJSON(`${API}/engine-types`);
