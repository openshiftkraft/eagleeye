import {
  Alert,
  Button,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  Checkbox,
  Content,
  EmptyState,
  EmptyStateBody,
  Flex,
  FlexItem,
  Icon,
  Label,
  LabelGroup,
  Modal,
  Pagination,
  ModalBody,
  ModalFooter,
  ModalHeader,
  PageSection,
  SearchInput,
  Spinner,
  Switch,
  Tab,
  TabTitleIcon,
  TabTitleText,
  Tabs,
  Title,
  ToggleGroup,
  ToggleGroupItem,
  Tooltip,
} from '@patternfly/react-core';
import {
  AnsibleTowerIcon, CheckCircleIcon, ExclamationCircleIcon, ExclamationTriangleIcon, EyeIcon, HandPaperIcon, InProgressIcon, LongArrowAltRightIcon,
  OutlinedCircleIcon, OutlinedQuestionCircleIcon, BriefcaseMedicalIcon, ShieldAltIcon, SyncAltIcon, TrashIcon,
} from '@patternfly/react-icons';
import { ExpandableRowContent, Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { Fragment, useEffect, useMemo, useState } from 'react';
import type { FC, ReactNode } from 'react';
import { Link, useSearchParams } from 'react-router';

import { advanceCampaign, deleteCampaign, fetchCve, fetchRunDocuments, startCampaign, usePolled } from './api';
import type { RunDocument } from './api';
import { AgentSandbox } from './AgentSandbox';
import { AgentLive } from './AgentLive';
import { Markdown } from './Markdown';
import { BOXED, Ext, When, envTitle } from './EnvironmentView';
import { MultiPicker } from './SearchSelect';
import { chainPath } from './TraceabilityChainPage';
import { BASE, SBOM } from './plugin';
import type { Adapt, AdaptRun, Campaign, CampaignTarget, CveAdvisory, CveApp, CveImpactRow, CveView } from './types';

const Muted: FC<{ children: ReactNode }> = ({ children }) => <Content component="small">{children}</Content>;

const Help: FC<{ text: string }> = ({ text }) => (
  <Tooltip content={text}>
    <span tabIndex={0} aria-label={text} style={{ marginLeft: 6, cursor: 'help', color: 'var(--pf-t--global--icon--color--subtle)' }}>
      <OutlinedQuestionCircleIcon />
    </span>
  </Tooltip>
);

/** Console pages of an environment: its workloads (list view), and the pods of one Deployment in it. */
const projectUrl = (ns: string) => `/k8s/cluster/projects/${ns}/workloads?view=list`;
const podsUrl = (ns: string, deployment: string) => `/k8s/ns/${ns}/deployments/${deployment}/pods`;

const SEVERITY: Record<string, 'red' | 'orange' | 'yellow' | 'grey'> = {
  CRITICAL: 'red', HIGH: 'red', MODERATE: 'orange', LOW: 'yellow',
};
const PHASE: Record<string, 'blue' | 'green' | 'orange' | 'red' | 'grey' | 'purple'> = {
  Planning: 'blue', AwaitingApproval: 'orange', Coding: 'blue', Checking: 'blue', Retrying: 'purple', NeedsPerson: 'orange',
  Paused: 'grey', Remediating: 'blue', AwaitingReview: 'orange', NeedsAgent: 'purple', Delivering: 'blue',
  Completed: 'green', Failed: 'red', Superseded: 'grey',
};
const PHASE_TEXT: Record<string, string> = {
  Planning: 'agent planning', AwaitingApproval: 'waiting for plan approval', Coding: 'agent making the change',
  Checking: 'checks running', Retrying: 'agent fixing a check', NeedsPerson: 'needs a person',
  Paused: 'paused', Remediating: 'bot is patching', AwaitingReview: 'waiting for review', NeedsAgent: 'handed to the agent',
  Delivering: 'being delivered', Completed: 'patched everywhere', Failed: 'failed', Superseded: 'replaced by a newer fix',
};

/** One environment cell: the version running there, red if vulnerable, green if fixed. */
const VersionCell: FC<{ rows: CveImpactRow[] }> = ({ rows }) => {
  if (!rows.length) return <Muted>not present</Muted>;
  return (
    <LabelGroup>
      {rows.map((r) => (
        <Tooltip key={`${r.package}${r.digest}`} content={
          <div>
            <div>{r.package} {r.version} in {r.image}</div>
            <div>image {r.digest?.slice(0, 19)}</div>
            <div>runs in {r.namespace} (click for the image's SBOM)</div>
            <div>evidence: SBOM {r.evidence.sbom?.slice(-12)}{r.evidence.revision ? `, built from ${r.evidence.revision.slice(0, 8)}` : ''}</div>
            {r.fixVersion && <div>fix: {r.fixVersion} ({r.fixKind === 'lightwell-backport' ? 'Lightwell backport' : 'upstream'})</div>}
          </div>
        }>
          <Link to={r.digest ? `${SBOM}?digest=${encodeURIComponent(r.digest)}&package=${encodeURIComponent(r.package)}`
            + `${r.cve ? `&cve=${encodeURIComponent(r.cve)}` : ''}&state=${r.state}`
            : podsUrl(r.namespace, r.component)}>
            <Label isCompact isClickable color={r.state === 'vulnerable' ? 'red' : 'green'}
              icon={r.state === 'vulnerable' ? <ExclamationCircleIcon /> : <CheckCircleIcon />}>
              {r.version}{r.state === 'vulnerable' && r.fixVersion ? ` → ${r.fixVersion}` : ''}
            </Label>
          </Link>
        </Tooltip>
      ))}
    </LabelGroup>
  );
};

/** One app: components × environments for the selected CVEs. */
const AppImpact: FC<{
  app: CveApp; rows: CveImpactRow[]; selected: boolean; onSelect?: (v: boolean) => void; canPatch: boolean;
}> = ({ app, rows, selected, onSelect, canPatch }) => {
  const comps = Array.from(new Set(rows.map((r) => `${r.component}|${r.package}`)));
  const vulnerable = rows.some((r) => r.state === 'vulnerable');
  return (
    <Card isCompact isSelected={selected} style={{ ...BOXED, marginBottom: 'var(--pf-t--global--spacer--md)',
      ...(selected ? { borderColor: 'var(--pf-t--global--border--color--clicked)' } : {}) }}>
      <CardHeader actions={{
        actions: onSelect && (app.owner ? (
          <To href={app.policyUrl}><Label isCompact color="grey" isClickable={!!app.policyUrl}>updated by {ownerName(app.owner)}</Label></To>
        ) : (
          <Tooltip content={!vulnerable ? 'Nothing vulnerable to patch' : !canPatch ? 'Starting a patch needs the cve-operator role' : 'Select to patch this application'}>
            <Checkbox id={`sel-${app.name}`} label="Patch" isChecked={selected} isDisabled={!vulnerable || !canPatch}
              onChange={(_e, v) => onSelect(v)} />
          </Tooltip>
        )),
      }}>
        <CardTitle>
          {app.dashboardApp ? <Link to={`${BASE}/${app.dashboardApp}`}>{app.displayName}</Link> : app.displayName}{' '}
          <Label isCompact color={vulnerable ? 'red' : 'green'}>{vulnerable ? 'vulnerable' : 'fixed'}</Label>
        </CardTitle>
      </CardHeader>
      <CardBody>
        <Table aria-label={`impact on ${app.name}`} variant="compact">
          <Thead>
            <Tr>
              <Th>Component</Th>
              <Th>CVE</Th>
              <Th>Package</Th>
              {app.environments.map((e) => (
                <Th key={e.name}>
                  <Link to={projectUrl(e.namespace)}>{envTitle(e.name)}</Link> <Muted>{e.namespace}</Muted>
                </Th>
              ))}
            </Tr>
          </Thead>
          <Tbody>
            {comps.map((key) => {
              const [comp, pkg] = key.split('|');
              return (
                <Tr key={key}>
                  <Td>{comp}</Td>
                  <Td>
                    {Array.from(new Set(rows.filter((r) => r.component === comp && r.package === pkg).map((r) => r.cve)))
                      .map((id) => <div key={id}>{id}</div>)}
                  </Td>
                  <Td><code>{pkg}</code></Td>
                  {app.environments.map((e) => (
                    <Td key={e.name}>
                      <VersionCell rows={rows.filter((r) => r.component === comp && r.package === pkg && r.environment === e.name)} />
                    </Td>
                  ))}
                </Tr>
              );
            })}
          </Tbody>
        </Table>
      </CardBody>
    </Card>
  );
};

const TARGET_PHASE: Record<string, ['blue' | 'green' | 'orange' | 'red' | 'grey' | 'purple', string]> = {
  pending: ['blue', 'In progress'], publishing: ['blue', 'In progress'], planning: ['blue', 'In progress'], 'plan-review': ['orange', 'Waiting for approval'],
  coding: ['blue', 'In progress'], checks: ['blue', 'In progress'], retrying: ['purple', 'Agent fixing a check'],
  review: ['orange', 'Waiting for merge'], 'promotion-review': ['orange', 'Waiting for approval'], delivering: ['blue', 'In progress'], remediating: ['blue', 'In progress'],
  paused: ['grey', 'Paused'], 'needs-agent': ['purple', 'With the agent'], 'needs-person': ['orange', 'Needs a person'],
  patched: ['green', 'Done'], failed: ['red', 'Failed'], superseded: ['grey', 'Superseded'],
  // done, and what runs now: not known yet, vulnerable again; an app the run left out
  deployed: ['blue', 'Deployed'], regressed: ['red', 'Vulnerable again'], skipped: ['grey', 'Skipped'],
};

type Variant = 'default' | 'success' | 'info' | 'pending' | 'warning' | 'danger';
type Step = {
  title: string; href?: string; variant: Variant; current?: boolean; description?: ReactNode; descHref?: string; manual?: boolean;
  /** the phase it stands for, when not its title (environments: deploy) */
  key?: string;
  /** shown in the box whatever its state (the conductor's runs, each with its link) */
  extra?: ReactNode;
};

/** An internal console path opens in place, anything else (GitLab) in a new tab. */
const ownerName = (o: string) => (o === 'renovate' ? 'Renovate' : o);

const To: FC<{ href?: string; children: ReactNode }> = ({ href, children }) =>
  !href ? <>{children}</> : href.startsWith('/') ? <Link to={href}>{children}</Link>
    : <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>;

// an agent run: a console path given by the API (a TaskRun), or the run in its own tool (a URL)
const jobPath = (name?: string) => (name && /^(\/|https?:\/\/)/.test(name) ? name : undefined);

/** A change's red path, each step linking to where it happens: the checks that failed (their
 *  pipeline run), the agent's plan (its issue), the approval (the comment), the agent's fix (its
 *  run), the checks of the fix. */
/** Where an MR's checks are seen: a check's own run (the conductor reports one per check), else
 *  the MR (its checks are not GitLab pipelines). */
const checksUrl = (mr?: CampaignTarget['mergeRequest']) => {
  if (!mr) return undefined;
  const runs = typeof mr.checks === 'object' && mr.checks ? Object.values(mr.checks).map((c) => c.url).filter(Boolean) : [];
  return runs[0] || mr.url;
};

const adaptSteps = (ad: Adapt, ph: string, lastFix: AdaptRun | undefined, runVariant: (s?: string) => Step['variant'],
  mr?: CampaignTarget['mergeRequest']): Step[] => {
  const spin = (label: string) => <Spinner size="md" aria-label={label} />;
  // what an agent's run does: live while it goes on, its log after
  const live = (r?: AdaptRun) => !!r?.run;
  const going = (r?: AdaptRun) => r?.state === 'Running' || r?.state === 'Pending';
  // the agent's traces (its fix run's "Traces" link: OpenShift's Observe -> Traces, this run's spans;
  // the plan is an analysis, with no agent and no traces)
  const traces = (r?: AdaptRun) => {
    const url = r?.links?.find((l) => l.title === 'Traces')?.url;
    return url ? <Ext href={url}>Traces</Ext> : undefined;
  };
  return [
    {
      title: 'Checks', key: 'checks', href: ad.failed?.url || checksUrl(mr),
      variant: ad.failed ? 'danger' : 'info', current: ph === 'needs-person' && !ad.plan,
      description: ad.failed ? 'failed' : undefined, descHref: ad.failed?.url,
    },
    {
      title: 'Plan', key: 'plan', href: ad.issue?.url || ad.plan?.url,
      variant: ad.issue ? 'success' : runVariant(ad.plan?.state), current: ph === 'agent-planning',
      description: ph === 'agent-planning' ? spin('the agent is writing the plan') : undefined, descHref: ad.plan?.url,
    },
    {
      title: 'Approval', key: 'approval', manual: true, href: ad.approval?.url || ad.issue?.url,
      variant: ad.approval ? 'success' : ph === 'plan-review' ? 'warning' : 'pending', current: ph === 'plan-review',
      descHref: ad.approval?.url || ad.issue?.url,
    },
    {
      // the agent's run where it happens (its sandbox), else its flow run
      title: 'Fix', key: 'fix', href: lastFix?.links?.[0]?.url || lastFix?.url,
      // and the rules its sandbox proposed, which a person approves before it is resumed
      extra: live(lastFix) ? <>
        <AgentLive key={`live-${lastFix!.run}`} run={lastFix!.run!} label={going(lastFix) ? 'Live' : 'Log'} />
        <AgentSandbox key={`sandbox-${lastFix!.run}`} run={lastFix!.run!} />
        {traces(lastFix)}
      </> : traces(lastFix),
      variant: runVariant(lastFix?.state), current: ph === 'fixing',
      description: ph === 'fixing' ? spin('the agent is fixing the change') : lastFix?.state === 'Failed' ? 'failed' : undefined,
      descHref: lastFix?.links?.[0]?.url || lastFix?.url,
    },
    {
      title: 'Checks', key: 'rechecks', href: ad.checks?.url,
      variant: runVariant(ad.checks?.state), current: !!ad.checks && ad.checks.state !== 'Succeeded',
      description: ad.checks?.state === 'Running' ? spin('checks running') : ad.checks?.state === 'Failed' ? 'failed' : undefined,
      descHref: ad.checks?.url,
    },
  ];
};

/** The steps of one app's remediation, each one real action with a link to its evidence:
 *  plan (issue) -> approval (comment) -> change (MR) -> checks -> merge -> build -> each environment. */
const stepsOf = (t: CampaignTarget, app?: CveApp): Step[] => {
  const mr = t.mergeRequest;
  const merged = mr?.state === 'merged';
  const legacy = !!t.plan?.legacy;
  const issueUrl = t.plan?.issue?.url || t.issue?.url;
  const job = (phase: string) => jobPath([...(t.jobs || [])].reverse().find((j) => j.phase === phase)?.name);
  const checks = mr ? checksOf(mr.checks) : undefined;
  const lastRetry = (t.retries || [])[(t.retries || []).length - 1];
  const chain = merged && mr?.mergeCommit && app?.dashboardApp ? releasePath(app, mr.mergeCommit) : undefined;
  const envs = t.environments || [];
  const built = merged && (t.next?.kind !== 'build' || envs.some((e) => e.state === 'patched'));
  const ph = t.phase;
  const pub = t.start?.state;
  const ad = t.adapt;
  const lastFix = ad?.fixes?.[(ad.fixes?.length || 0) - 1];
  const runVariant = (s?: string) => (s === 'Succeeded' ? 'success' : s === 'Failed' ? 'danger' : s ? 'info' : 'pending');
  const steps: Step[] = [
    // the publication that starts the flow (a PipelineRun the person started), when there is one
    ...(t.start ? [{
      title: 'Publish', key: 'publish', href: t.start.url,
      variant: pub === 'Succeeded' ? 'success' : pub === 'Failed' ? 'danger' : 'info',
      current: pub !== 'Succeeded' && pub !== 'Failed',
      description: pub === 'Failed' ? 'failed' : pub !== 'Succeeded' ? <Spinner size="md" aria-label="publishing the remediated build" /> : undefined,
      descHref: t.start.url,
    } as Step] : []),
    {
      // Prepare is the flow's own run (the tickets it opens are in the traceability chain); a plan is its issue
      title: (t.order || []).includes('prepare') ? 'Prepare' : 'Plan', key: (t.order || []).includes('prepare') ? 'prepare' : 'plan',
      href: (t.order || []).includes('prepare') ? job('plan') || issueUrl : issueUrl || job('plan'),
      variant: issueUrl || legacy ? 'success' : ph === 'failed' ? 'danger' : ph === 'planning' ? 'info' : 'pending',
      current: ph === 'planning', description: ph === 'planning' ? <Spinner size="md" aria-label="preparing" /> : undefined, descHref: job('plan'),
    },
    ...(!ad ? [{
      // approved on the plan issue, or in the tool the flow delegates the approval to (AO)
      title: 'Approval', manual: true, href: t.approval?.url || issueUrl,
      variant: t.approval && !t.approval.waiting ? 'success' : ph === 'plan-review' || t.approval?.waiting ? 'warning' : 'pending',
      current: ph === 'plan-review',
      description: ph === 'plan-review' ? (t.approval?.where ? `approve the plan in ${t.approval.where}` : 'comment "Approved" on the plan issue')
        : undefined,
      descHref: t.approval?.url || issueUrl,
    } as Step] : []),
    {
      // the commit that makes the change (the merge request is the Merge step's)
      title: 'Change', href: mr?.commitUrl || (mr ? `${mr.url}/diffs` : job('code')),
      variant: mr ? 'success' : ph === 'coding' ? 'info' : ph === 'failed' && t.approval ? 'danger' : 'pending',
      current: ph === 'coding', description: ph === 'coding' ? <Spinner size="md" aria-label="making the change" /> : undefined, descHref: job('code'),
    },
    ...(ad ? adaptSteps(ad, ph, lastFix, runVariant, mr) : [{
      title: 'Checks', href: checksUrl(mr),
      variant: merged || checks === 'success' ? 'success' : ph === 'retrying' ? 'info' : ph === 'needs-person' || checks === 'failed'
        ? 'danger' : mr ? 'info' : 'pending',
      current: ['checks', 'retrying', 'needs-person'].includes(ph),
      description: ph === 'needs-person' ? 'failed'
        : ph === 'checks' || ph === 'retrying' ? <Spinner size="md" aria-label="checks running" /> : undefined,
      descHref: ph === 'retrying' ? jobPath(lastRetry?.name) : checksUrl(mr),
    } as Step]),
    {
      // the merge request to merge while it waits, then the merge commit it made
      title: 'Merge', href: merged && mr?.mergeCommitUrl ? mr.mergeCommitUrl : mr?.url,
      variant: merged ? 'success' : ph === 'review' ? 'warning' : 'pending',
      current: ph === 'review', descHref: mr?.url,
    },
    {
      title: 'Build', href: t.build?.url,
      variant: built ? 'success' : merged ? 'info' : 'pending',
      // a spinner, linking to the build's PipelineRun
      current: merged && !built,
      description: merged && !built ? <Spinner size="md" aria-label="the app's pipeline is building" /> : undefined,
      descHref: t.build?.url,
    },
    ...envs.map((e): Step => {
      const isNext = !!built && t.next?.env === e.name;
      const kind = t.next?.kind;
      return {
        title: envTitle(e.name),
        href: e.state === 'patched' ? (e.release && app?.dashboardApp ? releasePath(app, e.release) : chain)
          : isNext && kind === 'merge' ? t.next?.url || undefined : chain,
        variant: e.state === 'patched' ? 'success' : isNext ? (kind === 'merge' ? 'warning' : 'info') : 'pending',
        current: isNext,
        description: isNext && kind !== 'merge' ? <Spinner size="md" aria-label="deploying" /> : undefined,
        descHref: isNext && (kind === 'merge' || kind === 'deploy') ? t.next?.url || undefined : chain,
        key: 'deploy',
      };
    }),
  ];
  // the flow's own order (Lightwell: the approval policy decides after the checks)
  const order = t.order || [];
  const rank = (st: Step) => {
    const i = order.indexOf(st.key || st.title.toLowerCase());
    return i < 0 ? order.length : i;
  };
  // a flow's order names its steps: those it does not name are not part of it
  const ordered = order.length
    ? steps.filter((st) => order.includes(st.key || st.title.toLowerCase())).sort((a, b) => rank(a) - rank(b))
    : steps;
  // each conductor run (an Ansible Orchestrator workflow) on the step where it happens: the first
  // step of its phase (deploy: the first environment)
  const runs = t.runs || [];
  const taken = new Set<string>();
  return ordered.map((st) => {
    const k = st.key || st.title.toLowerCase();
    const mine = runs.filter((r) => r.phase === k && !taken.has(r.url));
    if (!mine.length) return st;
    mine.forEach((r) => taken.add(r.url));
    return {
      ...st,
      extra: (
        // the conductor's run, in its own box: the Ansible icon, its workflow, its state
        <div style={{
          marginTop: 'var(--pf-t--global--spacer--sm)', padding: 'var(--pf-t--global--spacer--xs) var(--pf-t--global--spacer--sm)',
          border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: 'var(--pf-t--global--border--radius--small)',
          background: 'var(--pf-t--global--background--color--primary--default)',
          fontSize: 'var(--pf-t--global--font--size--body--sm)', textAlign: 'center',
        }}>
          {mine.map((r) => (
            <div key={r.url} style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 'var(--pf-t--global--spacer--xs)' }}>
              <Icon isInline aria-label={r.tool} title={r.tool}><AnsibleTowerIcon /></Icon>
              <To href={r.url}>{r.name.replace(/^.*—\s*/, '')}</To>
              {r.state === 'Running' ? <Spinner size="sm" aria-label={`${r.name} in progress`} />
                : <StepState variant={r.state === 'Succeeded' ? 'success' : r.state === 'Failed' ? 'danger' : 'pending'} word={r.state.toLowerCase()} />}
            </div>
          ))}
        </div>
      ),
    };
  });
};

/** A step's state: green tick when done, the status colours otherwise. */
const StepState: FC<{ variant: Variant; word: string }> = ({ variant, word }) => {
  switch (variant) {
    case 'success':
      return <Icon isInline status="success" title={word}><CheckCircleIcon /></Icon>;
    case 'info':
      return <Icon isInline status="info" title={word}><InProgressIcon /></Icon>;
    case 'warning':
      return <Icon isInline status="warning" title={word}><ExclamationTriangleIcon /></Icon>;
    case 'danger':
      return <Icon isInline status="danger" title={word}><ExclamationCircleIcon /></Icon>;
    default:
      return <Icon isInline title={word} style={{ color: 'var(--pf-t--global--icon--color--subtle)' }}><OutlinedCircleIcon /></Icon>;
  }
};

const RemediationSteps: FC<{ t: CampaignTarget; app?: CveApp }> = ({ t, app }) => {
  const word: Record<Variant, string> = {
    success: 'done', info: 'in progress', warning: 'waiting', danger: 'failed', pending: 'not started', default: 'not started',
  };
  return (
    <>
    {/* the steps as a workflow: a box per step with its state inside, arrows between them */}
    <div role="list" aria-label={`remediation steps of ${t.app}`}
      style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'stretch', gap: 'var(--pf-t--global--spacer--sm)' }}>
      {stepsOf(t, app).map((st, i) => (
        <Fragment key={st.title}>
          {i > 0 && (
            <Icon size="lg" aria-hidden="true" style={{ alignSelf: 'center', flex: 'none', color: 'var(--pf-t--global--icon--color--subtle)' }}><LongArrowAltRightIcon /></Icon>
          )}
          <div role="listitem" aria-current={st.current ? 'step' : undefined} style={{
            border: `${st.current ? 2 : 1}px solid var(--pf-t--global--border--color--${st.current ? 'hover' : 'default'})`,
            borderRadius: 'var(--pf-t--global--border--radius--small)',
            padding: 'var(--pf-t--global--spacer--md)',
            flex: '1 1 0', minWidth: 110, textAlign: 'center', position: 'relative',
            background: 'var(--pf-t--global--background--color--secondary--default)',
            fontSize: 'var(--pf-t--global--font--size--body--lg)',
          }}>
            {st.manual && (
              <HandPaperIcon aria-label="manual step" style={{
                position: 'absolute', top: 'var(--pf-t--global--spacer--xs)', right: 'var(--pf-t--global--spacer--xs)',
              }} />
            )}
            <span style={{ whiteSpace: 'nowrap' }}>
              {/* a step not reached yet: just its name */}
              {st.variant !== 'pending' && st.variant !== 'default' && <><StepState variant={st.variant} word={word[st.variant]} />{' '}</>}
              <To href={st.href}>{st.title}</To>
            </span>
            {['info', 'warning', 'danger'].includes(st.variant) && (
              <div style={{ fontSize: 'var(--pf-t--global--font--size--body--sm)' }}>
                <div>{word[st.variant]}</div>
                {st.description && <div><To href={st.descHref}>{st.description}</To></div>}
              </div>
            )}
            {st.extra}
          </div>
        </Fragment>
      ))}
    </div>
    </>
  );
};

/** Where a merged fix's release can be followed: its Traceability chain (GitOps Promoter apps), else the
 *  app's Release Dashboard page (deployments per environment). */
const releasePath = (app: CveApp, sha: string) =>
  app.delivery === 'gitops-promoter' || app.delivery === 'argocd' ? chainPath(app.dashboardApp as string, sha) : `${BASE}/${app.dashboardApp}`;

/** One word for an MR's checks: each required check reports separately (app pipeline, cve-verify). */
const checksOf = (checks?: string | Record<string, { status: string }>) => {
  if (!checks || typeof checks === 'string') return checks || 'none';
  const vals = Object.values(checks).map((c) => c.status);
  return vals.includes('failed') ? 'failed' : vals.some((v) => ['running', 'pending', 'created'].includes(v)) ? 'running'
    : vals.length ? 'success' : 'none';
};

/** Environment names of several apps in one promotion order: each app's own order is kept (dev before qa
 *  before prod) and an environment only some apps have is placed after the ones that precede it. */
const byPromotionOrder = (lists: string[][]) => {
  const out: string[] = [];
  for (const list of lists) {
    list.forEach((name, i) => {
      if (out.includes(name)) return;
      const prev = list.slice(0, i).reverse().find((p) => out.includes(p));
      out.splice(prev ? out.indexOf(prev) + 1 : 0, 0, name);
    });
  }
  return out;
};

/** A campaign's applications: one row per app, its environments, and its traceability (collapsed). */
const TargetsTable: FC<{ targets: CampaignTarget[]; apps: CveApp[] }> = ({ targets, apps }) => {
  const envs = byPromotionOrder(targets.map((t) => (t.environments || []).map((e) => e.name)));
  // each app's steps hidden until opened
  const [opened, setOpened] = useState<string[]>([]);
  const cols = 4 + envs.length;
  return (
    <Table aria-label="applications in this campaign" variant="compact">
      <Thead hasNestedHeader>
        <Tr>
          <Th rowSpan={2} screenReaderText="Traceability" />
          <Th rowSpan={2}>Application</Th>
          <Th rowSpan={2}>Library</Th>
          <Th rowSpan={2}>Status</Th>
          {envs.length > 0 && <Th colSpan={envs.length}>Environments</Th>}
        </Tr>
        <Tr>
          {envs.map((e) => <Th key={e} isSubheader>{envTitle(e)}</Th>)}
        </Tr>
      </Thead>
      {targets.map((t, i) => {
        const app = apps.find((a) => a.name === t.app);
        const mr = t.mergeRequest;
        const [color, text] = TARGET_PHASE[t.phase] || ['blue', t.phase];
        const isOpen = opened.includes(t.app) && t.phase !== 'skipped';
        return (
          <Tbody key={t.app} isExpanded={isOpen}>
            <Tr>
              {t.phase === 'skipped' ? <Td /> : <Td expand={{ rowIndex: i, isExpanded: isOpen,
                onToggle: () => setOpened(isOpen ? opened.filter((x) => x !== t.app) : [...opened, t.app]) }} />}
              <Td dataLabel="Application">{app?.displayName || t.app}</Td>
              <Td dataLabel="Library">
                {(t.patch || []).map((p) => (
                  <div key={`${p.component}${p.package}`}>{p.package.split(':').pop()} {p.from} → <strong>{p.to}</strong></div>
                ))}
              </Td>
              <Td dataLabel="Status">
                {(() => {
                  const cur = stepsOf(t, app).find((x) => x.current);
                  const label = <To href={cur?.descHref || cur?.href}><Label isCompact color={color} isClickable={!!cur}>{text}</Label></To>;
                  return t.message ? <Tooltip content={t.message}>{label}</Tooltip> : label;
                })()}
                {t.note && <div><Muted><To href={t.note.url}>{t.note.text}</To></Muted></div>}
              </Td>
              {envs.map((name) => {
                const e = (t.environments || []).find((x) => x.name === name);
                if (!e) return <Td key={name} dataLabel={envTitle(name)}><Muted>N/A</Muted></Td>;
                return (
                  <Td key={name} dataLabel={envTitle(name)}>
                    <Tooltip content={e.versions.join(', ') || e.state}>
                      <Link to={e.state === 'patched' && mr?.mergeCommit && app?.dashboardApp
                        ? releasePath(app, e.release || mr.mergeCommit) : projectUrl(e.namespace)}>
                        {t.next?.env === name && t.next.kind === 'merge' ? (
                          <Label isCompact isClickable color="orange">waiting</Label>
                        ) : (
                          <Label isCompact isClickable color={e.state === 'patched' ? 'green' : e.state === 'vulnerable' ? 'red'
                            : e.state === 'verifying' ? 'blue' : 'grey'}>
                            {e.state}
                          </Label>
                        )}
                      </Link>
                    </Tooltip>
                  </Td>
                );
              })}
            </Tr>
            <Tr isExpanded={isOpen}>
              <Td colSpan={cols}>
                <ExpandableRowContent>
                  <div style={{ marginBottom: 'var(--pf-t--global--spacer--md)' }}>
                    <RemediationSteps t={t} app={app} />
                  </div>
                  <Table aria-label={`traceability of ${t.app}`} variant="compact" gridBreakPoint=""
                    style={{ border: '1px solid var(--pf-t--global--border--color--default)' }}>
                    <Thead>
                      <Tr>
                        <Th modifier="nowrap">Issue</Th>
                        <Th modifier="nowrap">Remediation run</Th>
                        <Th modifier="nowrap">Merge request</Th>
                        <Th modifier="nowrap">Opened by</Th>
                        <Th modifier="nowrap">Merged by</Th>
                        <Th modifier="nowrap">Traceability chain</Th>
                      </Tr>
                    </Thead>
                    <Tbody>
                      <Tr>
                        <Td>{t.issue ? <Ext href={t.issue.url}>#{t.issue.iid}</Ext> : '-'}</Td>
                        <Td>{t.pipelineRun ? <Link to={t.pipelineRun.url}>{t.pipelineRun.name}</Link> : '-'}</Td>
                        <Td>
                          {mr ? (
                            <>
                              <Ext href={mr.url}>!{mr.iid}</Ext>{' '}
                              <Label isCompact color={checksOf(mr.checks) === 'success' ? 'green' : checksOf(mr.checks) === 'failed' ? 'red' : 'blue'}>
                                checks {checksOf(mr.checks)}
                              </Label>
                            </>
                          ) : '-'}
                        </Td>
                        <Td>{mr?.author || '-'}</Td>
                        <Td>{mr?.mergedBy || '-'}</Td>
                        <Td>
                          {mr?.mergeCommit && app?.dashboardApp
                            ? <Link to={releasePath(app, mr.mergeCommit)} aria-label="Open the traceability chain"><EyeIcon /></Link> : '-'}
                        </Td>
                      </Tr>
                    </Tbody>
                  </Table>
                </ExpandableRowContent>
              </Td>
            </Tr>
          </Tbody>
        );
      })}
    </Table>
  );
};

/** One field of the campaign header: "Requested by alice". */
const Field: FC<{ name: string; children: ReactNode }> = ({ name, children }) => (
  <FlexItem>
    <Flex direction={{ default: 'column' }} rowGap={{ default: 'rowGapNone' }}>
      <div><Muted><strong>{name}</strong></Muted></div>
      <div>{children}</div>
    </Flex>
  </FlexItem>
);

/** A document of a run, named by its run when an agent's run wrote it. */
type Doc = RunDocument & { label?: string };

const CampaignCard: FC<{ c: Campaign; apps: CveApp[]; canPatch: boolean; onChange: () => void }> = ({ c, apps, canPatch, onChange }) => {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string>();
  const phase = c.status.phase || 'Pending';
  const runLink = c.status.link || `/eagleeye/runs/${c.name}`;
  const [confirm, setConfirm] = useState(false);
  const next = () => {
    setBusy(true);
    advanceCampaign(c.name).then(onChange).catch((e: Error) => setErr(e.message)).finally(() => setBusy(false));
  };
  // the run it is read from (none yet for the campaign just started)
  const run = c.status.runs?.[0];
  const remove = () => {
    if (!run) return;
    setBusy(true);
    deleteCampaign(run).then(() => { setConfirm(false); onChange(); })
      .catch((e: Error) => setErr(e.message)).finally(() => setBusy(false));
  };
  const title = c.spec.advisories.map((a) => a.toUpperCase()).join(', ');
  const key = (c.status.runs?.[0] || c.name).replace('/', '-');
  // the documents its runs wrote (the backport brief of each version published) and those of the
  // agent's runs on its changes (their conversation), read once per runs
  const agentRuns = (c.status.targets || []).flatMap((t) => [t.adapt?.plan, ...(t.adapt?.fixes || [])]
    .filter((r): r is AdaptRun => !!r?.run && (r.state === 'Succeeded' || r.state === 'Failed'))
    .map((r) => `${r.run}|${t.app.split('~')[0]} ${r.mode || ''}`.trim()));
  const runs = [...(c.status.runs || []), ...agentRuns].join(',');
  const [docs, setDocs] = useState<Doc[]>([]);
  const [shown, setShown] = useState<Doc>();
  useEffect(() => {
    let live = true;
    Promise.all((runs ? runs.split(',') : []).map((r) => {
      const [run, label] = r.split('|');
      return fetchRunDocuments(run).then((ds) => ds.map((d) => ({ ...d, label } as Doc))).catch(() => [] as Doc[]);
    })).then((all) => live && setDocs(all.flat()));
    return () => { live = false; };
  }, [runs]);
  const docTitles = docs.map((d) => d.title).filter((t, i, all) => all.indexOf(t) === i);
  // a document's name without its extension and package prefix: com.h2database_h2_2.1.214.rhlw-00001.md → 2.1.214.rhlw-00001;
  // an agent run's document is named by its app and mode: wire-transfer-svc plan
  const docLabel = (d: Doc) => {
    if (d.label) return d.label;
    const base = d.name.replace(/\.md$/, '');
    return docs.filter((x) => x.title === d.title).length > 1 ? base.split('_').pop() || base : base.split('_').slice(1).join(' ');
  };
  return (
    <Card isCompact style={{ ...BOXED, marginBottom: 'var(--pf-t--global--spacer--md)' }}>
      <CardHeader actions={{
        actions: (
          <>
            {c.status.paused && canPatch && (
              <Button variant="primary" size="sm" onClick={next} isLoading={busy} isDisabled={busy}>Next step</Button>
            )}
            {!!c.status.runs?.length && (
              <Button variant="plain" size="sm" aria-label="Delete campaign" icon={<TrashIcon />} onClick={() => setConfirm(true)} />
            )}
          </>
        ),
      }}>
        <CardTitle>
          <ShieldAltIcon /> {c.spec.advisories.map((a) => a.toUpperCase()).join(', ')}{' '}
          <Link to={runLink}><Label isCompact isClickable color={PHASE[phase] || 'blue'}>{PHASE_TEXT[phase] || phase}</Label></Link>
        </CardTitle>
        <Flex alignItems={{ default: 'alignItemsFlexStart' }} spaceItems={{ default: 'spaceItemsLg' }} style={{ marginTop: 4 }}>
          {c.status.progress && <Field name="Environments patched">{c.status.progress}</Field>}
          <Field name="Requested by">{c.spec.requestedBy || '?'}</Field>
          <Field name="Started"><When at={c.created} /></Field>
          <Field name="Campaign">{c.name}</Field>
          {c.spec.stepMode && <Field name="Mode">step by step</Field>}
          {docTitles.map((t) => (
            <Field key={t} name={t}>
              {docs.filter((d) => d.title === t).map((d, i) => (
                <Fragment key={d.name}>
                  {i > 0 && ', '}
                  <Button variant="link" isInline onClick={() => setShown(d)}>{docLabel(d)}</Button>
                </Fragment>
              ))}
            </Field>
          ))}
        </Flex>
      </CardHeader>
      <CardBody>
        {c.status.paused && <Alert variant="info" isInline isPlain title={`Paused before: ${c.status.paused}`} />}
        {err && <Alert variant="danger" isInline isPlain title={err} />}
        <TargetsTable apps={apps}
          targets={c.status.targets || c.spec.targets.map((t) => ({ app: t.app, phase: 'pending' } as CampaignTarget))} />
      </CardBody>
      <Modal variant="large" isOpen={!!shown} onClose={() => setShown(undefined)} aria-labelledby={`doc-${key}`}>
        <ModalHeader title={shown ? `${shown.title}: ${shown.label || shown.name.replace(/\.md$/, '').split('_').slice(1).join(' ')}` : ''} labelId={`doc-${key}`} />
        <ModalBody>{shown && <Markdown text={shown.markdown} />}</ModalBody>
      </Modal>
      <Modal variant="small" isOpen={confirm} onClose={() => setConfirm(false)} aria-labelledby={`delete-${key}`}>
        <ModalHeader title={`Delete campaign ${title}?`} labelId={`delete-${key}`} titleIconVariant="warning" />
        <ModalBody>{c.name} · <When at={c.created} /></ModalBody>
        <ModalFooter>
          <Button variant="danger" onClick={remove} isLoading={busy} isDisabled={busy}>Delete</Button>
          <Button variant="link" onClick={() => setConfirm(false)}>Cancel</Button>
        </ModalFooter>
      </Modal>
    </Card>
  );
};

const PatchModal: FC<{
  open: boolean; onClose: () => void; advisories: CveAdvisory[]; apps: CveApp[]; rows: CveImpactRow[];
  onStarted: (name: string, requestedBy: string, order?: string[]) => void;
}> = ({ open, onClose, advisories, apps, rows, onStarted }) => {
  const [stepMode, setStepMode] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string>();
  const changes = useMemo(() => {
    const seen = new Map<string, CveImpactRow>();
    rows.filter((r) => r.state === 'vulnerable').forEach((r) => seen.set(`${r.app}|${r.component}|${r.package}`, r));
    return Array.from(seen.values());
  }, [rows]);
  const go = () => {
    setBusy(true);
    setErr(undefined);
    startCampaign({ advisories: advisories.map((a) => a.name), targets: apps.map((a) => a.name), stepMode })
      .then((r) => { onStarted(r.name, r.requestedBy, r.order); onClose(); })
      .catch((e: Error) => setErr(e.message))
      .finally(() => setBusy(false));
  };
  return (
    <Modal variant="medium" isOpen={open} onClose={onClose} aria-labelledby="patch-title">
      <ModalHeader title={`Patch ${apps.length} application${apps.length > 1 ? 's' : ''}`} labelId="patch-title" />
      <ModalBody>
        <Content component="p">
          For each application, the bot <strong>cve-remediator</strong> opens an issue, bumps the library on a branch, runs
          the tests and opens a merge request. A maintainer reviews and merges; the app's own pipelines then build, sign and
          promote the fix. If the tests fail, the AI agent <strong>cve-agent</strong> takes over the branch.
        </Content>
        <Table aria-label="planned changes" variant="compact">
          <Thead><Tr><Th>Application</Th><Th>Component</Th><Th>Package</Th><Th>Change</Th></Tr></Thead>
          <Tbody>
            {changes.map((r) => (
              <Tr key={`${r.app}${r.component}${r.package}`}>
                <Td>{apps.find((a) => a.name === r.app)?.displayName || r.app}</Td>
                <Td>{r.component}</Td>
                <Td><code>{r.package}</code></Td>
                <Td>{r.version} → <strong>{r.fixVersion}</strong> <Muted>({r.fixKind === 'lightwell-backport' ? 'Lightwell backport' : 'upstream fix'})</Muted></Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
        <div style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
          <Switch id="step-mode" label="Step by step: pause before each step until “Next step”" isChecked={stepMode}
            onChange={(_e, v) => setStepMode(v)} />
        </div>
        {err && <Alert variant="danger" isInline title="Could not start the campaign" style={{ marginTop: 12 }}>{err}</Alert>}
      </ModalBody>
      <ModalFooter>
        <Button variant="primary" onClick={go} isLoading={busy} isDisabled={busy || !changes.length}>Start remediation</Button>
        <Button variant="link" onClick={onClose}>Cancel</Button>
      </ModalFooter>
    </Modal>
  );
};

/** The page anchor of a campaign, by one of its runs (namespace/name). */
const campaignAnchor = (run: string) => `campaign-${run.replace('/', '-')}`;

const SEV_ORDER = ['CRITICAL', 'HIGH', 'MODERATE', 'LOW'];
type Scope = 'vulnerable' | 'fixed' | 'unaffected';
const SCOPES: { key: Scope; label: string }[] = [
  { key: 'vulnerable', label: 'Vulnerable' }, { key: 'fixed', label: 'Fixed' }, { key: 'unaffected', label: 'Not affected' },
];
const scopeOf = (a: CveAdvisory): Scope =>
  (a.summaryCounts.vulnerable || 0) > 0 ? 'vulnerable' : (a.summaryCounts.fixed || 0) > 0 ? 'fixed' : 'unaffected';

/** Most urgent first: vulnerable with no campaign fixing it, then severity, then the furthest environment it
 *  runs in (an app's last environment, prod, first), then the number of apps, then the newest. */
export const byUrgency = (apps: CveApp[], fixing: Set<string>) => {
  const tier = (a: CveAdvisory) => ({ vulnerable: fixing.has(a.name) ? 1 : 0, fixed: 2, unaffected: 3 })[scopeOf(a)];
  const sev = (a: CveAdvisory) => { const i = SEV_ORDER.indexOf((a.severity || '').toUpperCase()); return i < 0 ? SEV_ORDER.length : i; };
  // 0 = the app's last environment (prod), 1 = the one before...
  const depth = (a: CveAdvisory) => Math.min(99, ...a.impact.filter((r) => r.state === 'vulnerable').map((r) => {
    const envs = apps.find((app) => app.name === r.app)?.environments || [];
    const i = envs.findIndex((e) => e.name === r.environment);
    return i < 0 ? 99 : envs.length - 1 - i;
  }));
  const key = (a: CveAdvisory) => [tier(a), sev(a), depth(a), -(a.summaryCounts.affectedApps?.length || 0)];
  return (x: CveAdvisory, y: CveAdvisory) => {
    const kx = key(x), ky = key(y);
    for (let i = 0; i < kx.length; i++) if (kx[i] !== ky[i]) return kx[i] - ky[i];
    return (y.received || y.published || '').localeCompare(x.received || x.published || '');
  };
};

// phases where a person has to act (approve the plan, review, merge)
const WAITING = ['AwaitingApproval', 'NeedsPerson', 'AwaitingReview'];
type CState = 'waiting' | 'moving' | 'failed' | 'completed' | 'superseded';
const CSTATES: { key: CState; label: string }[] = [
  { key: 'waiting', label: 'Waiting' }, { key: 'moving', label: 'Moving' },
  { key: 'failed', label: 'Failed' }, { key: 'completed', label: 'Completed' }, { key: 'superseded', label: 'Superseded' },
];
// target phases where a person has to act (approve the agent's plan, review and merge)
const WAITING_TARGET = ['plan-review', 'review', 'promotion-review'];
const cstateOf = (c: Campaign): CState => {
  const p = c.status.phase || '';
  if (p === 'Failed') return 'failed';
  if (p === 'Completed') return 'completed';
  if (p === 'Superseded') return 'superseded';
  return WAITING.includes(p) || (c.status.targets || []).some((t) => WAITING_TARGET.includes(t.phase || '')) ? 'waiting' : 'moving';
};
/** Campaigns needing a person first, then moving, then failed, then completed, then superseded. */
const campaignRank = (c: Campaign) => CSTATES.findIndex((s) => s.key === cstateOf(c));

/** CVE Remediation: which apps and environments run a vulnerable version, patch them, follow the fix. */
export const CveImpactPage: FC = () => {
  // every 3 seconds: steps and statuses show as they happen
  const view = usePolled<CveView>(fetchCve, 3000);
  const v = view.data;
  // the CVEs selected, by CVE id: the advisory naming one changes while it is remediated (the fix's own
  // advisory takes the place of the first), and a selection by its name would lose its campaigns
  const [picked, setPicked] = useState<string[] | null>(null);
  const [targets, setTargets] = useState<string[]>([]);
  // filters live in the URL: a filtered list can be shared
  const [params, setParams] = useSearchParams();
  const q = params.get('q') || '';
  const list = (k: string) => (params.get(k) || '').split(',').filter(Boolean);
  // states: vulnerable by default; none selected (state=all) shows every advisory
  const states = params.get('state') === 'all' ? [] : params.has('state') ? list('state') : ['vulnerable'];
  const sevs = list('severity');
  const envs = list('env');
  const appsF = list('app');
  const setParam = (k: string, val: string) => setParams((p) => {
    if (val) p.set(k, val); else p.delete(k);
    return p;
  }, { replace: true });
  const toggleIn = (k: string, cur: string[], x: string, on: boolean) =>
    setParam(k, (on ? [...cur, x] : cur.filter((y) => y !== x)).join(','));
  const toggleState = (x: Scope, on: boolean) => {
    const next = on ? [...states, x] : states.filter((y) => y !== x);
    setParam('state', next.length === 1 && next[0] === 'vulnerable' ? '' : next.join(',') || 'all');
  };
  const [modal, setModal] = useState(false);
  const [started, setStarted] = useState<string>();
  // the campaign just started, shown at once until EagleEye has recorded it (a few seconds)
  const [optimistic, setOptimistic] = useState<Campaign>();
  const tab = params.get('tab') === 'campaigns' ? 'campaigns' : 'advisories';
  const [page, setPage] = useState(1);
  const [perPage, setPerPage] = useState(20);
  // campaign filters: every state by default (a finished campaign stays listed); cstate=all shows them all
  const cq = params.get('cq') || '';
  const cstates: string[] = params.get('cstate') === 'all' ? [] : params.has('cstate') ? list('cstate') : CSTATES.map((s) => s.key);
  const capps = list('capp');
  const toggleCState = (x: CState, on: boolean) => {
    const next = on ? [...cstates, x] : cstates.filter((y) => y !== x);
    setParam('cstate', next.length === CSTATES.length ? '' : next.join(',') || 'all');
  };

  const advisories = v?.advisories || [];
  const sel = picked ?? [];  // nothing selected until the user picks CVEs
  const fixing = new Set((v?.campaigns || []).filter((c) => ['waiting', 'moving'].includes(cstateOf(c))).flatMap((c) => c.spec.advisories));
  const envNames = Array.from(new Set((v?.apps || []).flatMap((app) => app.environments.map((e) => e.name))));
  const inScope = advisories.filter((a) => !states.length || states.includes(scopeOf(a)));
  // an environment or app filter keeps the advisories with a row there (in a chosen state)
  const rowsMatch = (a: CveAdvisory) => (!envs.length && !appsF.length) || a.impact.some((r) =>
    (!states.length || states.includes(r.state)) && (!envs.length || envs.includes(r.environment)) &&
    (!appsF.length || appsF.includes(r.app)));
  const matching = inScope.filter((a) => rowsMatch(a) &&
    (!q || JSON.stringify([a.id, a.summary, a.packages, a.severity, a.source]).toLowerCase().includes(q.toLowerCase())));
  const sevCount = (s: string) => matching.filter((a) => (a.severity || '').toUpperCase() === s).length;
  const shown = matching.filter((a) => !sevs.length || sevs.includes((a.severity || '').toUpperCase()))
    .sort(byUrgency(v?.apps || [], fixing));
  const filtered = !!(q || sevs.length || envs.length || appsF.length || params.has('state'));
  const pages = Math.max(1, Math.ceil(shown.length / perPage));
  const pageNo = Math.min(page, pages); // filters can shrink the list under the current page
  const pageRows = shown.slice((pageNo - 1) * perPage, pageNo * perPage);
  const selAdvs = advisories.filter((a) => sel.includes(a.id));
  const rows = selAdvs.flatMap((a) => a.impact.map((r) => ({ ...r, cve: a.id })));
  // impacted = still runs a vulnerable version somewhere; an app fixed everywhere is no longer listed
  const affectedApps = (v?.apps || []).filter((app) => rows.some((r) => r.app === app.name && r.state === 'vulnerable'));
  // every campaign until CVEs are selected, then only theirs
  const recorded = v?.campaigns || [];
  const campaigns = (optimistic && !recorded.some((c) => c.name === optimistic.name) ? [optimistic, ...recorded] : recorded).filter((c) => !sel.length
    || c.spec.advisories.some((a) => sel.some((id) => id.toLowerCase() === a.toLowerCase()) || selAdvs.some((x) => x.name === a)))
    .sort((x, y) => campaignRank(x) - campaignRank(y) || (y.created || '').localeCompare(x.created || ''));
  const cveIds = (c: Campaign) => c.spec.advisories.map((n) => advisories.find((a) => a.name === n)?.id || n);
  const cMatching = campaigns.filter((c) => (!capps.length || c.spec.targets.some((t) => capps.includes(t.app))) &&
    (!cq || JSON.stringify([c.name, cveIds(c), c.spec.targets, c.spec.requestedBy]).toLowerCase().includes(cq.toLowerCase())));
  const cShown = cMatching.filter((c) => !cstates.length || cstates.includes(cstateOf(c)));
  const cFiltered = !!(cq || capps.length || params.has('cstate'));
  const clearCampaignFilters = () => setParams((p) => { ['cq', 'cstate', 'capp'].forEach((k) => p.delete(k)); return p; }, { replace: true });
  const setTab = (t: string) => setParam('tab', t === 'campaigns' ? t : '');
  const toggleAdv = (id: string, on: boolean) => setPicked(on ? [...sel, id] : sel.filter((n) => n !== id));
  // an advisory's impact: select it and go to its apps (vulnerable) or its campaigns (fixed)
  // ?run=<namespace>/<run> (from a flow page): that run's campaign, its CVEs selected and scrolled to
  const [search] = useSearchParams();
  const fromRun = search.get('run');
  const [opened, setOpened] = useState<string | null>(null);
  useEffect(() => {
    const run = fromRun;
    const c = run && run !== opened ? recorded.find((x) => x.status.runs?.includes(run)) : undefined;
    if (!run || !c) return;
    setOpened(run);
    setPicked(advisories.filter((a) => c.spec.advisories.some((x) => x === a.name || x.toLowerCase() === a.id.toLowerCase())).map((a) => a.id));
    setTab('campaigns');
    // once the tab has rendered
    setTimeout(() => document.getElementById(campaignAnchor(run))?.scrollIntoView({ behavior: 'smooth', block: 'start' }), 200);
  }, [fromRun, opened, recorded, advisories]);
  const focus = (id: string, section: string) => {
    setPicked([id]);
    setTab(section === 'remediation-campaigns' ? 'campaigns' : 'advisories');
    setTimeout(() => document.getElementById(section)?.scrollIntoView({ behavior: 'smooth', block: 'start' }), 200);
  };

  return (
    <>
      <DocumentTitle>CVE Remediation</DocumentTitle>
      <ListPageHeader title="CVE Remediation">
        <Button variant="plain" aria-label="Refresh" onClick={view.reload} icon={<SyncAltIcon />} />
      </ListPageHeader>
      <PageSection>
        <Content component="p">
          Advisories arrive from Lightwell. For each one, every enrolled application's running images are matched, through
          their SBOMs, against the affected versions: the matrix shows which version runs in each environment. Select the
          applications to patch; each fix goes through that application's own review and delivery, and this page follows
          it until it runs everywhere.
        </Content>
        {view.error && <Alert variant="danger" isInline title="Could not load CVE data">{view.error}</Alert>}
        {!v && !view.error && <Spinner size="lg" />}
        {started && <Alert variant="success" isInline title={`Remediation campaign ${started} started`} style={{ marginBottom: 16 }}
          actionClose={<Button variant="plain" onClick={() => setStarted(undefined)}>×</Button>} />}
        {v && (
          <Tabs activeKey={tab} onSelect={(_e, k) => setTab(String(k))} aria-label="CVE Remediation" mountOnEnter>
          <Tab eventKey="advisories" title={<><TabTitleIcon><ShieldAltIcon /></TabTitleIcon><TabTitleText>Advisories</TabTitleText></>}>
            <Title headingLevel="h2" size="lg" style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
              Advisories<Help text="Vulnerabilities received from Lightwell (or entered by the security team), in OSV form: affected package, versions, and the fixed versions, including Lightwell backports for older release lines." />
            </Title>
            <Flex spaceItems={{ default: 'spaceItemsMd' }} alignItems={{ default: 'alignItemsCenter' }} style={{ margin: '8px 0' }}>
              <SearchInput placeholder="Search CVE, package, severity" value={q} onChange={(_e, x) => setParam('q', x)}
                onClear={() => setParam('q', '')} style={{ width: 300 }} />
              <ToggleGroup isCompact aria-label="State">
                {SCOPES.map((s) => (
                  <ToggleGroupItem key={s.key} isSelected={states.includes(s.key)}
                    text={`${s.label} (${advisories.filter((a) => scopeOf(a) === s.key).length})`}
                    onChange={(_e, on) => toggleState(s.key, on)} />
                ))}
              </ToggleGroup>
              <ToggleGroup isCompact aria-label="Severity">
                {SEV_ORDER.map((s) => (
                  <ToggleGroupItem key={s} isSelected={sevs.includes(s)} isDisabled={!sevCount(s) && !sevs.includes(s)}
                    text={`${s[0]}${s.slice(1).toLowerCase()} (${sevCount(s)})`} onChange={(_e, on) => toggleIn('severity', sevs, s, on)} />
                ))}
              </ToggleGroup>
              {envNames.length > 1 && (
                <ToggleGroup isCompact aria-label="Environment">
                  {envNames.map((e) => (
                    <ToggleGroupItem key={e} isSelected={envs.includes(e)} text={envTitle(e)}
                      onChange={(_e, on) => toggleIn('env', envs, e, on)} />
                  ))}
                </ToggleGroup>
              )}
              {(v.apps.length > 1 || appsF.length > 0) && (
                <MultiPicker ariaLabel="Applications" placeholder="All applications" values={appsF}
                  onChange={(x) => setParam('app', x.join(','))}
                  items={v.apps.map((app) => ({ value: app.name, text: app.displayName, label: app.displayName, description: app.project }))} />
              )}
              {filtered && <Button variant="link" isInline onClick={() => setParams((p) => { ['q', 'state', 'severity', 'env', 'app'].forEach((k) => p.delete(k)); return p; }, { replace: true })}>Clear filters</Button>}
            </Flex>
            {advisories.length === 0 ? (
              <EmptyState titleText="No advisories yet" headingLevel="h3">
                <EmptyStateBody>Lightwell has not sent any advisory.</EmptyStateBody>
              </EmptyState>
            ) : shown.length === 0 ? (
              <Muted>No advisory matches.</Muted>
            ) : (
              <>
              <Table aria-label="advisories" variant="compact">
                <Thead>
                  <Tr>
                    <Th screenReaderText="select" />
                    <Th>CVE</Th><Th>Severity</Th><Th>Package</Th><Th>Fixed in</Th><Th>Impact</Th><Th>Received</Th>
                  </Tr>
                </Thead>
                <Tbody>
                  {pageRows.map((a, i) => (
                    <Tr key={a.name}>
                      <Td select={{ rowIndex: i, isSelected: sel.includes(a.id), onSelect: (_e, on) => toggleAdv(a.id, on) }} />
                      <Td>
                        <strong>{a.id}</strong>{' '}
                        {a.source === 'lightwell' && <Label isCompact color="purple">Lightwell</Label>}
                        <div><Muted>{a.summary}</Muted></div>
                        {a.references[0] && <Ext href={a.references[0].url}>advisory</Ext>}
                      </Td>
                      <Td><Label isCompact color={SEVERITY[a.severity || ''] || 'grey'}>{a.severity}{a.cvss ? ` ${a.cvss}` : ''}</Label></Td>
                      <Td>{a.packages.map((p) => <div key={p.name}><code>{p.name}</code> <Muted>{p.ecosystem}</Muted></div>)}</Td>
                      <Td>{a.packages.map((p) => (
                        <div key={p.name}>
                          {p.fixed.join(', ')}
                          {p.backports.length > 0 && <div><Muted>Lightwell backports: {p.backports.map((b) => `${b.line}.x → ${b.version}`).join(', ')}</Muted></div>}
                        </div>
                      ))}</Td>
                      <Td>
                        {(a.summaryCounts.vulnerable || 0) > 0 ? (
                          <Label isCompact color="red" isClickable onClick={() => focus(a.id, 'impacted-apps')}>
                            {a.summaryCounts.affectedApps?.length} app(s), {a.summaryCounts.vulnerable} running
                          </Label>
                        ) : (a.summaryCounts.fixed || 0) > 0 ? (
                          <Label isCompact color="green" isClickable onClick={() => focus(a.id, 'remediation-campaigns')}>fixed everywhere</Label>
                        ) : <Label isCompact color="grey">not affected</Label>}
                      </Td>
                      <Td><Muted><When at={a.received || a.published} /></Muted></Td>
                    </Tr>
                  ))}
                </Tbody>
              </Table>
              {shown.length > 10 && (
                <Pagination itemCount={shown.length} perPage={perPage} page={pageNo} variant="bottom" isCompact
                  perPageOptions={[{ title: '20', value: 20 }, { title: '50', value: 50 }, { title: '100', value: 100 }]}
                  onSetPage={(_e, n) => setPage(n)} onPerPageSelect={(_e, n) => { setPerPage(n); setPage(1); }} />
              )}
              </>
            )}

            <Flex alignItems={{ default: 'alignItemsCenter' }} style={{ marginTop: 'var(--pf-t--global--spacer--xl)' }}>
              <FlexItem>
                <Title headingLevel="h2" size="lg" id="impacted-apps">
                  Impacted Applications{selAdvs.length ? `: ${selAdvs.map((a) => a.id).join(', ')}` : ''}
                  <Help text="Each cell is the version of the affected package that runs in that environment, read from the SBOM of the exact image deployed there. Red: vulnerable (with the fix version), green: fixed." />
                </Title>
              </FlexItem>
              <FlexItem align={{ default: 'alignRight' }}>
                <Tooltip content={v.canPatch ? 'Opens issues and merge requests in each selected application' : 'Starting a patch needs the cve-operator role'}>
                  <Button variant="primary" icon={<ShieldAltIcon />} isAriaDisabled={!targets.length || !v.canPatch}
                    onClick={() => setModal(true)}>
                    Patch selected apps{targets.length ? ` (${targets.length})` : ''}
                  </Button>
                </Tooltip>
              </FlexItem>
            </Flex>
            {!selAdvs.length && <Muted>Select one or more advisories to see their impact.</Muted>}
            {selAdvs.length > 0 && !affectedApps.length && <Muted>No application runs a vulnerable version.</Muted>}
            {selAdvs.length > 0 && affectedApps.map((app) => (
              <AppImpact key={app.name} app={app} rows={rows.filter((r) => r.app === app.name)} canPatch={v.canPatch}
                selected={targets.includes(app.name)}
                onSelect={(on) => setTargets(on ? [...targets, app.name] : targets.filter((t) => t !== app.name))} />
            ))}
          </Tab>
          <Tab eventKey="campaigns" title={<><TabTitleIcon><BriefcaseMedicalIcon /></TabTitleIcon><TabTitleText>Campaigns</TabTitleText></>}>
            <Title headingLevel="h2" size="lg" id="remediation-campaigns" style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
              Remediation campaigns{selAdvs.length ? `: ${selAdvs.map((a) => a.id).join(', ')}` : ''}<Help text="Each campaign patches the selected applications for the selected CVEs. Per application: the issue, the bot's patch and tests, the merge request and who merged it, then each environment turning patched once its running image carries the fixed version." />
            </Title>
            <Flex spaceItems={{ default: 'spaceItemsMd' }} alignItems={{ default: 'alignItemsCenter' }} style={{ margin: '8px 0' }}>
              <SearchInput placeholder="Search campaign, CVE, application, requester" value={cq}
                onChange={(_e, x) => setParam('cq', x)} onClear={() => setParam('cq', '')} style={{ width: 340 }} />
              <ToggleGroup isCompact aria-label="Campaign state">
                {CSTATES.map((s) => (
                  <ToggleGroupItem key={s.key} isSelected={cstates.includes(s.key)}
                    text={`${s.label} (${cMatching.filter((c) => cstateOf(c) === s.key).length})`}
                    onChange={(_e, on) => toggleCState(s.key, on)} />
                ))}
              </ToggleGroup>
              {(v.apps.length > 1 || capps.length > 0) && (
                <MultiPicker ariaLabel="Campaign applications" placeholder="All applications" values={capps}
                  onChange={(x) => setParam('capp', x.join(','))}
                  items={v.apps.map((app) => ({ value: app.name, text: app.displayName, label: app.displayName, description: app.project }))} />
              )}
              {cFiltered && <Button variant="link" isInline onClick={clearCampaignFilters}>Clear filters</Button>}
            </Flex>
            {campaigns.length === 0 ? <Muted>{sel.length ? 'No campaign for the selected CVEs.' : 'No campaign yet.'}</Muted>
              : cShown.length === 0 && <Muted>No campaign matches.</Muted>}
            {cShown.map((c) => (
              // keyed by the campaign's name: its first run changes as it moves (publish, then the intake),
              // and a new key would remount its card, opening every section the person collapsed
              <div key={c.name} id={c.status.runs?.[0] ? campaignAnchor(c.status.runs[0]) : undefined}>
                {(c.status.runs || []).map((x) => <span key={x} id={campaignAnchor(x)} />)}
                <CampaignCard c={c} apps={v.apps} canPatch={v.canPatch} onChange={view.reload} />
              </div>
            ))}
          </Tab>
          </Tabs>
        )}
      </PageSection>
      {v && (
        <PatchModal open={modal} onClose={() => setModal(false)} advisories={selAdvs}
          apps={v.apps.filter((a) => targets.includes(a.name))}
          rows={rows.filter((r) => targets.includes(r.app))}
          onStarted={(n, by, order) => {
            setStarted(n);
            // the flow's steps (publication first), nothing recorded yet
            setOptimistic({
              name: n, created: new Date().toISOString(), advance: 0,
              spec: { advisories: selAdvs.map((a) => a.id.toLowerCase()), targets: targets.map((app) => ({ app })), requestedBy: by },
              status: { phase: 'Remediating', targets: targets.map((app) => ({ app, phase: 'publishing', patch: [], environments: [],
                order, start: order?.includes('publish') ? { run: '', state: 'Running' } : undefined })) },
            });
            setTargets([]);
            setTab('campaigns');
            view.reload();
          }} />
      )}
    </>
  );
};
