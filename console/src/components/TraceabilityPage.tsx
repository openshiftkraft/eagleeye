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
  PageSection,
  Stack,
  StackItem,
  Title,
} from '@patternfly/react-core';
import { ArrowRightIcon } from '@patternfly/react-icons';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { Fragment, useCallback } from 'react';
import type { FC } from 'react';
import { Link, useParams } from 'react-router';

import { fetchChain, fetchChains, usePolled } from './api';
import { ActorLabel, Links, Loading, Muted, StateLabel, appPath, chainPath, runPath, when } from './common';
import type { ChainNode, Fact } from './types';

const FactLine: FC<{ f: Fact }> = ({ f }) => (
  <div>
    <Muted>
      {f.label}:{' '}
      {f.path ? (
        <Link to={f.path}>{f.value}</Link>
      ) : f.url ? (
        <a href={f.url} target="_blank" rel="noopener noreferrer">
          {f.value}
        </a>
      ) : (
        f.value
      )}
    </Muted>
  </div>
);

const Node: FC<{ n: ChainNode; i: number }> = ({ n, i }) => (
  <div
    style={{
      width: 230,
      padding: 'var(--pf-t--global--spacer--sm)',
      border: '1px solid var(--pf-t--global--border--color--default)',
      borderRadius: 'var(--pf-t--global--border--radius--small)',
    }}
  >
    <Stack>
      <StackItem>
        <strong>
          {i}. {n.title}
        </strong>{' '}
        <StateLabel state={n.state} reason={n.reason} />
      </StackItem>
      {n.actor && (
        <StackItem>
          <ActorLabel actor={n.actor} />
        </StackItem>
      )}
      {n.at && (
        <StackItem>
          <Muted>{when(n.at)}</Muted>
        </StackItem>
      )}
      <StackItem>
        {n.facts?.map((f) => (
          <FactLine key={f.label + f.value} f={f} />
        ))}
      </StackItem>
      {n.links && n.links.length > 0 && (
        <StackItem>
          <Muted>
            <Links links={n.links} />
          </Muted>
        </StackItem>
      )}
    </Stack>
  </div>
);

export const TraceabilityListPage: FC = () => {
  const { data, error } = usePolled(fetchChains);
  return (
    <>
      <DocumentTitle>Traceability</DocumentTitle>
      <ListPageHeader title="Traceability" />
      <PageSection>
        <Loading error={error} ready={!!data} />
        {data && data.length === 0 && <EmptyState titleText="Nothing to trace" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Traceability">
            <Thead>
              <Tr>
                <Th>App</Th>
                <Th>Fix</Th>
                <Th>Namespace</Th>
                <Th>State</Th>
                <Th>Started</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((c) => (
                <Tr key={`${c.namespace}/${c.name}`}>
                  <Td dataLabel="App">
                    <Link to={chainPath(c.namespace, c.name)}>{c.app}</Link>
                  </Td>
                  <Td dataLabel="Fix">{c.run.title}</Td>
                  <Td dataLabel="Namespace">{c.namespace}</Td>
                  <Td dataLabel="State">
                    <StateLabel state={c.state} reason={c.reason} />
                  </Td>
                  <Td dataLabel="Started">{when(c.startedAt)}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};

export const TraceabilityPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchChain(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load);
  let n = 0;

  return (
    <>
      <DocumentTitle>{v ? `${v.app} · ${v.run.title}` : 'Traceability'}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/traceability">Traceability</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{v?.app ?? name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        <Loading error={error} ready={!!v} />
        {v && (
          <Stack hasGutter>
            <StackItem>
              <Flex alignItems={{ default: 'alignItemsCenter' }} spaceItems={{ default: 'spaceItemsMd' }}>
                <FlexItem>
                  <Title headingLevel="h1">
                    <Link to={appPath(v.namespace, v.app)}>{v.app}</Link> · {v.run.title}
                  </Title>
                </FlexItem>
                <FlexItem>
                  <StateLabel state={v.state} reason={v.reason} />
                </FlexItem>
              </Flex>
              <Muted>
                {when(v.startedAt)} · <Link to={runPath(v.run.namespace, v.run.name)}>Run</Link>
              </Muted>
            </StackItem>
            {v.lanes.map((lane) => (
              <StackItem key={lane.title}>
                <Card isCompact>
                  <CardHeader>
                    <CardTitle>{lane.title}</CardTitle>
                  </CardHeader>
                  <CardBody>
                    <Flex alignItems={{ default: 'alignItemsFlexStart' }} spaceItems={{ default: 'spaceItemsSm' }}>
                      {lane.nodes.map((node, i) => (
                        <Fragment key={node.key}>
                          {i > 0 && (
                            <FlexItem style={{ paddingTop: 'var(--pf-t--global--spacer--sm)' }}>
                              <ArrowRightIcon color="var(--pf-t--global--icon--color--subtle)" />
                            </FlexItem>
                          )}
                          <FlexItem>
                            <Node n={node} i={++n} />
                          </FlexItem>
                        </Fragment>
                      ))}
                    </Flex>
                  </CardBody>
                </Card>
              </StackItem>
            ))}
          </Stack>
        )}
      </PageSection>
    </>
  );
};
