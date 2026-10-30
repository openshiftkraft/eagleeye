import { Alert, EmptyState, PageSection, Spinner } from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import type { FC } from 'react';
import { Link } from 'react-router';

import { fetchTickets, usePolled } from './api';
import { Ext, StateLabel, appPath, runPath, when } from './common';
import type { TicketRow } from './types';

const Row: FC<{ t: TicketRow; child?: boolean }> = ({ t, child }) => (
  <Tr>
    <Td dataLabel="Ticket">
      {child && '↳ '}
      {t.links?.[0] ? <Ext link={t.links[0]}>{t.number}</Ext> : t.number}
    </Td>
    <Td dataLabel="Title">{t.title}</Td>
    <Td dataLabel="ServiceNow">{t.ticketState}</Td>
    <Td dataLabel="State">
      <StateLabel state={t.state} />
    </Td>
    <Td dataLabel="Run">{t.run && <Link to={runPath(t.run.namespace, t.run.name)}>{t.run.title}</Link>}</Td>
    <Td dataLabel="App">{t.app && <Link to={appPath(t.namespace, t.app)}>{t.app}</Link>}</Td>
    <Td dataLabel="Opened">{when(t.openedAt)}</Td>
  </Tr>
);

export const TicketsPage: FC = () => {
  const { data, error } = usePolled(fetchTickets);

  return (
    <>
      <DocumentTitle>Tickets</DocumentTitle>
      <ListPageHeader title="Tickets" />
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!data && !error && <Spinner size="lg" />}
        {data && data.length === 0 && <EmptyState titleText="No tickets" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Tickets">
            <Thead>
              <Tr>
                <Th>Ticket</Th>
                <Th>Title</Th>
                <Th>ServiceNow</Th>
                <Th>State</Th>
                <Th>Run</Th>
                <Th>App</Th>
                <Th>Opened</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.flatMap((p) => [
                <Row key={`${p.namespace}/${p.number}`} t={p} />,
                ...(p.children ?? []).map((c) => <Row key={`${c.namespace}/${c.number}`} t={c} child />),
              ])}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};
