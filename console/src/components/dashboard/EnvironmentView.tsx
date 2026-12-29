import {
  Alert,
  Button,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  Content,
  DatePicker,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  ExpandableSection,
  Flex,
  FlexItem,
  Label,
  LabelGroup,
  List,
  ListItem,
  SearchInput,
  Title,
  ToggleGroup,
  ToggleGroupItem,
  Toolbar,
  ToolbarContent,
  ToolbarItem,
  Tooltip,
} from '@patternfly/react-core';
import {
  CheckCircleIcon,
  ExclamationCircleIcon,
  ExclamationTriangleIcon,
  HandPaperIcon,
  InProgressIcon,
  ProjectDiagramIcon,
  ShieldAltIcon,
} from '@patternfly/react-icons';
import { ExpandableRowContent, Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { Timestamp } from '@openshift-console/dynamic-plugin-sdk';
import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import type { FC, ReactNode, CSSProperties } from 'react';

import { rekorUrl, useTools } from './api';
import { attestationPage, useAttestationTenants } from '../attestation/api';

import type {
  AgentCall,
  CallTrace,
  Component,
  Deployment,
  EnvEvent,
  Environment,
  Gate,
  Issue,
  DiffLine,
  ManifestDiff,
  EnvRelease,
  PipelineRunSummary,
  TracesConfig,
} from './types';


/** A box drawn by the plugin itself, whatever the console's card style (OpenShift 4.22 draws cards flat). */
export const BOXED: CSSProperties = {
  border: '1px solid var(--pf-t--global--border--color--default)',
  borderRadius: 'var(--pf-t--global--border--radius--small)',
  background: 'var(--pf-t--global--background--color--secondary--default)',
};

/** Cards side by side, wrapping at a minimum width (a CSS grid: no console layout dependency). */
export const gridOf = (min: string): CSSProperties => ({
  display: 'grid', gap: 'var(--pf-t--global--spacer--md)',
  gridTemplateColumns: `repeat(auto-fill, minmax(min(${min}, 100%), 1fr))`,
});

export const Ext: FC<{ href?: string; children: ReactNode }> = ({ href, children }) =>
  href ? (
    <Button variant="link" isInline component="a" href={href} target="_blank" rel="noopener noreferrer">
      {children}
    </Button>
  ) : (
    <>{children}</>
  );

export const When: FC<{ at?: string }> = ({ at }) => (at ? <Timestamp timestamp={at} /> : <>-</>);

export const digest = (d?: string) => (d ? d.replace('sha256:', '').slice(0, 12) : '-');

const runStatus = (s?: string) => {
  if (s === 'Succeeded' || s === 'Completed') return <Label color="green" icon={<CheckCircleIcon />}>{s}</Label>;
  if (s === 'Failed' || s === 'Cancelled' || s === 'PipelineRunTimeout')
    return <Label color="red" icon={<ExclamationCircleIcon />}>{s}</Label>;
  return <Label color="blue" icon={<InProgressIcon />}>{s || 'Running'}</Label>;
};

// Console pages, relative so they open in whichever console serves the plugin.
const projectUrl = (ns: string) => `/k8s/cluster/projects/${ns}`;

export const envTitle = (name: string) => name.toUpperCase();

/**
 * Shield icon: signed provenance, or a warning when absent.
 *
 * When the image's EagleEye namespace has an attestation viewer, the shield
 * links to the attestation detail page (same pattern as the traceability chain's
 * "signed" pill). Otherwise it falls back to the Rekor transparency log.
 */
const Provenance: FC<{
  signed?: boolean | null;
  digest?: string | null;
  /** EagleEye tenant namespace — used to route through the right attestation viewer. */
  namespace?: string;
  /** Image repository path in the registry (e.g. "oci/benefits-mgmt-app"). */
  repository?: string;
}> = ({ signed, digest: d, namespace, repository }) => {
  const rekor = rekorUrl(useTools(), d);
  const viewers = useAttestationTenants();
  if (signed !== true) {
    return (
      <Tooltip content={signed === false ? 'Not signed' : 'No provenance on record'}>
        <ExclamationTriangleIcon color="var(--pf-t--global--icon--color--status--warning--default)"
          aria-label="no signed provenance" tabIndex={0} />
      </Tooltip>
    );
  }
  const icon = <ShieldAltIcon color="var(--pf-t--global--icon--color--status--success--default)" />;
  // Link to the attestation viewer when the tenant has one; fall back to Rekor otherwise.
  const hasViewer = namespace && repository && d && viewers.includes(namespace);
  return (
    <Tooltip content={hasViewer ? 'Signed provenance: open attestations' : rekor ? 'Signed provenance: open its transparency log entries' : 'Signed provenance'}>
      {hasViewer ? (
        <Link to={attestationPage(namespace, repository, d)}
          aria-label="signed provenance" onClick={(e) => e.stopPropagation()}>
          {icon}
        </Link>
      ) : rekor ? (
        <a href={rekor} target="_blank" rel="noopener noreferrer"
          aria-label="signed provenance" onClick={(e) => e.stopPropagation()}>
          {icon}
        </a>
      ) : (
        <span aria-label="signed provenance" tabIndex={0}>{icon}</span>
      )}
    </Tooltip>
  );
};

/** One component of an environment as a box; opens the namespace in OpenShift (new tab). */
const ComponentBox: FC<{ c: Component; namespace: string }> = ({ c, namespace }) => {
  const ready = c.desired > 0 && c.ready >= c.desired;
  const open = () => window.open(projectUrl(namespace), '_blank', 'noopener,noreferrer');
  return (
    <div role="link" tabIndex={0} title={`Open project ${namespace}`} onClick={open}
      onKeyDown={(e) => e.key === 'Enter' && open()}
      style={{
        cursor: 'pointer',
        border: 'var(--pf-t--global--border--width--box--default) solid var(--pf-t--global--border--color--default)',
        borderRadius: 'var(--pf-t--global--border--radius--small)',
        padding: 'var(--pf-t--global--spacer--sm) var(--pf-t--global--spacer--md)',
      }}>
      <Flex justifyContent={{ default: 'justifyContentSpaceBetween' }} alignItems={{ default: 'alignItemsCenter' }}
        flexWrap={{ default: 'nowrap' }}>
        <FlexItem>
          <strong>{c.name}</strong>
        </FlexItem>
        <FlexItem>
          <Provenance signed={c.signed} digest={c.digest} namespace={c.namespace} repository={c.repository} />
        </FlexItem>
      </Flex>
      <Content component="small">
        {ready ? (
          <CheckCircleIcon color="var(--pf-t--global--icon--color--status--success--default)" />
        ) : (
          <ExclamationCircleIcon color="var(--pf-t--global--icon--color--status--danger--default)" />
        )}{' '}
        {c.ready}/{c.desired} · <code>{digest(c.digest)}</code>
      </Content>
    </div>
  );
};

/** Issues closed by the merge requests deployed to an environment, newest deployment first. */
const envIssues = (env: Environment) => {
  const seen = new Map<number | string, Issue & { deployed: string }>();
  env.deployments.forEach((d) =>
    d.mergeRequests.forEach((m) =>
      m.issues.forEach((i) => seen.has(i.iid) || seen.set(i.iid, { ...i, deployed: d.short })),
    ),
  );
  return Array.from(seen.values());
};

const IssuesSection: FC<{ env: Environment }> = ({ env }) => {
  const [open, setOpen] = useState(false);
  const issues = envIssues(env);
  // a bounding box, collapsed or not: the features read as one block under the environment
  return (
    <div style={{
      border: '1px solid var(--pf-t--global--border--color--default)', borderRadius: 'var(--pf-t--global--border--radius--small)',
      padding: 'var(--pf-t--global--spacer--sm)',
    }}>
    <ExpandableSection isIndented toggleText={`Features in ${envTitle(env.name)} (${issues.length})`}
      isExpanded={open} onToggle={(_e, v) => setOpen(v)}>
      {issues.length === 0 ? (
        <Content component="small">No issue linked to the merge requests deployed here.</Content>
      ) : (
        <List isPlain>
          {issues.map((i) => (
            <ListItem key={i.iid}>
              <Ext href={i.url}>
                #{i.iid} {i.title}
              </Ext>{' '}
              <Label isCompact color={i.state === 'closed' ? 'green' : 'blue'}>{i.state}</Label>{' '}
              <Content component="small">in {i.deployed}</Content>
            </ListItem>
          ))}
        </List>
      )}
    </ExpandableSection>
    </div>
  );
};

/** Text filter over table rows, with a "shown / total" count. */
const useSearch = <T,>(rows: T[], text: (r: T) => string) => {
  const [query, setQuery] = useState('');
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    return q ? rows.filter((r) => text(r).toLowerCase().includes(q)) : rows;
  }, [rows, query, text]);
  const bar = (placeholder: string) => (
    <Toolbar>
      <ToolbarContent>
        <ToolbarItem>
          <SearchInput placeholder={placeholder} value={query} onChange={(_e, v) => setQuery(v)}
            onClear={() => setQuery('')} />
        </ToolbarItem>
        <ToolbarItem alignSelf="center">
          <Content component="small">{query ? `${shown.length} of ${rows.length}` : `${rows.length}`}</Content>
        </ToolbarItem>
      </ToolbarContent>
    </Toolbar>
  );
  return { shown, bar };
};

/** GitOps Promoter gates as labels: green passed, blue waiting, red failed; link to the run. */
/** One gate as a label: green passed, blue waiting, red failed; links to the run that reported it. */
export const GateLabel: FC<{ g: Gate }> = ({ g }) => {
  const color = g.phase === 'success' ? 'green' : g.phase === 'failure' ? 'red' : 'blue';
  const icon = g.phase === 'success' ? <CheckCircleIcon /> : g.phase === 'failure' ? <ExclamationCircleIcon /> : <InProgressIcon />;
  const label = (
    <Label isCompact color={color} icon={icon} href={g.url || undefined}
      {...(g.url ? { target: '_blank', rel: 'noopener noreferrer' } : {})}>
      {g.key}
    </Label>
  );
  return g.description ? <Tooltip content={`${g.key}: ${g.phase} · ${g.description}`}>{label}</Tooltip> : label;
};

export const GateChips: FC<{ gates?: Gate[] }> = ({ gates }) =>
  gates && gates.length ? (
    <>
    <LabelGroup numLabels={8}>
      {gates.map((g) => <span key={g.key}><GateLabel g={g} /></span>)}
    </LabelGroup>
    {gates.filter((g) => g.links?.length).map((g) => (
      <div key={`l${g.key}`}>
        <Muted>{g.key}:</Muted>{' '}
        {g.links!.map((l, i) => <span key={l.title}>{i ? ' · ' : ''}<Ext href={l.url}>{l.title}</Ext></span>)}
      </div>
    ))}
    </>
  ) : (
    <Muted>none reported</Muted>
  );

/** An open promotion into this environment: the MR, the release it carries, its gates. */
const PendingPromotionBox: FC<{ env: Environment }> = ({ env }) => {
  const p = env.pending;
  if (!p) return null;
  return (
    <div style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
      {/* an orange button to the promotion MR: it stands out from the running release */}
      <Button variant="warning" size="sm" icon={<HandPaperIcon />} isDisabled={!p.mr.url}
        {...(p.mr.url ? { component: 'a', href: p.mr.url, target: '_blank', rel: 'noopener noreferrer' } : {})}>
        Promotion pending{p.mr.iid ? ` !${p.mr.iid}` : ''}
      </Button>
      <Content component="p" style={{ marginTop: 4, marginBottom: 4 }}>
        {!p.mr.url && <><Muted>(no MR yet)</Muted><br /></>}
        <code>{p.short}</code> {p.title}
        <br />
        <Muted>
          waiting for {p.waitingFor}
          {p.mr.openedAt && <> · opened <When at={p.mr.openedAt} /></>}
          {!p.autoMerge && ' · merged by a human'}
        </Muted>
      </Content>
      <GateChips gates={p.gates} />
    </div>
  );
};

/** "Now running" card for one environment, with its issues in a collapsible section below. */
export const EnvironmentCard: FC<{ env: Environment; ahead?: number; aheadOf?: string; gitlabUrl?: string; argoUrl?: string | null }> = ({
  env, ahead, aheadOf, gitlabUrl, argoUrl,
}) => {
  const cur = env.current;
  const healthy = !!cur?.components.length && cur.components.every((c) => c.ready >= c.desired && c.desired > 0);
  return (
    <Flex direction={{ default: 'column' }} spaceItems={{ default: 'spaceItemsSm' }} style={{ height: '100%' }}>
      <FlexItem grow={{ default: 'grow' }}>
        <Card isFullHeight style={BOXED}>
          <CardHeader>
            <CardTitle>
              <Flex alignItems={{ default: 'alignItemsCenter' }} justifyContent={{ default: 'justifyContentSpaceBetween' }}>
                <FlexItem>
                  <Title headingLevel="h2" size="xl">{envTitle(env.name)}</Title>
                </FlexItem>
                <FlexItem>
                  <Link to={`${projectUrl(env.namespace)}/workloads?view=list`}>
                    <Label color={healthy ? 'green' : 'red'} isCompact isClickable>{healthy ? 'healthy' : 'not ready'}</Label>
                  </Link>
                </FlexItem>
              </Flex>
              <Content component="small">
                <Link to={`${projectUrl(env.namespace)}/workloads?view=list`}>{env.namespace}</Link>
                {env.argo && <> · <Ext href={argoUrl || undefined}>Argo CD {env.argo.sync}/{env.argo.health}</Ext></>}
              </Content>
            </CardTitle>
          </CardHeader>
          <CardBody>
            {cur?.revision ? (
              <>
                <Content component="p">
                  <strong>Commit:</strong>{' '}
                  <Ext href={gitlabUrl && cur.revision ? `${gitlabUrl}/-/commit/${cur.revision}` : undefined}>
                    <code>{cur.short}</code>
                  </Ext>
                  <br />
                  <Content component="small">
                    deployed <When at={cur.deployedAt} />
                    {ahead !== undefined && aheadOf && (
                      <> · {ahead === 0 ? `same as ${envTitle(aheadOf)}` : `${ahead} commit(s) behind ${envTitle(aheadOf)}`}</>
                    )}
                  </Content>
                </Content>
                <div style={gridOf('150px')}>
                  {cur.components.map((c) => (
                    <ComponentBox key={c.name} c={c} namespace={env.namespace} />
                  ))}
                </div>
              </>
            ) : (
              <Content component="p">No revision recorded yet.</Content>
            )}
            {env.gates && (
              <div style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
                <Muted>Gates on the running release</Muted>
                <div><GateChips gates={env.gates} /></div>
              </div>
            )}
            <PendingPromotionBox env={env} />
            {env.url && (
              <div style={{ marginTop: 'var(--pf-t--global--spacer--md)' }}>
                <Ext href={env.url}>Open the app</Ext>
              </div>
            )}
            {env.errors.map((e) => (
              <Alert key={e} variant="warning" isInline isPlain title={e} />
            ))}
          </CardBody>
        </Card>
      </FlexItem>
      <FlexItem>
        <IssuesSection env={env} />
      </FlexItem>
    </Flex>
  );
};

const imageTagUrl = (ns: string, stream: string, tag: string) => `/k8s/ns/${ns}/imagestreamtags/${stream}:${tag}`;

/** A titled box inside a deployment's details, so each kind of information is easy to find. */
const Section: FC<{ title: string; children: ReactNode }> = ({ title, children }) => (
  <Card isCompact isFullHeight style={BOXED}>
    <CardHeader>
      <CardTitle>
        <Title headingLevel="h4">{title}</Title>
      </CardTitle>
    </CardHeader>
    <CardBody>{children}</CardBody>
  </Card>
);

const Muted: FC<{ children: ReactNode }> = ({ children }) => <Content component="small">{children}</Content>;

/** PipelineRun name, status and start, or why it can't be shown. */
export const RunLine: FC<{ run: PipelineRunSummary | null }> = ({ run }) => {
  if (!run) return <Muted>No PipelineRun on record.</Muted>;
  if (run.forbidden) return <Muted>You cannot view this namespace's pipelines.</Muted>;
  return (
    <Flex spaceItems={{ default: 'spaceItemsSm' }} alignItems={{ default: 'alignItemsCenter' }}>
      <FlexItem>
        <Ext href={run.url}>{run.name}</Ext>
      </FlexItem>
      <FlexItem>{runStatus(run.status)}</FlexItem>
      <FlexItem>
        <Muted>
          <When at={run.start} />
        </Muted>
      </FlexItem>
    </Flex>
  );
};

const BuildSection: FC<{ run: PipelineRunSummary | null }> = ({ run }) => (
  <Section title="Build & tests">
    <DescriptionList isCompact isHorizontal>
      <DescriptionListGroup>
        <DescriptionListTerm>Pipeline run</DescriptionListTerm>
        <DescriptionListDescription>
          <RunLine run={run} />
        </DescriptionListDescription>
      </DescriptionListGroup>
      {run && !run.forbidden && (
        <>
          <DescriptionListGroup>
            <DescriptionListTerm>Tests</DescriptionListTerm>
            <DescriptionListDescription>{run.tests ? (run.testsUrl ? <Ext href={run.testsUrl}>{run.tests}</Ext> : run.tests) : '-'}</DescriptionListDescription>
          </DescriptionListGroup>
        </>
      )}
    </DescriptionList>
  </Section>
);

/** Container images the build pushed: name:tag (opens the image stream tag), digest, provenance. */
const ImagesSection: FC<{ run: PipelineRunSummary | null }> = ({ run }) => (
  <Section title="Images built">
    {!run || run.forbidden || run.images.length === 0 ? (
      <Muted>No image built by this run.</Muted>
    ) : (
      <Table aria-label="images built" variant="compact" borders={false}>
        <Thead>
          <Tr>
            <Th>Image</Th>
            <Th>Digest</Th>
            <Th>Provenance</Th>
          </Tr>
        </Thead>
        <Tbody>
          {run.images.map((i) => (
            <Tr key={i.component}>
              <Td dataLabel="Image">
                {i.tag ? (
                  <Ext href={imageTagUrl(i.namespace, i.component, i.tag)}>
                    {i.component}:{i.tag.slice(0, 8)}
                  </Ext>
                ) : (
                  i.component
                )}
              </Td>
              <Td dataLabel="Digest">
                <code>{digest(i.digest)}</code>
              </Td>
              <Td dataLabel="Provenance">
                <Provenance signed={i.signed} digest={i.digest} namespace={i.namespace} repository={i.repository} />
              </Td>
            </Tr>
          ))}
        </Tbody>
      </Table>
    )}
  </Section>
);

/** Everything about one deployment, one titled card per kind of information. */
const DeploymentDetails: FC<{ d: Deployment; env: Environment }> = ({ d, env }) => (
  <div style={{
    background: 'var(--pf-t--global--background--color--secondary--default)',
    borderRadius: 'var(--pf-t--global--border--radius--medium)',
    padding: 'var(--pf-t--global--spacer--lg)',
  }}>
    <Title headingLevel="h3">
      Deployment <code>{d.short}</code> to {envTitle(env.name)}
    </Title>
    <Content component="p" style={{ marginBottom: 'var(--pf-t--global--spacer--md)' }}>
      {d.commits[d.commits.length - 1]?.title}
      <br />
      <Muted>
        deployed <When at={d.at} />
        {d.by && ` by ${d.by}`}
      </Muted>
    </Content>
    <div style={gridOf('360px')}>
      <Section title={`Commits (${d.commits.length})`}>
        <List isPlain>
          {d.commits.map((c) => (
            <ListItem key={c.sha}>
              <Ext href={c.url}>{c.short}</Ext> {c.title} <Muted>({c.author})</Muted>
            </ListItem>
          ))}
        </List>
      </Section>
      <Section title="Merge requests & issues">
        {d.mergeRequests.length === 0 ? (
          <Muted>No merge request: direct commit to main.</Muted>
        ) : (
          <List isPlain>
            {d.mergeRequests.map((m) => (
              <ListItem key={m.iid}>
                <Ext href={m.url}>!{m.iid}</Ext> {m.title}{' '}
                <Muted>by {m.author}, merged by {m.mergedBy || '-'}</Muted>
                {m.labels.length > 0 && (
                  <LabelGroup>
                    {m.labels.map((l) => (
                      <Label key={l} isCompact color={l === 'ai-assisted' ? 'purple' : 'grey'}>{l}</Label>
                    ))}
                  </LabelGroup>
                )}
                {m.issues.map((i) => (
                  <div key={i.iid}>
                    closes <Ext href={i.url}>#{i.iid}</Ext> {i.title} <Label isCompact>{i.state}</Label>
                  </div>
                ))}
              </ListItem>
            ))}
          </List>
        )}
      </Section>
      <BuildSection run={d.build} />
      <ImagesSection run={d.build} />
      {d.promotion && (
        <Section title="Promotion">
          <DescriptionList isCompact isHorizontal>
            <DescriptionListGroup>
              <DescriptionListTerm>Merge request</DescriptionListTerm>
              <DescriptionListDescription>
                <Ext href={d.promotion.url}>!{d.promotion.iid}</Ext> {d.promotion.title}
              </DescriptionListDescription>
            </DescriptionListGroup>
            <DescriptionListGroup>
              <DescriptionListTerm>Merged by</DescriptionListTerm>
              <DescriptionListDescription>
                {d.promotion.mergedBy || '-'} <Muted><When at={d.promotion.mergedAt} /></Muted>
              </DescriptionListDescription>
            </DescriptionListGroup>
            {d.promotion.check && (
              <DescriptionListGroup>
                <DescriptionListTerm>Check</DescriptionListTerm>
                <DescriptionListDescription>{d.promotion.check.replace(/^###\s*/, '')}</DescriptionListDescription>
              </DescriptionListGroup>
            )}
            {d.promotion.gates && (
              <DescriptionListGroup>
                <DescriptionListTerm>Gates at merge</DescriptionListTerm>
                <DescriptionListDescription>
                  <GateChips gates={d.promotion.gates} />
                  {d.promotion.openedAt && <Muted>MR opened <When at={d.promotion.openedAt} /></Muted>}
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            {d.promotion.hydrated && (
              <DescriptionListGroup>
                <DescriptionListTerm>Manifests</DescriptionListTerm>
                <DescriptionListDescription>
                  <code>{d.promotion.hydrated.slice(0, 8)}</code> <Muted>on environment/{env.name}</Muted>
                  {d.promotion.restoredFrom && <Label isCompact color="orange">rollback</Label>}
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            <DescriptionListGroup>
              <DescriptionListTerm>{d.promotion.gates ? 'Verified by' : 'Rolled out by'}</DescriptionListTerm>
              <DescriptionListDescription>
                <RunLine run={d.deploy} />
              </DescriptionListDescription>
            </DescriptionListGroup>
          </DescriptionList>
        </Section>
      )}
      {d.release && (
        <Section title="Release">
          <Ext href={d.release.url}>{d.release.tag}</Ext>{' '}
          <Muted>
            <When at={d.release.at} />
          </Muted>
        </Section>
      )}
    </div>
  </div>
);

/** Deployments of one environment, newest first; the selected one is detailed below the table. */
/** Everything searchable about a deployment, lower-cased. */
const deploymentText = (d: Deployment) =>
  [
    d.sha,
    d.by,
    ...d.commits.flatMap((c) => [c.sha, c.title, c.author]),
    ...d.mergeRequests.flatMap((m) => [
      `!${m.iid}`, m.title, m.author, m.mergedBy, ...m.labels,
      ...m.issues.flatMap((i) => [`#${i.iid}`, i.title]),
    ]),
    ...[d.build, d.deploy].flatMap((r) =>
      r ? [r.name, r.status, r.tests, ...r.images.flatMap((i) => [i.component, i.tag, i.digest])] : [],
    ),
    d.promotion && `!${d.promotion.iid} ${d.promotion.title} ${d.promotion.mergedBy ?? ''}`,
    d.release?.tag,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();

// DatePicker values are local dates (YYYY-MM-DD); compare against the deployment time in local time.
const startOfDay = (v: string) => new Date(`${v}T00:00:00`).getTime();
const endOfDay = (v: string) => new Date(`${v}T23:59:59.999`).getTime();
const isDate = (v: string) => /^\d{4}-\d{2}-\d{2}$/.test(v) && !Number.isNaN(startOfDay(v));

export const EnvironmentDeployments: FC<{ env: Environment }> = ({ env }) => {
  const [selectedId, setSelectedId] = useState<number | undefined>(env.deployments[0]?.id);
  const [query, setQuery] = useState('');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const lo = isDate(from) ? startOfDay(from) : -Infinity;
    const hi = isDate(to) ? endOfDay(to) : Infinity;
    return env.deployments.filter((d) => {
      const at = new Date(d.at).getTime();
      return at >= lo && at <= hi && (!q || deploymentText(d).includes(q));
    });
  }, [env.deployments, query, from, to]);
  if (!env.deployments.length) return <Content component="p">No deployment recorded in GitLab yet.</Content>;
  const selected = shown.find((d) => d.id === selectedId) ?? shown[0];
  const promoted = env.deployments.some((d) => d.promotion !== null);
  const filtered = !!(query || from || to);
  return (
    <>
      <Toolbar>
        <ToolbarContent>
          <ToolbarItem>
            <SearchInput placeholder="Search commits, MRs, issues, pipelines, images" value={query}
              onChange={(_e, v) => setQuery(v)} onClear={() => setQuery('')} style={{ minWidth: 340 }} />
          </ToolbarItem>
          <ToolbarItem alignSelf="center">
            <Content component="small">Deployed</Content>
          </ToolbarItem>
          <ToolbarItem>
            <DatePicker value={from} placeholder="From (YYYY-MM-DD)" aria-label="Deployed from"
              onChange={(_e, v) => setFrom(v)}
              validators={[(d) => (isDate(to) && d.getTime() > endOfDay(to) ? 'After the end date' : '')]} />
          </ToolbarItem>
          <ToolbarItem>
            <DatePicker value={to} placeholder="To (YYYY-MM-DD)" aria-label="Deployed to"
              onChange={(_e, v) => setTo(v)}
              rangeStart={isDate(from) ? new Date(`${from}T00:00:00`) : undefined}
              validators={[(d) => (isDate(from) && d.getTime() < startOfDay(from) ? 'Before the start date' : '')]} />
          </ToolbarItem>
          <ToolbarItem alignSelf="center">
            <Content component="small">
              {filtered ? `${shown.length} of ${env.deployments.length}` : `${env.deployments.length}`} deployment(s)
            </Content>
          </ToolbarItem>
          {filtered && (
            <ToolbarItem>
              <Button variant="link" isInline onClick={() => { setQuery(''); setFrom(''); setTo(''); }}>
                Clear filters
              </Button>
            </ToolbarItem>
          )}
        </ToolbarContent>
      </Toolbar>
      {shown.length === 0 ? (
        <Content component="p">No deployment matches these filters.</Content>
      ) : (
        <>
          <Table aria-label={`${envTitle(env.name)} deployments`} variant="compact">
            <Thead>
              <Tr>
                <Th>Deployed</Th>
                <Th>Commit</Th>
                <Th>Changes</Th>
                <Th>Tests</Th>
                <Th>{promoted ? 'Promotion / release' : 'Pipeline run'}</Th>
              </Tr>
            </Thead>
            <Tbody>
              {shown.map((d) => {
                const head = d.commits[d.commits.length - 1];
                const issues = d.mergeRequests.reduce((n, m) => n + m.issues.length, 0);
                return (
                  <Tr key={d.id} isClickable isRowSelected={d.id === selected.id} onRowClick={() => setSelectedId(d.id)}>
                    <Td dataLabel="Deployed">
                      <When at={d.at} />
                    </Td>
                    <Td dataLabel="Commit">
                      <Ext href={head?.url}><code>{d.short}</code> {head?.title}</Ext>
                    </Td>
                    <Td dataLabel="Changes">
                      {d.commits.length} commit(s) · {d.mergeRequests.length} MR(s) · {issues} issue(s)
                    </Td>
                    <Td dataLabel="Tests">{d.build?.tests ? (d.build.testsUrl ? <Ext href={d.build.testsUrl}>{d.build.tests}</Ext> : d.build.tests) : '-'}</Td>
                    <Td dataLabel={promoted ? 'Promotion / release' : 'Pipeline run'}>
                      {promoted ? (
                        <>
                          {d.promotion ? <Ext href={d.promotion.url}>!{d.promotion.iid}</Ext> : '-'}
                          {d.release && <> / <Ext href={d.release.url}>{d.release.tag}</Ext></>}
                        </>
                      ) : d.build && !d.build.forbidden ? (
                        <>
                          <Ext href={d.build.url}>{d.build.name}</Ext> {runStatus(d.build.status)}
                        </>
                      ) : (
                        '-'
                      )}
                    </Td>
                  </Tr>
                );
              })}
            </Tbody>
          </Table>
          <div style={{ marginTop: 'var(--pf-t--global--spacer--lg)' }}>
            <DeploymentDetails d={selected} env={env} />
          </div>
        </>
      )}
    </>
  );
};

const eventText = (e: EnvEvent) => [e.source, e.type, e.reason, e.object, e.message].join(' ');

/** Kubernetes events and Argo CD syncs of one environment, searchable. */
export const EventsTable: FC<{ events: EnvEvent[] }> = ({ events }) => {
  const { shown, bar } = useSearch(events, eventText);
  if (!events.length) return <Content component="p">No recent events.</Content>;
  return (
    <>
      {bar('Search events (reason, object, message)')}
      <Table aria-label="events" variant="compact">
        <Thead>
          <Tr>
            <Th>When</Th>
            <Th>Source</Th>
            <Th>Reason</Th>
            <Th>Object</Th>
            <Th>Message</Th>
          </Tr>
        </Thead>
        <Tbody>
          {shown.map((e, i) => (
            <Tr key={`${e.at}-${i}`}>
              <Td dataLabel="When">
                <When at={e.at} />
              </Td>
              <Td dataLabel="Source">{e.source === 'argocd' ? 'Argo CD' : 'Kubernetes'}</Td>
              <Td dataLabel="Reason">
                {e.type === 'Warning' ? (
                  <Label color="orange" icon={<ExclamationTriangleIcon />} isCompact>{e.reason}</Label>
                ) : (
                  e.reason
                )}
                {e.count && e.count > 1 ? ` ×${e.count}` : ''}
              </Td>
              <Td dataLabel="Object">{e.object}</Td>
              <Td dataLabel="Message">{e.message}</Td>
            </Tr>
          ))}
        </Tbody>
      </Table>
    </>
  );
};

const callText = (c: AgentCall) =>
  [c.user, c.client, c.session, c.server, c.tool, c.outcome, c.status, c.error, c.result?.title,
    ...Object.entries(c.arguments || {}).map(([k, v]) => `${k}=${v}`)].join(' ');

const traceUrl = (cfg: TracesConfig, t: CallTrace) =>
  `/observe/traces/${t.traceId}?namespace=${encodeURIComponent(cfg.namespace)}` +
  `&name=${encodeURIComponent(cfg.name)}&tenant=${encodeURIComponent(cfg.tenant)}` +
  (t.spanId ? `&selectSpan=${t.spanId}` : '');

const Outcome: FC<{ c: AgentCall }> = ({ c }) => {
  switch (c.outcome || (c.allowed ? 'ok' : 'refused')) {
    case 'ok':
      return <Label color="green" icon={<CheckCircleIcon />} isCompact>succeeded</Label>;
    case 'tool-error':
      return <Label color="orange" icon={<ExclamationTriangleIcon />} isCompact>tool error</Label>;
    case 'rate-limited':
      return <Label color="orange" isCompact>rate limited {c.status}</Label>;
    case 'refused':
      return <Label color="red" icon={<ShieldAltIcon />} isCompact>refused {c.status}</Label>;
    default:
      return <Label color="red" icon={<ExclamationCircleIcon />} isCompact>failed {c.status ?? ''}</Label>;
  }
};

const TRACE_KIND = { tool: 'GitLab call', gateway: 'Gateway routing' } as const;

/** A link to a trace on the console's Observe -> Traces page (same console, no reload). */
export const TraceLink: FC<{ cfg: TracesConfig; t: CallTrace; children: ReactNode }> = ({ cfg, t, children }) => (
  <Button variant="link" isInline icon={<ProjectDiagramIcon />}
    component={(props: object) => <Link {...props} to={traceUrl(cfg, t)} />}>
    {children}
  </Button>
);

/** MCP tool calls seen by the gateway, with their traces: agent, user, tool, arguments, outcome. */
export const AgentActivityTable: FC<{ calls: AgentCall[]; traces?: TracesConfig }> = ({ calls, traces }) => {
  const { shown, bar } = useSearch(calls, callText);
  const [open, setOpen] = useState<Set<string>>(new Set());
  if (!calls.length) return <Content component="p">No MCP tool calls recorded since the gateway last restarted.</Content>;
  const toggle = (key: string) =>
    setOpen((o) => {
      const n = new Set(o);
      if (n.has(key)) n.delete(key);
      else n.add(key);
      return n;
    });
  return (
    <>
      {bar('Search calls (agent, user, tool, arguments, outcome)')}
      <Table aria-label="agent activity" variant="compact">
        <Thead>
          <Tr>
            <Th screenReaderText="Details" />
            <Th>When</Th>
            <Th>Agent</Th>
            <Th>User</Th>
            <Th>Tool</Th>
            <Th>Outcome</Th>
            <Th>Duration</Th>
            <Th>Trace</Th>
          </Tr>
        </Thead>
        {shown.map((c, i) => {
          const key = c.requestId || `${c.at}-${i}`;
          const isOpen = open.has(key);
          const main = (c.traces || [])[0];
          const args = Object.entries(c.arguments || {});
          return (
            <Tbody key={key} isExpanded={isOpen}>
              <Tr>
                <Td expand={{ rowIndex: i, isExpanded: isOpen, onToggle: () => toggle(key) }} />
                <Td dataLabel="When">
                  <When at={c.at} />
                </Td>
                <Td dataLabel="Agent">
                  {c.client || '-'}
                  {c.session && (
                    <Tooltip content="MCP session at the gateway: one agent run">
                      <Label isCompact style={{ marginLeft: 6 }}>{c.session}</Label>
                    </Tooltip>
                  )}
                </Td>
                <Td dataLabel="User">{c.user || '-'}</Td>
                <Td dataLabel="Tool">
                  <code>{c.tool}</code>
                  <div>
                    <Content component="small">{c.server}</Content>
                  </div>
                </Td>
                <Td dataLabel="Outcome">
                  <Outcome c={c} />
                  {c.result?.web_url && (
                    <div>
                      <Ext href={c.result.web_url}>{c.result.title || `#${c.result.iid}`}</Ext>
                    </div>
                  )}
                </Td>
                <Td dataLabel="Duration">{c.durationMs != null ? `${c.durationMs} ms` : '-'}</Td>
                <Td dataLabel="Trace">
                  {traces && main ? (
                    <TraceLink cfg={traces} t={main}>View trace</TraceLink>
                  ) : (
                    <Tooltip content="No trace for this call (before tracing was enabled, or not sampled)">
                      <span>-</span>
                    </Tooltip>
                  )}
                </Td>
              </Tr>
              <Tr isExpanded={isOpen}>
                <Td colSpan={8}>
                  <ExpandableRowContent>
                    <DescriptionList isHorizontal isCompact>
                      <DescriptionListGroup>
                        <DescriptionListTerm>Arguments</DescriptionListTerm>
                        <DescriptionListDescription>
                          {args.length ? (
                            <List isPlain>
                              {args.map(([k, v]) => (
                                <ListItem key={k}>
                                  <code>{k}</code> = {v}
                                </ListItem>
                              ))}
                            </List>
                          ) : (
                            'not recorded (only GitLab calls record their arguments)'
                          )}
                        </DescriptionListDescription>
                      </DescriptionListGroup>
                      {c.error && (
                        <DescriptionListGroup>
                          <DescriptionListTerm>Error</DescriptionListTerm>
                          <DescriptionListDescription>{c.error}</DescriptionListDescription>
                        </DescriptionListGroup>
                      )}
                      {c.result?.web_url && (
                        <DescriptionListGroup>
                          <DescriptionListTerm>Result</DescriptionListTerm>
                          <DescriptionListDescription>
                            <Ext href={c.result.web_url}>{c.result.web_url}</Ext>
                            {c.result.state ? ` (${c.result.state})` : ''}
                          </DescriptionListDescription>
                        </DescriptionListGroup>
                      )}
                      <DescriptionListGroup>
                        <DescriptionListTerm>Gateway</DescriptionListTerm>
                        <DescriptionListDescription>
                          HTTP {c.status ?? '-'}, request <code>{c.requestId || '-'}</code>
                        </DescriptionListDescription>
                      </DescriptionListGroup>
                      {traces && (c.traces || []).length > 0 && (
                        <DescriptionListGroup>
                          <DescriptionListTerm>Traces</DescriptionListTerm>
                          <DescriptionListDescription>
                            <List isPlain>
                              {(c.traces || []).map((t) => (
                                <ListItem key={t.traceId}>
                                  <TraceLink cfg={traces} t={t}>{TRACE_KIND[t.kind]}</TraceLink>{' '}
                                  <code>{t.traceId.slice(0, 12)}</code>
                                </ListItem>
                              ))}
                            </List>
                          </DescriptionListDescription>
                        </DescriptionListGroup>
                      )}
                    </DescriptionList>
                  </ExpandableRowContent>
                </Td>
              </Tr>
            </Tbody>
          );
        })}
      </Table>
    </>
  );
};

const tint = (status: 'success' | 'danger') =>
  `color-mix(in srgb, var(--pf-t--global--color--status--${status}--default) 14%, transparent)`;
const subtle = 'var(--pf-t--global--text--color--subtle)';

type Side = { n: number; text: string; op: '+' | '-' | ' '; expected: boolean };
type Row = { hunk?: string; left?: Side; right?: Side };

/** Unified diff lines -> side-by-side rows: context on both sides, a hunk's removals and additions
 *  paired line by line, line numbers from the @@ headers. */
const sideBySide = (lines: DiffLine[]): Row[] => {
  const rows: Row[] = [];
  let la = 0;
  let lb = 0;
  let minus: DiffLine[] = [];
  let plus: DiffLine[] = [];
  const flush = () => {
    for (let i = 0; i < Math.max(minus.length, plus.length); i++) {
      const m = minus[i];
      const p = plus[i];
      rows.push({
        left: m && { n: la++, text: m.text.slice(1), op: '-', expected: m.expected },
        right: p && { n: lb++, text: p.text.slice(1), op: '+', expected: p.expected },
      });
    }
    minus = [];
    plus = [];
  };
  for (const l of lines) {
    if (l.op === 'h') continue;
    if (l.op === '-') { minus.push(l); continue; }
    if (l.op === '+') { plus.push(l); continue; }
    flush();
    if (l.op === '@') {
      const m = /@@ -(\d+)(?:,\d+)? \+(\d+)/.exec(l.text);
      [la, lb] = m ? [Number(m[1]), Number(m[2])] : [la, lb];
      rows.push({ hunk: l.text });
    } else {
      rows.push({ left: { n: la++, text: l.text.slice(1), op: ' ', expected: false },
        right: { n: lb++, text: l.text.slice(1), op: ' ', expected: false } });
    }
  }
  flush();
  return rows;
};

const cell = { padding: '0 6px', verticalAlign: 'top', whiteSpace: 'pre-wrap', wordBreak: 'break-all' } as const;
const SideCells: FC<{ s?: Side }> = ({ s }) => {
  const changed = s && s.op !== ' ';
  const bg = !changed || s.expected ? undefined : tint(s.op === '+' ? 'success' : 'danger');
  return (
    <>
      <td style={{ ...cell, width: 44, textAlign: 'right', color: subtle, userSelect: 'none' }}>{s?.n ?? ''}</td>
      <td style={{ ...cell, background: s ? bg : 'var(--pf-t--global--background--color--secondary--default)',
        color: s?.expected ? subtle : undefined }}
        title={s?.expected ? 'expected: environment field' : undefined}>
        {s ? `${changed ? s.op : ' '} ${s.text}` : ''}
      </td>
    </>
  );
};

/** The manifest diff between two environments, side by side (default) or unified. */
const DiffView: FC<{ d: ManifestDiff }> = ({ d }) => {
  const [mode, setMode] = useState<'split' | 'unified'>('split');
  const rows = useMemo(() => sideBySide(d.lines), [d.lines]);
  return (
    <>
      <ToggleGroup isCompact aria-label="Diff layout" style={{ marginBottom: 'var(--pf-t--global--spacer--sm)' }}>
        <ToggleGroupItem text="Side by side" isSelected={mode === 'split'} onChange={() => setMode('split')} />
        <ToggleGroupItem text="Unified" isSelected={mode === 'unified'} onChange={() => setMode('unified')} />
      </ToggleGroup>
      <Muted> Greyed lines are expected environment differences (namespace, environment label, replicas).</Muted>
      <div style={{ maxHeight: 520, overflow: 'auto', fontFamily: 'var(--pf-t--global--font--family--mono)', fontSize: 12 }}>
        {mode === 'split' ? (
          <table style={{ width: '100%', tableLayout: 'fixed', borderCollapse: 'collapse' }}>
            <colgroup><col style={{ width: 44 }} /><col /><col style={{ width: 44 }} /><col /></colgroup>
            <thead>
              <tr style={{ position: 'sticky', top: 0, background: 'var(--pf-t--global--background--color--primary--default)' }}>
                <th colSpan={2} style={{ ...cell, textAlign: 'left' }}>{envTitle(d.from)}</th>
                <th colSpan={2} style={{ ...cell, textAlign: 'left' }}>{envTitle(d.to)}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (r.hunk ? (
                <tr key={i}><td colSpan={4} style={{ ...cell, color: subtle,
                  background: 'var(--pf-t--global--background--color--secondary--default)' }}>{r.hunk}</td></tr>
              ) : (
                <tr key={i}><SideCells s={r.left} /><SideCells s={r.right} /></tr>
              )))}
            </tbody>
          </table>
        ) : (
          <pre style={{ margin: 0 }}>
            {d.lines.map((l, i) => (
              <div key={i} style={{
                color: l.op === 'h' || l.op === '@' || l.expected ? subtle : undefined,
                background: l.expected || (l.op !== '+' && l.op !== '-') ? undefined : tint(l.op === '+' ? 'success' : 'danger'),
              }}>{l.text}{l.expected ? '   (expected: environment field)' : ''}</div>
            ))}
          </pre>
        )}
      </div>
    </>
  );
};

/** "Same release": release.json of every environment side by side, and the manifest diff between
 *  neighbouring environments; differences the overlays are expected to make are greyed out. */
export const ReleaseIdentityView: FC<{ envs: EnvRelease[]; diffs: ManifestDiff[] }> = ({ envs, diffs }) => {
  const names = Array.from(new Set(envs.flatMap((e) => Object.keys(e.release?.images || {})))).sort();
  return (
    <>
      <Table aria-label="release identity" variant="compact">
        <Thead>
          <Tr>
            <Th>Environment</Th>
            <Th>Source commit</Th>
            {names.map((n) => <Th key={n}>{n}</Th>)}
            <Th>Manifests (env fields removed)</Th>
            <Th>Branch head</Th>
          </Tr>
        </Thead>
        <Tbody>
          {envs.map((e) => (
            <Tr key={e.name}>
              <Td dataLabel="Environment">{envTitle(e.name)}</Td>
              <Td dataLabel="Source commit">{e.release ? <Ext href={e.commitUrl}><code>{e.release.drySha.slice(0, 8)}</code></Ext> : <Muted>no release yet</Muted>}</Td>
              {names.map((n) => (
                <Td key={n} dataLabel={n}><code>{digest(e.release?.images[n]?.split('@')[1])}</code></Td>
              ))}
              <Td dataLabel="Manifests"><code>{e.release ? e.release.manifestsHash.slice(0, 16) : '-'}</code></Td>
              <Td dataLabel="Branch head">{e.head ? <Ext href={e.headUrl}><code>{e.head.slice(0, 8)}</code></Ext> : <code>-</code>} <Muted>{e.branch}</Muted></Td>
            </Tr>
          ))}
        </Tbody>
      </Table>
      {diffs.length > 0 && (
        <Title headingLevel="h3" style={{ marginTop: 'var(--pf-t--global--spacer--xl)' }}>Compare environments</Title>
      )}
      {diffs.map((d) => (
        <div key={`${d.from}-${d.to}`} style={{ marginTop: 'var(--pf-t--global--spacer--lg)' }}>
          <Title headingLevel="h4">
            {envTitle(d.from)} → {envTitle(d.to)}{' '}
            {d.sameRelease ? (
              <Label color="green" icon={<CheckCircleIcon />} isCompact>same release</Label>
            ) : (
              <Label color="orange" icon={<ExclamationTriangleIcon />} isCompact>different release</Label>
            )}{' '}
            {d.unexpected > 0 ? (
              <Label color={d.sameRelease ? 'red' : 'grey'} isCompact>{d.unexpected} unexpected changed line(s)</Label>
            ) : (
              <Label color="green" isCompact>only expected environment differences</Label>
            )}
          </Title>
          {d.lines.length === 0 ? (
            <Muted>Identical manifests.</Muted>
          ) : (
            <ExpandableSection toggleText={`Manifest diff (${d.lines.filter((l) => l.op === '+' || l.op === '-').length} lines)`}>
              <DiffView d={d} />
            </ExpandableSection>
          )}
        </div>
      ))}
    </>
  );
};
