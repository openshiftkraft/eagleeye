/**
 * EagleEye page: shows OCI referrers (attestations and signatures) for a
 * specific container image, with tabs for OCI Referrers, Cosign Signature,
 * SLSA Provenance, SBOM, and Dependency Signatures.
 */
import {
  Breadcrumb,
  BreadcrumbItem,
  Card,
  CardBody,
  CardTitle,
  DescriptionList,
  DescriptionListGroup,
  DescriptionListTerm,
  DescriptionListDescription,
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
import { fetchAttestations, fetchConfig, fetchImages, fetchReferrers } from './api';
import { COSIGN_SIGN, CYCLONEDX_BOM, DEPENDENCY_SIGNATURES, SPDX_DOCUMENT } from './types';
import type { AttestationDetail, ImageInfo, ReferrerInfo } from './types';
import { ReferrerList } from './ReferrerList';
import { CosignSignatureView } from './CosignSignatureView';
import { AttestationView } from './AttestationView';
import { SbomView } from './SbomView';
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
  const [imageInfo, setImageInfo] = useState<ImageInfo | null>(null);
  const [tagName, setTagName] = useState<string>('');
  const [tagCreated, setTagCreated] = useState<string>('');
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
      fetchImages(namespace).catch(() => [] as ImageInfo[]),
    ])
      .then(([refs, atts, cfg, imgs]) => {
        setReferrers(refs);
        setAttestations(atts);
        setRekorUiUrl(cfg?.rekorUiUrl ?? '');
        const img = imgs.find((i) => i.repository === decodedRepo);
        if (img) {
          setImageInfo(img);
          const tag = img.tags.find((t) => t.digest === digest);
          if (tag) {
            setTagName(tag.name);
            if (tag.created) setTagCreated(tag.created);
          }
        }
        setLoading(false);
      })
      .catch((e: Error) => { setError(e.message); setLoading(false); });
  }, [namespace, decodedRepo, digest]);

  const cosignAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes('cosign/sign') || a.summary.predicateType.includes(COSIGN_SIGN),
  );
  const slsaAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes('slsa.dev/provenance'),
  );
  const sbomAttestations = attestations.filter(
    (a) => a.summary.predicateType.includes(CYCLONEDX_BOM) || a.summary.predicateType.includes(SPDX_DOCUMENT),
  );
  const depAttestations = attestations.filter(
    (a) => a.summary.predicateType === DEPENDENCY_SIGNATURES,
  );

  const attCount = slsaAttestations.length + sbomAttestations.length + depAttestations.length;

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
          {tagName && <Label isCompact color="blue" style={{ marginLeft: '12px' }}>{tagName}</Label>}
          {tagCreated && (
            <Label isCompact color="grey" style={{ marginLeft: '8px' }}>
              {new Date(tagCreated).toLocaleString(undefined, {
                year: 'numeric', month: 'short', day: 'numeric',
                hour: '2-digit', minute: '2-digit',
              })}
            </Label>
          )}
        </Title>

        {loading || error ? (
          <Loading error={error} ready={!loading} />
        ) : (
          <>
            <Card style={{ marginTop: '16px', marginBottom: '16px' }}>
              <CardTitle>Image Details</CardTitle>
              <CardBody>
                <DescriptionList isHorizontal>
                  {imageInfo?.registry && (
                    <DescriptionListGroup>
                      <DescriptionListTerm>Registry</DescriptionListTerm>
                      <DescriptionListDescription>{imageInfo.registry}</DescriptionListDescription>
                    </DescriptionListGroup>
                  )}
                  <DescriptionListGroup>
                    <DescriptionListTerm>Repository</DescriptionListTerm>
                    <DescriptionListDescription>{decodedRepo}</DescriptionListDescription>
                  </DescriptionListGroup>
                  {tagName && (
                    <DescriptionListGroup>
                      <DescriptionListTerm>Tag</DescriptionListTerm>
                      <DescriptionListDescription>{tagName}</DescriptionListDescription>
                    </DescriptionListGroup>
                  )}
                  <DescriptionListGroup>
                    <DescriptionListTerm>Digest</DescriptionListTerm>
                    <DescriptionListDescription>
                      <code style={{ fontSize: '12px' }}>{digest}</code>
                    </DescriptionListDescription>
                  </DescriptionListGroup>
                  <DescriptionListGroup>
                    <DescriptionListTerm>OCI Referrers</DescriptionListTerm>
                    <DescriptionListDescription>
                      <Label color={referrers.length > 0 ? 'green' : 'grey'}>
                        {referrers.length} referrer{referrers.length !== 1 ? 's' : ''}
                      </Label>
                    </DescriptionListDescription>
                  </DescriptionListGroup>
                  <DescriptionListGroup>
                    <DescriptionListTerm>Attestations</DescriptionListTerm>
                    <DescriptionListDescription>
                      <Label color={attestations.length > 0 ? 'green' : 'grey'}>
                        {attCount} attestation{attCount !== 1 ? 's' : ''}, {cosignAttestations.length} signature{cosignAttestations.length !== 1 ? 's' : ''}
                      </Label>
                    </DescriptionListDescription>
                  </DescriptionListGroup>
                </DescriptionList>
              </CardBody>
            </Card>

            <Tabs
              activeKey={activeTab}
              onSelect={(_, k) => setActiveTab(k as number)}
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
                    Cosign Signature{' '}
                    <Label isCompact color="blue">{cosignAttestations.length}</Label>
                  </TabTitleText>
                }
              >
                <TabContent id="cosign-tab">
                  <CosignSignatureView
                    attestations={cosignAttestations}
                    namespace={namespace}
                    repository={decodedRepo}
                    digest={digest}
                    rekorUiUrl={rekorUiUrl}
                  />
                </TabContent>
              </Tab>
              <Tab
                eventKey={2}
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
                eventKey={3}
                title={
                  <TabTitleText>
                    SBOM{' '}
                    <Label isCompact color="blue">{sbomAttestations.length}</Label>
                  </TabTitleText>
                }
              >
                <TabContent id="sbom-tab">
                  <SbomView
                    attestations={sbomAttestations}
                    namespace={namespace}
                    repository={decodedRepo}
                    digest={digest}
                    rekorUiUrl={rekorUiUrl}
                  />
                </TabContent>
              </Tab>
              <Tab
                eventKey={4}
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
          </>
        )}
      </PageSection>
    </>
  );
};
