# Optional AWS EKS Terraform Overlay

> **Optional cloud overlay — NOT required for the local `kind` demo.**
> Local bring-up continues to use `make up` and `make demo` with zero cloud credentials or AWS spend.

This directory illustrates how `kube-paas` maps from a 3-node local `kind` cluster to a least-privilege managed AWS EKS cluster using pinned Terraform modules (`terraform >= 1.6`, `hashicorp/aws ~> 5.0`, `terraform-aws-modules/vpc/aws ~> 5.13`, `terraform-aws-modules/eks/aws ~> 20.24`).

## Migration Deltas: Local `kind` to AWS EKS

| Layer | Local `kind` (`kube-paas` default) | AWS EKS Overlay (`terraform/`) |
| :--- | :--- | :--- |
| **CNI & NetworkPolicy** | `kindnet` (renders `NetworkPolicy` objects, does **not** enforce L3/L4 drops) | AWS **VPC CNI** managed addon with `enableNetworkPolicy = "true"` (`before_compute = true`) to enforce operator-reconciled `NetworkPolicy` resources |
| **Tempo Trace Storage** | Single-binary Tempo with `backend: local` (`/var/tempo/traces`, `persistence.enabled: false`, `6h` retention) — or a local PVC in stateful setups | Dedicated encrypted **Amazon S3** bucket (`aws_s3_bucket.tempo_traces`) with public access blocked, versioning enabled, and lifecycle expiration (`var.tempo_retention_days`) |
| **Ingress / Gateway API** | Envoy Gateway `EnvoyProxy` exposed as `NodePort` `30080` (`hack/kind-config.yaml` maps host port `80` → `30080`) | **AWS NLB** provisioned via AWS Load Balancer Controller when `envoyService.type` is switched from `NodePort` to `LoadBalancer` (subnet discovery tags set on VPC subnets) |
| **Workload AWS Identity** | Static/none (no cloud IAM calls locally) | **IRSA** (`enable_irsa = true`) with OIDC-federated role `aws_iam_role.tempo_irsa` scoped strictly to the Tempo bucket (`system:serviceaccount:observability:tempo`); compatible with EKS Pod Identity for additional addons |
| **API & Secrets Hardening** | Localhost kubeconfig, default etcd | Private-only API endpoint by default (`cluster_endpoint_public_access = false`), KMS envelope encryption for Kubernetes `secrets`, control-plane audit logs (`api`, `audit`, `authenticator`) |
| **Node Security** | Docker-in-Docker nodes | Private subnets only, IMDSv2 enforced (`http_tokens = "required"`), encrypted `gp3` root volumes, zero SSH key pairs or `0.0.0.0/0` admin rules |

## Files

- `main.tf` — VPC, EKS cluster (`v1.31` default), managed node group, VPC CNI NetworkPolicy addon, S3 trace bucket, and least-privilege Tempo IRSA role.
- `variables.tf` — Parameterized region, cluster sizing, private/public API controls, tags, and retention window (no hardcoded account IDs or secrets).
- `outputs.tf` — Cluster endpoint, OIDC provider ARN, VPC/subnet IDs, Tempo bucket/role outputs, and `aws eks update-kubeconfig` helper command.

## Post-Apply Platform Deltas (Summary)

After an explicitly approved `terraform apply` against a target AWS account:

1. Install AWS Load Balancer Controller (using IRSA or EKS Pod Identity) and change `gitops/platform/envoy-gateway/gateway.yaml` `envoyService.type` from `NodePort` to `LoadBalancer` with NLB annotations.
2. Update `gitops/platform/otel-tempo/tempo-values-kind.yaml` (in a cloud overlay) to set `storage.trace.backend: s3`, point at `tempo_s3_bucket_name`, and annotate the `tempo` `ServiceAccount` in namespace `observability` with `eks.amazonaws.com/role-arn: <tempo_irsa_role_arn>`.
3. Add explicit EKS Access Entries for operators/CI (`enable_cluster_creator_admin_permissions` defaults to `false`).
4. Replace local `kind` image loads with signed GHCR or ECR pulls verified by Kyverno `ImageValidatingPolicy`.

## Offline Validation

No remote providers or cloud APIs are invoked during offline checks:

```bash
terraform -chdir=terraform fmt -check
```

`terraform init`, `terraform validate`, `terraform plan`, and `terraform apply` require network provider downloads and/or live AWS access and are intentionally **not** run without explicit cloud approval.
