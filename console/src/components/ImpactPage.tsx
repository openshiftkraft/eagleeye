import {
  Alert,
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

import { fetchImpact, fetchImpacts, usePolled } from './api';
import {
  Details,
  Links,
  Muted,
  StateLabel,
  appPath,
  impactPath,
  mergeWord,
  outcomeWord,
  ownerWord,
  policyWord,
  releasePath,
  rowsOf,
  runPath,
  when,
} from './common';

// What the running image has of the package: red while vulnerable, green once fixed.
const RUNNING: Record<string, { word: string; color: 'red' | 'green' | 'grey' }> = {
  vulnerable: { word: 'Vulnerable', color: 'red' },
  fixed: { word: 'Fixed', color: 'green' },
  absent: { word: 'Not used', color: 'grey' },
  unknown: { word: 'No SBOM', color: 'grey' },
};

const packageName = (purl: string) => purl.split('/').pop() ?? purl;

export const ImpactListPage: FC = () => {
  const { data, error } = usePolled(fetchImpacts);

  return (
    <>
      <DocumentTitle>Impact</DocumentTitle>
      <ListPageHeader title="Impact" />
      <PageSection>
        {error && <Alert variant="danger" isInline title={error} />}
        {!data && !error && <Spinner size="lg" />}
        {data && data.length === 0 && <EmptyState titleText="No fixes" headingLevel="h2" />}
        {data && data.length > 0 && (
          <Table variant="compact" aria-label="Impact">
            <Thead>
              <Tr>
                <Th>Fix</Th>
                <Th>Namespace</Th>
                <Th>Apps found</Th>
                <Th>Running vulnerable</Th>
                <Th>State</Th>
                <Th>Started</Th>
              </Tr>
            </Thead>
            <Tbody>
              {data.map((im) => (
                <Tr key={`${im.namespace}/${im.name}`}>
                  <Td dataLabel="Fix">
                    <Link to={impactPath(im.namespace, im.name)}>{im.title}</Link>
                    {im.cve && (
                      <>
                        {' '}
                        <Label isCompact variant="outline">
                          {im.cve}
                        </Label>
                      </>
                    )}
                  </Td>
                  <Td dataLabel="Namespace">{im.namespace}</Td>
                  <Td dataLabel="Apps found">{im.affected}</Td>
                  <Td dataLabel="Running vulnerable">
                    {im.vulnerableRunning > 0 ? (
                      <Label isCompact color="red">
                        {im.vulnerableRunning}
                      </Label>
                    ) : (
                      0
                    )}
                  </Td>
                  <Td dataLabel="State">
                    <StateLabel state={im.state} reason={im.reason} />
                  </Td>
                  <Td dataLabel="Started">{when(im.startedAt)}</Td>
                </Tr>
              ))}
            </Tbody>
          </Table>
        )}
      </PageSection>
    </>
  );
};

export const ImpactPage: FC = () => {
  const { namespace = '', name = '' } = useParams();
  const load = useCallback(() => fetchImpact(namespace, name), [namespace, name]);
  const { data: v, error } = usePolled(load);

  return (
    <>
      <DocumentTitle>{v?.title ?? 'Impact'}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/impact">Impact</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{v?.title ?? name}</BreadcrumbItem>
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
                  <Title headingLevel="h1">{v.title}</Title>
                </FlexItem>
                <FlexItem>
                  <StateLabel state={v.state} reason={v.reason} />
                </FlexItem>
                {v.cve && (
                  <FlexItem>
                    <Label isCompact variant="outline">
                      {v.cve}
                    </Label>
                  </FlexItem>
                )}
              </Flex>
              <Muted>
                <Links links={[...(v.links ?? []), ...(v.impactLinks ?? [])]} />
              </Muted>
            </StackItem>
            <StackItem>
              <Card isCompact>
                <CardHeader>
                  <CardTitle>Apps found</CardTitle>
                </CardHeader>
                <CardBody>
                  {v.apps.length === 0 ? (
                    <EmptyState titleText="No app uses this artifact" headingLevel="h3" />
                  ) : (
                    <Table variant="compact" aria-label="Apps found">
                      <Thead>
                        <Tr>
                          <Th>App</Th>
                          <Th>Version found</Th>
                          <Th>Remediation by</Th>
                          <Th>Merge</Th>
                          <Th>Policy</Th>
                          <Th>Result</Th>
                          <Th>State</Th>
                          <Th>Run</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {v.apps.map((a) => (
                          <Tr key={a.app}>
                            <Td dataLabel="App">
                              <Link to={appPath(v.namespace, a.app)}>{a.app}</Link>
                            </Td>
                            <Td dataLabel="Version found">{a.versions?.join(', ')}</Td>
                            <Td dataLabel="Remediation by">{ownerWord(a.owner)}</Td>
                            <Td dataLabel="Merge">{a.owner === 'ao' ? mergeWord(a.approval) : undefined}</Td>
                            <Td dataLabel="Policy">
                              {a.policyValid ? (
                                policyWord(true)
                              ) : (
                                <Label isCompact color="red">
                                  {policyWord(false, a.policyError)}
                                </Label>
                              )}
                            </Td>
                            <Td dataLabel="Result">{outcomeWord(a.outcome)}</Td>
                            <Td dataLabel="State">
                              <StateLabel state={a.state} reason={a.reason} />
                            </Td>
                            <Td dataLabel="Run">
                              {a.run && <Link to={runPath(a.run.namespace, a.run.name)}>Run</Link>}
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
                  <CardTitle>Running</CardTitle>
                </CardHeader>
                <CardBody>
                  {v.running.length === 0 ? (
                    <EmptyState titleText="Nothing deployed" headingLevel="h3" />
                  ) : (
                    <Table variant="compact" aria-label="Running">
                      <Thead>
                        <Tr>
                          <Th>App</Th>
                          <Th>Environment</Th>
                          <Th>Version running</Th>
                          <Th>Status</Th>
                          <Th>SBOM</Th>
                          <Th>Links</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {v.running.map((e) => (
                          <Tr key={e.app + e.environment}>
                            <Td dataLabel="App">
                              <Link to={releasePath(v.namespace, e.app)}>{e.app}</Link>
                            </Td>
                            <Td dataLabel="Environment">{e.environment}</Td>
                            <Td dataLabel="Version running">{e.version}</Td>
                            <Td dataLabel="Status">
                              <Label isCompact color={RUNNING[e.status].color}>
                                {RUNNING[e.status].word}
                              </Label>
                            </Td>
                            <Td dataLabel="SBOM">
                              {e.sbomPath && <Link to={`${e.sbomPath}?package=${encodeURIComponent(packageName(v.package))}`}>SBOM</Link>}
                            </Td>
                            <Td dataLabel="Links">
                              <Links links={e.links} />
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
                  <Table variant="compact" aria-label="Runs">
                    <Thead>
                      <Tr>
                        <Th>Run</Th>
                        <Th>State</Th>
                        <Th>Started</Th>
                      </Tr>
                    </Thead>
                    <Tbody>
                      {v.runs.map((r) => (
                        <Tr key={r.name}>
                          <Td dataLabel="Run">
                            <Link to={runPath(r.namespace, r.name)}>{r.title}</Link>
                          </Td>
                          <Td dataLabel="State">
                            <StateLabel state={r.state} reason={r.reason} />
                          </Td>
                          <Td dataLabel="Started">{when(r.startedAt)}</Td>
                        </Tr>
                      ))}
                    </Tbody>
                  </Table>
                </CardBody>
              </Card>
            </StackItem>
            <StackItem>
              <Details
                rows={[
                  ['package', v.package],
                  ...(v.sbomLabel ? [['SBOM label', v.sbomLabel] as [string, string]] : []),
                  ...rowsOf(v.details),
                ]}
              />
            </StackItem>
          </Stack>
        )}
      </PageSection>
    </>
  );
};
