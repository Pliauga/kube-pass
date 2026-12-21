# Optional Admission Webhooks (ADR-0009)

By default, `kube-paas` validates and defaults `App` custom resources **without** admission webhooks:

- **Validation:** OpenAPI schema constraints plus Kubernetes CEL `XValidation` rules in the `App` CRD (`platform.pliauga.dev/v1alpha1`), enforced synchronously by `kube-apiserver`.
- **Defaulting:** Pure in-controller `ApplyDefaults(spec)` inside `AppReconciler` without mutating the user's stored `App.spec`.
- **Why no webhooks by default:** Avoids requiring `cert-manager`, eliminates webhook bootstrap deadlocks during `kind` bring-up, and saves ~150–250 MB of cluster RAM.

## Enabling Webhooks Later

Enable a mutating/validating webhook overlay in this directory only if cross-object admission checks (such as globally unique `spec.expose.host` across namespaces) or external registry checks become required:

1. Scaffold webhooks with Kubebuilder (`kubebuilder create webhook --group platform --version v1alpha1 --kind App --defaulting --programmatic-validation`).
2. Add TLS certificate management (e.g., `cert-manager` `Issuer` + `Certificate`) and configure `MutatingWebhookConfiguration` / `ValidatingWebhookConfiguration` with `cert-manager.io/inject-ca-from`.
3. Pass `--webhook-port=9443` and `--webhook-cert-path` to the operator manager container and expose port `9443` on its Service.
4. Keep the CRD CEL rules enabled as defense-in-depth alongside the webhook.
