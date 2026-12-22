/**
 * EagleEye page: shows OCI referrers (attestations and signatures) for a
 * specific container image, with tabs for OCI Referrers, SLSA Provenance,
 * and Dependency Signatures.
 */
import {
  Breadcrumb,
  BreadcrumbItem,
  Label,
  PageSection,
  Tab,
  TabContent,
  TabTitleText,
  Tabs,
  Title,
} from '@patternfly/react-core';
import { DocumentTitle } from '@openshift-console/dynamic-plugin-sdk';
import { useEffect, useState, type FC } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';

import { fetchAttestations, fetchConfig, fetchReferrers } from './api';
import type { AttestationDetail, ReferrerInfo } from './types';
import { ReferrerList } from './ReferrerList';
import { AttestationView } from './AttestationView';
import { DependencyReportView } from './DependencyReportView';

export const AttestationDetailPage: FC = () => {
  const { repo, digest } = useParams<{ repo: string; digest: string }>();
  const [searchParams] = useSearchParams();
  const tenant = searchParams.get('tenant') ?? undefined;
  const decodedRepo = repo ? decodeURIComponent(repo) : '';
  const digestHash = digest?.replace('sha256:', '') ?? '';

  const [referrers, setReferrers] = useState<ReferrerInfo[]>([]);
  const [attestations, setAttestations] = useState<AttestationDetail[]>([]);
  const [rekorUiUrl, setRekorUiUrl] = useState<string>('');
  const [loading, setLoading] = useState(true);
  const [activeTab, setActiveTab] = useState(0);

  useEffect(() => {
    if (!decodedRepo || !digest) return;
    setLoading(true);

    Promise.all([
      fetchReferrers(decodedRepo, digestHash, tenant),
      fetchAttestations(decodedRepo, digestHash, tenant),
      fetchConfig(tenant),
    ])
      .then(([refs, atts, cfg]) => {
        setReferrers(refs);
        setAttestations(atts);
        setRekorUiUrl(cfg?.rekorUiUrl ?? '');
        setLoading(false);
      })
      .catch(() => setLoading(false));
  }, [decodedRepo, digest, digestHash]);

  const slsaAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes('slsa.dev/provenance'),
  );
  const depAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes('lightwell.redhat.com/dependency-signatures'),
  );

  return (
    <>
      <DocumentTitle>{`${decodedRepo} — Attestation Viewer`}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to="/eagleeye/attestation-viewer">Images</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{decodedRepo}</BreadcrumbItem>
        </Breadcrumb>

        <Title headingLevel="h1" style={{ marginTop: '12px' }}>
          {decodedRepo}{' '}
          <code style={{ fontSize: '14px' }}>{digest?.substring(7, 19)}</code>
        </Title>

        {loading ? (
          <p>Loading...</p>
        ) : (
          <Tabs
            activeKey={activeTab}
            onSelect={(_, k) => setActiveTab(k as number)}
            style={{ marginTop: '16px' }}
          >
            <Tab
              eventKey={0}
              title={
                <TabTitleText>
                  OCI Referrers{' '}
                  <Label isCompact color="blue">{referrers.length}</Label>
                </TabTitleText>
              }
            >
              <TabContent id="referrers-tab">
                <ReferrerList
                  referrers={referrers}
                  repository={decodedRepo}
                  digest={digest ?? ''}
                  tenant={tenant}
                />
              </TabContent>
            </Tab>
            <Tab
              eventKey={1}
              title={
                <TabTitleText>
                  SLSA Provenance{' '}
                  <Label isCompact color="blue">{slsaAttestations.length}</Label>
                </TabTitleText>
              }
            >
              <TabContent id="slsa-tab">
                <AttestationView
                  attestations={slsaAttestations}
                  repoName={decodedRepo}
                  digestHash={digestHash}
                  rekorUiUrl={rekorUiUrl}
                  tenant={tenant}
                />
              </TabContent>
            </Tab>
            <Tab
              eventKey={2}
              title={
                <TabTitleText>
                  Dependency Signatures{' '}
                  <Label isCompact color="blue">{depAttestations.length}</Label>
                </TabTitleText>
              }
            >
              <TabContent id="depsig-tab">
                <DependencyReportView
                  attestations={depAttestations}
                  repoName={decodedRepo}
                  digestHash={digestHash}
                  rekorUiUrl={rekorUiUrl}
                  tenant={tenant}
                />
              </TabContent>
            </Tab>
          </Tabs>
        )}
      </PageSection>
    </>
  );
};
