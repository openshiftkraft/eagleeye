// Shapes served by eagleeye-api (internal/api/view.go).

export type State = 'Pending' | 'Running' | 'Waiting' | 'Succeeded' | 'Failed' | 'Skipped';

export type Link = { kind: string; url: string; label?: string };

export type RunSummary = {
  namespace: string;
  name: string;
  title: string;
  state: State;
  reason?: string;
  startedAt?: string;
  finishedAt?: string;
  apps: number;
};

export type Ticket = { number: string; ticketState?: string; state: State; links?: Link[] };

export type Item = { name: string; state: State; summary?: string; links?: Link[] };

export type Step = {
  name: string;
  state: State;
  reason?: string;
  summary?: string;
  by?: string;
  finishedAt?: string;
  links?: Link[];
  items?: Item[];
  details?: Record<string, string>;
};

export type AppRun = {
  name: string;
  app: string;
  gitlabPath?: string;
  state: State;
  reason?: string;
  policy?: { remediationOwner?: string; approval?: string };
  ticket?: Ticket;
  steps: Step[];
  links?: Link[];
  details?: Record<string, string>;
};

export type RunView = RunSummary & {
  advisory?: { package: string; fixedVersion: string; cve?: string; severity?: string; links?: Link[] };
  impact?: { sbomLabel?: string; affected: number; classified?: { ao: number; renovate: number; policyFailures: number } };
  ticket?: Ticket;
  steps: Step[];
  appRuns: AppRun[];
  links?: Link[];
  details?: Record<string, string>;
};
