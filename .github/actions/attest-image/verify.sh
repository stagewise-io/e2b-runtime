#!/usr/bin/env bash
# Verifies that SUBJECT (repository@digest) has SLSA provenance and SPDX SBOM
# attestations signed by the workflow running this job in this repository.
set -euo pipefail

workflow="${GITHUB_WORKFLOW_REF%@*}"
for predicate in https://slsa.dev/provenance/v1 https://spdx.dev/Document/v2.3; do
  gh attestation verify "oci://$SUBJECT" --bundle-from-oci \
    --repo "$GITHUB_REPOSITORY" \
    --signer-workflow "$workflow" \
    --predicate-type "$predicate" >/dev/null
done
