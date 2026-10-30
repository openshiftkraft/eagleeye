import {
  Alert,
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  DescriptionList,
  DescriptionListDescription,
  DescriptionListGroup,
  DescriptionListTerm,
  EmptyState,
  Flex,
  FlexItem,
  Label,
  PageSection,
  Spinner,
  Stack,
  StackItem,
  Title,
} from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchApp, fetchApps, usePolled } from './api';
import {
  Details,
  Ext,
  Links,
  Muted,
  StateLabel,
  appPath,
  mergeWord,
  outcomeWord,
  ownerWord,
  policyWord,
  releasePath,
  rowsOf,
  runPath,
  when,
} from './common';
import type { State } from './types';

const PolicyLabel: FC<{ valid: boolean; error?: string }> = ({ valid, error }) =>
  valid ? <>{policyWord(true)}</> : (
    <Label isCompact color="red">
      {policyWord(false, error)}
    </Label>
  );

// Argo CD health as a state: green only when Healthy.
const healthState = (health?: string): State =>
  health === 'Healthy' ? 'Succeeded' : health === 'Progressing' ? 'Running' : health ? 'Failed' : 'Pending';

const HealthLabel: FC<{ health?: string }> = ({ health }) =>
  health ? (
    <Label isCompact color={healthState(health) === 'Succeeded' ? 'green' : healthState(health) === 'Running' ? 'blue' : 'red'}>
      {health}
    </Label>
  ) : null;

export const AppsPage: FC = () => {
  const { data, error } = usePolled(fetchApps);

  return (
    <>
      <DocumentTitle>Apps</DocumentTitle>
      <ListPageHeader title="Apps" />
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!data && !error && <Spinner size="lg" />}
        {data && data.length === 0 && <EmptyState titleText="No apps" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Apps">
            <Thead>
              <Tr>
                <Th>App</Th>
                <Th>Namespace</Th>
                <Th>Remediation by</Th>
                <Th>Merge</Th>
                <Th>Policy</Th>
                <Th>Health</Th>
                <Th>Last run</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((a) => (
                <Tr key={`${a.namespace}/${a.name}`}>
                  <Td dataLabel="App">
                    <Link to={appPath(a.namespace, a.name)}>{a.name}</Link>
                  </Td>
                  <Td dataLabel="Namespace">{a.namespace}</Td>
                  <Td dataLabel="Remediation by">{ownerWord(a.owner)}</Td>
                  <Td dataLabel="Merge">{a.owner === 'ao' ? mergeWord(a.approval) : undefined}</Td>
                  <Td dataLabel="Policy">
                    <PolicyLabel valid={a.policyValid} error={a.policyError} />
                  </Td>
                  <Td dataLabel="Health">
                    <HealthLabel health={a.health} />
                  </Td>
                  <Td dataLabel="Last run">
                    {a.lastRun && (
                      <>
                        <Link to={runPath(a.lastRun.run.namespace, a.lastRun.run.name)}>{a.lastRun.run.title}</Link>{' '}
                        <StateLabel state={a.lastRun.state} reason={a.lastRun.reason} />
                      </>
                    )}
                  </Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};

export const AppPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchApp(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load);

  return (
    <>
      <DocumentTitle>{name}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/apps">Apps</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!v && !error && <Spinner size="lg" />}
        {v && (
          <Stack hasGutter>
            <StackItem>
              <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsMd' }}>
                <FlexItem>
                  <Title headingLevel="h1">{v.name}</Title>
                </FlexItem>
                <FlexItem>
                  <HealthLabel health={v.health} />
                </FlexItem>
              </Flex>
              <Muted>
                {v.gitlabPath} · <Link to={releasePath(v.namespace, v.name)}>Release Dashboard</Link> · <Links links={v.links} />
              </Muted>
            </StackItem>
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Policy</CardTitle>
                </CardHeader>
                <CardBody>
                  <DescriptionList isCompact isHorizontal>
                    <DescriptionListGroup>
                      <DescriptionListTerm>Remediation by</DescriptionListTerm>
                      <DescriptionListDescription>{ownerWord(v.owner) ?? '—'}</DescriptionListDescription>
                    </DescriptionListGroup>
                    {v.owner === 'ao' && (
                      <DescriptionListGroup>
                        <DescriptionListTerm>Merge</DescriptionListTerm>
                        <DescriptionListDescription>{mergeWord(v.approval)}</DescriptionListDescription>
                      </DescriptionListGroup>
                    )}
                    <DescriptionListGroup>
                      <DescriptionListTerm>Policy file</DescriptionListTerm>
                      <DescriptionListDescription>
                        <PolicyLabel valid={v.policyValid} error={v.policyError} />
                      </DescriptionListDescription>
                    </DescriptionListGroup>
                  </DescriptionList>
                </CardBody>
              </Card>
            </StackItem>
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Deployments</CardTitle>
                </CardHeader>
                <CardBody>
                  {v.deployments.length === 0 ? (
                    <EmptyState titleText="Not deployed" headingLevel="h3" />
                  ) : (
                    <Table variant="compact" aria-label="Deployments">
                      <Thead>
                        <Tr>
                          <Th>Environment</Th>
                          <Th>Sync</Th>
                          <Th>Health</Th>
                          <Th>Updated</Th>
                          <Th>Links</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {v.deployments.map((d) => (
                          <Tr key={d.environment}>
                            <Td dataLabel="Environment">{d.environment}</Td>
                            <Td dataLabel="Sync">{d.sync}</Td>
                            <Td dataLabel="Health">
                              <HealthLabel health={d.health} />
                            </Td>
                            <Td dataLabel="Updated">{when(d.finishedAt)}</Td>
                            <Td dataLabel="Links">
                              <Links links={d.links} />
                            </Td>
                          </Tr>
                        ))}
                      </Tbody>
                    </Table>
                  )}
                </CardBody>
              </Card>
            </StackItem>
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Runs</CardTitle>
                </CardHeader>
                <CardBody>
                  {v.runs.length === 0 ? (
                    <EmptyState titleText="No runs" headingLevel="h3" />
                  ) : (
                    <Table variant="compact" aria-label="Runs">
                      <Thead>
                        <Tr>
                          <Th>Fix</Th>
                          <Th>State</Th>
                          <Th>Result</Th>
                          <Th>MR</Th>
                          <Th>Merged by</Th>
                          <Th>Ticket</Th>
                          <Th>Started</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {v.runs.map((r) => (
                          <Tr key={`${r.run.namespace}/${r.run.name}`}>
                            <Td dataLabel="Fix">
                              <Link to={runPath(r.run.namespace, r.run.name)}>{r.run.title}</Link>
                            </Td>
                            <Td dataLabel="State">
                              <StateLabel state={r.state} reason={r.reason} />
                            </Td>
                            <Td dataLabel="Result">{outcomeWord(r.outcome)}</Td>
                            <Td dataLabel="MR">{r.change && <Ext link={r.change} />}</Td>
                            <Td dataLabel="Merged by">{r.mergedBy}</Td>
                            <Td dataLabel="Ticket">
                              {r.ticket?.links?.[0] && <Ext link={r.ticket.links[0]}>{r.ticket.number}</Ext>}
                            </Td>
                            <Td dataLabel="Started">{when(r.startedAt)}</Td>
                          </Tr>
                        ))}
                      </Tbody>
                    </Table>
                  )}
                </CardBody>
              </Card>
            </StackItem>
            <StackItem>
              <Details
                rows={[...rowsOf(v.details), ...v.deployments.flatMap((d) => rowsOf(d.details, d.environment))]}
              />
            </StackItem>
          </Stack>
        )}
      </PageSection>
    </>
  );
};
