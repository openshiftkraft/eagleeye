/** Console plugin name (its API proxy path) and the routes of the Release Dashboard views in EagleEye. */
export const PLUGIN = 'eagleeye-console';
export const BASE = '/eagleeye/release-dashboard';
export const CHAIN = '/eagleeye/traceability-chain';
export const CVE = '/eagleeye/cve-remediation';
export const SBOM = '/eagleeye/sbom';

/** The campaign a flow run belongs to, on the CVE page. */
export const campaignPath = (namespace: string, run: string) => `${CVE}?run=${encodeURIComponent(`${namespace}/${run}`)}`;
