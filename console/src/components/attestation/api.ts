/**
 * API client for the attestation viewer, routed through the EagleEye
 * console plugin proxy to the per-tenant attestation-viewer service.
 */
import { consoleFetchJSON } from '@openshift-console/dynamic-plugin-sdk';
import type {
  ImageInfo,
  ReferrerInfo,
  AttestationDetail,
  VerificationResult,
} from './types';

const API = '/api/proxy/plugin/eagleeye-console/api/api/attestation-viewer';

// Append tenant query param when set.
const t = (url: string, tenant?: string) =>
  tenant ? `${url}${url.includes('?') ? '&' : '?'}tenant=${tenant}` : url;

// The attestation-viewer backend expects bare repo names (no oci/ prefix)
// and bare hex digests (no sha256: prefix).
const bareRepo = (repo: string) => repo.replace(/^oci\//, '');
const bareDigest = (digest: string) => digest.replace(/^sha256:/, '');

export const fetchTenants = (): Promise<{ tenants: string[] }> =>
  consoleFetchJSON(`${API}/tenants`);

export const fetchImages = (tenant?: string): Promise<ImageInfo[]> =>
  consoleFetchJSON(t(`${API}/images`, tenant));

export const fetchReferrers = (repo: string, digest: string, tenant?: string): Promise<ReferrerInfo[]> =>
  consoleFetchJSON(t(`${API}/referrers/${bareRepo(repo)}/${bareDigest(digest)}`, tenant));

export const fetchAttestations = (repo: string, digest: string, tenant?: string): Promise<AttestationDetail[]> =>
  consoleFetchJSON(t(`${API}/attestations/${bareRepo(repo)}/${bareDigest(digest)}`, tenant));

export const fetchReferrerPayload = (
  repo: string,
  digest: string,
  refDigest: string,
  tenant?: string,
): Promise<Record<string, unknown>> =>
  consoleFetchJSON(t(`${API}/referrers/${bareRepo(repo)}/${bareDigest(digest)}/payload/${bareDigest(refDigest)}`, tenant));

export const verifyAttestation = async (
  repo: string,
  digest: string,
  type: string,
  tenant?: string,
): Promise<VerificationResult> => {
  const url = t(`${API}/verify/${bareRepo(repo)}/${bareDigest(digest)}?type=${encodeURIComponent(type)}`, tenant);
  const res = await consoleFetchJSON(url, 'POST');
  return res as VerificationResult;
};

export const fetchConfig = (tenant?: string): Promise<Record<string, string>> =>
  consoleFetchJSON(t(`${API}/config`, tenant));
