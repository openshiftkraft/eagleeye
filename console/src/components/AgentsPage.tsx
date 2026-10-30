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
  Title,
} from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchAgent, fetchAgents, usePolled } from './api';
import { Details, Links, Loading, Muted, StateLabel, agentPath, appPath, outcomeWord, rowsOf, runPath, when } from './common';
import type { ToolCall } from './types';

const outcome = (o?: string) => outcomeWord(o) ?? (o === 'verified' ? 'Verified' : o === 'failed' ? 'Failed' : o);

const SERVER: Record<string, string> = { gitlab: 'GitLab MCP', oc: 'oc', tpa: 'TPA', skill: 'Skill' };

const CallOutcome: FC<{ c: ToolCall }> = ({ c }) => (
  <Label isCompact color={c.outcome === 'ok' ? 'green' : c.outcome === 'refused' ? 'orange' : 'red'}>
    {c.outcome}
  </Label>
);

export const AgentsListPage: FC = () => {
  const { data, error } = usePolled(fetchAgents);
  return (
    <>
      <DocumentTitle>Agents</DocumentTitle>
      <ListPageHeader title="Agents" />
      <PageSection>
        <Loading error={error} ready={!!data} />
        {data && data.length === 0 && <EmptyState titleText="No agent runs" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Agents">
            <Thead>
              <Tr>
                <Th>Agent</Th>
                <Th>App</Th>
                <Th>Fix</Th>
                <Th>Namespace</Th>
                <Th>Result</Th>
                <Th>State</Th>
                <Th>Tool calls</Th>
                <Th>Started</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((a) => (
                <Tr key={`${a.namespace}/${a.name}`}>
                  <Td dataLabel="Agent">
                    <Link to={agentPath(a.namespace, a.name)}>{a.agent}</Link>
                  </Td>
                  <Td dataLabel="App">{a.app && <Link to={appPath(a.namespace, a.app)}>{a.app}</Link>}</Td>
                  <Td dataLabel="Fix">{a.run && <Link to={runPath(a.run.namespace, a.run.name)}>{a.run.title}</Link>}</Td>
                  <Td dataLabel="Namespace">{a.namespace}</Td>
                  <Td dataLabel="Result">{outcome(a.outcome)}</Td>
                  <Td dataLabel="State">
                    <StateLabel state={a.state} />
                  </Td>
                  <Td dataLabel="Tool calls">{a.calls}</Td>
                  <Td dataLabel="Started">{when(a.startedAt)}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};

export const AgentPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchAgent(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load);
  return (
    <>
      <DocumentTitle>{v?.agent ?? name}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/agents">Agents</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{v?.agent ?? name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        <Loading error={error} ready={!!v} />
        {v && (
          <Stack hasGutter>
            <StackItem>
              <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsMd' }}>
                <FlexItem>
                  <Title headingLevel="h1">{v.agent}</Title>
                </FlexItem>
                <FlexItem>
                  <StateLabel state={v.state} />
                </FlexItem>
                {outcome(v.outcome) && (
                  <FlexItem>
                    <Label isCompact variant="outline">
                      {outcome(v.outcome)}
                    </Label>
                  </FlexItem>
                )}
              </Flex>
              <Muted>
                {v.runtime === 'opencode' ? 'OpenCode' : v.runtime} · skill {v.skill} · {when(v.startedAt)}
                {v.finishedAt && ` – ${when(v.finishedAt)}`}
                {v.app && (
                  <>
                    {' · '}
                    <Link to={appPath(v.namespace, v.app)}>{v.app}</Link>
                  </>
                )}
                {v.run && (
                  <>
                    {' · '}
                    <Link to={runPath(v.run.namespace, v.run.name)}>Run</Link>
                  </>
                )}
                {' · '}
                <Links links={v.links} />
              </Muted>
            </StackItem>
            {v.summary && (
              <StackItem>
                <Card isCompact>
                  <CardHeader>
                    <CardTitle>Agent's summary</CardTitle>
                  </CardHeader>
                  <CardBody>{v.summary}</CardBody>
                </Card>
              </StackItem>
            )}
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Tool calls</CardTitle>
                </CardHeader>
                <CardBody>
                  {v.toolCalls.length === 0 ? (
                    <EmptyState titleText="No tool calls" headingLevel="h3" />
                  ) : (
                    <Table variant="compact" aria-label="Tool calls">
                      <Thead>
                        <Tr>
                          <Th>When</Th>
                          <Th>Tool</Th>
                          <Th>Call</Th>
                          <Th>On</Th>
                          <Th>Result</Th>
                          <Th>Duration</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {v.toolCalls.map((c, i) => (
                          <Tr key={i}>
                            <Td dataLabel="When">{when(c.at)}</Td>
                            <Td dataLabel="Tool">{SERVER[c.server] ?? c.server}</Td>
                            <Td dataLabel="Call">
                              <code>{c.tool}</code>
                            </Td>
                            <Td dataLabel="On">
                              {c.url ? (
                                <a href={c.url} target="_blank" rel="noopener noreferrer">
                                  {c.target}
                                </a>
                              ) : (
                                c.target
                              )}
                            </Td>
                            <Td dataLabel="Result">
                              <CallOutcome c={c} />
                            </Td>
                            <Td dataLabel="Duration">{c.durationMs ? `${(c.durationMs / 1000).toFixed(1)} s` : ''}</Td>
                          </Tr>
                        ))}
                      </Tbody>
                    </Table>
                  )}
                </CardBody>
              </Card>
            </StackItem>
            <StackItem>
              <Details rows={rowsOf(v.details)} />
            </StackItem>
          </Stack>
        )}
      </PageSection>
    </>
  );
};
