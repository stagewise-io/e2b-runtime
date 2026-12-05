#!/usr/bin/env bash
# Verifies that SUBJECT (repository@digest) has SLSA provenance naming SOURCE as
# its source commit and an SPDX SBOM, both signed by the workflow running this
# job in this repository.
set -euo pipefail

workflow="${GITHUB_WORKFLOW_REF%@*}"
attestations() {
  gh attestation verify "oci://$SUBJECT" --bundle-from-oci \
    --repo "$GITHUB_REPOSITORY" \
    --signer-workflow "$workflow" \
    --predicate-type "$1" --format json
}

attestations https://slsa.dev/provenance/v1 |
  jq -e --arg source "$SOURCE" \
    'any(.[]; .verificationResult.statement.predicate.buildDefinition.resolvedDependencies[0].digest.gitCommit == $source)' >/dev/null
attestations https://spdx.dev/Document/v2.3 >/dev/null
