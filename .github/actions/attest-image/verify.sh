#!/usr/bin/env bash
# Verifies that SUBJECT (repository@digest) has an SPDX SBOM and SLSA provenance
# naming this workflow commit, signed by the workflow running this job in this
# repository. When SOURCE differs from the workflow commit, it also requires a
# signed pinned-source statement linking SOURCE to this workflow commit.
set -euo pipefail

workflow="${GITHUB_WORKFLOW_REF%@*}"
attestations() {
  gh attestation verify "oci://$SUBJECT" --bundle-from-oci \
    --repo "$GITHUB_REPOSITORY" \
    --signer-workflow "$workflow" \
    --predicate-type "$1" --format json
}

attestations https://slsa.dev/provenance/v1 |
  jq -e --arg commit "$GITHUB_SHA" \
    'any(.[]; .verificationResult.statement.predicate.buildDefinition.resolvedDependencies[0].digest.gitCommit == $commit)' >/dev/null
attestations https://spdx.dev/Document/v2.3 >/dev/null
if [[ "$SOURCE" != "$GITHUB_SHA" ]]; then
  attestations https://klex.bot/attestations/pinned-source/v1 |
    jq -e --arg source "$SOURCE" --arg commit "$GITHUB_SHA" \
      'any(.[]; .verificationResult.statement.predicate | .gitCommit == $source and .workflowCommit == $commit)' >/dev/null
fi
