#!/bin/sh
# Copyright The Luna Authors
# SPDX-License-Identifier: Apache-2.0

# Scan a container image for known vulnerabilities with Grype. Covers the OS
# packages as well as the Go binaries.
#
# Usage: hack/scan-image.sh IMAGE [SARIF_FILE]
#
# Reports vulnerabilities that have a fix, and prints how many don't. Exits
# with 10 if a fixable one is high or critical, and with another non-zero code
# if the scan failed or can't be trusted because the image's OS wasn't
# recognized.
#
# IMAGE is anything Grype accepts; prefix it with "registry:" to scan the
# published image rather than a local one. Needs grype and jq.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
  echo "usage: $0 IMAGE [SARIF_FILE]" >&2
  exit 2
fi
image=$1
sarif=${2:-}
GRYPE=${GRYPE:-grype}

# The OS of the final stage in Dockerfile.common. A scanner that mistakes it
# for another distribution checks the packages against the wrong data and can
# report a clean image, so a mismatch is an error.
EXPECTED_DISTRO=${EXPECTED_DISTRO:-ubuntu}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

set -- "$image" --platform linux/amd64 --only-fixed -o table -o "json=$tmp/scan.json"
if [ -n "$sarif" ]; then
  set -- "$@" -o "sarif=$sarif"
fi

echo "Scanning $image"
"$GRYPE" "$@"

distro=$(jq -r '.distro.name // "unknown"' "$tmp/scan.json")
version=$(jq -r '.distro.version // "unknown"' "$tmp/scan.json")
if [ "$distro" != "$EXPECTED_DISTRO" ]; then
  echo "error: $image was scanned as '$distro $version', expected '$EXPECTED_DISTRO'; its OS package results can't be trusted" >&2
  exit 1
fi

blocking=$(jq '[.matches[] | select(.vulnerability.severity == "High" or .vulnerability.severity == "Critical")] | length' "$tmp/scan.json")
echo "OS: $distro $version"
jq -r '"Fixable: \(.matches | length), no fix yet: \(.ignoredMatches // [] | length)"' "$tmp/scan.json"
if [ "$blocking" -gt 0 ]; then
  echo "error: $image has $blocking fixable high or critical vulnerabilities" >&2
  exit 10
fi
