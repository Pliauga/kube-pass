/*
Copyright 2026 Pliauga.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

var reservedEnvPrefixes = []string{
	"OTEL_",
	"LD_",
	"SSL_CERT_",
}

var reservedEnvNames = map[string]struct{}{
	"HTTP_PROXY":  {},
	"HTTPS_PROXY": {},
	"NO_PROXY":    {},
	"http_proxy":  {},
	"https_proxy": {},
	"no_proxy":    {},
	"GODEBUG":     {},
}

func isReservedEnvVar(name string) bool {
	if _, ok := reservedEnvNames[name]; ok {
		return true
	}
	for _, prefix := range reservedEnvPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

const minMetricsInterval = 15 * time.Second

const (
	// DefaultOTelEndpoint is the cluster-local OpenTelemetry Collector gRPC endpoint.
	DefaultOTelEndpoint = "http://otel-collector.observability.svc:4317"
	// DefaultMetricsPath is the default Prometheus scrape path.
	DefaultMetricsPath = "/metrics"
	// DefaultMetricsPortName is the default named Service port scraped by Prometheus.
	DefaultMetricsPortName = "http"
	// DefaultMetricsInterval is the default ServiceMonitor scrape interval.
	DefaultMetricsInterval = "30s"
	// DefaultReadinessPath is the default HTTP readiness probe path.
	DefaultReadinessPath = "/readyz"
	// DefaultLivenessPath is the default HTTP liveness probe path.
	DefaultLivenessPath = "/healthz"
	// DefaultCostTier is the default allocation tier label.
	DefaultCostTier = "standard"
)

// EffectiveAppSpec holds resolved, immutable defaults computed from AppSpec
// without mutating the user's stored Custom Resource (ADR-0009).
type EffectiveAppSpec struct {
	Image                  string
	Port                   int32
	Owner                  string
	Replicas               *int32
	Env                    []corev1.EnvVar
	Resources              corev1.ResourceRequirements
	Autoscaling            *platformv1alpha1.AutoscalingSpec
	Expose                 *platformv1alpha1.ExposeSpec
	TracingEnabled         bool
	TracingEndpoint        string
	MetricsEnabled         bool
	MetricsPath            string
	MetricsPortName        string
	MetricsInterval        string
	ReadinessPath          string
	LivenessPath           string
	ServiceAccountName     string
	CostTier               string
	EffectiveMinReplicaNum int32
}

// ValidationError marks a deterministic user-spec error that should not be retried with backoff.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// ApplyDefaults resolves platform defaults from spec into a pure EffectiveAppSpec.
func ApplyDefaults(spec platformv1alpha1.AppSpec) EffectiveAppSpec {
	eff := EffectiveAppSpec{
		Image:              spec.Image,
		Port:               spec.Port,
		Owner:              spec.Owner,
		Env:                append([]corev1.EnvVar(nil), spec.Env...),
		Resources:          *spec.Resources.DeepCopy(),
		TracingEnabled:     true,
		TracingEndpoint:    DefaultOTelEndpoint,
		MetricsEnabled:     true,
		MetricsPath:        DefaultMetricsPath,
		MetricsPortName:    DefaultMetricsPortName,
		MetricsInterval:    DefaultMetricsInterval,
		ReadinessPath:      DefaultReadinessPath,
		LivenessPath:       DefaultLivenessPath,
		ServiceAccountName: spec.ServiceAccountName,
		CostTier:           spec.CostTier,
	}

	if eff.CostTier == "" {
		eff.CostTier = DefaultCostTier
	}

	// Default requests/limits satisfy Kyverno require-resources on every App.
	if eff.Resources.Requests == nil {
		eff.Resources.Requests = corev1.ResourceList{}
	}
	if eff.Resources.Limits == nil {
		eff.Resources.Limits = corev1.ResourceList{}
	}
	if _, ok := eff.Resources.Requests[corev1.ResourceCPU]; !ok {
		eff.Resources.Requests[corev1.ResourceCPU] = resource.MustParse("100m")
	}
	if _, ok := eff.Resources.Requests[corev1.ResourceMemory]; !ok {
		eff.Resources.Requests[corev1.ResourceMemory] = resource.MustParse("128Mi")
	}
	if _, ok := eff.Resources.Limits[corev1.ResourceCPU]; !ok {
		eff.Resources.Limits[corev1.ResourceCPU] = resource.MustParse("500m")
	}
	if _, ok := eff.Resources.Limits[corev1.ResourceMemory]; !ok {
		eff.Resources.Limits[corev1.ResourceMemory] = resource.MustParse("256Mi")
	}

	if spec.Autoscaling != nil {
		as := spec.Autoscaling.DeepCopy()
		if as.TargetCPUUtilization == nil {
			target := int32(70)
			as.TargetCPUUtilization = &target
		}
		eff.Autoscaling = as
		eff.EffectiveMinReplicaNum = as.MinReplicas
	} else {
		replicas := int32(1)
		if spec.Replicas != nil {
			replicas = *spec.Replicas
		}
		eff.Replicas = &replicas
		eff.EffectiveMinReplicaNum = replicas
	}

	if spec.Expose != nil {
		ex := spec.Expose.DeepCopy()
		if ex.Path == "" {
			ex.Path = "/"
		}
		eff.Expose = ex
	}

	if spec.Tracing != nil {
		if spec.Tracing.Enabled != nil {
			eff.TracingEnabled = *spec.Tracing.Enabled
		}
		if spec.Tracing.Endpoint != "" {
			eff.TracingEndpoint = spec.Tracing.Endpoint
		}
	}

	if spec.Metrics != nil {
		if spec.Metrics.Enabled != nil {
			eff.MetricsEnabled = *spec.Metrics.Enabled
		}
		if spec.Metrics.Path != "" {
			eff.MetricsPath = spec.Metrics.Path
		}
		if spec.Metrics.PortName != "" {
			eff.MetricsPortName = spec.Metrics.PortName
		}
		if spec.Metrics.Interval != "" {
			eff.MetricsInterval = spec.Metrics.Interval
		}
	}

	if spec.Probes != nil {
		if spec.Probes.ReadinessPath != "" {
			eff.ReadinessPath = spec.Probes.ReadinessPath
		}
		if spec.Probes.LivenessPath != "" {
			eff.LivenessPath = spec.Probes.LivenessPath
		}
	}

	return eff
}

// ValidateSpec checks invariants that are awkward to express in CRD CEL rules
// (and catches mutual-exclusivity even if a caller bypasses admission CEL).
func ValidateSpec(spec platformv1alpha1.AppSpec, eff EffectiveAppSpec) error {
	if spec.Replicas != nil && spec.Autoscaling != nil {
		return &ValidationError{Message: "replicas and autoscaling are mutually exclusive"}
	}
	return ValidateEffectiveSpec(eff)
}

// ValidateEffectiveSpec checks resolved-spec invariants.
func ValidateEffectiveSpec(eff EffectiveAppSpec) error {
	if eff.Replicas != nil && eff.Autoscaling != nil {
		return &ValidationError{Message: "replicas and autoscaling are mutually exclusive"}
	}

	seen := make(map[string]struct{}, len(eff.Env))
	for _, envVar := range eff.Env {
		name := strings.TrimSpace(envVar.Name)
		if name == "" {
			return &ValidationError{Message: "env var name must not be empty"}
		}
		if _, dup := seen[name]; dup {
			return &ValidationError{Message: fmt.Sprintf("duplicate env var name %q", name)}
		}
		if isReservedEnvVar(name) {
			return &ValidationError{Message: fmt.Sprintf("env var name %q is reserved by the platform", name)}
		}
		seen[name] = struct{}{}
	}

	if eff.MetricsInterval != "" {
		interval, err := time.ParseDuration(eff.MetricsInterval)
		if err != nil {
			return &ValidationError{Message: fmt.Sprintf("invalid metrics.interval %q: %v", eff.MetricsInterval, err)}
		}
		if interval < minMetricsInterval {
			return &ValidationError{Message: fmt.Sprintf("metrics.interval (%s) must be at least 15s", eff.MetricsInterval)}
		}
	}

	for name, qty := range eff.Resources.Requests {
		if qty.Sign() < 0 {
			return &ValidationError{Message: fmt.Sprintf("resources.requests.%s (%s) must not be negative", name, qty.String())}
		}
	}
	for name, qty := range eff.Resources.Limits {
		if qty.Sign() < 0 {
			return &ValidationError{Message: fmt.Sprintf("resources.limits.%s (%s) must not be negative", name, qty.String())}
		}
	}

	if reqCPU, hasReq := eff.Resources.Requests[corev1.ResourceCPU]; hasReq {
		if limCPU, hasLim := eff.Resources.Limits[corev1.ResourceCPU]; hasLim && reqCPU.Cmp(limCPU) > 0 {
			return &ValidationError{Message: fmt.Sprintf("resources.requests.cpu (%s) exceeds limits.cpu (%s)", reqCPU.String(), limCPU.String())}
		}
	}
	if reqMem, hasReq := eff.Resources.Requests[corev1.ResourceMemory]; hasReq {
		if limMem, hasLim := eff.Resources.Limits[corev1.ResourceMemory]; hasLim && reqMem.Cmp(limMem) > 0 {
			return &ValidationError{Message: fmt.Sprintf("resources.requests.memory (%s) exceeds limits.memory (%s)", reqMem.String(), limMem.String())}
		}
	}

	return nil
}
