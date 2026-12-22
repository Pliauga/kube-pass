# Day-2 Operations Runbook

Quick operational commands for the local `kind` platform (`kube-paas`).

## Bring-Up & Verification

```bash
make up          # Create 3-node kind cluster, build/load local images, install Envoy Gateway + Argo CD + operator + dev App
make demo        # Wait for App/hello Ready=True and assert HTTP 200 on http://hello.local:80/
make verify      # Verification suite (unit, envtest >= 80%, schema, policies, alerts, lint)
make test-e2e    # Live kind e2e test (TestAppE2E)
make down        # Delete the kind cluster
```

## Accessing Platform UIs (Port-Forward)

| Service | Command | Local URL |
| :--- | :--- | :--- |
| **Argo CD** | `kubectl port-forward svc/argocd-server -n argocd 8080:80` | `http://localhost:8080` |
| **Grafana** | `kubectl port-forward svc/kube-prometheus-stack-grafana -n monitoring 3000:80` | `http://localhost:3000` |
| **Prometheus** | `kubectl port-forward svc/kube-prometheus-stack-prometheus -n monitoring 9090:9090` | `http://localhost:9090` |
| **Tempo API** | `kubectl port-forward svc/tempo -n observability 3200:3200` | `http://localhost:3200/ready` |

Retrieve generated local UI passwords (never hardcode them):

```bash
# Argo CD admin password
kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d; echo

# Grafana admin password
kubectl -n monitoring get secret kube-prometheus-stack-grafana -o jsonpath='{.data.admin-password}' | base64 -d; echo
```

## Common Troubleshooting

### Check Operator Health & Reconcile Logs
```bash
kubectl get app -A
kubectl get pods -n operator-system
kubectl logs -n operator-system deploy/operator-controller-manager --tail=50
```

### Verify Drift Reversion
```bash
kubectl scale deployment/hello -n dev --replicas=3
sleep 5
kubectl get deployment/hello -n dev -o jsonpath='{.spec.replicas}{"\n"}'  # reverts to 1
```

### Check Kyverno Policy Violations
```bash
kubectl get validatingpolicy,imagevalidatingpolicy
kubectl get policyreport -A
./hack/scripts/verify_policy_demos.sh
```

### Verify End-to-End Trace in Tempo
```bash
./hack/scripts/check_trace_e2e.sh
```

### Laptop Memory Check
Measured full-stack 3-node steady-state footprint: **~5.36 GiB** with Cilium, Kyverno, and observability (**~5.60 GiB** with optional webhook and Argo Rollouts) inside a `7.75 GiB` Docker VM.
```bash
docker stats --no-stream --format 'table {{.Name}}\t{{.MemUsage}}\t{{.MemPerc}}'
```
If approaching Docker Desktop's memory limit, run `make down` to reclaim RAM or disable unused stacks (`helm uninstall kube-prometheus-stack -n monitoring`).
