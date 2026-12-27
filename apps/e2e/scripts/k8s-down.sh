#!/usr/bin/env bash
# Deletes the kind cluster scripts/k8s-up.sh created, with all its data.
set -euo pipefail

E2E_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

KUBECONFIG="$E2E_DIR/.k8s/kubeconfig" kind delete cluster --name paca-e2e
rm -rf "$E2E_DIR/.k8s"
