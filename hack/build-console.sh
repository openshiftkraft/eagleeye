#!/usr/bin/env bash
# Start the cluster builds of eagleeye-console and eagleeye-api from the committed tree (HEAD)
# and return; the Deployment rolls out when the images land.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
ns=eagleeye-console
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/console" "$tmp/api"
git archive HEAD console | tar -x -C "$tmp/console" --strip-components=1
git archive HEAD | tar -x -C "$tmp/api" --exclude=console

oc start-build eagleeye-console -n "$ns" --from-dir="$tmp/console"
oc start-build eagleeye-api -n "$ns" --from-dir="$tmp/api"
