#!/usr/bin/env bash
# Send an advisory (a CloudEvent carrying an OSV record) to EagleEye, as a feed would: it becomes an
# Advisory in eagleeye-security, shown in the CVE Remediation view with its impact per environment.
#   ./hack/send-advisory.sh <event.json>
# EAGLEEYE_URL: the API (default: the eagleeye-events Route). The event's source must have a token in
# Secret eagleeye-console/eagleeye-event-tokens (key tokens, "source token" lines); one is added for
# it when missing. Prints no token.
set -euo pipefail
file=${1:?usage: $0 <event.json>}
url=${EAGLEEYE_URL:-https://$(oc get route eagleeye-events -n eagleeye-console -o jsonpath='{.spec.host}')}
source=$(python3 -c "import json,sys; print(json.load(open(sys.argv[1]))['source'])" "$file")
tokens=$(oc get secret eagleeye-event-tokens -n eagleeye-console -o jsonpath='{.data.tokens}' 2>/dev/null | base64 -d || true)
token=$(printf '%s\n' "$tokens" | awk -v s="$source" '$1 == s {print $2}')
if [ -z "$token" ]; then
  token=$(openssl rand -hex 24)
  printf '%s\n%s %s\n' "$tokens" "$source" "$token" | sed '/^$/d' |
    oc create secret generic eagleeye-event-tokens -n eagleeye-console --from-file=tokens=/dev/stdin \
      --dry-run=client -o yaml | oc apply -f - >/dev/null
  echo "token added for source $source (the API reads it at start: restart it)"
fi
curl -sS --fail-with-body -k -X POST "$url/advisories" -H "Authorization: Bearer $token" \
  -H "Content-Type: application/cloudevents+json" --data-binary @"$file"
echo "sent $(basename "$file") to $url/advisories"
