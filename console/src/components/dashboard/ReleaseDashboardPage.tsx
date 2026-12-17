import {
  Alert,
  Button,
  Content,
  EmptyState,
  EmptyStateBody,
  Flex,
  FlexItem,
  List,
  ListItem,
  PageSection,
  Spinner,
  Tab,
  TabTitleText,
  Tabs,
  Title,
} from '@patternfly/react-core';
import { SyncAltIcon } from '@patternfly/react-icons';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader, Timestamp } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';

import { fetchApp, fetchApps, fetchChain, usePolled } from './api';
import { AppPicker, ReleasePicker, defaultApp } from './SearchSelect';
import { AgentActivityTable, EnvironmentDeployments, EnvironmentCard, EventsTable, Ext, ReleaseIdentityView, When, envTitle, gridOf } from './EnvironmentView';
import type { AppView } from './types';
import { BASE } from './plugin';
import { chainPath } from './TraceabilityChainPage';

/** The agent's runs on the app's code: what it worked on, how it went, where to see it (sandbox, traces). */
const AgentRunsTable: FC<{ view: AppView }> = ({ view }) => {
  const runs = view.agentRuns || [];
  if (!runs.length) return null;
  return (
    <Table aria-label="agent runs" variant="compact" style={{ marginBottom: 24 }}>
      <Thead>
        <Tr>
          <Th>When</Th>
          <Th>Agent run</Th>
          <Th>On</Th>
          <Th>State</Th>
          <Th>See it in</Th>
        </Tr>
      </Thead>
      <Tbody>
        {runs.map((r) => (
          <Tr key={r.run || r.name}>
            <Td dataLabel="When"><When at={r.at} /></Td>
            <Td dataLabel="Agent run">{r.url ? <Link to={r.url}>{r.mode || r.name}</Link> : r.mode || r.name}</Td>
            <Td dataLabel="On">
              {r.change && <Ext href={`${view.gitlabUrl}/-/merge_requests/${r.change}`}>!{r.change}</Ext>}
              {r.issue && <> <Ext href={`${view.gitlabUrl}/-/issues/${r.issue}`}>#{r.issue}</Ext></>}
            </Td>
            <Td dataLabel="State">{r.state}</Td>
            <Td dataLabel="See it in">
              {/* a plan is an analysis, with no agent and no traces */}
              {(r.links || []).filter((l) => r.mode !== 'plan' || l.title !== 'Traces').map((l, i) => <span key={l.title}>{i ? ' · ' : ''}<Ext href={l.url}>{l.title}</Ext></span>)}
            </Td>
          </Tr>
        ))}
      </Tbody>
    </Table>
  );
};

/** Everything about one app: environments side by side, then each environment's trail. */
export const AppOverview: FC<{ view: AppView }> = ({ view }) => {
  // ?tab=agent (the Traceability chain's "Agent activity" link) opens that tab
  const [params] = useSearchParams();
  const [tab, setTab] = useState<string | number>(params.get('tab') || view.environments[0]?.name || 'agent');
  return (
    <>
      <div style={gridOf('340px')}>
        {view.environments.map((env) => {
          const cmp = view.compare.find((c) => c.to === env.name);
          return <EnvironmentCard key={env.name} env={env} ahead={cmp?.ahead.length} aheadOf={cmp?.from}
            gitlabUrl={view.gitlabUrl} argoUrl={view.promotion?.argoUrl} />;
        })}
      </div>

      {view.compare
        .filter((c) => c.ahead.length > 0)
        .map((c) => (
          <Alert key={`${c.from}-${c.to}`} variant="info" isInline style={{ marginTop: 16 }}
            title={`${envTitle(c.from)} has ${c.ahead.length} commit(s) not yet in ${envTitle(c.to)}`}>
            <List isPlain>
              {c.ahead.map((cm) => (
                <ListItem key={cm.sha}>
                  <Ext href={cm.url}><code>{cm.short}</code> {cm.title}</Ext> <Content component="small">({cm.author})</Content>
                </ListItem>
              ))}
            </List>
          </Alert>
        ))}

      <Tabs activeKey={tab} onSelect={(_e, k) => setTab(k)} style={{ marginTop: 24 }} mountOnEnter>
        {[
          ...view.environments.map((env) => (
            <Tab key={env.name} eventKey={env.name} title={<TabTitleText>{envTitle(env.name)}</TabTitleText>}>
              <PageSection padding={{ default: 'noPadding' }} style={{ paddingTop: 16 }}>
                <Title headingLevel="h3">Deployments</Title>
                <Content component="p">
                  <Content component="small">
                    Every deployment to {envTitle(env.name)} recorded in GitLab, newest first. Select one to see its
                    commits, merge requests and issues, build and tests, images and, for promoted environments,
                    the promotion and release.
                  </Content>
                </Content>
                <EnvironmentDeployments env={env} />
                <Title headingLevel="h3" style={{ marginTop: 32 }}>Events</Title>
                <Content component="p">
                  <Content component="small">
                    Kubernetes events in {env.namespace} and Argo CD syncs, newest first.
                  </Content>
                </Content>
                <EventsTable events={env.events} />
              </PageSection>
            </Tab>
          )),
          ...(view.releaseIdentity
            ? [
                <Tab key="identity" eventKey="identity" title={<TabTitleText>Release identity</TabTitleText>}>
                  <PageSection padding={{ default: 'noPadding' }} style={{ paddingTop: 16 }}>
                    <Content component="p">
                      What each environment branch runs (GitOps Promoter). The same release has the same
                      source commit, image digests and manifests hash in every environment; the
                      release-identity gate blocks a promotion when they differ.
                      {view.promotion?.argoUrl && (
                        <> <Button variant="link" isInline component="a" href={view.promotion.argoUrl} target="_blank"
                          rel="noopener noreferrer">Argo CD</Button></>
                      )}
                    </Content>
                    <ReleaseIdentityView envs={view.releaseIdentity.environments} diffs={view.releaseIdentity.diffs} />
                  </PageSection>
                </Tab>,
              ]
            : []),
          <Tab key="agent" eventKey="agent" title={<TabTitleText>Agent activity</TabTitleText>}>
            <PageSection padding={{ default: 'noPadding' }} style={{ paddingTop: 16 }}>
              <Content component="p">
                MCP tool calls through the governed gateway (GitLab and OpenShift tools): which agent and
                user, which tool with which arguments, and what came of it. Expand a call for details;
                its trace opens in Observe → Traces.
              </Content>
              <AgentRunsTable view={view} />
              <AgentActivityTable calls={view.agentActivity} traces={view.traces} />
            </PageSection>
          </Tab>,
        ]}
      </Tabs>
      {view.errors.map((e) => (
        <Alert key={e} variant="warning" isInline isPlain title={e} />
      ))}
    </>
  );
};

export const ReleaseDashboardPage: FC = () => {
  const { app } = useParams<{ app?: string }>();
  const navigate = useNavigate();
  const apps = usePolled(fetchApps, 120000);
  const selected = app || defaultApp(apps.data);
  const loadApp = useCallback(() => fetchApp(selected as string), [selected]);
  const view = usePolled(selected ? loadApp : null, 3000);
  // the app's commits, for the commit box (it opens the commit's traceability chain)
  const loadChain = useCallback(() => fetchChain(selected as string), [selected]);
  const chain = usePolled(selected ? loadChain : null, 30000);

  return (
    <>
      <DocumentTitle>Release Dashboard</DocumentTitle>
      <ListPageHeader title="Release Dashboard">
        <Flex alignItems={{ default: 'alignItemsCenter' }}>
          {apps.data && apps.data.length > 0 && (
            <FlexItem>
              <AppPicker apps={apps.data} value={selected} onPick={(v) => navigate(`${BASE}/${v}`)} namesOnly />
            </FlexItem>
          )}
          {selected && chain.data && chain.data.releases.length > 0 && (
            <FlexItem>
              <ReleasePicker releases={chain.data.releases} onPick={(sha) => navigate(chainPath(selected, sha))} />
            </FlexItem>
          )}
          <FlexItem>
            <Button variant="plain" aria-label="Refresh" onClick={view.reload} icon={<SyncAltIcon />} />
          </FlexItem>
          {view.data && (
            <FlexItem>
              <Button variant="link" component={(props: object) => <Link {...props} to={chainPath(view.data!.app)} />}>
                Traceability chain
              </Button>
            </FlexItem>
          )}
          {view.data && (
            <FlexItem>
              <Button variant="link" component="a" href={view.data.gitlabUrl} target="_blank"
                rel="noopener noreferrer">
                GitLab {view.data.gitlabProject}
              </Button>
            </FlexItem>
          )}
        </Flex>
      </ListPageHeader>
      <PageSection>
        <Content component="p">
          What happened in each environment: what runs now, every deployment with its commits, merge requests,
          issues, tests and pipelines, promotions and releases, cluster events, and agent activity.
          {view.data && (
            <>
              {' '}Updated <Timestamp timestamp={view.data.generatedAt} />.
            </>
          )}
        </Content>
        {(apps.error || view.error) && <Alert variant="danger" isInline title={apps.error || view.error} />}
        {apps.data && apps.data.length === 0 && (
          <EmptyState titleText="No application you can see" headingLevel="h4">
            <EmptyStateBody>
              The dashboard shows apps whose environments you can view. Ask for view access to their projects.
            </EmptyStateBody>
          </EmptyState>
        )}
        {!view.data && !view.error && (apps.loading || view.loading) && <Spinner size="lg" />}
        {view.data && <AppOverview view={view.data} />}
      </PageSection>
    </>
  );
};
