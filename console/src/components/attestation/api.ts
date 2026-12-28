/**
 * The tenants' attestation viewers, through eagleeye-api (/api/attestation-viewer): a tenant is its
 * EagleEye namespace, and only those the viewer can read and that have a viewer are served.
 */
import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import { useEffect, useState } from 'react';
import type { SetFeatureFlag } from '@openshift-console/dynamic-plugin-sdk';
import type {
  ImageInfo,
  ReferrerInfo,
  AttestationDetail,
  VerificationResult,
} from './types';
import { PLUGIN } from '../dashboard/plugin';

const API = `/api/proxy/plugin/${PLUGIN}/api/api/attestation-viewer`;

const q = (params: Record<string, string>) => new URLSearchParams(params).toString();

/** The namespaces whose attestation viewer the viewer can use. */
export const fetchTenants = (): Promise<{ tenants: string[] }> => consoleFetchJSON(`${API}/tenants`);

let tenants: Promise<string[]> | undefined;
/** fetchTenants, once per page load. */
export const attestationTenants = (): Promise<string[]> =>
  (tenants ??= fetchTenants().then((d) => d.tenants ?? []).catch(() => { tenants = undefined; return []; }));

/** The namespaces with a viewer the viewer can use, read once per page load. */
export const useAttestationTenants = (): string[] => {
  const [t, setT] = useState<string[]>([]);
  useEffect(() => {
    let live = true;
    attestationTenants().then((v) => live && setT(v));
    return () => { live = false; };
  }, []);
  return t;
};

/** Feature flag EAGLEEYE_ATTESTATIONS (console.flag): the attestation pages show only where a viewer is. */
export const ATTESTATIONS_FLAG = 'EAGLEEYE_ATTESTATIONS';
export const attestationsFlag = (setFlag: SetFeatureFlag) => {
  attestationTenants().then((t) => setFlag(ATTESTATIONS_FLAG, t.length > 0));
};

/** The page of an image's attestations (repository as its registry names it). */
export const attestationPage = (namespace: string, repository: string, digest: string) =>
  `/eagleeye/attestation-viewer/image?${q({ namespace, repository, digest })}`;

export const fetchImages = (namespace: string): Promise<ImageInfo[]> =>
  consoleFetchJSON(`${API}/images?${q({ namespace })}`);

export const fetchReferrers = (namespace: string, repository: string, digest: string): Promise<ReferrerInfo[]> =>
  consoleFetchJSON(`${API}/referrers?${q({ namespace, repository, digest })}`);

export const fetchAttestations = (namespace: string, repository: string, digest: string): Promise<AttestationDetail[]> =>
  consoleFetchJSON(`${API}/attestations?${q({ namespace, repository, digest })}`);

export const fetchReferrerPayload = (
  namespace: string,
  repository: string,
  digest: string,
  referrer: string,
): Promise<Record<string, unknown>> =>
  consoleFetchJSON(`${API}/payload?${q({ namespace, repository, digest, referrer })}`);

export const verifyAttestation = (
  namespace: string,
  repository: string,
  digest: string,
  type: string,
): Promise<VerificationResult> =>
  consoleFetchJSON.post(`${API}/verify?${q({ namespace, repository, digest, type })}`, {}) as Promise<VerificationResult>;

export const fetchConfig = (namespace: string): Promise<Record<string, string>> =>
  consoleFetchJSON(`${API}/config?${q({ namespace })}`);

export const verifySignature = (
  namespace: string,
  repository: string,
  digest: string,
): Promise<VerificationResult> =>
  consoleFetchJSON.post(`${API}/verify-signature?${q({ namespace, repository, digest })}`, {}) as Promise<VerificationResult>;

export const fetchTpaLink = (namespace: string, serialNumber: string): Promise<{ url?: string }> =>
  consoleFetchJSON(`${API}/tpa-link?${q({ namespace, serialNumber })}`);
