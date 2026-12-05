#!/usr/bin/env bash
# Verifies that SUBJECT (repository@digest) has an SPDX SBOM and SLSA provenance
# signed by this repository's workflow, and that the provenance ties the image to
# SOURCE: either it names SOURCE, or a signed pinned-source statement names SOURCE
# and the workflow commit that the provenance names.
set -euo pipefail

workflow="${GITHUB_WORKFLOW_REF%@*}"
attestations() {
  gh attestation verify "oci://$SUBJECT" --bundle-from-oci \
    --repo "$GITHUB_REPOSITORY" \
    --signer-workflow "$workflow" \
    --predicate-type "$1" --format json
}

attestations https://spdx.dev/Document/v2.3 >/dev/null
built_from="$(attestations https://slsa.dev/provenance/v1 |
  jq -c '[.[].verificationResult.statement.predicate.buildDefinition.resolvedDependencies[0].digest.gitCommit]')"
jq -e --arg source "$SOURCE" 'index($source) != null' <<<"$built_from" >/dev/null && exit 0

pinned="$(attestations https://klex.bot/attestations/pinned-source/v1)"
jq -e --arg source "$SOURCE" --argjson built "$built_from" \
  'any(.[].verificationResult.statement.predicate; .gitCommit == $source and (.workflowCommit as $w | $built | index($w) != null))' \
  <<<"$pinned" >/dev/null
