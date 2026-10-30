import { Alert, EmptyState, PageSection, Spinner } from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import type { FC } from 'react';
import { Link } from 'react-router';

import { fetchRuns, usePolled } from './api';
import { StateLabel, when } from './common';

export const runPath = (namespace: string, name: string) =>
  `/eagleeye/runs/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`;

export const RunsPage: FC = () => {
  const { data, error } = usePolled(fetchRuns);

  return (
    <>
      <DocumentTitle>Runs</DocumentTitle>
      <ListPageHeader title="Runs" />
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!data && !error && <Spinner size="lg" />}
        {data && data.length === 0 && <EmptyState titleText="No runs" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Runs">
            <Thead>
              <Tr>
                <Th>Fix</Th>
                <Th>Namespace</Th>
                <Th>Apps</Th>
                <Th>State</Th>
                <Th>Started</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((r) => (
                <Tr key={`${r.namespace}/${r.name}`}>
                  <Td dataLabel="Fix">
                    <Link to={runPath(r.namespace, r.name)}>{r.title}</Link>
                  </Td>
                  <Td dataLabel="Namespace">{r.namespace}</Td>
                  <Td dataLabel="Apps">{r.apps}</Td>
                  <Td dataLabel="State">
                    <StateLabel state={r.state} reason={r.reason} />
                  </Td>
                  <Td dataLabel="Started">{when(r.startedAt)}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};
