#!/usr/bin/env bash
# Builds the images from this checkout, creates a throwaway kind cluster and
# installs deploy/helm/paca into it. Safe to run again to pick up changes.
#
#   SKIP_BUILD=1  reuse the images already tagged :k8s-e2e
#
# Needs docker, kind, kubectl and helm. The cluster gets its own kubeconfig
# (apps/e2e/.k8s/kubeconfig), so your ~/.kube/config is never touched.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
K8S_DIR="$ROOT_DIR/apps/e2e/k8s"
CHART_DIR="$ROOT_DIR/deploy/helm/paca"
CLUSTER=paca-e2e
NAMESPACE=paca
TAG=k8s-e2e
export KUBECONFIG="$ROOT_DIR/apps/e2e/.k8s/kubeconfig"

for tool in docker kind kubectl helm; do
  command -v "$tool" >/dev/null || { echo "Missing required tool: $tool" >&2; exit 1; }
done

declare -A CONTEXTS=(
  [paca-api]="$ROOT_DIR/services/api"
  [paca-web]="$ROOT_DIR/apps/web"
  [paca-realtime]="$ROOT_DIR/services/realtime"
  [paca-agent-runner]="$ROOT_DIR/services/agent-runner"
  [paca-mcp]="$ROOT_DIR/apps/mcp"
  [paca-agent-server-stub]="$K8S_DIR/agent-server-stub"
)

if [[ -z "${SKIP_BUILD:-}" ]]; then
  for image in "${!CONTEXTS[@]}"; do
    echo "==> Building $image:$TAG"
    docker build -t "$image:$TAG" "${CONTEXTS[$image]}"
  done
fi

mkdir -p "$(dirname "$KUBECONFIG")"
if kind get clusters | grep -qx "$CLUSTER"; then
  kind export kubeconfig --name "$CLUSTER"
else
  echo "==> Creating kind cluster $CLUSTER"
  kind create cluster --name "$CLUSTER" --config "$K8S_DIR/kind.yaml" --wait 2m
fi

echo "==> Loading images into the cluster"
for image in "${!CONTEXTS[@]}"; do
  kind load docker-image --name "$CLUSTER" "$image:$TAG"
done

if ! compgen -G "$CHART_DIR/charts/rustfs-*.tgz" >/dev/null; then
  helm dependency update "$CHART_DIR"
fi

upgrade=
helm status paca -n "$NAMESPACE" >/dev/null 2>&1 && upgrade=1

echo "==> Installing the chart"
helm upgrade --install paca "$CHART_DIR" \
  --namespace "$NAMESPACE" --create-namespace \
  --values "$K8S_DIR/values.yaml"

kubectl -n "$NAMESPACE" apply -f "$K8S_DIR/mock-oidc.yaml"

# The chart does not set a NodePort; pin the one kind.yaml publishes.
kubectl -n "$NAMESPACE" patch service paca-gateway --type strategic \
  --patch '{"spec":{"ports":[{"port":80,"nodePort":30080}]}}'

# The image tags never change, so a re-run has to restart to use new builds.
if [[ -n "$upgrade" ]]; then
  kubectl -n "$NAMESPACE" rollout restart deployment
fi

echo "==> Waiting for the workloads"
for workload in $(kubectl -n "$NAMESPACE" get deployment,statefulset -o name); do
  kubectl -n "$NAMESPACE" rollout status "$workload" --timeout 10m
done

echo "==> Stack is up. Base URL: http://localhost:8088"
