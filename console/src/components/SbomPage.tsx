import {
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardHeader,
  CardTitle,
  PageSection,
  SearchInput,
  Stack,
  StackItem,
  Title,
} from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';

import { fetchSbom, usePolled } from './api';
import { Details, Links, Loading, Muted, appPath } from './common';

const ECOSYSTEM: Record<string, string> = { maven: 'Maven', rpm: 'RPM', npm: 'npm', pypi: 'PyPI', golang: 'Go' };

export const SbomPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const [params] = useSearchParams();
  const [filter, setFilter] = useState(params.get('package') ?? '');
  const load = useCallback(() => fetchSbom(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load, 60000);
  const shown = (s: string) => !filter || s.toLowerCase().includes(filter.toLowerCase());
  const listed = v?.ecosystems.reduce((n, e) => n + e.packages.length, 0) ?? 0;

  return (
    <>
      <DocumentTitle>{`SBOM ${name}`}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>SBOM</BreadcrumbItem>
          <BreadcrumbItem isActive>{name}</BreadcrumbItem>
        </Breadcrumb>
      </PageSection>
      <PageSection>
        <Loading error={error} ready={!!v} />
        {v && (
          <Stack hasGutter>
            <StackItem>
              <Title headingLevel="h1">SBOM {v.app && <Link to={appPath(v.namespace, v.app)}>{v.app}</Link>}</Title>
              <Muted>
                {v.format} · {v.origin === 'tpa' ? 'TPA' : v.origin} · {listed} packages listed of {v.total} components
                {v.usedBy && v.usedBy.length > 0 && ` · running in ${v.usedBy.join(', ')}`} · <Links links={v.links} />
              </Muted>
            </StackItem>
            <StackItem>
              <SearchInput placeholder="Package" value={filter} onChange={(_e, s) => setFilter(s)} onClear={() => setFilter('')} />
            </StackItem>
            {v.ecosystems.map((eco) => {
              const pkgs = eco.packages.filter((p) => shown(p.name));
              if (pkgs.length === 0) return null;
              return (
                <StackItem key={eco.name}>
                  <Card isCompact>
                    <CardHeader>
                      <CardTitle>
                        {ECOSYSTEM[eco.name] ?? eco.name} ({pkgs.length})
                      </CardTitle>
                    </CardHeader>
                    <CardBody>
                      <Table variant="compact" aria-label={eco.name}>
                        <Thead>
                          <Tr>
                            <Th>Package</Th>
                            <Th>Version</Th>
                          </Tr>
                        </Thead>
                        <Tbody>
                          {pkgs.map((p) => (
                            <Tr key={p.purl}>
                              <Td dataLabel="Package">{p.name}</Td>
                              <Td dataLabel="Version">{p.version}</Td>
                            </Tr>
                          ))}
                        </Tbody>
                      </Table>
                    </CardBody>
                  </Card>
                </StackItem>
              );
            })}
            <StackItem>
              <Details
                rows={[['subject', v.subject], ['labels', (v.labels ?? []).join(', ')], ...Object.entries(v.details ?? {})]}
              />
            </StackItem>
          </Stack>
        )}
      </PageSection>
    </>
  );
};
