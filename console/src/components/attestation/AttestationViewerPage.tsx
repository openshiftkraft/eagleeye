/**
 * EagleEye page: lists container images from the tenant's Nexus OCI registry
 * and their tags in a master-detail layout matching the standalone viewer.
 *
 * Top card: image list table. Bottom card: tag detail table for the selected
 * image, with sortable Created column and "View attestations" action links.
 *
 * A tenant is its EagleEye namespace: when the user can read several that have a viewer (an
 * admin), a selector appears; a tenant's user sees only their own registry.
 */
import {
  Card,
  CardBody,
  CardTitle,
  EmptyState,
  Label,
  PageSection,
  Select,
  SelectOption,
  MenuToggle,
  Split,
  SplitItem,
} from '@patternfly/react-core';
import { Table, Thead, Tr, Th, Tbody, Td } from '@patternfly/react-table';
import {
  CubeIcon,
  RegistryIcon,
  SearchIcon,
  SortAmountDownIcon,
  SortAmountUpIcon,
} from '@patternfly/react-icons';
import { DocumentTitle, ListPageHeader } from '@openshift-console/dynamic-plugin-sdk';
import { useCallback, useEffect, useMemo, useState, type FC } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';

import { usePolled } from '../api';
import { Loading } from '../common';
import { attestationPage, attestationTenants, fetchImages } from './api';
import type { ImageInfo } from './types';

function shortDigest(digest: string): string {
  if (!digest) return '';
  const parts = digest.split(':');
  return parts.length > 1 ? parts[1].substring(0, 12) : digest.substring(0, 12);
}

function formatDate(iso: string): string {
  if (!iso) return '-';
  try {
    const d = new Date(iso);
    return d.toLocaleString(undefined, {
      year: 'numeric', month: 'short', day: 'numeric',
      hour: '2-digit', minute: '2-digit',
    });
  } catch {
    return iso;
  }
}

function formatSize(bytes: number): string {
  if (!bytes || bytes === 0) return '-';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

type SortOrder = 'newest' | 'oldest';

export const AttestationViewerPage: FC = () => {
  const [tenants, setTenants] = useState<string[]>([]);
  // the namespace chosen, in the URL (?namespace=): the image page's breadcrumb comes back to it
  const [search, setSearch] = useSearchParams();
  const tenant = search.get('namespace') ?? undefined;
  const setTenant = useCallback((ns: string) => setSearch({ namespace: ns }, { replace: true }), [setSearch]);
  const [tenantOpen, setTenantOpen] = useState(false);
  const [selectedRepo, setSelectedRepo] = useState<string | null>(null);
  const [sortOrder, setSortOrder] = useState<SortOrder>('newest');
  const navigate = useNavigate();

  useEffect(() => {
    attestationTenants().then((t) => {
      setTenants(t);
      if (t.length === 1 && !tenant) setTenant(t[0]);
    });
  }, [setTenant, tenant]);

  const loader = useCallback(
    () => (tenant ? fetchImages(tenant) : Promise.resolve([])),
    [tenant],
  );
  const { data: images, error } = usePolled(loader, 10000);

  const imagesWithTags = useMemo(
    () => (images ?? []).filter((img) => img.tags && img.tags.length > 0),
    [images],
  );

  const selectedImage: ImageInfo | null = selectedRepo
    ? imagesWithTags.find((img) => img.repository === selectedRepo) ?? null
    : null;

  const sortedTags = useMemo(() => {
    if (!selectedImage) return [];
    return [...selectedImage.tags].sort((a, b) => {
      if (!a.created && !b.created) return 0;
      if (!a.created) return 1;
      if (!b.created) return -1;
      return sortOrder === 'newest'
        ? b.created.localeCompare(a.created)
        : a.created.localeCompare(b.created);
    });
  }, [selectedImage, sortOrder]);

  return (
    <>
      <DocumentTitle>SLSA Attestations</DocumentTitle>
      <ListPageHeader title="SLSA Attestations" />
      <PageSection>
        {tenants.length > 1 && (
          <div style={{ marginBottom: '16px' }}>
            <Select
              isOpen={tenantOpen}
              onOpenChange={setTenantOpen}
              selected={tenant}
              onSelect={(_e, val) => { setTenant(val as string); setTenantOpen(false); setSelectedRepo(null); }}
              toggle={(ref) => (
                <MenuToggle ref={ref} onClick={() => setTenantOpen(!tenantOpen)} isExpanded={tenantOpen}>
                  {tenant ?? 'Select a namespace'}
                </MenuToggle>
              )}
            >
              {tenants.map((t) => (
                <SelectOption key={t} value={t}>
                  {t}
                </SelectOption>
              ))}
            </Select>
          </div>
        )}

        {!tenant && tenants.length > 1 && (
          <EmptyState titleText="Select a namespace" headingLevel="h2" />
        )}

        {tenant && (
          <>
            <Loading error={error} ready={!!images} />
            {images && images.length === 0 && (
              <EmptyState titleText="No container images" headingLevel="h2" />
            )}
            {imagesWithTags.length > 0 && (
              <>
                <div style={{ fontSize: '16px', fontWeight: 600, color: 'var(--pf-t--global--text--color--regular)', marginBottom: '16px' }}>
                  <RegistryIcon style={{ marginRight: '8px', color: 'var(--pf-t--global--text--color--subtle)' }} />
                  Registry: {imagesWithTags[0]?.registry}
                </div>

                <Card style={{ marginBottom: '16px' }}>
                  <CardBody>
                    <Table variant="compact" aria-label="Container images">
                      <Thead>
                        <Tr>
                          <Th>Image</Th>
                          <Th>Tags</Th>
                        </Tr>
                      </Thead>
                      <Tbody>
                        {imagesWithTags.map((img) => (
                          <Tr
                            key={img.repository}
                            isClickable
                            isRowSelected={selectedRepo === img.repository}
                            onRowClick={() => setSelectedRepo(img.repository)}
                            style={{ cursor: 'pointer' }}
                          >
                            <Td dataLabel="Image">
                              <CubeIcon style={{ marginRight: '8px', color: 'var(--pf-t--global--text--color--subtle)' }} />
                              <span style={{ fontWeight: 600 }}>{img.repository}</span>
                            </Td>
                            <Td dataLabel="Tags">
                              <Label isCompact color="blue">
                                {img.tags.length} tag{img.tags.length !== 1 ? 's' : ''}
                              </Label>
                            </Td>
                          </Tr>
                        ))}
                      </Tbody>
                    </Table>
                  </CardBody>
                </Card>

                {selectedImage ? (
                  <Card>
                    <CardTitle>
                      <Split hasGutter>
                        <SplitItem>
                          <CubeIcon style={{ marginRight: '8px', color: 'var(--pf-t--global--text--color--subtle)' }} />
                        </SplitItem>
                        <SplitItem isFilled>
                          <span style={{ fontWeight: 600, fontSize: '16px' }}>{selectedImage.repository}</span>
                        </SplitItem>
                        <SplitItem>
                          <Label color="blue">
                            {selectedImage.tags.length} tag{selectedImage.tags.length !== 1 ? 's' : ''}
                          </Label>
                        </SplitItem>
                      </Split>
                    </CardTitle>
                    <CardBody>
                      <Table aria-label={`Tags for ${selectedImage.repository}`} variant="compact">
                        <Thead>
                          <Tr>
                            <Th>Tag</Th>
                            <Th>
                              <span
                                onClick={() => setSortOrder((prev) => prev === 'newest' ? 'oldest' : 'newest')}
                                style={{
                                  cursor: 'pointer',
                                  fontWeight: sortOrder === 'oldest' ? 700 : undefined,
                                  color: sortOrder === 'oldest' ? 'var(--pf-t--global--text--color--link--default)' : undefined,
                                }}
                              >
                                Created{' '}
                                {sortOrder === 'oldest'
                                  ? <SortAmountUpIcon style={{ fontSize: '12px' }} />
                                  : <SortAmountDownIcon style={{ fontSize: '12px', opacity: 0.4 }} />
                                }
                              </span>
                            </Th>
                            <Th>Digest</Th>
                            <Th>Size</Th>
                            <Th>Actions</Th>
                          </Tr>
                        </Thead>
                        <Tbody>
                          {sortedTags.map((tag) => (
                            <Tr
                              key={tag.name}
                              isClickable
                              onRowClick={() => navigate(attestationPage(tenant, selectedImage.repository, tag.digest))}
                              style={{ cursor: 'pointer' }}
                            >
                              <Td dataLabel="Tag">
                                <Label color="grey" isCompact>{tag.name}</Label>
                              </Td>
                              <Td dataLabel="Created">
                                <span style={{ fontSize: '13px' }}>{formatDate(tag.created)}</span>
                              </Td>
                              <Td dataLabel="Digest">
                                <code style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--regular)' }}>
                                  {shortDigest(tag.digest)}
                                </code>
                              </Td>
                              <Td dataLabel="Size">{formatSize(tag.size)}</Td>
                              <Td dataLabel="Actions">
                                <Link
                                  to={attestationPage(tenant, selectedImage.repository, tag.digest)}
                                  style={{ textDecoration: 'none' }}
                                >
                                  <SearchIcon style={{ color: 'var(--pf-t--global--color--brand--default)' }} />
                                  <span style={{ marginLeft: '4px', color: 'var(--pf-t--global--color--brand--default)', fontSize: '13px' }}>
                                    View attestations
                                  </span>
                                </Link>
                              </Td>
                            </Tr>
                          ))}
                        </Tbody>
                      </Table>
                    </CardBody>
                  </Card>
                ) : (
                  <Card>
                    <CardBody>
                      <p style={{ color: 'var(--pf-t--global--text--color--subtle)', textAlign: 'center', padding: '24px' }}>
                        Select an image above
                      </p>
                    </CardBody>
                  </Card>
                )}
              </>
            )}
          </>
        )}
      </PageSection>
    </>
  );
};
