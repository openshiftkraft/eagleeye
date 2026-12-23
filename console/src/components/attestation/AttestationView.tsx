/**
 * Table view for SLSA provenance attestations with per-row signature verification.
 *
 * Displays attestations in a compact table with columns: Build Type (TaskRun/PipelineRun),
 * Date, Signer (from the Fulcio certificate SAN), and a verification status pill.
 *
 * Clicking a row expands it to show the full predicate type, certificate details
 * (identity, OIDC issuer), and the raw in-toto statement as an interactive JSON tree.
 *
 * Signature verification:
 * - Initial state: grey "Unverified" pill — certificate identity is extracted from the
 *   sigstore bundle but NOT cryptographically verified.
 * - Clicking the pill calls `POST /api/verify/{repo}/{digest}?type=slsaprovenance`,
 *   which runs `cosign verify-attestation` on the backend to check the signature,
 *   certificate chain (via TUF root), and Rekor transparency log entry.
 * - After verification: green "Verified" pill, with the Rekor log index shown as a
 *   link to the Rekor search UI.
 */
import { useState, useCallback } from 'react';
import {
  Card,
  CardBody,
  CardTitle,
  Flex,
  FlexItem,
  Label,
  DescriptionList,
  DescriptionListGroup,
  DescriptionListTerm,
  DescriptionListDescription,
  Spinner,
  Tooltip,
} from '@patternfly/react-core';
import {
  Table,
  Thead,
  Tr,
  Th,
  Tbody,
  Td,
} from '@patternfly/react-table';
import {
  CheckCircleIcon,
  QuestionCircleIcon,
  ExclamationCircleIcon,
} from '@patternfly/react-icons';
import type { AttestationDetail, VerificationResult } from './types';
import { JsonTreeView } from './JsonTreeView';
import { verifyAttestation } from './api';

interface Props {
  attestations: AttestationDetail[];
  repoName?: string;
  digestHash?: string;
  rekorUiUrl?: string;
  namespace: string;
}

function buildTypeShortName(buildType?: string): string {
  if (!buildType) return '-';
  if (buildType.includes('PipelineRun')) return 'PipelineRun';
  if (buildType.includes('TaskRun')) return 'TaskRun';
  return buildType;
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

function formatDuration(startIso: string, endIso: string): string {
  if (!startIso || !endIso) return '-';
  const ms = new Date(endIso).getTime() - new Date(startIso).getTime();
  if (ms < 0) return '-';
  const totalSec = Math.floor(ms / 1000);
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  if (min === 0) return `${sec}s`;
  return `${min}m ${sec}s`;
}

function extractSlsaSummary(payload: Record<string, unknown>) {
  const pred = payload?.predicate as Record<string, unknown> | undefined;
  if (!pred) return null;

  const meta = pred.metadata as Record<string, string> | undefined;
  const started = meta?.buildStartedOn ?? '';
  const finished = meta?.buildFinishedOn ?? '';
  const duration = formatDuration(started, finished);

  const inv = pred.invocation as Record<string, unknown> | undefined;
  const env = inv?.environment as Record<string, unknown> | undefined;
  const labels = env?.labels as Record<string, string> | undefined;
  const params = inv?.parameters as Record<string, unknown> | undefined;

  const buildType = (pred.buildType as string) ?? '';
  const bc = pred.buildConfig as Record<string, unknown[]> | undefined;
  const materials = (pred.materials as unknown[]) ?? [];

  if (buildType.includes('PipelineRun')) {
    const tasks = (bc?.tasks ?? []) as Record<string, unknown>[];
    const totalResults = tasks.reduce((sum, t) => sum + ((t.results as unknown[])?.length ?? 0), 0);
    const name = labels?.['tekton.dev/pipeline'] ?? 'PipelineRun';
    return { type: 'pipeline' as const, name, tasks: tasks.length, duration, materials: materials.length, results: totalResults };
  } else {
    const steps = (bc?.steps ?? []) as unknown[];
    const name = labels?.['tekton.dev/pipelineTask'] ?? 'TaskRun';
    const paramCount = params ? Object.keys(params).length : 0;
    return { type: 'task' as const, name, steps: steps.length, duration, materials: materials.length, parameters: paramCount };
  }
}

function cosignPredicateType(predicateType: string): string {
  if (predicateType.includes('slsa.dev/provenance')) return 'slsaprovenance';
  return predicateType;
}

export function AttestationView({ attestations, repoName, digestHash, rekorUiUrl, namespace }: Props) {
  const [expandedIdx, setExpandedIdx] = useState<number | null>(null);
  const [verifyState, setVerifyState] = useState<Record<number, 'idle' | 'verifying' | 'done'>>({});
  const [verifyResults, setVerifyResults] = useState<Record<number, VerificationResult>>({});

  const handleVerify = useCallback(async (idx: number, predicateType: string) => {
    if (!repoName || !digestHash) return;
    setVerifyState((prev) => ({ ...prev, [idx]: 'verifying' }));

    try {
      const type = cosignPredicateType(predicateType);
      const result = await verifyAttestation(namespace, repoName, digestHash, type);
      setVerifyResults((prev) => ({ ...prev, [idx]: result }));
    } catch (err) {
      setVerifyResults((prev) => ({
        ...prev,
        [idx]: { verified: false, certificateIdentity: null, certificateOidcIssuer: null, rekorLogIndex: null, error: String(err) },
      }));
    }
    setVerifyState((prev) => ({ ...prev, [idx]: 'done' }));
  }, [repoName, digestHash, namespace]);

  if (attestations.length === 0) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>No attestations of this type found.</p>;
  }

  return (
    <div style={{ marginTop: '16px' }}>
      <Table aria-label="SLSA Provenance attestations" variant="compact">
        <Thead>
          <Tr>
            <Th>Build Type</Th>
            <Th>Date</Th>
            <Th>Signer</Th>
            <Th>Status</Th>
          </Tr>
        </Thead>
        <Tbody>
          {attestations.map((att, idx) => {
            const summary = att.summary;
            const vState = verifyState[idx] ?? 'idle';
            const vResult = verifyResults[idx];
            const isExpanded = expandedIdx === idx;

            return (
              <>
                <Tr
                  key={idx}
                  isClickable
                  onRowClick={() => setExpandedIdx(isExpanded ? null : idx)}
                  style={{ cursor: 'pointer' }}
                >
                  <Td dataLabel="Build Type">
                    <Label color="blue" isCompact>{buildTypeShortName(summary.buildType)}</Label>
                  </Td>
                  <Td dataLabel="Date">
                    <span style={{ fontSize: '13px' }}>{summary.date || '-'}</span>
                  </Td>
                  <Td dataLabel="Signer">
                    <code style={{ fontSize: '12px' }}>{summary.signer}</code>
                  </Td>
                  <Td dataLabel="Status">
                    {vState === 'done' && vResult?.verified ? (
                      <Label color="green" icon={<CheckCircleIcon />} isCompact>Verified</Label>
                    ) : vState === 'done' && vResult ? (
                      <Label color="red" icon={<ExclamationCircleIcon />} isCompact>{vResult.error || 'Failed'}</Label>
                    ) : (
                      <Label color="grey" icon={<QuestionCircleIcon />} isCompact>Unverified</Label>
                    )}
                  </Td>
                </Tr>
                {isExpanded && (
                  <Tr key={`${idx}-detail`}>
                    <Td colSpan={4} style={{ overflow: 'hidden', maxWidth: 0 }}>
                      <DescriptionList isHorizontal style={{ margin: '8px 0' }}>
                        <DescriptionListGroup>
                          <DescriptionListTerm>Predicate Type</DescriptionListTerm>
                          <DescriptionListDescription>{summary.predicateType}</DescriptionListDescription>
                        </DescriptionListGroup>
                        {(summary.verification?.certificateIdentity || summary.verification?.certificateOidcIssuer) && (
                          <DescriptionListGroup>
                            <DescriptionListTerm>Certificate</DescriptionListTerm>
                            <DescriptionListDescription>
                              {summary.verification.certificateIdentity && (
                                <div style={{ fontSize: '13px' }}>
                                  <strong>Identity:</strong> <code>{summary.verification.certificateIdentity}</code>
                                </div>
                              )}
                              {summary.verification.certificateOidcIssuer && (
                                <div style={{ fontSize: '13px' }}>
                                  <strong>OIDC Issuer:</strong> <code>{summary.verification.certificateOidcIssuer}</code>
                                </div>
                              )}
                              {vState === 'done' && vResult?.verified && (vResult.rekorLogIndex ?? summary.verification.rekorLogIndex) && (
                                <div style={{ fontSize: '13px' }}>
                                  <strong>Rekor Log Index:</strong>{' '}
                                  {rekorUiUrl ? (
                                    <a href={`${rekorUiUrl}/?logIndex=${vResult.rekorLogIndex ?? summary.verification.rekorLogIndex}`} target="_blank" rel="noopener noreferrer">
                                      {vResult.rekorLogIndex ?? summary.verification.rekorLogIndex}
                                    </a>
                                  ) : (
                                    <code>{vResult.rekorLogIndex ?? summary.verification.rekorLogIndex}</code>
                                  )}
                                </div>
                              )}
                            </DescriptionListDescription>
                          </DescriptionListGroup>
                        )}
                        <DescriptionListGroup>
                          <DescriptionListTerm>Signature</DescriptionListTerm>
                          <DescriptionListDescription>
                            {vState === 'verifying' ? (
                              <Spinner size="md" aria-label="Verifying" />
                            ) : vState === 'done' && vResult ? (
                              vResult.verified ? (
                                <Label color="green" icon={<CheckCircleIcon />}>Verified</Label>
                              ) : (
                                <Label color="red" icon={<ExclamationCircleIcon />}>
                                  {vResult.error || 'Verification failed'}
                                </Label>
                              )
                            ) : (
                              <Tooltip content="Extracted from bundle only. Click to cryptographically verify with cosign." maxWidth="320px">
                                <Label
                                  color="grey"
                                  icon={<QuestionCircleIcon />}
                                  onClick={() => handleVerify(idx, summary.predicateType)}
                                  style={{ cursor: 'pointer' }}
                                >
                                  Unverified
                                </Label>
                              </Tooltip>
                            )}
                          </DescriptionListDescription>
                        </DescriptionListGroup>
                      </DescriptionList>
                      {(() => {
                        const slsa = extractSlsaSummary(att.payload);
                        if (!slsa) return null;
                        return (
                          <Card style={{ margin: '12px 0' }}>
                            <CardTitle>SLSA Provenance Summary — {slsa.name}</CardTitle>
                            <CardBody>
                              <Flex spaceItems={{ default: 'spaceItemsMd' }}>
                                {slsa.type === 'pipeline' ? (
                                  <>
                                    <FlexItem><StatBox title="Tasks" value={slsa.tasks} /></FlexItem>
                                    <FlexItem><StatBox title="Duration" value={slsa.duration} /></FlexItem>
                                    <FlexItem><StatBox title="Materials" value={slsa.materials} /></FlexItem>
                                    <FlexItem><StatBox title="Results" value={slsa.results} /></FlexItem>
                                  </>
                                ) : (
                                  <>
                                    <FlexItem><StatBox title="Steps" value={slsa.steps} /></FlexItem>
                                    <FlexItem><StatBox title="Duration" value={slsa.duration} /></FlexItem>
                                    <FlexItem><StatBox title="Materials" value={slsa.materials} /></FlexItem>
                                    <FlexItem><StatBox title="Parameters" value={slsa.parameters} /></FlexItem>
                                  </>
                                )}
                              </Flex>
                            </CardBody>
                          </Card>
                        );
                      })()}
                      <div style={{ maxHeight: '500px', overflow: 'auto', maxWidth: 'calc(100vw - 320px)' }}>
                        <JsonTreeView data={att.payload} />
                      </div>
                    </Td>
                  </Tr>
                )}
              </>
            );
          })}
        </Tbody>
      </Table>
    </div>
  );
}
