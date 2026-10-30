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
  advisory?: { name: string; package: string; fixedVersion: string; cve?: string; severity?: string; links?: Link[] };
  impact?: { sbomLabel?: string; affected: number; classified?: { ao: number; renovate: number; policyFailures: number } };
  ticket?: Ticket;
  steps: Step[];
  appRuns: AppRun[];
  links?: Link[];
  details?: Record<string, string>;
};

export type RunRef = { namespace: string; name: string; title: string };

export type ImpactSummary = {
  vulnerableRunning: number;
  namespace: string;
  name: string;
  title: string;
  cve?: string;
  severity?: string;
  affected: number;
  ao: number;
  renovate: number;
  policyFailures: number;
  state: State;
  reason?: string;
  startedAt?: string;
};

export type ImpactApp = {
  app: string;
  gitlabPath?: string;
  versions?: string[];
  owner?: string;
  approval?: string;
  policyValid: boolean;
  policyError?: string;
  outcome?: string;
  state: State;
  reason?: string;
  run?: RunRef;
  links?: Link[];
};

export type ImpactView = ImpactSummary & {
  package: string;
  fixedVersion: string;
  sbomLabel?: string;
  links?: Link[];
  runs: RunSummary[];
  apps: ImpactApp[];
  running: EnvImpact[];
  impactLinks?: Link[];
  details?: Record<string, string>;
};

export type AppRunRef = {
  run: RunRef;
  state: State;
  reason?: string;
  outcome?: string;
  startedAt?: string;
  finishedAt?: string;
  change?: Link;
  mergedBy?: string;
  ticket?: Ticket;
  links?: Link[];
};

export type AppSummary = {
  namespace: string;
  name: string;
  gitlabPath: string;
  owner?: string;
  approval?: string;
  policyValid: boolean;
  policyError?: string;
  health?: string;
  lastRun?: AppRunRef;
  state: State;
};

export type Deployment = {
  environment: string;
  sync?: string;
  health?: string;
  state: State;
  finishedAt?: string;
  links?: Link[];
  details?: Record<string, string>;
};

export type AppView = AppSummary & {
  links?: Link[];
  deployments: Deployment[];
  runs: AppRunRef[];
  details?: Record<string, string>;
};

export type TicketRow = {
  namespace: string;
  number: string;
  role: 'parent' | 'child';
  title: string;
  ticketState?: string;
  state: State;
  comments?: number;
  links?: Link[];
  run?: RunRef;
  app?: string;
  openedAt?: string;
  children?: TicketRow[];
};

export type EnvImpact = {
  app: string;
  environment: string;
  version?: string;
  status: 'vulnerable' | 'fixed' | 'absent' | 'unknown';
  image?: string;
  sbomPath?: string;
  links?: Link[];
};

