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
import { Link, useSearchParams } from 'react-router';

import { Loading } from '../common';
import { fetchAttestations, fetchConfig, fetchReferrers } from './api';
import { DEPENDENCY_SIGNATURES } from './types';
import type { AttestationDetail, ReferrerInfo } from './types';
import { ReferrerList } from './ReferrerList';
import { AttestationView } from './AttestationView';
import { DependencyReportView } from './DependencyReportView';

export const AttestationDetailPage: FC = () => {
  // ?namespace=&repository=&digest= (attestationPage): the tenant and the image as its registry names it
  const [searchParams] = useSearchParams();
  const namespace = searchParams.get('namespace') ?? '';
  const decodedRepo = searchParams.get('repository') ?? '';
  const digest = searchParams.get('digest') ?? '';
  const digestHash = digest.replace('sha256:', '');

  const [referrers, setReferrers] = useState<ReferrerInfo[]>([]);
  const [attestations, setAttestations] = useState<AttestationDetail[]>([]);
  const [rekorUiUrl, setRekorUiUrl] = useState<string>('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [activeTab, setActiveTab] = useState(0);

  useEffect(() => {
    if (!namespace || !decodedRepo || !digest) return;
    setLoading(true);
    setError(undefined);

    Promise.all([
      fetchReferrers(namespace, decodedRepo, digest),
      fetchAttestations(namespace, decodedRepo, digest),
      fetchConfig(namespace),
    ])
      .then(([refs, atts, cfg]) => {
        setReferrers(refs);
        setAttestations(atts);
        setRekorUiUrl(cfg?.rekorUiUrl ?? '');
        setLoading(false);
      })
      .catch((e: Error) => { setError(e.message); setLoading(false); });
  }, [namespace, decodedRepo, digest]);

  const slsaAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes('slsa.dev/provenance'),
  );
  const depAttestations = attestations.filter(
    (a) => a.summary.predicateType === DEPENDENCY_SIGNATURES,
  );

  return (
    <>
      <DocumentTitle>{`${decodedRepo} — Attestation Viewer`}</DocumentTitle>
      <PageSection>
        <Breadcrumb>
          <BreadcrumbItem>
            <Link to={`/eagleeye/attestation-viewer?${new URLSearchParams({ namespace })}`}>Images</Link>
          </BreadcrumbItem>
          <BreadcrumbItem isActive>{decodedRepo}</BreadcrumbItem>
        </Breadcrumb>

        <Title headingLevel="h1" style={{ marginTop: '12px' }}>
          {decodedRepo}{' '}
          <code style={{ fontSize: '14px' }}>{digestHash.substring(0, 12)}</code>
        </Title>

        {loading || error ? (
          <Loading error={error} ready={!loading} />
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
                  digest={digest}
                  namespace={namespace}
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
                  namespace={namespace}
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
                  namespace={namespace}
                />
              </TabContent>
            </Tab>
          </Tabs>
        )}
      </PageSection>
    </>
  );
};
