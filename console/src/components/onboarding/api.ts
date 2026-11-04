import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';

// internal/api/onboarding.go
const API = '/api/proxy/plugin/eagleeye-console/api/api/onboarding';

export type TemplateParam = {
  name: string;
  title?: string;
  description?: string;
  value?: string;
  required?: boolean;
  generated?: boolean;
  templates: string[];
};

export type OnboardingTemplate = { name: string; namespace: string; kind: string; title: string; description?: string; params: TemplateParam[] };

export type OnboardingRequest = { templates: string[]; params: Record<string, string> };

export type OnboardingPlan = {
  app: string;
  project: string;
  objects: string[];
  fileList: string[];
  branches: string[];
  webhooks: { object: string; secret: string }[];
  tokens: string[];
  platform: string[];
  denied: string[];
  errors: string[];
};

export type OnboardingResult = {
  app: string;
  mergeRequest?: string;
  applied: string[];
  branchesCreated: string[];
  webhookAdded: boolean;
  tokenCreated: boolean;
};

export const fetchTemplates = (): Promise<OnboardingTemplate[]> => consoleFetchJSON(`${API}/templates`);

export const fetchProject = (path: string): Promise<Record<string, string>> =>
  consoleFetchJSON(`${API}/project?path=${encodeURIComponent(path)}`);

export const planOnboarding = (req: OnboardingRequest): Promise<OnboardingPlan> => consoleFetchJSON.post(`${API}/plan`, req);

export const applyOnboarding = (req: OnboardingRequest): Promise<OnboardingResult> => consoleFetchJSON.post(API, req);

/** The params of the picked templates, a name asked once (as internal/onboarding.Params). */
export const mergeParams = (picked: OnboardingTemplate[]): TemplateParam[] => {
  const out: TemplateParam[] = [];
  const index = new Map<string, number>();
  picked.forEach((t) =>
    t.params.forEach((p) => {
      const i = index.get(p.name);
      if (i !== undefined) {
        out[i] = { ...out[i], required: out[i].required || p.required, templates: [...out[i].templates, t.name], value: out[i].value || p.value };
        return;
      }
      index.set(p.name, out.length);
      out.push({ ...p, templates: [t.name] });
    }),
  );
  return out;
};
