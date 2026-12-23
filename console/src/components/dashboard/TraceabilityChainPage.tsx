import {
  Alert,
  Button,
  Card,
  CardBody,
  CardFooter,
  CardHeader,
  CardTitle,
  Content,
  Divider,
  EmptyState,
  EmptyStateBody,
  ExpandableSection,
  Flex,
  FlexItem,
  Icon,
  Label,
  LabelGroup,
  List,
  ListItem,
  PageSection,
  Spinner,
  Title,
  Tooltip,
} from '@patternfly/react-core';
import {
  ArrowDownIcon, ArrowRightIcon, CogIcon, ShieldAltIcon, ExclamationTriangleIcon, ExternalLinkAltIcon, OutlinedQuestionCircleIcon, RobotIcon,
  SyncAltIcon, UserIcon,
} from '@patternfly/react-icons';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import type { FC, ReactNode } from 'react';
import { Link, useLocation, useNavigate } from 'react-router';

import { fetchApps, fetchChain, rekorUrl, usePolled, useTools } from './api';
import { attestationPage, useAttestationTenants } from '../attestation/api';
import { AgentLive } from './AgentLive';
import { ARGO_ICON } from './argoIcon';
import { BOXED, Ext, GateLabel, RunLine, TraceLink, When, digest, envTitle } from './EnvironmentView';
import { BASE, CHAIN, CVE } from './plugin';
import { AppPicker, ReleasePicker, defaultApp } from './SearchSelect';
import type {
  Adapt, AdaptRun, Chain, ChainActor, ChainDeployment, ChainPromotion, ChainStep, ChainView, TracesConfig,
} from './types';

/** Route of this page: /<plugin>-chain?app=<app>&sha=<commit>. */
export const chainPath = (app: string, sha?: string) =>
  `${CHAIN}?app=${encodeURIComponent(app)}${sha ? `&sha=${encodeURIComponent(sha)}` : ''}`;

/** Statuses where the release still moves: the page refreshes faster. */

const Muted: FC<{ children: ReactNode }> = ({ children }) => <Content component="small">{children}</Content>;

/** Who did the step: a person (blue), the agent on behalf of a person (purple), the platform (grey). */
const ActorBadge: FC<{ a?: ChainActor; traces?: TracesConfig | null }> = ({ a, traces }) => {
  if (!a) return null;
  if (a.kind === 'agent') {
    const t = a.traces?.[0];
    return (
      <span>
        <Label color="purple" icon={<RobotIcon />} isCompact>
          Agent{a.client ? ` (${a.client})` : ''} for {a.who || '?'}
        </Label>
        {a.session && <Muted> session {a.session}</Muted>}
        {traces && t && <> · <TraceLink cfg={traces} t={t}>trace</TraceLink></>}
      </span>
    );
  }
  if (a.kind === 'platform') return <Label color="grey" icon={<CogIcon />} isCompact>Platform{a.who ? `: ${a.who}` : ''}</Label>;
  return <Label color="blue" icon={<UserIcon />} isCompact>{a.who || 'User'}</Label>;
};

/** What the current step is doing, waiting for, or why it failed. */
const NowBox: FC<{ s: ChainStep; stopped?: boolean }> = ({ s, stopped }) => (
  <div style={{ marginTop: 'var(--pf-t--global--spacer--sm)' }}>
    {s.failed ? (
      <Alert variant="danger" isInline isPlain title={s.failed.what}
        actionLinks={s.failed.url && <Ext href={s.failed.url}>see the run</Ext>} />
    ) : s.action ? (
      <Alert variant="warning" isInline title={`Waiting for ${s.action.who}: ${s.action.what}`}
        actionLinks={s.action.url && (
          <Button variant="primary" size="sm" component="a" href={s.action.url} target="_blank"
            rel="noopener noreferrer">Open the MR</Button>
        )} />
    ) : s.doing ? (
      <Flex spaceItems={{ default: 'spaceItemsSm' }} alignItems={{ default: 'alignItemsCenter' }} flexWrap={{ default: 'nowrap' }}>
        {!stopped && <FlexItem><Spinner size="sm" aria-label="in progress" /></FlexItem>}
        <FlexItem><Muted>{s.doing}</Muted></FlexItem>
      </Flex>
    ) : null}
  </div>
);

/** A small (?) after a box title: what the box is. */
const Help: FC<{ text: string }> = ({ text }) => (
  <Tooltip content={text}>
    <span tabIndex={0} aria-label={text} style={{ marginLeft: 6, cursor: 'help', color: 'var(--pf-t--global--icon--color--subtle)' }}>
      <OutlinedQuestionCircleIcon />
    </span>
  </Tooltip>
);

/** What each box of the chain is. */
const HELP = {
  issue: 'The work item that says why the change is made. It comes first: the branch, the commits and the merge request all point back to it.',
  branch: 'Where the change was developed, apart from main. Its name starts with the issue number, so the branch points to its issue.',
  commits: 'The code changes made on the branch. Each message says "Refs #<issue>"; commits written with an AI agent carry an "Assisted-by" trailer.',
  mr: 'The request to merge the branch into main. CI tests it, a maintainer reviews and merges it, and "Closes #<issue>" closes the issue.',
  agent: 'The checks failed: an agent planned a fix in an issue, a person approved it there, and the agent pushed the fix onto the same merge request.',
  main: 'The merge commit on the protected main branch. Everything delivered below is built from this exact commit.',
  build: 'The main pipeline: tests, container images tagged with the commit, provenance signed by Tekton Chains, and every environment rendered with those exact images.',
  promotion: 'GitOps Promoter\'s merge request into this environment\'s branch. Its gates (provenance, same release, previous environment healthy) must pass; dev and qa merge automatically, prod waits for a person.',
  deployment: 'Argo CD syncs the environment from its branch, then the verify pipeline runs smoke tests and records the GitLab deployment.',
  env: 'An environment and its namespace: first the promotion into it, then its deployment.',
  release: 'The GitLab Release of this commit: cut when the build renders the environments, completed as each environment is reached, released when prod is.',
  direct: 'This commit reached main without an issue or a merge request, so nobody reviewed it.',
};

/** One link of the chain: what the step produced, then who acted (Actor). The current step has an
 *  accent border, a "now" label and what it is doing. */
const Node: FC<{
  n: number; title: string; help: string; actor?: ChainActor; traces?: TracesConfig | null; inner?: boolean;
  now?: ChainStep; stopped?: boolean; width?: number | string; children: ReactNode;
}> = ({ n, title, help, actor, traces, inner, now, stopped, width = 270, children }) => {
  const accent = now?.failed ? '--pf-t--global--color--status--danger--default'
    : now?.action ? '--pf-t--global--color--status--warning--default' : '--pf-t--global--color--brand--default';
  return (
    // inner: a step inside an environment card, in the secondary colour so it stands out within it
    <Card isCompact variant={inner ? 'secondary' : 'default'}
      style={{
        width, height: '100%',
        // its own box whatever the console's card style (bounding boxes on the steps)
        border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: 'var(--pf-t--global--border--radius--small)',
        background: `var(--pf-t--global--background--color--${inner ? 'primary' : 'secondary'}--default)`,
        ...(now && !stopped ? { outline: `2px solid var(${accent})` } : {}),
      }}>
      <CardHeader>
        <CardTitle>
          <Muted>{n}.</Muted> {title}<Help text={help} />{' '}
          {now && (stopped ? <Label isCompact color="grey">delivered later</Label>
            : <Label isCompact color={now.failed ? 'red' : now.action ? 'orange' : 'blue'}>now</Label>)}
        </CardTitle>
      </CardHeader>
      <CardBody>
        {children}
        {now && <NowBox s={now} stopped={stopped} />}
      </CardBody>
      {actor && (
        <>
          <Divider />
          <CardFooter style={{ paddingTop: 'var(--pf-t--global--spacer--sm)' }}>
            <div><Muted>Actor</Muted></div>
            <ActorBadge a={actor} traces={traces} />
          </CardFooter>
        </>
      )}
    </Card>
  );
};

/** A lane: nodes left to right with arrows between them, wrapping on narrow screens (or on one
 *  line, scrolling sideways, when oneLine). */
/** The chain going on at the next line: rows stay aligned on the first box. */
const Down: FC<{ x?: number }> = ({ x }) => (
  <div style={{
    padding: 'var(--pf-t--global--spacer--xs) 0',
    ...(x !== undefined ? { marginLeft: x - 8 } : { paddingLeft: 'var(--pf-t--global--spacer--lg)' }),
  }}>
    <ArrowDownIcon />
  </div>
);

const Lane: FC<{
  title: string; subtitle: string; tail?: ReactNode; oneLine?: boolean;
  // the nodes bring their own arrows (the Delivery lane: the arrow into each environment)
  noArrows?: boolean;
  // a box on a line of its own after the nodes, then the nodes that follow it on another line
  below?: ReactNode; then?: ReactNode[]; children: ReactNode[];
}> = ({ title, subtitle, tail, oneLine, noArrows, below, then, children }) => {
  // the arrow down to the next line leaves from the row's last box
  const row = useRef<HTMLDivElement>(null);
  const last = useRef<HTMLDivElement>(null);
  const [x, setX] = useState<number>();
  useLayoutEffect(() => {
    if (!below) return undefined;
    const place = () => {
      if (!row.current || !last.current) return;
      const a = row.current.getBoundingClientRect();
      const b = last.current.getBoundingClientRect();
      setX(b.left - a.left + b.width / 2);
    };
    place();
    window.addEventListener('resize', place);
    return () => window.removeEventListener('resize', place);
  }, [below, children.length]);
  return (
  <div ref={row} style={{ marginBottom: 'var(--pf-t--global--spacer--xl)', ...(oneLine ? { overflowX: 'auto' } : {}) }}>
    <Title headingLevel="h2" size="lg">{title}</Title>
    <Content component="p"><Muted>{subtitle}</Muted></Content>
    <Flex spaceItems={{ default: 'spaceItemsSm' }} alignItems={{ default: 'alignItemsStretch' }}
      flexWrap={oneLine ? { default: 'nowrap' } : undefined}>
      {children.flatMap((c, i) => [
        ...(i && !noArrows ? [<FlexItem key={`a${i}`} alignSelf={{ default: 'alignSelfCenter' }}><ArrowRightIcon /></FlexItem>] : []),
        <FlexItem key={`n${i}`} {...(noArrows ? { alignSelf: { default: 'alignSelfCenter' as const } } : {})}>
          {below && i === children.length - 1 ? <div ref={last} style={{ height: '100%' }}>{c}</div> : c}
        </FlexItem>,
      ])}
      {tail && <FlexItem alignSelf={{ default: 'alignSelfCenter' }}>{tail}</FlexItem>}
    </Flex>
    {below && <><Down x={x} />{below}</>}
    {then && then.length > 0 && (
      <>
        <Down />
        <Flex spaceItems={{ default: 'spaceItemsSm' }} alignItems={{ default: 'alignItemsStretch' }}>
          {then.flatMap((c, i) => [
            ...(i ? [<FlexItem key={`a${i}`} alignSelf={{ default: 'alignSelfCenter' }}><ArrowRightIcon /></FlexItem>] : []),
            <FlexItem key={`n${i}`}>{c}</FlexItem>,
          ])}
        </Flex>
      </>
    )}
  </div>
  );
};

/** One environment: a card like the other steps, holding its promotion and, once started, its deployment. */
const EnvGroup: FC<{ env: string; namespace?: string; children: ReactNode[] }> = ({ env, namespace, children }) => (
  <Card isCompact style={{ ...BOXED, height: '100%' }}>
    <CardHeader>
      <CardTitle>
        {envTitle(env)}
        {namespace && <Muted> · {namespace}</Muted>}
        <Help text={HELP.env} />
      </CardTitle>
    </CardHeader>
    <CardBody>
      <Flex spaceItems={{ default: 'spaceItemsSm' }} alignItems={{ default: 'alignItemsStretch' }} flexWrap={{ default: 'nowrap' }}>
        {children.flatMap((c, i) => [
          ...(i ? [<FlexItem key={`a${i}`} alignSelf={{ default: 'alignSelfCenter' }}><ArrowRightIcon /></FlexItem>] : []),
          <FlexItem key={`n${i}`}>{c}</FlexItem>,
        ])}
      </Flex>
    </CardBody>
  </Card>
);

const PromotionNode: FC<{ n: number; p: ChainPromotion; now?: ChainStep; stopped?: boolean }> = ({ n, p, now, stopped }) => (
  <Node n={n} inner title="Promotion" help={HELP.promotion} now={now} stopped={stopped}
    actor={p.state === 'merged' ? p.actor : { kind: 'platform', who: 'GitOps Promoter' }}>
    {p.mr?.url && <Ext href={p.mr.url}>!{p.mr.iid}</Ext>}{' '}
    {p.repoUrl && <div><Ext href={p.repoUrl}>promote commit in {p.repo}</Ext></div>}
    {p.state === 'merged' && !p.repoUrl && (p.mr?.url
      ? <div><Muted>merged by {p.mr.mergedBy} <When at={p.mr.mergedAt} /></Muted></div>
      : <div><Muted>deployed without a merge request</Muted></div>)}
  </Node>
);

/** The arrow into an environment, with the gates its promotion must pass in a box under it, titled
 * "Promotion Gates": one under the other, each with its own links. */
const GateArrow: FC<{ gates: ChainPromotion['gates'] }> = ({ gates }) => (
  <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', maxWidth: 220 }}>
    <ArrowRightIcon />
    {gates.length > 0 && (
      <div style={{
        marginTop: 'var(--pf-t--global--spacer--sm)', padding: 'var(--pf-t--global--spacer--sm)',
        border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: 'var(--pf-t--global--border--radius--small)',
        background: 'var(--pf-t--global--background--color--secondary--default)', minWidth: 160,
      }}>
        <div style={{ fontWeight: 'var(--pf-t--global--font--weight--body--bold)', marginBottom: 'var(--pf-t--global--spacer--sm)' }}>
          Promotion Gates
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--pf-t--global--spacer--sm)' }}>
          {gates.map((g) => (
            <div key={g.key}>
              <GateLabel g={g} />
              {!!g.links?.length && (
                <div style={{ marginTop: 'var(--pf-t--global--spacer--xs)', paddingLeft: 'var(--pf-t--global--spacer--xs)' }}>
                  <Muted>{g.links.map((l, i) => <span key={l.title}>{i ? ' · ' : ''}<Ext href={l.url}>{l.title}</Ext></span>)}</Muted>
                </div>
              )}
            </div>
          ))}
        </div>
      </div>
    )}
  </div>
);

const DeploymentNode: FC<{ n: number; d?: ChainDeployment; now?: ChainStep; app?: string }> = ({ n, d, now, app }) => (
  <Node n={n} inner title="Deployment" help={HELP.deployment} now={now} actor={{ kind: 'platform', who: 'Argo CD, verify pipeline' }}>
    {d && (
      <>
        {d.at && <Muted><When at={d.at} /></Muted>}
        {/* the app as deployed: its own box, the Argo CD application that deploys it next to its name */}
        <div style={{
          margin: 'var(--pf-t--global--spacer--sm) 0', padding: 'var(--pf-t--global--spacer--xs) var(--pf-t--global--spacer--sm)',
          border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: 'var(--pf-t--global--border--radius--small)',
          background: 'var(--pf-t--global--background--color--secondary--default)',
        }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--pf-t--global--spacer--sm)' }}>
            <strong>{d.workloadUrl ? <Ext href={d.workloadUrl}>{app || d.workload}</Ext> : app}</strong>
            {d.argoUrl && (
              <a href={d.argoUrl} target="_blank" rel="noopener noreferrer" title="The Argo CD application that deploys it">
                <img src={ARGO_ICON} alt="Argo CD application" style={{ height: '1.2em', verticalAlign: 'middle' }} />
              </a>
            )}
            {d.appUrl && (
              <a href={d.appUrl} target="_blank" rel="noopener noreferrer" title="Open the running app">
                <Icon isInline><ExternalLinkAltIcon aria-label="Open the running app" /></Icon>
              </a>
            )}
          </div>
        </div>
        {d.at && <div><Muted>verified:</Muted> <RunLine run={d.verify} /></div>}
        <div>
          {d.branchUrl && <Ext href={d.branchUrl}>manifests</Ext>}{' '}
          {d.environmentsUrl && <><Ext href={d.environmentsUrl}>GitLab</Ext>{' '}</>}
          <Link to={`/k8s/cluster/projects/${d.namespace}`}>{d.namespace}</Link>
        </div>
      </>
    )}
  </Node>
);

/** A run on the red path, linked to where it ran, with its state. */
const AdaptRunLine: FC<{ r?: AdaptRun; what: string; traces?: boolean }> = ({ r, what, traces }) => {
  if (!r) return null;
  const color = r.state === 'Succeeded' ? 'green' : r.state === 'Failed' ? 'red' : 'blue';
  const word = r.state === 'Succeeded' ? 'passed' : r.state === 'Failed' ? 'failed' : 'running';
  const link = r.url?.startsWith('/') ? <Link to={r.url}>{what}</Link> : <Ext href={r.url || ''}>{what}</Ext>;
  // an agent's run: what it did, live while it goes on
  const log = r.run ? <> · <AgentLive key={r.run} run={r.run} inline label="Agent Sandbox logs" /></> : null;
  // and its traces on the console's Observe -> Traces (the run's "Traces" link)
  const t = traces ? r.links?.find((l) => l.title === 'Traces')?.url : undefined;
  // (on its own line, right below the sandbox logs)
  const tr = t ? <div>· {t.startsWith('/') ? <Link to={t}>Traces</Link> : <Ext href={t}>Traces</Ext>}</div> : null;
  return <><div>{link} <Label isCompact color={color}>{word}</Label> <Muted><When at={r.at} /></Muted>{log}</div>{tr}</>;
};

/** One part of the red path: a short title, then its lines. */
const RedPathSection: FC<{ title: string; children: ReactNode }> = ({ title, children }) => (
  <div style={{ padding: 'var(--pf-t--global--spacer--sm) 0' }}>
    <Content component="small" style={{ fontWeight: 'var(--pf-t--global--font--weight--body--bold)' }}>{title}</Content>
    <div style={{ display: 'grid', gap: 'var(--pf-t--global--spacer--xs)', marginTop: 'var(--pf-t--global--spacer--xs)' }}>
      {children}
    </div>
  </div>
);

/** The red path between the merge request and main: failed checks, the agent's plan (issue), who
 *  approved it, the agent's fix runs, the checks of the fix; one section each, separated. */
const AgentFixNode: FC<{ n: number; a: Adapt; traces?: TracesConfig | null; activity?: string }> = ({ n, a, traces, activity }) => {
  const sections: { key: string; title: string; body: ReactNode }[] = [];
  if (a.failed) sections.push({ key: 'failed', title: 'Checks', body: <AdaptRunLine r={a.failed} what="run" /> });
  if (a.issue) {
    sections.push({
      key: 'plan', title: 'Plan', body: (
        <>
          <div><Ext href={a.issue.url}>{a.issue.iid}</Ext> {a.issue.title}</div>
          {a.plan && <AdaptRunLine r={a.plan} what="plan run" />}
        </>
      ),
    });
    sections.push({
      key: 'approval', title: 'Approval', body: a.approval ? (
        <div>
          {a.approval.url ? <Ext href={a.approval.url}>{a.approval.command}</Ext> : a.approval.command}
          <Muted> by {a.approval.by || '?'} <When at={a.approval.at} /></Muted>
        </div>
      ) : <div><Label isCompact color="orange">waiting for approval</Label></div>,
    });
  }
  if (a.fixes?.length) {
    sections.push({
      key: 'fix', title: a.fixes.length > 1 ? `Fix (${a.fixes.length} runs)` : 'Fix',
      body: a.fixes.map((f) => <AdaptRunLine key={f.name} r={f} traces what={f.mode && f.mode !== 'apply' ? `run (${f.mode})` : 'run'} />),
    });
  }
  if (a.checks) sections.push({ key: 'checks', title: 'Checks of the fix', body: <AdaptRunLine r={a.checks} what="run" /> });
  return (
    <Node n={n} title="Agent fix" help={HELP.agent} traces={traces} width="fit-content"
      actor={a.issue?.author ? { kind: 'agent', who: a.issue.author } : undefined}>
      <div style={{ display: 'grid', gridTemplateColumns: `repeat(${sections.length}, minmax(180px, max-content))` }}>
        {sections.map((sec, i) => (
          <div key={sec.key} style={{
            padding: '0 var(--pf-t--global--spacer--lg)',
            ...(i > 0 ? { borderLeft: '2px solid var(--pf-t--global--border--color--hover)' } : { paddingLeft: 0 }),
          }}>
            <RedPathSection title={sec.title}>{sec.body}</RedPathSection>
          </div>
        ))}
      </div>
      {activity && (
        <div style={{ marginTop: 'var(--pf-t--global--spacer--sm)' }}>
          <Link to={activity}>Agent activity</Link>
        </div>
      )}
    </Node>
  );
};

/** A commit that reached main without issue or merge request: one warning instead of four empty boxes. */
const DirectCommitBox: FC<{ c: Chain }> = ({ c }) => (
  <Card isCompact style={{ ...BOXED, width: 400, height: '100%' }}>
    <CardHeader>
      <CardTitle>
        <ExclamationTriangleIcon color="var(--pf-t--global--icon--color--status--warning--default)" /> No issue, no merge request
        <Help text={HELP.direct} />
      </CardTitle>
    </CardHeader>
    <CardBody>
      Committed directly to main by <strong>{c.main.actor.who || c.main.author || '?'}</strong>: nobody reviewed it
      and no work item says why. <Ext href={c.main.url}>{c.main.short}</Ext>
    </CardBody>
  </Card>
);

/** The steps still ahead, in one greyed line: next: QA → PROD → released. */
const NextHint: FC<{ steps: ChainStep[] }> = ({ steps }) => {
  const names = steps.filter((s) => s.state === 'next' && s.key !== 'release').map((s) => {
    const [kind, env] = s.key.split(':');
    return env ? envTitle(env) : kind === 'build' ? 'Build' : kind;
  });
  const left = names.filter((x, i) => names.indexOf(x) === i);
  if (!left.length) return null;
  return <Muted>next: {left.join(' → ')}</Muted>;
};

const ChainLanes: FC<{ c: Chain; traces?: TracesConfig | null; app?: string; dashboard?: string }> = ({ c, traces, app, dashboard }) => {
  const tools = useTools();
  // a signed image opens its attestations where its tenant has a viewer, else the transparency log
  const viewers = useAttestationTenants();
  const mr = c.mergeRequest;
  const step = (key: string) => c.steps.find((s) => s.key === key);
  const shown = (key: string) => (step(key)?.state ?? 'next') !== 'next';
  const now = (key: string) => (step(key)?.state === 'current' ? step(key) : undefined);
  const stopped = c.status.label === 'superseded';
  let n = 0;

  const change = c.change === 'direct' ? [<DirectCommitBox key="direct" c={c} />] : [
    <Node key="issue" n={++n} title="Issue" help={HELP.issue} actor={c.issues?.[0]?.actor} traces={traces}>
      {c.issues?.length ? (
        <List isPlain>
          {c.issues.map((i) => (
            <ListItem key={i.iid}>
              <Ext href={i.url}>#{i.iid}</Ext> {i.title} <Label isCompact>{i.state}</Label>
              <div><Muted>opened by {i.author || '?'} <When at={i.createdAt} /></Muted></div>
            </ListItem>
          ))}
        </List>
      ) : <Muted>The merge request names no issue.</Muted>}
    </Node>,
    <Node key="branch" n={++n} title="Branch" help={HELP.branch} actor={c.branch?.actor} traces={traces}>
      <code>{c.branch?.name}</code>
      <div>
        <Muted>
          Working copy of main where the change was made
          {c.issues?.[0] ? <>, named after issue #{c.issues[0].iid}</> : null}.
          {' '}Its {c.commits?.length ?? 0} commit(s) reached main through {mr ? `!${mr.iid}` : 'the merge request'}.
        </Muted>
      </div>
      {c.branch && <div><Ext href={c.branch.url}>See its commits in {mr ? `!${mr.iid}` : 'GitLab'}</Ext></div>}
    </Node>,
    <Node key="commits" n={++n} title={`Commits (${c.commits?.length ?? 0})`} help={HELP.commits} actor={c.branch?.actor} traces={traces}>
      <List isPlain>
        {(c.commits || []).map((m) => (
          <ListItem key={m.sha}>
            <Ext href={m.url}>{m.short}</Ext> {m.title}{' '}
            {m.assisted && <Label isCompact color="purple">AI-assisted</Label>}
            <div><Muted>{m.author}</Muted></div>
          </ListItem>
        ))}
      </List>
    </Node>,
    <Node key="mr" n={++n} title="Merge request" help={HELP.mr} actor={mr?.actor} traces={traces}>
      {mr && (
        <>
          <Ext href={mr.url}>!{mr.iid}</Ext> {mr.title}
          {mr.labels.length > 0 && (
            <LabelGroup>{mr.labels.map((l) => <Label key={l} isCompact color={l === 'ai-assisted' ? 'purple' : 'grey'}>{l}</Label>)}</LabelGroup>
          )}
          <div><Muted>checks:</Muted> <RunLine run={c.check} /></div>
          {c.check?.tests && <div><Muted>{c.check.testsUrl ? <Ext href={c.check.testsUrl}>{c.check.tests}</Ext> : c.check.tests}</Muted></div>}
        </>
      )}
    </Node>,
  ];
  // the red path on a line of its own, under the change
  // the agent's runs on this app, all of them, on the Release Dashboard's Agent activity tab
  const agent = c.adapt ? <AgentFixNode n={++n} a={c.adapt} traces={traces}
    activity={dashboard ? `${BASE}/${dashboard}?tab=agent` : undefined} /> : undefined;

  const mainN = ++n;
  // Build and sign ends the change: Delivery holds only the environments, on one line
  const built: ReactNode[] = [];
  if (shown('build')) {
    built.push(
      <Node key="build" n={++n} title="Build and sign" help={HELP.build} now={now('build')} actor={{ kind: 'platform', who: 'main pipeline, Tekton Chains' }}>
        <RunLine run={c.build} />
        {c.build?.tests && <div><Muted>tests: {c.build.testsUrl ? <Ext href={c.build.testsUrl}>{c.build.tests}</Ext> : c.build.tests}</Muted></div>}
        <List isPlain>
          {(c.build?.images || []).map((i) => (
            <ListItem key={i.component}>
              {i.tag ? <Link to={`/k8s/ns/${i.namespace}/imagestreamtags/${i.component}:${i.tag}`}><code>{i.component}@{digest(i.digest)}</code></Link>
                : <code>{i.component}@{digest(i.digest)}</code>}{' '}
              {i.signed ? (
                i.repository && viewers.includes(i.namespace) ? (
                  <Link to={attestationPage(i.namespace, i.repository, i.digest)}><Label isCompact isClickable color="green">signed</Label></Link>
                ) : rekorUrl(tools, i.digest) ? (
                  <Ext href={rekorUrl(tools, i.digest)!}><Label isCompact isClickable color="green">signed</Label></Ext>
                ) : <Label isCompact color="green">signed</Label>
              ) : <Label isCompact color="orange">not signed</Label>}
            </ListItem>
          ))}
        </List>
      </Node>,
    );
  }
  const delivery: ReactNode[] = [];
  for (const p of c.promotions) {
    if (!shown(`promotion:${p.env}`)) continue;
    const d = c.deployments.find((x) => x.env === p.env);
    delivery.push(
      <GateArrow key={`g${p.env}`} gates={p.gates} />,
      <EnvGroup key={p.env} env={p.env} namespace={d?.namespace}>
        {[
          <PromotionNode key="p" n={++n} p={p} now={now(`promotion:${p.env}`)} stopped={stopped} />,
          ...(shown(`deployment:${p.env}`) ? [<DeploymentNode key="d" n={++n} d={d} app={app} now={now(`deployment:${p.env}`)} />] : []),
        ]}
      </EnvGroup>,
    );
  }

  const merged: ReactNode[] = [
    <Node key="main" n={mainN} title="Merged into main" help={HELP.main} actor={c.main.actor}>
      <Ext href={c.main.url}>{c.main.short}</Ext> {c.main.title}
      <div><Muted>{mr?.mergedAt ? <>merged <When at={mr.mergedAt} /></> : <When at={c.main.at} />}</Muted></div>
    </Node>,
    ...built,
  ];

  return (
    <>
      <Lane title="The change" below={agent} then={agent ? merged : undefined}
        subtitle="Who asked, what the agent and the developer did, who approved the merge into main, what the platform built from it.">
        {agent ? change : [...change, ...merged]}
      </Lane>

      <Lane title="Delivery" oneLine noArrows tail={!stopped && <NextHint steps={c.steps} />}
        subtitle="The release's promotion through each environment.">
        {delivery}
      </Lane>
    </>
  );
};

/** The GitLab Release: cut when the build renders the environments, completed as each one is reached. */
const ReleaseCard: FC<{ c: Chain }> = ({ c }) => {
  const step = c.steps.find((s) => s.key === 'release');
  const r = c.release;
  // no GitLab Release object: released when every environment runs it, at the last arrival
  const lastAt = c.deployments.map((d) => d.at).filter(Boolean).sort().pop() || undefined;
  return (
    <Card isCompact style={{ ...BOXED, marginBottom: 'var(--pf-t--global--spacer--lg)' }}>
      <CardHeader>
        <CardTitle>
          Release<Help text={HELP.release} />{' '}
          {r ? <Ext href={r.url}>{r.tag}</Ext> : step?.state === 'done'
            ? <Label isCompact color="green">released <When at={lastAt} /></Label>
            : <Muted>not released yet</Muted>}{' '}
          {r && (r.released ? (
            <Label isCompact color="green">released <When at={r.at || undefined} /></Label>
          ) : (
            <Label isCompact color={c.status.label === 'superseded' ? 'grey' : 'blue'}>
              {c.status.label === 'superseded' ? 'delivered in a later release' : 'in progress'}
              {r.reached.length ? `: reached ${r.reached.join(', ')}` : ''}
            </Label>
          ))}{' '}
          {c.security && (
            <Tooltip content={`Remediates ${c.security.cves.join(', ')}${c.security.campaign
              ? ` (campaign ${c.security.campaign})` : ''}${c.security.bot ? ', patched by the remediation bot' : ''}`}>
              <Link to={CVE}>
                <Label isCompact color="red" icon={<ShieldAltIcon />} isClickable>
                  Security fix: {c.security.cves.join(', ')}
                </Label>
              </Link>
            </Tooltip>
          )}
        </CardTitle>
        <ActorBadge a={r?.actor || { kind: 'platform', who: 'hydrator' }} />
      </CardHeader>
      <CardBody>
        {(r?.createdAt || c.identity) && (
          <ExpandableSection toggleText="Release details" isIndented>
            <Flex spaceItems={{ default: 'spaceItemsXl' }}>
              {r?.createdAt && <FlexItem><Muted>cut</Muted> <When at={r.createdAt} /></FlexItem>}
              {c.identity && (
                <>
                  <FlexItem><Muted>source</Muted> <code>{c.identity.drySha.slice(0, 8)}</code></FlexItem>
                  {Object.entries(c.identity.images).map(([k, ref]) => (
                    <FlexItem key={k}><Muted>{k}</Muted> <code>{digest(ref.split('@')[1])}</code></FlexItem>
                  ))}
                  <FlexItem><Muted>manifests</Muted> <code>{c.identity.manifestsHash.slice(0, 16)}</code></FlexItem>
                  <FlexItem>
                    <Muted>release.json</Muted>{' '}
                    {c.identity.files.map((f, i) => (
                      <span key={f.env}>{i ? ', ' : ''}<Ext href={f.url}>{f.env}</Ext></span>
                    ))}
                  </FlexItem>
                </>
              )}
            </Flex>
          </ExpandableSection>
        )}
        {step?.state === 'current' && <NowBox s={step} />}
      </CardBody>
    </Card>
  );
};

/** Where the release is, in one line at the top. */
const StatusLine: FC<{ c: Chain }> = ({ c }) => {
  const variant = ({
    building: 'info', 'in-progress': 'info', 'waiting-for-person': 'warning', blocked: 'danger',
    released: 'success', superseded: 'custom',
  } as const)[c.status.label];
  return (
    <Alert isInline variant={variant} style={{ marginBottom: 'var(--pf-t--global--spacer--lg)' }}
      title={<><Ext href={c.main.url}><code>{c.short}</code></Ext> · {c.supersededBy
        ? `delivered in a later release (${c.supersededBy.short})` : c.status.text}</>} />
  );
};

/** One release, end to end: every artefact links to the real object and shows who acted. */
export const TraceabilityChainPage: FC = () => {
  const navigate = useNavigate();
  const q = new URLSearchParams(useLocation().search);
  const apps = usePolled(fetchApps, 120000);
  const app = q.get('app') || defaultApp(apps.data);
  const sha = q.get('sha') || undefined;
  const load = useCallback(() => fetchChain(app as string, sha), [app, sha]);
  const view = usePolled<ChainView>(app ? load : null, 3000);
  const v = view.data;

  return (
    <>
      <DocumentTitle>Traceability chain</DocumentTitle>
      <ListPageHeader title="Traceability chain">
        <Flex alignItems={{ default: 'alignItemsCenter' }}>
          {apps.data && (
            <FlexItem>
              <AppPicker apps={apps.data} value={app} onPick={(a) => navigate(chainPath(a))} />
            </FlexItem>
          )}
          {v && v.releases.length > 0 && (
            <FlexItem>
              <ReleasePicker releases={v.releases} value={v.chain?.sha} onPick={(x) => navigate(chainPath(v.app, x))} />
            </FlexItem>
          )}
          <FlexItem>
            <Button variant="plain" aria-label="Refresh" onClick={view.reload} icon={<SyncAltIcon />} />
          </FlexItem>
          {v?.chain && (
            <FlexItem>
              <Button variant="link" component={(props: object) => <Link {...props} to={`${BASE}/${v.app}`} />}>
                Release Dashboard
              </Button>
              <Button variant="link" component="a" href={v.chain.gitlabUrl} target="_blank" rel="noopener noreferrer">GitLab</Button>
            </FlexItem>
          )}
        </Flex>
      </ListPageHeader>
      <PageSection>
        <Content component="p">
          One release from request to production, as far as it got. Every box links to the real object; the badge
          says who acted: a person, the agent on a person's behalf (with its trace), or the platform.
        </Content>
        {view.error && <Alert variant="danger" isInline title="Could not load the chain">{view.error}</Alert>}
        {!v && !view.error && <Spinner size="lg" />}
        {v && !v.chain && (
          <EmptyState titleText="Nothing built yet" headingLevel="h2">
            <EmptyStateBody>{v.displayName || v.app} has no release building or promoted yet.</EmptyStateBody>
          </EmptyState>
        )}
        {v?.chain && <StatusLine c={v.chain} />}
        {v?.chain?.supersededBy && (
          <Alert isInline variant="info" style={{ marginBottom: 'var(--pf-t--global--spacer--lg)' }}
            title={<>Delivered in a later release: <Link to={chainPath(v.app, v.chain.supersededBy.sha)}>{v.chain.supersededBy.title || v.chain.supersededBy.short}</Link>,
              which includes this change and reached {v.chain.supersededBy.envs.map(envTitle).join(', ')}</>} />
        )}
        {v?.chain && <ReleaseCard c={v.chain} />}
        {v?.chain && <ChainLanes c={v.chain} traces={v.traces} app={v.displayName || v.app} dashboard={v.app} />}
      </PageSection>
    </>
  );
};
