/**
 * Renders the custom `https://lightwell.redhat.com/dependency-signatures/v1` attestation.
 *
 * This attestation is produced by the `verify-dependency-signatures` pipeline task, which
 * resolves all Maven dependencies, downloads their PGP or sigstore signatures, and verifies
 * each one against trusted keys. The report is then signed and attached to the image as a
 * sigstore bundle via `cosign attest`.
 *
 * Layout:
 * - Build Context card: source repo, commit, timestamp, certificate identity, and a
 *   clickable signature verification pill (same pattern as AttestationView).
 * - Verification Summary: stat cards showing counts per status (Fully Verified, Integrity
 *   Only, Missing, Failed) broken down by Maven Central and Lightwell remediated deps.
 * - Dependencies table: filterable by status and source type, with tooltip explanations
 *   on each status pill.
 * - Expandable raw attestation: interactive JSON tree of the full in-toto statement.
 */
import { useState, useMemo, useCallback } from 'react';
import {
  Card,
  CardBody,
  CardTitle,
  Label,
  DescriptionList,
  DescriptionListGroup,
  DescriptionListTerm,
  DescriptionListDescription,
  ExpandableSection,
  Spinner,
  Toolbar,
  ToolbarContent,
  ToolbarItem,
  Select,
  SelectOption,
  MenuToggle,
  MenuToggleElement,
  Title,
  Flex,
  FlexItem,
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
  ExclamationTriangleIcon,
  ExclamationCircleIcon,
  QuestionCircleIcon,
  SecurityIcon,
} from '@patternfly/react-icons';
import { DEPENDENCY_SIGNATURES } from './types';
import type { AttestationDetail, DependencyReport, VerificationResult } from './types';
import { JsonTreeView } from './JsonTreeView';
import { verifyAttestation } from './api';

interface Props {
  attestations: AttestationDetail[];
  repoName?: string;
  digestHash?: string;
  rekorUiUrl?: string;
  namespace: string;
}

function statusIcon(status: string) {
  switch (status) {
    case 'integrity_and_identity':
      return <CheckCircleIcon color="var(--pf-t--global--icon--color--status--success--default)" />;
    case 'integrity_only':
      return <ExclamationTriangleIcon color="var(--pf-t--global--icon--color--status--warning--default)" />;
    case 'missing':
      return <QuestionCircleIcon color="var(--pf-t--global--icon--color--subtle)" />;
    case 'failed':
      return <ExclamationCircleIcon color="var(--pf-t--global--icon--color--status--danger--default)" />;
    default:
      return <QuestionCircleIcon color="var(--pf-t--global--icon--color--subtle)" />;
  }
}

function statusLabel(status: string): { text: string; color: 'green' | 'yellow' | 'grey' | 'red' | 'orange'; tooltip: string } {
  switch (status) {
    case 'integrity_and_identity':
      return {
        text: 'Integrity + Identity', color: 'green',
        tooltip: "The signature matches the dependency's SHA fingerprint (it hasn't been modified since signing) and the signature's authenticity was verified against a public key.",
      };
    case 'integrity_only':
      return {
        text: 'Integrity Only', color: 'yellow',
        tooltip: "The signature matches the dependency's SHA fingerprint (it hasn't been modified since signing) but the signature's authenticity couldn't be verified against a public key.",
      };
    case 'missing':
      return {
        text: 'Missing', color: 'grey',
        tooltip: "The dependency didn't provide a signature.",
      };
    case 'failed':
      return {
        text: 'Failed', color: 'red',
        tooltip: 'Bad signature — the artifact may have been tampered with.',
      };
    default:
      return { text: status, color: 'grey', tooltip: '' };
  }
}

function StatCard({ title, value, color }: { title: string; value: number; color: string }) {
  return (
    <div style={{
      textAlign: 'center',
      padding: '16px 24px',
      borderRadius: '8px',
      backgroundColor: 'var(--pf-t--global--background--color--secondary--default)',
      minWidth: '120px',
    }}>
      <div style={{ fontSize: '28px', fontWeight: 700, color }}>{value}</div>
      <div style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)', marginTop: '4px' }}>{title}</div>
    </div>
  );
}

export function DependencyReportView({ attestations, repoName, digestHash, rekorUiUrl, namespace }: Props) {
  const [statusFilter, setStatusFilter] = useState<string | null>(null);
  const [typeFilter, setTypeFilter] = useState<string | null>(null);
  const [statusOpen, setStatusOpen] = useState(false);
  const [typeOpen, setTypeOpen] = useState(false);
  const [showRaw, setShowRaw] = useState(false);
  const [verifyStatus, setVerifyStatus] = useState<'idle' | 'verifying' | 'done'>('idle');
  const [verifyResult, setVerifyResult] = useState<VerificationResult | null>(null);

  const handleVerify = useCallback(async () => {
    if (!repoName || !digestHash) return;
    setVerifyStatus('verifying');
    try {
      const result = await verifyAttestation(namespace, repoName, digestHash, DEPENDENCY_SIGNATURES);
      setVerifyResult(result);
    } catch (err) {
      setVerifyResult({ verified: false, certificateIdentity: null, certificateOidcIssuer: null, rekorLogIndex: null, error: String(err) });
    }
    setVerifyStatus('done');
  }, [repoName, digestHash, namespace]);

  if (attestations.length === 0) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>No dependency signatures attestation found.</p>;
  }

  const att = attestations[0];
  const predicate = att.payload?.predicate as DependencyReport | undefined;

  if (!predicate || !predicate.dependencies) {
    return <p style={{ padding: '16px', color: 'var(--pf-t--global--text--color--subtle)' }}>Attestation found but no dependency report in predicate.</p>;
  }

  const report = predicate;

  const filteredDeps = useMemo(() => {
    return report.dependencies.filter((dep) => {
      if (statusFilter && dep.status !== statusFilter) return false;
      if (typeFilter && dep.type !== typeFilter) return false;
      return true;
    });
  }, [report.dependencies, statusFilter, typeFilter]);

  const summary = report.summary;

  return (
    <div style={{ marginTop: '16px' }}>
      {report.metadata && (
        <Card style={{ marginBottom: '16px' }}>
          <CardTitle>Build Context</CardTitle>
          <CardBody>
            <DescriptionList isHorizontal>
              <DescriptionListGroup>
                <DescriptionListTerm>Repository</DescriptionListTerm>
                <DescriptionListDescription>
                  <a href={report.metadata.repo_url} target="_blank" rel="noopener noreferrer">
                    {report.metadata.repo_url}
                  </a>
                </DescriptionListDescription>
              </DescriptionListGroup>
              <DescriptionListGroup>
                <DescriptionListTerm>Commit</DescriptionListTerm>
                <DescriptionListDescription>
                  <code style={{ fontSize: '12px' }}>{report.metadata.commit_sha}</code>
                </DescriptionListDescription>
              </DescriptionListGroup>
              <DescriptionListGroup>
                <DescriptionListTerm>Commit Title</DescriptionListTerm>
                <DescriptionListDescription>{report.metadata.commit_title}</DescriptionListDescription>
              </DescriptionListGroup>
              <DescriptionListGroup>
                <DescriptionListTerm>Timestamp</DescriptionListTerm>
                <DescriptionListDescription>{report.metadata.timestamp}</DescriptionListDescription>
              </DescriptionListGroup>
              {att.summary.verification?.certificateIdentity && (
                <DescriptionListGroup>
                  <DescriptionListTerm>Certificate</DescriptionListTerm>
                  <DescriptionListDescription>
                    <div style={{ fontSize: '13px' }}>
                      <strong>Identity:</strong> <code>{att.summary.verification.certificateIdentity}</code>
                    </div>
                    {att.summary.verification.certificateOidcIssuer && (
                      <div style={{ fontSize: '13px' }}>
                        <strong>OIDC Issuer:</strong> <code>{att.summary.verification.certificateOidcIssuer}</code>
                      </div>
                    )}
                    {verifyStatus === 'done' && verifyResult?.verified && (verifyResult.rekorLogIndex ?? att.summary.verification.rekorLogIndex) && (
                      <div style={{ fontSize: '13px' }}>
                        <strong>Rekor Log Index:</strong>{' '}
                        {rekorUiUrl ? (
                          <a href={`${rekorUiUrl}/?logIndex=${verifyResult.rekorLogIndex ?? att.summary.verification.rekorLogIndex}`} target="_blank" rel="noopener noreferrer">
                            {verifyResult.rekorLogIndex ?? att.summary.verification.rekorLogIndex}
                          </a>
                        ) : (
                          <code>{verifyResult.rekorLogIndex ?? att.summary.verification.rekorLogIndex}</code>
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
                    <Tooltip content="Extracted from bundle only. Click to cryptographically verify with cosign." maxWidth="320px">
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
      )}

      {summary && (
        <Card style={{ marginBottom: '16px' }}>
          <CardTitle>
            <SecurityIcon style={{ marginRight: '8px' }} />
            Verification Summary — {summary.total} dependencies
          </CardTitle>
          <CardBody>
            <Flex>
              <FlexItem>
                <Title headingLevel="h4" size="md" style={{ marginBottom: '8px' }}>Maven Central ({summary.maven_central?.total ?? 0})</Title>
                <Flex spaceItems={{ default: 'spaceItemsMd' }}>
                  <FlexItem>
                    <StatCard title="Fully Verified" value={summary.maven_central?.integrity_and_identity ?? 0} color="var(--pf-t--global--icon--color--status--success--default)" />
                  </FlexItem>
                  <FlexItem>
                    <StatCard title="Integrity Only" value={summary.maven_central?.integrity_only ?? 0} color="var(--pf-t--global--icon--color--status--warning--default)" />
                  </FlexItem>
                  <FlexItem>
                    <StatCard title="Missing Sig" value={summary.maven_central?.missing_signature ?? 0} color="var(--pf-t--global--icon--color--subtle)" />
                  </FlexItem>
                  <FlexItem>
                    <StatCard title="Failed" value={summary.maven_central?.failed ?? 0} color="var(--pf-t--global--icon--color--status--danger--default)" />
                  </FlexItem>
                </Flex>
              </FlexItem>
            </Flex>

            {summary.lightwell && summary.lightwell.total > 0 && (
              <div style={{ marginTop: '16px' }}>
                <Title headingLevel="h4" size="md" style={{ marginBottom: '8px' }}>
                  Lightwell Remediated ({summary.lightwell.total})
                </Title>
                <Flex spaceItems={{ default: 'spaceItemsMd' }}>
                  <FlexItem>
                    <StatCard title="Fully Verified" value={summary.lightwell.integrity_and_identity} color="var(--pf-t--global--icon--color--status--success--default)" />
                  </FlexItem>
                  <FlexItem>
                    <StatCard title="Missing Sig" value={summary.lightwell.missing_signature} color="var(--pf-t--global--icon--color--subtle)" />
                  </FlexItem>
                  <FlexItem>
                    <StatCard title="Failed" value={summary.lightwell.failed} color="var(--pf-t--global--icon--color--status--danger--default)" />
                  </FlexItem>
                </Flex>
              </div>
            )}
          </CardBody>
        </Card>
      )}

      <Card>
        <CardTitle>
          Dependencies ({filteredDeps.length}
          {filteredDeps.length !== report.dependencies.length
            ? ` of ${report.dependencies.length}`
            : ''})
        </CardTitle>
        <CardBody>
          <Toolbar>
            <ToolbarContent>
              <ToolbarItem>
                <Select
                  toggle={(toggleRef: React.Ref<MenuToggleElement>) => (
                    <MenuToggle ref={toggleRef} onClick={() => setStatusOpen(!statusOpen)} isExpanded={statusOpen}>
                      {statusFilter ? statusLabel(statusFilter).text : 'All statuses'}
                    </MenuToggle>
                  )}
                  onSelect={(_e, value) => {
                    setStatusFilter(value === 'all' ? null : value as string);
                    setStatusOpen(false);
                  }}
                  selected={statusFilter ?? 'all'}
                  isOpen={statusOpen}
                  onOpenChange={setStatusOpen}
                >
                  <SelectOption value="all">All statuses</SelectOption>
                  <SelectOption value="integrity_and_identity">Integrity + Identity</SelectOption>
                  <SelectOption value="integrity_only">Integrity Only</SelectOption>
                  <SelectOption value="missing">Missing</SelectOption>
                  <SelectOption value="failed">Failed</SelectOption>
                </Select>
              </ToolbarItem>
              <ToolbarItem>
                <Select
                  toggle={(toggleRef: React.Ref<MenuToggleElement>) => (
                    <MenuToggle ref={toggleRef} onClick={() => setTypeOpen(!typeOpen)} isExpanded={typeOpen}>
                      {typeFilter === 'lightwell' ? 'Lightwell' : typeFilter === 'maven-central' ? 'Maven Central' : 'All types'}
                    </MenuToggle>
                  )}
                  onSelect={(_e, value) => {
                    setTypeFilter(value === 'all' ? null : value as string);
                    setTypeOpen(false);
                  }}
                  selected={typeFilter ?? 'all'}
                  isOpen={typeOpen}
                  onOpenChange={setTypeOpen}
                >
                  <SelectOption value="all">All types</SelectOption>
                  <SelectOption value="maven-central">Maven Central</SelectOption>
                  <SelectOption value="lightwell">Lightwell</SelectOption>
                </Select>
              </ToolbarItem>
            </ToolbarContent>
          </Toolbar>

          <Table aria-label="Dependencies" variant="compact">
            <Thead>
              <Tr>
                <Th>Status</Th>
                <Th>GAV</Th>
                <Th>Source</Th>
                <Th>Signature</Th>
              </Tr>
            </Thead>
            <Tbody>
              {filteredDeps.map((dep, idx) => {
                const sl = statusLabel(dep.status);
                return (
                  <Tr key={idx}>
                    <Td dataLabel="Status">
                      <Tooltip content={sl.tooltip} maxWidth="320px">
                        <span style={{ cursor: 'help', whiteSpace: 'nowrap' }}>
                          {statusIcon(dep.status)}{' '}
                          <Label color={sl.color} isCompact>{sl.text}</Label>
                        </span>
                      </Tooltip>
                    </Td>
                    <Td dataLabel="GAV">
                      <code style={{ fontSize: '12px' }}>{dep.gav}</code>
                    </Td>
                    <Td dataLabel="Source">
                      <Label
                        color={dep.type === 'lightwell' ? 'purple' : 'blue'}
                        isCompact
                      >
                        {dep.type}
                      </Label>
                    </Td>
                    <Td dataLabel="Signature">
                      <span style={{ fontSize: '12px', color: 'var(--pf-t--global--text--color--subtle)' }}>{dep.signature}</span>
                    </Td>
                  </Tr>
                );
              })}
            </Tbody>
          </Table>
        </CardBody>
      </Card>

      <div style={{ marginTop: '16px' }}>
        <ExpandableSection
          toggleText={showRaw ? 'Hide raw attestation' : 'Show raw attestation'}
          isExpanded={showRaw}
          onToggle={() => setShowRaw(!showRaw)}
        >
          <div style={{ maxHeight: '500px', overflow: 'auto' }}>
            <JsonTreeView data={att.payload} />
          </div>
        </ExpandableSection>
      </div>
    </div>
  );
}
