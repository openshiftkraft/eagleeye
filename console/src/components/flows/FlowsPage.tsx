import { EmptyState, PageSection } from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import type { FC } from 'react';
import { Link } from 'react-router';

import { usePolled } from '../api';
import { Loading, StateLabel, when } from '../common';
import { fetchFlows, flowPath } from './api';

export const FlowsPage: FC = () => {
  const { data, error } = usePolled(fetchFlows);

  return (
    <>
      <DocumentTitle>Flows</DocumentTitle>
      <ListPageHeader title="Flows" />
      <PageSection>
        <Loading error={error} ready={!!data} />
        {data && data.length === 0 && <EmptyState titleText="No flows" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Flows">
            <Thead>
              <Tr>
                <Th>Flow</Th>
                <Th>Namespace</Th>
                <Th>Stages</Th>
                <Th>Last run</Th>
                <Th>Started</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((f) => (
                <Tr key={`${f.namespace}/${f.name}`}>
                  <Td dataLabel="Flow">
                    <Link to={flowPath(f.namespace, f.name)}>{f.name}</Link>
                  </Td>
                  <Td dataLabel="Namespace">{f.namespace}</Td>
                  <Td dataLabel="Stages">{f.stages.map((s) => s.title).join(' → ')}</Td>
                  <Td dataLabel="Last run">{f.lastRun ? <StateLabel state={f.lastRun.state} /> : '—'}</Td>
                  <Td dataLabel="Started">{when(f.lastRun?.startedAt)}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};
