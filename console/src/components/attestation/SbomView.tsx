/**
 * Displays CycloneDX or SPDX SBOM attestations with a summary card
 * showing component counts and license statistics.
 */
import { useState, useCallback } from 'react';
import {
  Button,
  Card,
  CardBody,
  CardTitle,
  DescriptionList,
  DescriptionListGroup,
  DescriptionListTerm,
  DescriptionListDescription,
  Flex,
  FlexItem,
  Label,
  Spinner,
  Tooltip,
} from '@patternfly/react-core';
import {
  CheckCircleIcon,
  QuestionCircleIcon,
  ExclamationCircleIcon,
} from '@patternfly/react-icons';
import type { AttestationDetail, VerificationResult } from './types';
import { JsonTreeView } from './JsonTreeView';
import { verifyAttestation, fetchTpaLink } from './api';

interface Props {
  attestations: AttestationDetail[];
  namespace: string;
  repository: string;
  digest: string;
  rekorUiUrl?: string;
}

function StatBox({ title, value }: { title: string; value: string | number }) {
  return (
    <div style={{
      textAlign: 'center',
      padding: '16px 24px',
      borderRadius: '8px',
      backgroundColor: 'var(--pf-t--global--background--color--secondary--default)',
      minWidth: '100px',
    }}>
      <div style={{ fontSize: '28px', fontWeight: 700, color: 'var(--pf-t--global--text--color--regular)' }}>{value}</div>
      <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)', marginTop: '4px' }}>{title}</div>
    </div>
  );
}

function extractSbomSummary(payload: Record<string, unknown>) {
  const pred = payload?.predicate as Record<string, unknown> | undefined;
  if (!pred) return null;

  const components = (pred.components ?? []) as Record<string, unknown>[];
  const meta = pred.metadata as Record<string, unknown> | undefined;
  const component = meta?.component as Record<string, string> | undefined;
  const name = component?.name ?? 'SBOM';
  const format = (pred.bomFormat as string) ?? '';
  const specVersion = (pred.specVersion as string) ?? '';
  const serialNumber = (pred.serialNumber as string) ?? '';

  const properties = (meta?.properties ?? []) as Array<{ name: string; value: string }>;
  const propMap = new Map(properties.map((p) => [p.name, p.value]));
  const repoUrl = propMap.get('syft:image:labels:org.opencontainers.image.source') ?? '';
  const commitSha = propMap.get('syft:image:labels:org.opencontainers.image.revision') ?? '';
  const imageName = propMap.get('syft:image:labels:name')
    ?? propMap.get('syft:image:labels:org.opencontainers.image.title') ?? '';
  const imageSummary = propMap.get('syft:image:labels:summary')
    ?? propMap.get('syft:image:labels:org.opencontainers.image.description') ?? '';

  const libraries = components.filter((c) => c.type === 'library');
  const files = components.filter((c) => c.type === 'file');

  let withLicense = 0;
  const licenseSet = new Set<string>();
  for (const c of components) {
    const licenses = c.licenses as Array<Record<string, Record<string, string>>> | undefined;
    if (licenses && licenses.length > 0) {
      withLicense++;
      for (const lic of licenses) {
        const id = lic.license?.id ?? lic.license?.name ?? '';
        if (id) licenseSet.add(id);
      }
    }
  }

  return {
    name, format, specVersion, serialNumber,
    repoUrl, commitSha, imageName, imageSummary,
    totalComponents: components.length,
    libraries: libraries.length,
    files: files.length,
    withLicense,
    uniqueLicenses: licenseSet.size,
  };
}

export function SbomView({ attestations, namespace, repository, digest, rekorUiUrl }: Props) {
  const [verifyStatus, setVerifyStatus] = useState<'idle' | 'verifying' | 'done'>('idle');
  const [verifyResult, setVerifyResult] = useState<VerificationResult | null>(null);
  const [showPayload, setShowPayload] = useState(false);
  const [tpaLink, setTpaLink] = useState<string | null>(null);
  const [tpaLinkLoading, setTpaLinkLoading] = useState(false);

  const handleVerify = useCallback(async () => {
    if (!namespace || !repository || !digest) return;
    setVerifyStatus('verifying');
    try {
      const att = attestations[0];
      const result = await verifyAttestation(namespace, repository, digest, att.summary.predicateType);
      setVerifyResult(result);
    } catch (err) {
      setVerifyResult({ verified: false, certificateIdentity: null, certificateOidcIssuer: null, rekorLogIndex: null, error: String(err) });
    }
    setVerifyStatus('done');
  }, [namespace, repository, digest, attestations]);

  const handleResolveTpa = useCallback(async () => {
    if (attestations.length === 0) return;
    const pred = attestations[0].payload?.predicate as Record<string, unknown> | undefined;
    const serialNumber = pred?.serialNumber as string | undefined;
    if (!serialNumber) return;

    setTpaLinkLoading(true);
    try {
      const data = await fetchTpaLink(namespace, serialNumber);
      if (data?.url) setTpaLink(data.url);
    } catch {}
    setTpaLinkLoading(false);
  }, [namespace, attestations]);

  if (attestations.length === 0) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>No SBOM attestation found for this image.</p>;
  }

  const att = attestations[0];
  const summary = extractSbomSummary(att.payload);

  if (!summary) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>Attestation found but could not parse SBOM content.</p>;
  }

  const cert = att.summary.verification;

  return (
    <div style={{ marginTop: '16px' }}>
      <Card style={{ marginBottom: '16px' }}>
        <CardTitle>Build Context</CardTitle>
        <CardBody>
          <DescriptionList isHorizontal>
            <DescriptionListGroup>
              <DescriptionListTerm>Component</DescriptionListTerm>
              <DescriptionListDescription>{summary.name}</DescriptionListDescription>
            </DescriptionListGroup>
            <DescriptionListGroup>
              <DescriptionListTerm>Format</DescriptionListTerm>
              <DescriptionListDescription>{summary.format} {summary.specVersion}</DescriptionListDescription>
            </DescriptionListGroup>
            {summary.repoUrl && (
              <DescriptionListGroup>
                <DescriptionListTerm>Repository</DescriptionListTerm>
                <DescriptionListDescription>
                  <a href={summary.repoUrl} target="_blank" rel="noopener noreferrer">
                    {summary.repoUrl}
                  </a>
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            {summary.commitSha && (
              <DescriptionListGroup>
                <DescriptionListTerm>Commit</DescriptionListTerm>
                <DescriptionListDescription>
                  <code style={{ fontSize: '12px' }}>{summary.commitSha}</code>
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            <DescriptionListGroup>
              <DescriptionListTerm>Date</DescriptionListTerm>
              <DescriptionListDescription>{att.summary.date || '-'}</DescriptionListDescription>
            </DescriptionListGroup>
            {cert?.certificateIdentity && (
              <DescriptionListGroup>
                <DescriptionListTerm>Certificate</DescriptionListTerm>
                <DescriptionListDescription>
                  <div style={{ fontSize: '13px' }}>
                    <strong>Identity:</strong> <code>{cert.certificateIdentity}</code>
                  </div>
                  {cert.certificateOidcIssuer && (
                    <div style={{ fontSize: '13px' }}>
                      <strong>OIDC Issuer:</strong> <code>{cert.certificateOidcIssuer}</code>
                    </div>
                  )}
                  {verifyStatus === 'done' && verifyResult?.verified && (verifyResult.rekorLogIndex ?? cert.rekorLogIndex) && (
                    <div style={{ fontSize: '13px' }}>
                      <strong>Rekor Log Index:</strong>{' '}
                      {rekorUiUrl ? (
                        <a href={`${rekorUiUrl}/?logIndex=${verifyResult.rekorLogIndex ?? cert.rekorLogIndex}`} target="_blank" rel="noopener noreferrer">
                          {verifyResult.rekorLogIndex ?? cert.rekorLogIndex}
                        </a>
                      ) : (
                        <code>{verifyResult.rekorLogIndex ?? cert.rekorLogIndex}</code>
                      )}
                    </div>
                  )}
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            <DescriptionListGroup>
              <DescriptionListTerm>Signature</DescriptionListTerm>
              <DescriptionListDescription>
                {verifyStatus === 'verifying' ? (
                  <Spinner size="md" aria-label="Verifying" />
                ) : verifyStatus === 'done' && verifyResult ? (
                  verifyResult.verified ? (
                    <Label color="green" icon={<CheckCircleIcon />}>Verified</Label>
                  ) : (
                    <Label color="red" icon={<ExclamationCircleIcon />}>{verifyResult.error || 'Verification failed'}</Label>
                  )
                ) : (
                  <Tooltip content="Click to cryptographically verify with cosign." maxWidth="320px">
                    <Label
                      color="grey"
                      icon={<QuestionCircleIcon />}
                      onClick={handleVerify}
                      style={{ cursor: 'pointer' }}
                    >
                      Unverified
                    </Label>
                  </Tooltip>
                )}
              </DescriptionListDescription>
            </DescriptionListGroup>
          </DescriptionList>
        </CardBody>
      </Card>

      <Card style={{ marginBottom: '16px' }}>
        <CardTitle>
          SBOM Summary — {summary.name}
          <span style={{ marginLeft: '16px' }}>
            {tpaLinkLoading ? (
              <Spinner size="md" aria-label="Resolving" />
            ) : tpaLink ? (
              <Label color="blue" isCompact>
                <a href={tpaLink} target="_blank" rel="noopener noreferrer" style={{ color: 'inherit', textDecoration: 'none' }}>
                  View in Trusted Profile Analyzer
                </a>
              </Label>
            ) : (
              <Tooltip content="Look up this signed SBOM in Red Hat Trusted Profile Analyzer by its serialNumber." maxWidth="320px">
                <Label
                  color="grey"
                  icon={<QuestionCircleIcon />}
                  isCompact
                  onClick={handleResolveTpa}
                  style={{ cursor: 'pointer' }}
                >
                  Resolve in TPA
                </Label>
              </Tooltip>
            )}
          </span>
        </CardTitle>
        <CardBody>
          <DescriptionList isHorizontal style={{ marginBottom: '12px' }}>
            {summary.serialNumber && (
              <DescriptionListGroup>
                <DescriptionListTerm>Serial No</DescriptionListTerm>
                <DescriptionListDescription>
                  <code style={{ fontSize: '12px' }}>{summary.serialNumber}</code>
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
            {summary.imageName && (
              <DescriptionListGroup>
                <DescriptionListTerm>Image</DescriptionListTerm>
                <DescriptionListDescription>
                  <div style={{ fontWeight: 600 }}>{summary.imageName}</div>
                  {summary.imageSummary && (
                    <div style={{ fontSize: '13px', color: 'var(--pf-t--global--text--color--subtle)', marginTop: '2px' }}>{summary.imageSummary}</div>
                  )}
                </DescriptionListDescription>
              </DescriptionListGroup>
            )}
          </DescriptionList>
          <Flex spaceItems={{ default: 'spaceItemsMd' }}>
            <FlexItem><StatBox title="Libraries" value={summary.libraries} /></FlexItem>
            <FlexItem><StatBox title="Files" value={summary.files} /></FlexItem>
            <FlexItem><StatBox title="Licensed" value={summary.withLicense} /></FlexItem>
            <FlexItem><StatBox title="License Types" value={summary.uniqueLicenses} /></FlexItem>
          </Flex>
        </CardBody>
      </Card>

      <div style={{ marginTop: '16px' }}>
        {showPayload ? (
          <div style={{ maxHeight: '500px', overflow: 'auto', maxWidth: 'calc(100vw - 320px)' }}>
            <JsonTreeView data={att.payload} defaultExpanded={false} />
          </div>
        ) : (
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setShowPayload(true)}
          >
            Render raw attestation (large payload)
          </Button>
        )}
      </div>
    </div>
  );
}
