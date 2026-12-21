#!/usr/bin/env bash
set -euo pipefail

CLUSTER_NAME="${CLUSTER_NAME:-kube-paas}"
REGISTRY="${REGISTRY:-ghcr.io/pliauga}"
ENVOY_GATEWAY_VERSION="${ENVOY_GATEWAY_VERSION:-1.10.1}"
ARGOCD_VERSION="${ARGOCD_VERSION:-10.20.12}"

if ! kind get clusters | grep -qx "${CLUSTER_NAME}"; then
  echo "Creating kind cluster ${CLUSTER_NAME}..."
  kind create cluster --name "${CLUSTER_NAME}" --config hack/kind-config.yaml
else
  echo "kind cluster ${CLUSTER_NAME} already exists."
fi

echo "Building local e2e images..."
docker build -t "${REGISTRY}/sample-app:e2e" sample-app
docker build -t "${REGISTRY}/kube-paas-operator:e2e" operator

echo "Loading images into kind cluster ${CLUSTER_NAME}..."
kind load docker-image --name "${CLUSTER_NAME}" \
  "${REGISTRY}/sample-app:e2e" \
  "${REGISTRY}/kube-paas-operator:e2e"

echo "Installing Envoy Gateway ${ENVOY_GATEWAY_VERSION}..."
helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm \
  --version "${ENVOY_GATEWAY_VERSION}" \
  --namespace envoy-gateway-system \
  --create-namespace \
  -f gitops/platform/envoy-gateway/values-kind.yaml \
  --wait

echo "Applying EnvoyProxy, GatewayClass, and platform Gateway..."
kubectl apply -f gitops/platform/envoy-gateway/gateway.yaml

echo "Installing Argo CD ${ARGOCD_VERSION}..."
helm upgrade --install argocd oci://ghcr.io/argoproj/argo-helm/argo-cd \
  --version "${ARGOCD_VERSION}" \
  --namespace argocd \
  --create-namespace \
  -f gitops/platform/argocd/values-kind.yaml \
  --wait

echo "Deploying kube-paas operator..."
kustomize build gitops/platform/operator | kubectl apply --server-side -f -
kubectl wait --for=condition=Established crd/apps.platform.pliauga.dev --timeout=120s
kubectl rollout status deployment/operator-controller-manager -n operator-system --timeout=180s

echo "Applying Argo CD AppProject and root App-of-Apps..."
kubectl apply -f gitops/bootstrap/project.yaml
kubectl apply -f gitops/bootstrap/root-app.yaml

echo "Ensuring dev and prod namespaces exist..."
kubectl create namespace dev --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace prod --dry-run=client -o yaml | kubectl apply -f -

echo "Labeling dev and prod namespaces for Pod Security Admission (restricted) and Gateway exposure..."
kubectl label namespace dev prod \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted \
  platform.pliauga.dev/expose-enabled=true \
  --overwrite

echo "Applying dev App overlay locally..."
kustomize build gitops/apps/overlays/dev | kubectl apply -f -

echo "Bootstrap complete. Run 'make demo' to verify the sample app."
