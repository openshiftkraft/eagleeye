/**
 * Displays raw OCI referrers for a container image.
 *
 * Referrers are fetched from the `sha256-<digest>` attestation index tag in the
 * OCI registry. Each referrer is a sigstore bundle manifest containing an attestation
 * or signature. The table shows:
 * - Type: derived from the `dev.sigstore.bundle.predicateType` annotation
 * - Digest: manifest digest of the referrer
 * - Predicate Type: the full in-toto predicate type URI
 * - Size: manifest size in bytes
 *
 * Clicking a row fetches and displays the decoded payload (the in-toto statement
 * extracted from the sigstore bundle's DSSE envelope) as an interactive JSON tree.
 */
import {
  Label,
  Spinner,
} from '@patternfly/react-core';
import {
  Table,
  Thead,
  Tr,
  Th,
  Tbody,
  Td,
} from '@patternfly/react-table';
import { useState } from 'react';
import type { ReferrerInfo } from './types';
import { JsonTreeView } from './JsonTreeView';
import { fetchReferrerPayload } from './api';

interface Props {
  referrers: ReferrerInfo[];
  repository: string;
  digest: string;
  namespace: string;
}

function referrerTypeLabel(ref: ReferrerInfo): { text: string; color: 'blue' | 'green' | 'orange' | 'purple' | 'grey' } {
  const predType = ref.annotations?.['dev.sigstore.bundle.predicateType'] ?? '';
  if (predType.includes('slsa.dev/provenance')) return { text: 'SLSA Provenance', color: 'green' };
  if (predType.includes('cyclonedx.org/bom')) return { text: 'CycloneDX SBOM', color: 'purple' };
  if (predType.includes('spdx.dev/Document')) return { text: 'SPDX SBOM', color: 'purple' };
  if (predType.includes('dependency-signatures')) return { text: 'Dependency Signatures', color: 'orange' };
  if (predType.includes('cosign/sign') || predType.includes('sigstore.dev/cosign')) return { text: 'Cosign Signature', color: 'blue' };
  if (ref.artifactType.includes('sigstore')) return { text: 'Sigstore Bundle', color: 'purple' };
  if (ref.artifactType.includes('empty')) return { text: 'Signature', color: 'grey' };
  return { text: predType || ref.artifactType || 'Unknown', color: 'grey' };
}

function shortDigest(digest: string): string {
  const parts = digest.split(':');
  return parts.length > 1 ? parts[1].substring(0, 12) : digest.substring(0, 12);
}

export function ReferrerList({ referrers, repository, digest, namespace }: Props) {
  const [expandedReferrer, setExpandedReferrer] = useState<string | null>(null);
  const [payloadCache, setPayloadCache] = useState<Record<string, unknown>>({});
  const [loadingPayload, setLoadingPayload] = useState<string | null>(null);

  if (referrers.length === 0) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>No OCI referrers found for this image.</p>;
  }

  const handleToggle = async (referrerDigest: string) => {
    if (expandedReferrer === referrerDigest) {
      setExpandedReferrer(null);
      return;
    }

    setExpandedReferrer(referrerDigest);

    if (!payloadCache[referrerDigest]) {
      setLoadingPayload(referrerDigest);
      try {
        const data = await fetchReferrerPayload(namespace, repository, digest, referrerDigest);
        setPayloadCache((prev) => ({ ...prev, [referrerDigest]: data }));
      } catch (err) {
        // ignore
      }
      setLoadingPayload(null);
    }
  };

  return (
    <Table aria-label="OCI Referrers" variant="compact" style={{ marginTop: '16px' }}>
      <Thead>
        <Tr>
          <Th>Type</Th>
          <Th>Digest</Th>
          <Th>Predicate Type</Th>
          <Th>Size</Th>
        </Tr>
      </Thead>
      <Tbody>
        {referrers.map((ref) => {
          const label = referrerTypeLabel(ref);
          const isExpanded = expandedReferrer === ref.digest;

          return (
            <>
              <Tr
                key={ref.digest}
                isClickable
                onRowClick={() => handleToggle(ref.digest)}
                style={{ cursor: 'pointer' }}
              >
                <Td dataLabel="Type">
                  <Label color={label.color} isCompact>{label.text}</Label>
                </Td>
                <Td dataLabel="Digest">
                  <code style={{ fontSize: '12px' }}>{shortDigest(ref.digest)}</code>
                </Td>
                <Td dataLabel="Predicate Type">
                  <span style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>
                    {ref.annotations?.['dev.sigstore.bundle.predicateType'] || '-'}
                  </span>
                </Td>
                <Td dataLabel="Size">{ref.size} B</Td>
              </Tr>
              {isExpanded && (
                <Tr key={`${ref.digest}-detail`}>
                  <Td colSpan={4} style={{ overflow: 'hidden', maxWidth: 0 }}>
                    {loadingPayload === ref.digest ? (
                      <Spinner size="md" aria-label="Loading payload" style={{ margin: '16px' }} />
                    ) : payloadCache[ref.digest] ? (
                      <div style={{ maxHeight: '500px', overflow: 'auto', margin: '8px 0', maxWidth: 'calc(100vw - 320px)' }}>
                        <JsonTreeView data={payloadCache[ref.digest]} />
                      </div>
                    ) : (
                      <p style={{ padding: '8px', color: 'var(--pf-t--global--text--color--subtle)' }}>Could not load payload.</p>
                    )}
                  </Td>
                </Tr>
              )}
            </>
          );
        })}
      </Tbody>
    </Table>
  );
}
