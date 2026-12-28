/**
 * Type definitions for the Attestation Viewer frontend.
 *
 * These interfaces model the OCI registry data structures used to browse container
 * images, their OCI 1.1 referrers (sigstore bundles), and the in-toto attestation
 * payloads embedded within them (SLSA provenance, dependency signature reports).
 */

/** A single tag on a container image in the OCI registry. */
export interface TagInfo {
  /** Tag name — typically a git commit SHA. */
  name: string;
  /** Image manifest digest (e.g. `sha256:abcd...`). Used to look up referrers. */
  digest: string;
  /** OCI media type of the manifest (e.g. `application/vnd.oci.image.manifest.v1+json`). */
  mediaType: string;
  /** Manifest size in bytes. */
  size: number;
  /** Image creation timestamp from the `org.opencontainers.image.created` manifest annotation. */
  created: string;
}

/** A container image repository and its tags, as returned by the OCI registry catalog + tags/list APIs. */
export interface ImageInfo {
  /** Repository path within the registry (e.g. `oci/wire-transfer-audit`). */
  repository: string;
  /** Registry hostname (e.g. `nexus-oci-9xhds.apps.ocp.example.com`). */
  registry: string;
  /** Available tags — filtered to exclude cosign-internal `sha256-*` attestation index tags. */
  tags: TagInfo[];
}

/**
 * An OCI 1.1 referrer attached to a container image.
 *
 * Referrers are discovered by fetching the OCI image index at the `sha256-<digest>` tag
 * in the registry. Each entry in that index is a sigstore bundle manifest containing
 * an attestation (SLSA provenance, dependency signatures) or a cosign signature.
 *
 * The `annotations` field carries sigstore-specific metadata:
 * - `dev.sigstore.bundle.predicateType`: the in-toto predicate type URI
 * - `dev.sigstore.bundle.content`: typically `dsse-envelope`
 * - `org.opencontainers.image.created`: creation timestamp
 */
export interface ReferrerInfo {
  /** Manifest digest of this referrer (e.g. `sha256:...`). */
  digest: string;
  /** OCI media type (always `application/vnd.oci.image.manifest.v1+json` for sigstore bundles). */
  mediaType: string;
  /** Artifact type — `application/vnd.dev.sigstore.bundle.v0.3+json` for attestations. */
  artifactType: string;
  /** Manifest size in bytes. */
  size: number;
  /** OCI annotations from the referrer manifest entry. */
  annotations: Record<string, string> | null;
}

/**
 * Result of signature verification for an attestation.
 *
 * Two states are meaningful:
 * - **Unverified** (`verified: false`, no `error`): certificate identity and OIDC issuer
 *   were extracted from the sigstore bundle's `verificationMaterial.certificate.rawBytes`,
 *   but the signature has NOT been cryptographically verified. The Rekor log index is
 *   read from `verificationMaterial.tlogEntries[0].logIndex`.
 * - **Verified** (`verified: true`): cosign has cryptographically verified the signature,
 *   checked the certificate chain against the Fulcio root (via TUF), and confirmed the
 *   signing event exists in the Rekor transparency log.
 *
 * A failed verification sets `error` with a description.
 */
export interface VerificationResult {
  /** Whether cosign has cryptographically verified this attestation's signature. */
  verified: boolean;
  /** Certificate SAN — the signing identity (e.g. a Kubernetes SA URI or user email). */
  certificateIdentity: string | null;
  /** OIDC issuer that authenticated the signer (from Fulcio extension OID 1.3.6.1.4.1.57264.1.1). */
  certificateOidcIssuer: string | null;
  /** Rekor transparency log entry index — links to the immutable signing event record. */
  rekorLogIndex: string | null;
  /** Error message if verification failed. */
  error: string | null;
}

/**
 * Summary of an attestation extracted from a sigstore bundle's DSSE envelope.
 *
 * The `signer` field comes from the Fulcio certificate's Subject Alternative Name.
 * For Tekton Chains attestations this is the `tekton-chains-controller` service account URI.
 * For custom pipeline attestations it is the `pipeline` service account in the build namespace.
 */
export interface AttestationSummary {
  /** Index within the list of attestations for this image. */
  index: number;
  /** In-toto predicate type URI (e.g. `https://slsa.dev/provenance/v0.2`). */
  predicateType: string;
  /** Attestation creation date — from the predicate metadata or OCI annotation. */
  date: string;
  /** Signing identity extracted from the Fulcio certificate in the bundle. */
  signer: string;
  /** For SLSA provenance: `tekton.dev/v1/TaskRun` or `tekton.dev/v1/PipelineRun`. */
  buildType?: string;
  /** Signature verification state — initially unverified (extracted from bundle), verified after cosign check. */
  verification: VerificationResult;
}

/**
 * Full attestation detail: summary metadata plus the decoded in-toto statement payload.
 *
 * The payload is the JSON-decoded content of the DSSE envelope's base64 `payload` field,
 * containing `_type`, `subject`, `predicateType`, and `predicate`.
 */
export interface AttestationDetail {
  summary: AttestationSummary;
  /** The full decoded in-toto statement (predicateType, subject, predicate). */
  payload: Record<string, unknown>;
}

/**
 * Dependency signature verification report — the predicate content of the custom
 * `https://lightwell.redhat.com/dependency-signatures/v1` attestation.
 *
 * Produced by the `verify-dependency-signatures` pipeline task, which resolves all Maven
 * dependencies, downloads their PGP/sigstore signatures, and verifies each one.
 */
export interface DependencyReport {
  metadata: {
    /** Source repository URL. */
    repo_url: string;
    /** Git commit SHA that triggered the build. */
    commit_sha: string;
    /** Git commit title/message. */
    commit_title: string;
    /** ISO 8601 timestamp of the verification run. */
    timestamp: string;
  };
  /** Per-dependency verification results. */
  dependencies: Dependency[];
  /** Aggregate counts by source type (Maven Central vs Lightwell remediated). */
  summary: DependencySummary;
}

/**
 * Verification result for a single Maven dependency.
 *
 * Status values:
 * - `integrity_and_identity`: signature valid AND signing key verified against trust store
 * - `integrity_only`: signature structurally valid but signing key not in trust store
 * - `missing`: no signature file available for this dependency
 * - `failed`: bad signature — artifact may have been tampered with
 */
export interface Dependency {
  /** Maven GAV coordinate (e.g. `com.fasterxml.jackson.core:jackson-databind:2.21.2`). */
  gav: string;
  /** Dependency source: `maven-central` (PGP signatures) or `lightwell` (sigstore provenance). */
  type: 'maven-central' | 'lightwell';
  /** Signature mechanism used (e.g. `pgp-asc`, `sigstore-provenance`, `none`). */
  signature: string;
  /** Verification status. */
  status: 'integrity_and_identity' | 'integrity_only' | 'missing' | 'failed';
}

/** Aggregate dependency signature verification counts, broken down by source type. */
export interface DependencySummary {
  /** Total number of dependencies analyzed. */
  total: number;
  maven_central: {
    total: number;
    integrity_and_identity: number;
    integrity_only: number;
    missing_signature: number;
    failed: number;
  };
  lightwell: {
    total: number;
    integrity_and_identity: number;
    missing_signature: number;
    failed: number;
  };
}

/** The predicate type of the dependency signature reports (the lab's verify-dependency-signatures task). */
export const DEPENDENCY_SIGNATURES = 'https://lightwell.redhat.com/dependency-signatures/v1';

export const CYCLONEDX_BOM = 'https://cyclonedx.org/bom';
export const SPDX_DOCUMENT = 'https://spdx.dev/Document';
export const COSIGN_SIGN = 'https://sigstore.dev/cosign/sign/v1';
