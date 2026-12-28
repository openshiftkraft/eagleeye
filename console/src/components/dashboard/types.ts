// Mirrors the JSON returned by eagleeye-api /api/dashboard (internal/api/dashboard.go).

export type Commit = { short: string; sha: string; title: string; author: string; at: string; url: string };

export type Issue = { iid: number | string; title: string; url: string; state: string };

export type MergeRequest = {
  iid: number;
  title: string;
  url: string;
  author: string;
  labels: string[];
  mergedAt?: string;
  mergedBy?: string;
  issues: Issue[];
};

/** In-toto attestation Tekton Chains pushed next to the image (an ImageStreamTag `<stream>:sha256-<hex>.att`). */
export type Attestation = { namespace: string; imageStreamTag: string };

export type ImageBuild = {
  component: string; // image stream name
  namespace: string; // where the pipeline pushed it
  tag?: string | null; // commit SHA
  digest: string;
  /** its repository path in its registry (its reference without host and tag) */
  repository?: string;
  signed: boolean;
  attestation?: Attestation | null;
};

export type PipelineRunSummary = {
  name: string;
  pipeline?: string;
  status?: string;
  start?: string;
  end?: string;
  url: string;
  tests?: string;
  /** where the tests ran (the step's logs), when they reported TEST_OUTPUT */
  testsUrl?: string;
  images: ImageBuild[];
  forbidden?: boolean;
};

/** A promotion gate (GitOps Promoter commit status): who reports it, its phase, details link. */
export type Gate = {
  key: string; phase: 'success' | 'pending' | 'failure' | string; description?: string; url?: string;
  /** more about the check: what it checked, the policy it applied... */
  links?: { title: string; url: string }[];
};

export type Promotion = {
  iid: number;
  title: string;
  url: string;
  mergedBy?: string;
  mergedAt?: string;
  check?: string;
  // GitOps Promoter: the promotion MR environment/<env>-next -> environment/<env>
  openedAt?: string;
  hydrated?: string; // manifest commit on the environment branch
  gates?: Gate[]; // proposed gates at merge time
  activeGates?: Gate[];
  restoredFrom?: string;
};

/** An open promotion into an environment (GitOps Promoter). */
export type PendingPromotion = {
  sha: string;
  short: string;
  title?: string;
  mr: { iid?: number | null; url?: string | null; openedAt?: string };
  gates: Gate[];
  autoMerge: boolean;
  waitingFor: string;
};

export type EnvRelease = {
  name: string;
  branch: string;
  head?: string | null;
  headUrl?: string;
  commitUrl?: string;
  release?: { drySha: string; images: Record<string, string>; manifestsHash: string } | null;
};
export type DiffLine = { op: '+' | '-' | ' ' | '@' | 'h'; text: string; expected: boolean };
export type ManifestDiff = { from: string; to: string; sameRelease: boolean; unexpected: number; lines: DiffLine[] };

export type Deployment = {
  id: number;
  sha: string;
  short: string;
  at: string;
  by?: string;
  commits: Commit[];
  mergeRequests: MergeRequest[];
  build: PipelineRunSummary | null;
  deploy: PipelineRunSummary | null;
  promotion: Promotion | null;
  release: { tag: string; url: string; at?: string } | null;
};

export type Component = {
  name: string;
  image: string;
  digest?: string;
  ready: number;
  desired: number;
  updatedAt?: string;
  pipelineRun?: string;
  promotedBy?: string;
  signed?: boolean | null;
  attestation?: Attestation | null;
  /** EagleEye tenant namespace (for routing attestation viewer requests). */
  namespace?: string;
  /** Image repository path in the registry (e.g. "oci/benefits-mgmt-app"). */
  repository?: string;
};

export type EnvEvent = {
  at: string;
  source: 'kubernetes' | 'argocd';
  type?: string;
  reason?: string;
  object?: string;
  message: string;
  count?: number;
};

export type Environment = {
  name: string;
  namespace: string;
  url?: string;
  current: {
    revision?: string;
    short?: string;
    title?: string;
    deployedAt?: string;
    components: Component[];
  } | null;
  deployments: Deployment[];
  events: EnvEvent[];
  argo?: { sync?: string; health?: string; revision?: string };
  gates?: Gate[]; // GitOps Promoter: live gates of the running release
  pending?: PendingPromotion | null;
  errors: string[];
};

export type CallTrace = { kind: 'tool' | 'gateway'; traceId: string; spanId?: string };

/** One MCP tool call: gateway audit log joined (by request id) with its traces in Tempo. */
export type AgentCall = {
  at: string;
  user?: string;
  /** OAuth client the agent's token was issued to (claude-code, mcp-cli, ...) */
  client?: string | null;
  /** short id of the agent's MCP session at the gateway */
  session?: string | null;
  allowed: boolean;
  status?: number;
  tool?: string;
  server?: string;
  durationMs?: number;
  requestId?: string;
  outcome?: 'ok' | 'tool-error' | 'refused' | 'rate-limited' | 'error';
  error?: string | null;
  result?: { web_url?: string; iid?: string; state?: string; title?: string };
  arguments?: Record<string, string>;
  traces?: CallTrace[];
};

/** The Tempo instance behind the console's Observe -> Traces page. */
export type TracesConfig = { namespace: string; name: string; tenant: string };

export type AppView = {
  app: string;
  displayName: string;
  gitlabProject: string;
  gitlabUrl: string;
  generatedAt: string;
  environments: Environment[];
  compare: { from: string; to: string; ahead: Commit[] }[];
  agentActivity: AgentCall[];
  /** the agent's runs on the app's code, newest first */
  agentRuns?: (AdaptRun & { change?: string; issue?: string })[];
  traces?: TracesConfig;
  promotion?: { type: 'gitops-promoter'; namespace: string; strategy: string; argoUrl?: string };
  releaseIdentity?: { environments: EnvRelease[]; diffs: ManifestDiff[] };
  errors: string[];
};

export type AppSummary = {
  name: string; displayName: string; gitlabProject?: string; promotion?: string | null;
  environments: { name: string; namespace: string }[];
};

/** Who did a step of the chain: a person, the agent (on behalf of a person), or the platform. */
export type ChainActor = {
  kind: 'user' | 'agent' | 'platform';
  who?: string | null;
  client?: string | null; // agent: OAuth client (claude-code, ...)
  session?: string | null; // agent: MCP session at the gateway
  traces?: CallTrace[];
};
export type ChainIssue = Issue & { author?: string; createdAt?: string; actor: ChainActor };
export type ChainCommit = Commit & { assisted: boolean };
export type ChainPromotion = {
  /** a promotion made by a commit to a deployment repo (its commits) */
  repoUrl?: string; repo?: string;
  env: string;
  state: 'merged' | 'pending' | 'not-started';
  mr: { iid?: number | null; url?: string | null; title?: string; mergedBy?: string; mergedAt?: string; openedAt?: string } | null;
  gates: Gate[];
  waitingFor?: string;
  actor: ChainActor;
};
export type ChainDeployment = {
  env: string;
  namespace: string;
  /** the deployed workload (console) and the running app (its Route) */
  workloadUrl?: string; workload?: string; appUrl?: string;
  at?: string;
  verify: PipelineRunSummary | null;
  argoUrl?: string | null;
  environmentsUrl: string;
  branchUrl?: string | null;
};
export type Chain = {
  /** the change's red path: its checks failed and an agent fixed it */
  adapt?: Adapt;
  sha: string;
  short: string;
  gitlabUrl: string;
  issues: ChainIssue[] | null;
  branch: { name: string; url: string; actor: ChainActor } | null;
  commits: ChainCommit[] | null;
  mergeRequest: (MergeRequest & { createdAt?: string; actor: ChainActor }) | null;
  check: PipelineRunSummary | null;
  main: Commit & { mergedBy?: string; actor: ChainActor };
  build: PipelineRunSummary | null;
  identity: { drySha: string; images: Record<string, string>; manifestsHash: string; files: { env: string; url: string }[] } | null;
  promotions: ChainPromotion[];
  deployments: ChainDeployment[];
  release: {
    tag: string; name?: string; url: string; at?: string | null; createdAt?: string;
    released: boolean; reached: string[]; actor: ChainActor;
  } | null;
  change: 'merge-request' | 'direct';
  security?: { cves: string[]; campaign?: string | null; bot: boolean } | null;
  /** superseded: the newer release that contains this change and went further */
  supersededBy?: { sha: string; short: string; title?: string; envs: string[] } | null;
  steps: ChainStep[];
  status: ChainStatus;
};
export type ChainRelease = {
  sha: string; short: string; title?: string; author?: string | null; at?: string | null; envs: string[];
  state: 'released' | 'in progress' | 'building' | 'build failed' | 'superseded';
};
/** Where a release is: each step done, current (what it does or waits for) or next. */
export type ChainStep = {
  key: string; // change, main, build, release, promotion:<env>, deployment:<env>, released
  state: 'done' | 'current' | 'next';
  label?: string;
  doing?: string | null;
  action?: { who: string; what: string; url?: string | null } | null;
  failed?: { what: string; url?: string | null } | null;
};
export type ChainStatus = {
  label: 'building' | 'in-progress' | 'waiting-for-person' | 'blocked' | 'released' | 'superseded';
  text: string;
};
export type ChainView = { app: string; displayName?: string; releases: ChainRelease[]; chain: Chain | null; traces?: TracesConfig | null };

// ---- CVE impact analysis (CVE impact CRDs) ----
export type CveImpactRow = {
  app: string; component: string; environment: string; namespace: string; image: string; digest?: string;
  package: string; ecosystem: string; version: string; state: 'vulnerable' | 'fixed';
  fixVersion?: string | null; fixKind?: 'upstream' | 'lightwell-backport' | null;
  evidence: { source: string; sbom?: string; revision?: string };
  /** the CVE this row is about (set by the page when several CVEs are shown) */
  cve?: string;
};
export type CveAdvisory = {
  name: string; id: string; severity?: string; cvss?: string; source?: string; summary?: string; details?: string;
  published?: string; received?: string; references: { type?: string; url: string }[];
  packages: { ecosystem: string; name: string; fixed: string[]; backports: { line: string; version: string }[] }[];
  impact: CveImpactRow[]; unscanned: { app: string; environment: string; component: string }[];
  summaryCounts: { vulnerable?: number; fixed?: number; affectedApps?: string[]; unscanned?: number };
  lastAnalyzed?: string;
};
export type CveApp = {
  name: string; displayName: string; project: string; delivery?: string;
  environments: { name: string; namespace: string }[]; dashboardApp?: string | null;
  /** who remediates it when not EagleEye's flows (renovate), and its policy file */
  owner?: string; policyUrl?: string;
};
/** A run of the agent, or of a check, on a change's red path. */
/** run: the flow run (namespace/name) whose documents can be read, for an agent's run. */
export type AdaptRun = {
  name: string; url?: string; state: string; mode?: string; at?: string; run?: string;
  /** where the run is seen in other tools (its sandbox in OpenShell...) */
  links?: { title: string; url: string }[];
};

/** A change's red path: failed checks, the agent's plan (issue), its approval (a command), the fixes. */
export type Adapt = {
  failed?: AdaptRun;
  plan?: AdaptRun;
  issue?: { iid: string; title?: string; url: string; state?: string; author?: string };
  approval?: { command: string; by?: string; at: string; url?: string };
  fixes?: AdaptRun[];
  checks?: AdaptRun;
};

export type CampaignTarget = {
  adapt?: Adapt;
  app: string; project?: string; phase: string; message?: string; branch?: string; tests?: string;
  /** why the status is what it is (a skip, a lost fix), and where to see it */
  note?: { text: string; url?: string };
  patch?: { component: string; package: string; from: string; to: string }[];
  issue?: { iid: number | string; url: string };
  mergeRequest?: { iid: number; url: string; title: string; state: string; checks: string | Record<string, { status: string; description?: string; url?: string }>; draft?: boolean;
    mergedBy?: string; mergedAt?: string; mergeCommit?: string; author?: string; labels: string[];
    commitUrl?: string; mergeCommitUrl?: string };
  pipelineRun?: { name: string; status: string; url: string; message?: string };
  environments?: { name: string; namespace: string; state: string; versions: string[]; release?: string }[];
  /** what a merged fix waits for: the next environment and its promotion MR */
  /** agent flow (controller): the plan issue, who approved, the change, retries, the agent's Jobs */
  plan?: { legacy?: boolean; issue?: { iid: number; url: string }; fix?: string; summary?: string; job?: string; at?: string };
  /** where: the tool the approval is given in (Ansible Orchestrator), url: its page there */
  approval?: { legacy?: boolean; by?: string; at?: string; comment?: string; where?: string; url?: string; waiting?: boolean };
  code?: { legacy?: boolean; branch?: string; commit?: string; mr?: number; localChecks?: string; job?: string };
  retries?: { name: string; sha?: string; status?: string; summary?: string; checks?: string[] }[];
  jobs?: { phase: string; name: string }[];
  /** the app's main pipeline run on the merge commit (dashboard API) */
  build?: { name?: string; status?: string; url?: string; start?: string } | null;
  next?: { env: string; kind: 'merge' | 'promote' | 'build' | 'verify' | 'deploy'; url?: string | null; iid?: number | null } | null;
  /** the flow's phases in order (plan, change, checks, approval, merge, build, deploy): the steps follow it */
  order?: string[];
  /** the run that started the campaign (a publication) */
  start?: { run: string; state: string; url?: string };
  /** the conductor's executions behind it (AO workflows: Start, Merged, Deploy) */
  runs?: { name: string; state: string; url: string; tool: string; phase?: string }[];
};
export type Campaign = {
  name: string; created: string; advance: number;
  spec: { advisories: string[]; targets: { app: string }[]; strategy?: string; stepMode?: boolean; requestedBy?: string };
  status: { phase?: string; summary?: string; progress?: string; paused?: string | null; stepsTaken?: number;
    targets?: CampaignTarget[]; updated?: string;
    /** the page of the run behind the campaign (its flow run) */
    link?: string;
    /** its runs (namespace/name), the one it is read from first: present when it can be removed from the view */
    runs?: string[] };
};
export type CveView = { advisories: CveAdvisory[]; apps: CveApp[]; campaigns: Campaign[]; canPatch: boolean; gitlabUrl: string };
export type SbomView = {
  id: string; name?: string; ingested?: string; gitlabUrl?: string | null;
  labels: { app?: string; component?: string; digest?: string; revision?: string; image?: string; pipelinerun?: string; source?: string };
  packages: { name?: string; version?: string; purl?: string }[];
};
