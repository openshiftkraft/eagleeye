/**
 * Displays the cosign container image signature with signer identity,
 * image reference, digest, and signature verification.
 */
import { useState, useCallback } from 'react';
import {
  Card,
  CardBody,
  CardTitle,
  DescriptionList,
  DescriptionListGroup,
  DescriptionListTerm,
  DescriptionListDescription,
  ExpandableSection,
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
import { verifySignature } from './api';

interface Props {
  attestations: AttestationDetail[];
  namespace: string;
  repository: string;
  digest: string;
  rekorUiUrl?: string;
}

function extractSignatureInfo(payload: Record<string, unknown>) {
  const critical = payload?.critical as Record<string, unknown> | undefined;
  if (!critical) return null;

  const identity = critical.identity as Record<string, string> | undefined;
  const image = critical.image as Record<string, string> | undefined;

  return {
    imageRef: identity?.['docker-reference'] ?? '',
    imageDigest: image?.['docker-manifest-digest'] ?? '',
    type: (critical.type as string) ?? '',
  };
}

export function CosignSignatureView({ attestations, namespace, repository, digest, rekorUiUrl }: Props) {
  const [verifyStatus, setVerifyStatus] = useState<'idle' | 'verifying' | 'done'>('idle');
  const [verifyResult, setVerifyResult] = useState<VerificationResult | null>(null);
  const [showRaw, setShowRaw] = useState(false);

  const handleVerify = useCallback(async () => {
    if (!namespace || !repository || !digest) return;
    setVerifyStatus('verifying');
    try {
      const result = await verifySignature(namespace, repository, digest);
      setVerifyResult(result);
    } catch (err) {
      setVerifyResult({ verified: false, certificateIdentity: null, certificateOidcIssuer: null, rekorLogIndex: null, error: String(err) });
    }
    setVerifyStatus('done');
  }, [namespace, repository, digest]);

  if (attestations.length === 0) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>No cosign signature found for this image.</p>;
  }

  const att = attestations[0];
  const cert = att.summary.verification;
  const sigInfo = extractSignatureInfo(att.payload);

  return (
    <div style={{ marginTop: '16px' }}>
      <Card style={{ marginBottom: '16px' }}>
        <CardTitle>Image Signature</CardTitle>
        <CardBody>
          <DescriptionList isHorizontal>
            {sigInfo && (
              <>
                <DescriptionListGroup>
                  <DescriptionListTerm>Image</DescriptionListTerm>
                  <DescriptionListDescription>
                    <code style={{ fontSize: '12px' }}>{sigInfo.imageRef}</code>
                  </DescriptionListDescription>
                </DescriptionListGroup>
                <DescriptionListGroup>
                  <DescriptionListTerm>Digest</DescriptionListTerm>
                  <DescriptionListDescription>
                    <code style={{ fontSize: '12px' }}>{sigInfo.imageDigest}</code>
                  </DescriptionListDescription>
                </DescriptionListGroup>
                <DescriptionListGroup>
                  <DescriptionListTerm>Type</DescriptionListTerm>
                  <DescriptionListDescription>{sigInfo.type}</DescriptionListDescription>
                </DescriptionListGroup>
              </>
            )}
            <DescriptionListGroup>
              <DescriptionListTerm>Signed</DescriptionListTerm>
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

      <div style={{ marginTop: '16px' }}>
        <ExpandableSection
          toggleText={showRaw ? 'Hide raw signature' : 'Show raw signature'}
          isExpanded={showRaw}
          onToggle={() => setShowRaw(!showRaw)}
        >
          <div style={{ maxHeight: '500px', overflow: 'auto', maxWidth: 'calc(100vw - 320px)' }}>
            <JsonTreeView data={att.payload} />
          </div>
        </ExpandableSection>
      </div>
    </div>
  );
}
