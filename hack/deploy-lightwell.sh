#!/usr/bin/env bash
# EagleEye on a Lightwell lab, in one go: CRDs, plugin + API + operator, their
# images built on the cluster, the plugin enabled in the console, GitLab, then each tenant.
#   hack/deploy-lightwell.sh <guid> [<guid>...]
# Run as cluster-admin from the lightwell branch; the images are built from the committed code (HEAD).
# Idempotent; secrets are created on the cluster and never printed. It starts the image builds and
# returns: the Deployments roll out when the images exist (oc get builds -n eagleeye-console).
# GITLAB_TOKEN (optional): a token for GitLab, else the lab's root token (Secret
# gitlab/root-user-personal-token, as the workshop's own scripts use). ADVISORIES and SINCE are passed
# to hack/setup-lightwell.sh.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
[ $# -ge 1 ] || { echo "usage: hack/deploy-lightwell.sh <guid> [<guid>...]" >&2; exit 1; }
for tool in oc git jq envsubst python3; do
  command -v "$tool" >/dev/null || { echo "missing: $tool" >&2; exit 1; }
done
[ "$(oc auth can-i '*' '*' --all-namespaces)" = yes ] || { echo "needs a cluster-admin login (oc login)" >&2; exit 1; }
[ -z "$(git status --porcelain -- console cmd internal api deploy)" ] ||
  echo "warning: uncommitted changes are not built (the images are built from HEAD)" >&2

echo "== cluster: $(oc whoami --show-server), branch $(git rev-parse --abbrev-ref HEAD) @ $(git rev-parse --short HEAD)"

echo "== 1. CRDs and EagleEye"
oc apply --server-side -f config/crd >/dev/null
oc get namespace eagleeye-templates >/dev/null 2>&1 || oc create namespace eagleeye-templates >/dev/null
oc apply -f deploy/console/eagleeye-console.yaml >/dev/null
oc apply -f deploy/operator/eagleeye-operator.yaml >/dev/null
./hack/build-console.sh 2>&1 | grep -E 'started|rror' || true

echo "== 2. the plugin in the console"
if oc get console.operator cluster -o jsonpath='{.spec.plugins}' | grep -q '"eagleeye-console"'; then
  echo "already enabled"
elif [ -n "$(oc get console.operator cluster -o jsonpath='{.spec.plugins}')" ]; then
  oc patch console.operator cluster --type=json -p '[{"op":"add","path":"/spec/plugins/-","value":"eagleeye-console"}]' >/dev/null
  echo "enabled"
else
  oc patch console.operator cluster --type=merge -p '{"spec":{"plugins":["eagleeye-console"]}}' >/dev/null
  echo "enabled"
fi

echo "== 3. GitLab"
if oc get secret eagleeye-engine-gitlab -n eagleeye-system >/dev/null 2>&1; then
  echo "engine already configured"
else
  url=https://gitlab-gitlab.$(oc get ingresses.config cluster -o jsonpath='{.spec.domain}')
  token=${GITLAB_TOKEN:-$(oc get secret root-user-personal-token -n gitlab -o jsonpath='{.data.token}' 2>/dev/null | base64 -d || true)}
  [ -n "$token" ] || { echo "no GitLab token: set GITLAB_TOKEN" >&2; exit 1; }
  oc create secret generic eagleeye-engine-gitlab -n eagleeye-system --from-literal=type=gitlab \
    --from-literal=url="$url" --from-literal=token="$token" --from-literal=policyFile=.lightwell/policy.json >/dev/null
  unset token
  echo "engine configured ($url)"
fi

echo "== 4. tenants"
for guid in "$@"; do
  echo "-- $guid"
  ./hack/setup-lightwell.sh "$guid"
done

console=$(oc get route console -n openshift-console -o jsonpath='{.spec.host}')
cat <<EOF
== done
The images are building (about 3 minutes): oc get builds -n eagleeye-console | tail -2
Then hard-refresh https://$console/eagleeye/cve-remediation
EOF
