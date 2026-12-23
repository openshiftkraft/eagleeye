# EagleEye

CVE remediation views for the OpenShift console. EagleEye shows which applications a vulnerability
affects, starts a remediation campaign, and follows it through the tools of the software supply chain:
the published fix, tickets, merge requests and their checks, the agent that adapts the code when the
checks fail, the build, and each environment's promotion. Every step links to the tool where it
happens.

EagleEye runs no step itself. Flows are Tekton Pipelines with a few `eagleeye.io/*` annotations;
EagleEye reads what the tools record (Tekton, GitLab, Argo CD, GitOps Promoter, Trusted Profile
Analyzer, OpenShell...) and joins it by ids. A person can start a flow from the console, as
themselves.

## Parts

- **Operator** (`cmd/eagleeye-operator`): reads the tools on a loop, finds the cluster's tenants and
  writes what it reads as `eagleeye.io` objects.
- **API** (`cmd/eagleeye-api`): serves the views; reads with the viewer's own token, so each person sees
  only the namespaces OpenShift lets them read.
- **Console plugin** (`console/`): CVE Remediation, Release Dashboard, Traceability Chain, SBOM and
  Flows pages, and SLSA Attestations where a tenant has an attestation viewer
  (`attestationViewer.enabled`).

## Install

With the Helm chart in [`deploy/chart/eagleeye`](deploy/chart/eagleeye): it installs the CRDs, builds
the images on the cluster from this repository (or pulls them from `image.registry`), and deploys the operator, the API and the console
plugin. Settings are in [`values.yaml`](deploy/chart/eagleeye/values.yaml): the cluster's domain, the
source revision, the tools, and how tenants are found (`files/tenants.yaml`).
