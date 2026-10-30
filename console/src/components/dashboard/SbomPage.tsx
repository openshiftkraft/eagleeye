import { Alert, Content, Label, PageSection, SearchInput, Spinner, Toolbar, ToolbarContent, ToolbarItem } from '@patternfly/react-core';
import { Table, Tbody, Td, Th, Thead, Tr } from '@patternfly/react-table';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useState } from 'react';
import type { FC } from 'react';
import { Link, useLocation } from 'react-router';

import { fetchSbom, usePolled } from './api';
import { Ext, When } from './EnvironmentView';
import { BASE } from './plugin';

/** The SBOM of one running image: what built it and every package it ships (from the SBOM store). */
export const SbomPage: FC = () => {
  const q = new URLSearchParams(useLocation().search);
  const digest = q.get('digest') || '';
  const highlight = q.get('package') || '';
  const cve = q.get('cve') || 'the CVE';
  const vulnerable = q.get('state') === 'vulnerable';
  const load = useCallback(() => fetchSbom(digest), [digest]);
  const view = usePolled(digest ? load : null, 300000);
  const [filter, setFilter] = useState(highlight.split(':').pop() || '');
  const s = view.data;
  const l = s?.labels || {};
  const rows = (s?.packages || []).filter((p) => !filter || `${p.name} ${p.purl}`.toLowerCase().includes(filter.toLowerCase()));
  const isHit = (purl?: string, name?: string) => !!highlight && (name === highlight || (purl || '').includes(highlight.replace(':', '/')));
  return (
    <>
      <DocumentTitle>SBOM</DocumentTitle>
      <ListPageHeader title={`SBOM: ${l.component || l.app || digest.slice(0, 19)}`} />
      <PageSection>
        {view.error && <Alert variant="danger" isInline title="Could not load the SBOM">{view.error}</Alert>}
        {!s && !view.error && <Spinner size="lg" />}
        {s && (
          <>
            <Content component="p">
              {l.app && <>App <Link to={`${BASE}/${l.app}`}>{l.app}</Link> · </>}
              {l.revision && <>built from <Ext href={s.gitlabUrl ? `${s.gitlabUrl}/-/commit/${l.revision}` : undefined}><code>{l.revision.slice(0, 8)}</code></Ext> · </>}
              {l.pipelinerun && l.image && (
                <>by <Link to={`/k8s/ns/${l.image.split('/')[1]}/tekton.dev~v1~PipelineRun/${l.pipelinerun}`}>{l.pipelinerun}</Link> · </>
              )}
              uploaded <When at={s.ingested} /> · {s.packages.length} packages
            </Content>
            <Toolbar>
              <ToolbarContent>
                <ToolbarItem>
                  <SearchInput placeholder="Search packages" value={filter} onChange={(_e, v) => setFilter(v)} onClear={() => setFilter('')} />
                </ToolbarItem>
              </ToolbarContent>
            </Toolbar>
            <Table aria-label="packages" variant="compact">
              <Thead><Tr><Th>Package</Th><Th>Version</Th><Th>Package URL</Th></Tr></Thead>
              <Tbody>
                {rows.map((p) => (
                  <Tr key={p.purl || `${p.name}@${p.version}`} isRowSelected={isHit(p.purl, p.name)}>
                    <Td>{p.name} {isHit(p.purl, p.name) && (
                      <Label isCompact color={vulnerable ? 'red' : 'green'}>{vulnerable ? `vulnerable to ${cve}` : `fixed for ${cve}`}</Label>
                    )}</Td>
                    <Td>{p.version}</Td>
                    <Td><code>{p.purl}</code></Td>
                  </Tr>
                ))}
              </Tbody>
            </Table>
          </>
        )}
      </PageSection>
    </>
  );
};
