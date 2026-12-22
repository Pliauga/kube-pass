#!/usr/bin/env bash
set -euo pipefail

CLUSTER_NAME="${CLUSTER_NAME:-kube-paas}"
REGISTRY="${REGISTRY:-ghcr.io/pliauga}"
CNI="${CNI:-kindnet}"
CILIUM_VERSION="${CILIUM_VERSION:-1.20.6}"
WEBHOOKS="${WEBHOOKS:-false}"
CERT_MANAGER_VERSION="${CERT_MANAGER_VERSION:-v1.22.0}"
ROLLOUTS="${ROLLOUTS:-false}"
ROLLOUTS_GW_API="${ROLLOUTS_GW_API:-false}"
ARGO_ROLLOUTS_VERSION="${ARGO_ROLLOUTS_VERSION:-2.44.2}"
GITOPS_REPO_URL="${GITOPS_REPO_URL:-}"
ENVOY_GATEWAY_VERSION="${ENVOY_GATEWAY_VERSION:-1.10.1}"
ARGOCD_VERSION="${ARGOCD_VERSION:-10.20.12}"

if ! kind get clusters | grep -qx "${CLUSTER_NAME}"; then
  if [ "${CNI}" = "cilium" ]; then
    echo "Creating kind cluster ${CLUSTER_NAME} (CNI=cilium)..."
    kind create cluster --name "${CLUSTER_NAME}" --config hack/kind-config-cilium.yaml
    echo "Installing Cilium ${CILIUM_VERSION}..."
    helm repo add cilium https://helm.cilium.io/ >/dev/null 2>&1 || true
    helm repo update cilium >/dev/null
    helm upgrade --install cilium cilium/cilium \
      --version "${CILIUM_VERSION}" \
      --namespace kube-system \
      -f gitops/platform/cilium/values-kind.yaml \
      --wait --timeout 5m
    kubectl wait --for=condition=Ready nodes --all --timeout=180s
  else
    echo "Creating kind cluster ${CLUSTER_NAME} (CNI=kindnet)..."
    kind create cluster --name "${CLUSTER_NAME}" --config hack/kind-config.yaml
  fi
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

if [ "${WEBHOOKS}" = "true" ]; then
  echo "Installing cert-manager ${CERT_MANAGER_VERSION}..."
  helm repo add jetstack https://charts.jetstack.io >/dev/null 2>&1 || true
  helm repo update jetstack >/dev/null
  helm upgrade --install cert-manager jetstack/cert-manager \
    --version "${CERT_MANAGER_VERSION}" \
    --namespace cert-manager \
    --create-namespace \
    -f gitops/platform/cert-manager/values-kind.yaml \
    --wait --timeout 5m
fi

if [ "${ROLLOUTS}" = "true" ]; then
  echo "Installing Argo Rollouts ${ARGO_ROLLOUTS_VERSION}..."
  helm repo add argo https://argoproj.github.io/argo-helm >/dev/null 2>&1 || true
  helm repo update argo >/dev/null
  ROLLOUTS_VALUES=(-f gitops/platform/argo-rollouts/values-kind.yaml)
  if [ "${ROLLOUTS_GW_API}" = "true" ]; then
    echo "Enabling opt-in Gateway API traffic-router plugin..."
    ROLLOUTS_VALUES+=(-f gitops/platform/argo-rollouts/values-gatewayapi-kind.yaml)
  fi
  helm upgrade --install argo-rollouts argo/argo-rollouts \
    --version "${ARGO_ROLLOUTS_VERSION}" \
    --namespace argo-rollouts \
    --create-namespace \
    "${ROLLOUTS_VALUES[@]}" \
    --wait --timeout 5m
fi

echo "Deploying kube-paas operator..."
if [ "${WEBHOOKS}" = "true" ]; then
  kustomize build gitops/platform/operator-webhook | kubectl apply --server-side -f -
  kubectl wait --for=condition=Established crd/apps.platform.pliauga.dev --timeout=120s
  kubectl wait --for=condition=Ready certificate/kube-paas-webhook-serving-cert -n operator-system --timeout=120s
else
  kustomize build gitops/platform/operator | kubectl apply --server-side -f -
  kubectl wait --for=condition=Established crd/apps.platform.pliauga.dev --timeout=120s
fi
kubectl rollout status deployment/operator-controller-manager -n operator-system --timeout=180s

echo "Applying Argo CD AppProject and root App-of-Apps..."
kubectl apply -f gitops/bootstrap/project.yaml
if [ -n "${GITOPS_REPO_URL}" ]; then
  sed "s|repoURL: .*|repoURL: ${GITOPS_REPO_URL}|g" gitops/bootstrap/root-app.yaml | kubectl apply -f -
else
  kubectl apply -f gitops/bootstrap/root-app.yaml
fi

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
