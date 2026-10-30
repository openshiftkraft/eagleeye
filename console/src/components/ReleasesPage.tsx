import {
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  EmptyState,
  Flex,
  FlexItem,
  Label,
  PageSection,
  Stack,
  StackItem,
  Tab,
  Tabs,
  TabTitleText,
  Title,
} from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchRelease, fetchReleases, usePolled } from './api';
import { Details, Links, Loading, Muted, appPath, releasePath, rowsOf, runPath, when } from './common';
import type { EnvironmentView } from './types';

// Argo CD health in colour: green only when Healthy.
export const HealthLabel: FC<{ health?: string }> = ({ health }) =>
  health ? (
    <Label isCompact color={health === 'Healthy' ? 'green' : health === 'Progressing' ? 'blue' : 'red'}>
      {health}
    </Label>
  ) : null;

const Environment: FC<{ env: EnvironmentView }> = ({ env }) => {
  const [tab, setTab] = useState<string | number>('rollouts');
  return (
    <Card isCompact>
      <CardHeader>
        <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsSm' }}>
          <FlexItem>
            <CardTitle>{env.environment}</CardTitle>
          </FlexItem>
          <FlexItem>
            <HealthLabel health={env.health} />
          </FlexItem>
          <FlexItem>
            <Muted>{env.sync}</Muted>
          </FlexItem>
        </Flex>
      </CardHeader>
      <CardBody>
        <Stack hasGutter>
          <StackItem>
            <Muted>
              Running {env.revision} {env.title && `· ${env.title}`} · {when(env.deployedAt)}
              {env.run && (
                <>
                  {' · '}
                  <Link to={runPath(env.run.namespace, env.run.name)}>Run</Link>
                </>
              )}
              {env.sbomPath && (
                <>
                  {' · '}
                  <Link to={env.sbomPath}>SBOM</Link>
                </>
              )}
              {' · '}
              <Links links={env.links} />
            </Muted>
          </StackItem>
          <StackItem>
            <Tabs activeKey={tab} onSelect={(_e, k) => setTab(k)} isBox={false}>
              <Tab eventKey="rollouts" title={<TabTitleText>Rollouts</TabTitleText>}>
                <Table variant="compact" aria-label="Rollouts">
                  <Thead>
                    <Tr>
                      <Th>When</Th>
                      <Th>Revision</Th>
                      <Th>Change</Th>
                      <Th>Health</Th>
                      <Th>Run</Th>
                      <Th>Links</Th>
                    </Tr>
                  </Thead>
                  <Tbody>
                    {env.history.map((h) => (
                      <Tr key={h.at + h.revision}>
                        <Td dataLabel="When">{when(h.at)}</Td>
                        <Td dataLabel="Revision">{h.revision}</Td>
                        <Td dataLabel="Change">{h.title}</Td>
                        <Td dataLabel="Health">
                          <HealthLabel health={h.health} />
                        </Td>
                        <Td dataLabel="Run">{h.run && <Link to={runPath(h.run.namespace, h.run.name)}>{h.run.title}</Link>}</Td>
                        <Td dataLabel="Links">
                          <Links links={h.links} />
                          {h.sbomPath && (
                            <>
                              {h.links && h.links.length > 0 && ' · '}
                              <Link to={h.sbomPath}>SBOM</Link>
                            </>
                          )}
                        </Td>
                      </Tr>
                    ))}
                  </Tbody>
                </Table>
              </Tab>
              <Tab eventKey="events" title={<TabTitleText>Events</TabTitleText>}>
                {env.events.length === 0 ? (
                  <EmptyState titleText="No events" headingLevel="h4" />
                ) : (
                  <Table variant="compact" aria-label="Events">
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
                      {env.events.map((e, i) => (
                        <Tr key={i}>
                          <Td dataLabel="When">{when(e.at)}</Td>
                          <Td dataLabel="Source">{e.source === 'argocd' ? 'Argo CD' : 'Kubernetes'}</Td>
                          <Td dataLabel="Reason">
                            {e.type === 'Warning' ? (
                              <Label isCompact color="orange">
                                {e.reason}
                              </Label>
                            ) : (
                              e.reason
                            )}
                          </Td>
                          <Td dataLabel="Object">{e.object}</Td>
                          <Td dataLabel="Message">{e.message}</Td>
                        </Tr>
                      ))}
                    </Tbody>
                  </Table>
                )}
              </Tab>
            </Tabs>
          </StackItem>
          <StackItem>
            <Details rows={[...(env.image ? [['image', env.image] as [string, string]] : []), ...rowsOf(env.details)]} />
          </StackItem>
        </Stack>
      </CardBody>
    </Card>
  );
};

export const ReleasesListPage: FC = () => {
  const { data, error } = usePolled(fetchReleases);
  return (
    <>
      <DocumentTitle>Releases</DocumentTitle>
      <ListPageHeader title="Releases" />
      <PageSection>
        <Loading error={error} ready={!!data} />
        {data && data.length === 0 && <EmptyState titleText="Nothing deployed" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Releases">
            <Thead>
              <Tr>
                <Th>App</Th>
                <Th>Environment</Th>
                <Th>Namespace</Th>
                <Th>Running</Th>
                <Th>Health</Th>
                <Th>Deployed</Th>
                <Th>Run</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((r) => (
                <Tr key={`${r.namespace}/${r.app}/${r.environment}`}>
                  <Td dataLabel="App">
                    <Link to={releasePath(r.namespace, r.app)}>{r.app}</Link>
                  </Td>
                  <Td dataLabel="Environment">{r.environment}</Td>
                  <Td dataLabel="Namespace">{r.namespace}</Td>
                  <Td dataLabel="Running">
                    {r.revision} {r.title && <Muted>{r.title}</Muted>}
                  </Td>
                  <Td dataLabel="Health">
                    <HealthLabel health={r.health} />
                  </Td>
                  <Td dataLabel="Deployed">{when(r.deployedAt)}</Td>
                  <Td dataLabel="Run">{r.run && <Link to={runPath(r.run.namespace, r.run.name)}>{r.run.title}</Link>}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};

export const ReleasePage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchRelease(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load);
  return (
    <>
      <DocumentTitle>{name}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/releases">Releases</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        <Loading error={error} ready={!!v} />
        {v && (
          <Stack hasGutter>
            <StackItem>
              <Title headingLevel="h1">
                <Link to={appPath(v.namespace, v.app)}>{v.app}</Link>
              </Title>
              <Muted>
                {v.gitlabPath} · <Links links={v.links} />
              </Muted>
            </StackItem>
            {v.environments.map((e) => (
              <StackItem key={e.environment}>
                <Environment env={e} />
              </StackItem>
            ))}
          </Stack>
        )}
      </PageSection>
    </>
  );
};
