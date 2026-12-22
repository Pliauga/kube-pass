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
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	testAppName        = "hello"
	testNamespace      = "dev"
	testImage          = "ghcr.io/pliauga/sample-app:0.1.0"
	testOwner          = "platform-team"
	testHost           = "hello.local"
	testEnvFoo         = "FOO"
	testEnvLogLevel    = "LOG_LEVEL"
	testInterval15s    = "15s"
	testVersionUnknown = "unknown"
	testResultPass     = "pass"
	testResultFail     = "fail"
)

func baseApp() *platformv1alpha1.App {
	return &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Name:       testAppName,
			Namespace:  testNamespace,
			Generation: 2,
		},
		Spec: platformv1alpha1.AppSpec{
			Image: testImage,
			Port:  8080,
			Owner: testOwner,
		},
	}
}

func TestApplyDefaultsAndValidation(t *testing.T) {
	app := baseApp()
	eff := ApplyDefaults(app.Spec)

	if eff.Replicas == nil || *eff.Replicas != 1 {
		t.Fatalf("expected default replicas=1, got %v", eff.Replicas)
	}
	if !eff.TracingEnabled || eff.TracingEndpoint != DefaultOTelEndpoint {
		t.Fatalf("unexpected tracing defaults: enabled=%v endpoint=%q", eff.TracingEnabled, eff.TracingEndpoint)
	}
	if !eff.MetricsEnabled || eff.MetricsPath != DefaultMetricsPath || eff.MetricsInterval != DefaultMetricsInterval {
		t.Fatalf("unexpected metrics defaults: %+v", eff)
	}
	if eff.CostTier != DefaultCostTier {
		t.Fatalf("expected costTier=%q, got %q", DefaultCostTier, eff.CostTier)
	}
	if got := eff.Resources.Requests[corev1.ResourceCPU]; got.String() != "100m" {
		t.Fatalf("expected default cpu request 100m, got %s", got.String())
	}
	if got := eff.Resources.Limits[corev1.ResourceMemory]; got.String() != "256Mi" {
		t.Fatalf("expected default memory limit 256Mi, got %s", got.String())
	}
	if err := ValidateEffectiveSpec(eff); err != nil {
		t.Fatalf("expected valid defaults, got %v", err)
	}

	// Duplicate env var must return ValidationError.
	dup := app.Spec
	dup.Env = []corev1.EnvVar{{Name: testEnvFoo, Value: "1"}, {Name: testEnvFoo, Value: "2"}}
	if err := ValidateEffectiveSpec(ApplyDefaults(dup)); err == nil {
		t.Fatal("expected ValidationError for duplicate env var")
	}

	// Empty env name must return ValidationError.
	empty := app.Spec
	empty.Env = []corev1.EnvVar{{Name: "  ", Value: "1"}}
	if err := ValidateEffectiveSpec(ApplyDefaults(empty)); err == nil {
		t.Fatal("expected ValidationError for empty env var name")
	}

	// Request > limit must return ValidationError.
	badRes := app.Spec
	badRes.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")},
	}
	if err := ValidateEffectiveSpec(ApplyDefaults(badRes)); err == nil {
		t.Fatal("expected ValidationError when cpu request exceeds limit")
	}

	badMem := app.Spec
	badMem.Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
	}
	if err := ValidateEffectiveSpec(ApplyDefaults(badMem)); err == nil {
		t.Fatal("expected ValidationError when memory request exceeds limit")
	}

	// Replicas + autoscaling rejected.
	r := int32(2)
	both := app.Spec
	both.Replicas = &r
	both.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 5}
	if err := ValidateSpec(both, ApplyDefaults(both)); err == nil {
		t.Fatal("expected ValidationError when replicas and autoscaling are both set")
	}

	// Normal env vars remain allowed.
	normalEnv := app.Spec
	normalEnv.Env = []corev1.EnvVar{
		{Name: testEnvLogLevel, Value: "info"},
		{Name: "APP_NAME", Value: "hello"},
		{Name: testEnvFoo, Value: "bar"},
	}
	if err := ValidateEffectiveSpec(ApplyDefaults(normalEnv)); err != nil {
		t.Fatalf("expected normal env vars to be allowed, got %v", err)
	}

	// Reserved env vars rejected (OPR-01).
	for _, reserved := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_SERVICE_NAME",
		"LD_PRELOAD",
		"LD_LIBRARY_PATH",
		"HTTP_PROXY",
		"HTTPS_PROXY",
		"NO_PROXY",
		"http_proxy",
		"https_proxy",
		"no_proxy",
		"SSL_CERT_FILE",
		"SSL_CERT_DIR",
		"GODEBUG",
	} {
		badEnv := app.Spec
		badEnv.Env = []corev1.EnvVar{{Name: reserved, Value: "override"}}
		err := ValidateEffectiveSpec(ApplyDefaults(badEnv))
		if _, ok := errors.AsType[*ValidationError](err); !ok {
			t.Fatalf("expected ValidationError for reserved env var %q, got %v", reserved, err)
		}
	}

	// Negative resource quantities rejected (OPR-05).
	for _, tc := range []struct {
		name string
		res  corev1.ResourceRequirements
	}{
		{
			name: "negative cpu request",
			res:  corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("-100m")}},
		},
		{
			name: "negative memory request",
			res:  corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("-64Mi")}},
		},
		{
			name: "negative cpu limit",
			res:  corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("-500m")}},
		},
		{
			name: "negative memory limit",
			res:  corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("-256Mi")}},
		},
		{
			name: "negative ephemeral-storage request",
			res:  corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceEphemeralStorage: resource.MustParse("-1Gi")}},
		},
	} {
		negRes := app.Spec
		negRes.Resources = tc.res
		err := ValidateEffectiveSpec(ApplyDefaults(negRes))
		if _, ok := errors.AsType[*ValidationError](err); !ok {
			t.Fatalf("expected ValidationError for %s, got %v", tc.name, err)
		}
	}

	// metrics.interval < 15s or invalid rejected; >= 15s allowed (OPR-05).
	for _, badInterval := range []string{"0s", "5s", "14s", "not-a-duration"} {
		badMetrics := app.Spec
		badMetrics.Metrics = &platformv1alpha1.MetricsSpec{Interval: badInterval}
		err := ValidateEffectiveSpec(ApplyDefaults(badMetrics))
		if _, ok := errors.AsType[*ValidationError](err); !ok {
			t.Fatalf("expected ValidationError for metrics.interval=%q, got %v", badInterval, err)
		}
	}
	for _, goodInterval := range []string{testInterval15s, "30s", "1m", "1h"} {
		goodMetrics := app.Spec
		goodMetrics.Metrics = &platformv1alpha1.MetricsSpec{Interval: goodInterval}
		if err := ValidateEffectiveSpec(ApplyDefaults(goodMetrics)); err != nil {
			t.Fatalf("expected valid metrics.interval=%q, got %v", goodInterval, err)
		}
	}
}

func TestApplyDefaultsOverrides(t *testing.T) {
	disabled := false
	spec := baseApp().Spec
	spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 6}
	spec.Expose = &platformv1alpha1.ExposeSpec{Host: testHost}
	spec.Tracing = &platformv1alpha1.TracingSpec{Enabled: &disabled, Endpoint: "http://custom:4317"}
	spec.Metrics = &platformv1alpha1.MetricsSpec{Enabled: &disabled, Path: "/prom", PortName: "metrics", Interval: testInterval15s}
	spec.Probes = &platformv1alpha1.ProbesSpec{ReadinessPath: "/ready", LivenessPath: "/live"}
	spec.CostTier = "burst"

	eff := ApplyDefaults(spec)
	if eff.Replicas != nil {
		t.Fatalf("expected nil fixed replicas when autoscaling is set, got %v", *eff.Replicas)
	}
	if eff.Autoscaling == nil || eff.Autoscaling.TargetCPUUtilization == nil || *eff.Autoscaling.TargetCPUUtilization != 70 {
		t.Fatalf("expected default targetCPUUtilization=70, got %+v", eff.Autoscaling)
	}
	if eff.EffectiveMinReplicaNum != 2 {
		t.Fatalf("expected EffectiveMinReplicaNum=2, got %d", eff.EffectiveMinReplicaNum)
	}
	if eff.Expose == nil || eff.Expose.Path != "/" {
		t.Fatalf("expected default expose path='/', got %+v", eff.Expose)
	}
	if eff.TracingEnabled || eff.TracingEndpoint != "http://custom:4317" {
		t.Fatalf("unexpected tracing override: %+v", eff)
	}
	if eff.MetricsEnabled || eff.MetricsPath != "/prom" || eff.MetricsPortName != "metrics" || eff.MetricsInterval != testInterval15s {
		t.Fatalf("unexpected metrics override: %+v", eff)
	}
	if eff.ReadinessPath != "/ready" || eff.LivenessPath != "/live" {
		t.Fatalf("unexpected probes override: %s / %s", eff.ReadinessPath, eff.LivenessPath)
	}
}

func TestBuildDeploymentHardeningAndAutoscaling(t *testing.T) {
	app := baseApp()
	eff := ApplyDefaults(app.Spec)
	dep := BuildDeployment(app, eff)

	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Fatalf("expected replicas=1, got %v", dep.Spec.Replicas)
	}
	podSC := dep.Spec.Template.Spec.SecurityContext
	if podSC == nil || podSC.RunAsNonRoot == nil || !*podSC.RunAsNonRoot || podSC.SeccompProfile == nil || podSC.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Fatalf("unexpected pod securityContext: %+v", podSC)
	}
	if dep.Spec.Template.Spec.AutomountServiceAccountToken == nil || *dep.Spec.Template.Spec.AutomountServiceAccountToken {
		t.Fatal("expected automountServiceAccountToken=false")
	}
	c := dep.Spec.Template.Spec.Containers[0]
	if c.SecurityContext == nil || c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Fatal("expected readOnlyRootFilesystem=true")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Fatal("expected allowPrivilegeEscalation=false")
	}
	if len(c.SecurityContext.Capabilities.Drop) != 1 || c.SecurityContext.Capabilities.Drop[0] != "ALL" {
		t.Fatalf("expected capabilities drop ALL, got %+v", c.SecurityContext.Capabilities)
	}
	if dep.Labels[labelOwner] != testOwner || dep.Labels[labelAppVersion] != "0.1.0" {
		t.Fatalf("unexpected standard labels: %+v", dep.Labels)
	}

	foundOTel := false
	for _, ev := range c.Env {
		if ev.Name == "OTEL_EXPORTER_OTLP_ENDPOINT" && ev.Value == DefaultOTelEndpoint {
			foundOTel = true
		}
	}
	if !foundOTel {
		t.Fatalf("expected OTel endpoint env var in %+v", c.Env)
	}

	// When autoscaling is set, Spec.Replicas must be omitted (nil) to avoid fighting HPA.
	app.Spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 5}
	autoDep := BuildDeployment(app, ApplyDefaults(app.Spec))
	if autoDep.Spec.Replicas != nil {
		t.Fatalf("expected Deployment.Spec.Replicas=nil when autoscaling is enabled, got %d", *autoDep.Spec.Replicas)
	}

	// Digest version label truncation.
	app.Spec.Image = "ghcr.io/pliauga/sample-app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	digestDep := BuildDeployment(app, ApplyDefaults(app.Spec))
	if digestDep.Labels[labelAppVersion] != "0123456789ab" {
		t.Fatalf("expected truncated digest label, got %q", digestDep.Labels[labelAppVersion])
	}
}

func TestImageVersionLabelSanitization(t *testing.T) {
	tests := []struct {
		image string
		want  string
	}{
		{"ghcr.io/pliauga/app:0.1.0", "0.1.0"},
		{"ghcr.io/pliauga/app:v1.0+build.1", "v1.0-build.1"},
		{"ghcr.io/pliauga/app:---v1.0---", "v1.0"},
		{"ghcr.io/pliauga/app:...", testVersionUnknown},
		{"ghcr.io/pliauga/app", testVersionUnknown},
		{"ghcr.io/pliauga/app@sha256:!!!", testVersionUnknown},
		{"ghcr.io/pliauga/app:" + strings.Repeat("a", 80), strings.Repeat("a", 63)},
		{"ghcr.io/pliauga/app:" + strings.Repeat("a", 62) + "-bbbb", strings.Repeat("a", 62)},
	}
	for _, tc := range tests {
		if got := imageVersionLabel(tc.image); got != tc.want {
			t.Errorf("imageVersionLabel(%q) = %q (len %d), want %q (len %d)", tc.image, got, len(got), tc.want, len(tc.want))
		}
	}
}

func TestBuildServiceAndNetworkPolicy(t *testing.T) {
	app := baseApp()
	eff := ApplyDefaults(app.Spec)
	svc := BuildService(app, eff)
	if svc.Spec.Type != corev1.ServiceTypeClusterIP || len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 8080 {
		t.Fatalf("unexpected Service spec: %+v", svc.Spec)
	}

	np := BuildNetworkPolicy(app, eff)
	if len(np.Spec.PolicyTypes) != 2 || np.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress || np.Spec.PolicyTypes[1] != networkingv1.PolicyTypeEgress {
		t.Fatalf("expected default deny Ingress+Egress, got %+v", np.Spec.PolicyTypes)
	}
	if len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) != 2 {
		t.Fatalf("expected gateway and monitoring ingress peers, got %+v", np.Spec.Ingress)
	}
	gwPeer := np.Spec.Ingress[0].From[0]
	if gwPeer.NamespaceSelector == nil || gwPeer.NamespaceSelector.MatchLabels[labelNamespaceName] != GatewayNamespace ||
		gwPeer.PodSelector == nil || gwPeer.PodSelector.MatchLabels[labelAppName] != "envoy" ||
		gwPeer.PodSelector.MatchLabels[labelAppComponent] != "proxy" {
		t.Fatalf("unexpected gateway ingress peer: %+v", gwPeer)
	}
	promPeer := np.Spec.Ingress[0].From[1]
	if promPeer.NamespaceSelector == nil || promPeer.NamespaceSelector.MatchLabels[labelNamespaceName] != MonitoringNamespace ||
		promPeer.PodSelector == nil || promPeer.PodSelector.MatchLabels[labelAppName] != "prometheus" {
		t.Fatalf("unexpected prometheus ingress peer: %+v", promPeer)
	}

	if len(np.Spec.Egress) != 2 {
		t.Fatalf("expected DNS + OTel egress rules when tracing enabled, got %d", len(np.Spec.Egress))
	}
	if len(np.Spec.Egress[0].To) != 1 {
		t.Fatalf("expected narrowed DNS egress peer, got %+v", np.Spec.Egress[0].To)
	}
	dnsPeer := np.Spec.Egress[0].To[0]
	if dnsPeer.NamespaceSelector == nil || dnsPeer.NamespaceSelector.MatchLabels[labelNamespaceName] != KubeSystemNamespace ||
		dnsPeer.PodSelector == nil || dnsPeer.PodSelector.MatchLabels[labelK8sApp] != "kube-dns" {
		t.Fatalf("unexpected DNS egress peer: %+v", dnsPeer)
	}
	if len(np.Spec.Egress[1].To) != 1 {
		t.Fatalf("expected narrowed OTel egress peer, got %+v", np.Spec.Egress[1].To)
	}
	otelPeer := np.Spec.Egress[1].To[0]
	if otelPeer.NamespaceSelector == nil || otelPeer.NamespaceSelector.MatchLabels[labelNamespaceName] != ObservabilityNamespace ||
		otelPeer.PodSelector == nil || otelPeer.PodSelector.MatchLabels[labelAppName] != "opentelemetry-collector" {
		t.Fatalf("unexpected OTel egress peer: %+v", otelPeer)
	}

	disabled := false
	app.Spec.Tracing = &platformv1alpha1.TracingSpec{Enabled: &disabled}
	npNoTrace := BuildNetworkPolicy(app, ApplyDefaults(app.Spec))
	if len(npNoTrace.Spec.Egress) != 1 {
		t.Fatalf("expected only DNS egress rule when tracing disabled, got %d", len(npNoTrace.Spec.Egress))
	}
}

func TestBuildStatusStates(t *testing.T) {
	app := baseApp()
	app.Spec.Expose = &platformv1alpha1.ExposeSpec{Host: testHost}
	eff := ApplyDefaults(app.Spec)
	managed := []platformv1alpha1.ManagedResource{
		{Kind: "Service", Name: testAppName},
		{Kind: kindDeployment, Name: testAppName},
	}

	// Progressing when 0/1 available.
	one := int32(1)
	dep := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &one}, Status: appsv1.DeploymentStatus{AvailableReplicas: 0}}
	prog := BuildStatus(app, eff, dep, managed, nil, "")
	if prog.Phase != platformv1alpha1.PhaseProgressing || prog.URL != "http://hello.local/" {
		t.Fatalf("unexpected progressing status: %+v", prog)
	}
	if prog.ManagedResources[0].Kind != kindDeployment {
		t.Fatalf("expected sorted managedResources, got %+v", prog.ManagedResources)
	}

	// Ready when 1/1 available.
	dep.Status.AvailableReplicas = 1
	ready := BuildStatus(app, eff, dep, managed, nil, "")
	if ready.Phase != platformv1alpha1.PhaseReady || !meta.IsStatusConditionTrue(ready.Conditions, platformv1alpha1.ConditionReady) {
		t.Fatalf("unexpected ready status: %+v", ready)
	}

	// Degraded on error.
	deg := BuildStatus(app, eff, nil, nil, errors.New("boom"), "ReconcileError")
	if deg.Phase != platformv1alpha1.PhaseDegraded || !meta.IsStatusConditionTrue(deg.Conditions, platformv1alpha1.ConditionDegraded) {
		t.Fatalf("unexpected degraded status: %+v", deg)
	}

	// Scaled to zero.
	zero := int32(0)
	app.Spec.Replicas = &zero
	effZero := ApplyDefaults(app.Spec)
	depZero := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &zero}}
	sz := BuildStatus(app, effZero, depZero, managed, nil, "")
	if sz.Phase != platformv1alpha1.PhaseReady || !meta.IsStatusConditionTrue(sz.Conditions, platformv1alpha1.ConditionReady) {
		t.Fatalf("unexpected scaled-to-zero status: %+v", sz)
	}

	// Terminating.
	now := metav1.Now()
	app.DeletionTimestamp = &now
	term := BuildStatus(app, effZero, nil, managed, nil, "")
	if term.Phase != platformv1alpha1.PhaseTerminating {
		t.Fatalf("expected Terminating phase, got %q", term.Phase)
	}

	// HPA mode: Deployment.Spec.Replicas is nil, falls back to Status.Replicas.
	hpaApp := baseApp()
	hpaApp.Spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 5}
	hpaEff := ApplyDefaults(hpaApp.Spec)
	hpaDep := &appsv1.Deployment{Status: appsv1.DeploymentStatus{Replicas: 3, AvailableReplicas: 3}}
	hpaSt := BuildStatus(hpaApp, hpaEff, hpaDep, managed, nil, "")
	if hpaSt.Phase != platformv1alpha1.PhaseReady || hpaSt.DesiredReplicas != 3 || hpaSt.AvailableReplicas != 3 {
		t.Fatalf("unexpected HPA status: %+v", hpaSt)
	}
}

func TestBuildHPAAndPDB(t *testing.T) {
	app := baseApp()
	eff := ApplyDefaults(app.Spec)
	if hpa := BuildHPA(app, eff); hpa != nil {
		t.Fatalf("expected nil HPA when autoscaling is unset, got %+v", hpa)
	}

	target := int32(65)
	app.Spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{
		MinReplicas:          2,
		MaxReplicas:          6,
		TargetCPUUtilization: &target,
	}
	effAuto := ApplyDefaults(app.Spec)
	hpa := BuildHPA(app, effAuto)
	if hpa == nil || hpa.Kind != "HorizontalPodAutoscaler" || hpa.APIVersion != autoscalingv2.SchemeGroupVersion.String() {
		t.Fatalf("unexpected HPA metadata: %+v", hpa)
	}
	if hpa.Spec.ScaleTargetRef.Kind != kindDeployment || hpa.Spec.ScaleTargetRef.Name != app.Name {
		t.Fatalf("unexpected scaleTargetRef: %+v", hpa.Spec.ScaleTargetRef)
	}
	if *hpa.Spec.MinReplicas != 2 || hpa.Spec.MaxReplicas != 6 {
		t.Fatalf("unexpected HPA bounds: min=%v max=%d", hpa.Spec.MinReplicas, hpa.Spec.MaxReplicas)
	}
	if *hpa.Spec.Metrics[0].Resource.Target.AverageUtilization != 65 {
		t.Fatalf("unexpected targetCPUUtilization: %+v", hpa.Spec.Metrics)
	}

	// Fallback when TargetCPUUtilization is nil directly on EffectiveAppSpec.
	effAuto.Autoscaling.TargetCPUUtilization = nil
	hpaDefault := BuildHPA(app, effAuto)
	if *hpaDefault.Spec.Metrics[0].Resource.Target.AverageUtilization != 70 {
		t.Fatalf("expected fallback targetCPUUtilization=70, got %+v", hpaDefault.Spec.Metrics)
	}

	pdb := BuildPDB(app, effAuto)
	if pdb.Kind != "PodDisruptionBudget" || pdb.Spec.MinAvailable == nil || pdb.Spec.MinAvailable.IntVal != 1 {
		t.Fatalf("unexpected PDB spec: %+v", pdb)
	}
	if pdb.Spec.Selector.MatchLabels[labelAppName] != app.Name {
		t.Fatalf("unexpected PDB selector: %+v", pdb.Spec.Selector)
	}
}

func TestBuildHTTPRouteAndServiceMonitor(t *testing.T) {
	app := baseApp()
	eff := ApplyDefaults(app.Spec)
	if hr := BuildHTTPRoute(app, eff); hr != nil {
		t.Fatalf("expected nil HTTPRoute when expose is unset, got %+v", hr)
	}

	app.Spec.Expose = &platformv1alpha1.ExposeSpec{Host: testHost, Path: "/api"}
	eff = ApplyDefaults(app.Spec)
	hr := BuildHTTPRoute(app, eff)
	if hr == nil {
		t.Fatal("expected HTTPRoute")
	}
	if hr.GroupVersionKind() != httpRouteGVK() {
		t.Fatalf("unexpected HTTPRoute GVK: %v", hr.GroupVersionKind())
	}
	hosts, _, err := unstructured.NestedStringSlice(hr.Object, "spec", "hostnames")
	if err != nil || len(hosts) != 1 || hosts[0] != testHost {
		t.Fatalf("unexpected hostnames: %v err=%v", hosts, err)
	}
	parentRefs, _, err := unstructured.NestedSlice(hr.Object, "spec", "parentRefs")
	if err != nil || len(parentRefs) != 1 {
		t.Fatalf("unexpected parentRefs: %v err=%v", parentRefs, err)
	}
	pr := parentRefs[0].(map[string]any)
	if pr[keyName] != GatewayName || pr[keyNamespace] != GatewayNamespace {
		t.Fatalf("unexpected parentRef: %+v", pr)
	}
	rules, _, err := unstructured.NestedSlice(hr.Object, "spec", "rules")
	if err != nil || len(rules) != 1 {
		t.Fatalf("unexpected rules: %v err=%v", rules, err)
	}
	rule := rules[0].(map[string]any)
	backend := rule["backendRefs"].([]any)[0].(map[string]any)
	if backend[keyName] != app.Name || backend["port"] != int64(8080) {
		t.Fatalf("unexpected backendRef: %+v", backend)
	}
	matchPath := rule["matches"].([]any)[0].(map[string]any)["path"].(map[string]any)
	if matchPath["type"] != "PathPrefix" || matchPath["value"] != "/api" {
		t.Fatalf("unexpected path match: %+v", matchPath)
	}

	sm := BuildServiceMonitor(app, eff)
	if sm.GroupVersionKind() != serviceMonitorGVK() {
		t.Fatalf("unexpected ServiceMonitor GVK: %v", sm.GroupVersionKind())
	}
	endpoints, _, err := unstructured.NestedSlice(sm.Object, "spec", "endpoints")
	if err != nil || len(endpoints) != 1 {
		t.Fatalf("unexpected endpoints: %v err=%v", endpoints, err)
	}
	ep := endpoints[0].(map[string]any)
	if ep["port"] != DefaultMetricsPortName || ep["path"] != DefaultMetricsPath || ep["interval"] != DefaultMetricsInterval {
		t.Fatalf("unexpected ServiceMonitor endpoint: %+v", ep)
	}
}

func TestMetricsHelpers(t *testing.T) {
	app := baseApp()
	app.Namespace = "metrics-test"
	eff := ApplyDefaults(app.Spec)

	RecordReconcile(resultSuccess, 50*time.Millisecond)
	RecordAppStatus(app, eff, true)
	eff.CostTier = "burst"
	RecordAppStatus(app, eff, false)
	RecordDeprovision(app.Namespace)

	families, err := ctrlmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	found := map[string]bool{}
	infoSeries := 0
	for _, mf := range families {
		found[mf.GetName()] = true
		if mf.GetName() == "kube_paas_app_info" {
			for _, m := range mf.GetMetric() {
				var ns, name string
				for _, lp := range m.GetLabel() {
					if lp.GetName() == keyNamespace {
						ns = lp.GetValue()
					}
					if lp.GetName() == keyApp {
						name = lp.GetValue()
					}
				}
				if ns == app.Namespace && name == app.Name {
					infoSeries++
				}
			}
		}
	}
	for _, name := range []string{
		"kube_paas_app_info",
		"kube_paas_app_ready",
		"kube_paas_app_deprovisions_total",
		"kube_paas_reconcile_duration_seconds",
	} {
		if !found[name] {
			t.Fatalf("expected metric %q to be registered", name)
		}
	}
	if infoSeries != 1 {
		t.Fatalf("expected stale info series to be deleted leaving 1 series, got %d", infoSeries)
	}

	DeleteAppMetrics(app)
}

func TestCheckPolicyReportsAndApplyPolicyStatus(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add scheme: %v", err)
	}

	app := baseApp()
	pod1 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name + "-abc123",
			Namespace: app.Namespace,
			Labels: map[string]string{
				labelAppName:      app.Name,
				labelAppManagedBy: FieldOwner,
			},
		},
	}
	pod2 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name + "-def456",
			Namespace: app.Namespace,
			Labels: map[string]string{
				labelAppName:      app.Name,
				labelAppManagedBy: FieldOwner,
			},
		},
	}
	gvk := schema.GroupVersionKind{Group: policyReportGroup, Version: policyReportVersion, Kind: "PolicyReport"}
	report := &unstructured.Unstructured{
		Object: map[string]any{
			"metadata": map[string]any{
				keyName:      "polr-test",
				keyNamespace: app.Namespace,
			},
			"results": []any{
				map[string]any{
					keyResult: testResultPass,
					keyResources: []any{
						map[string]any{keyKind: kindDeployment, keyName: app.Name},
						map[string]any{keyKind: kindPod, keyName: app.Name + "-abc123"},
					},
				},
				map[string]any{
					keyResult: "warn",
					keyResources: []any{
						map[string]any{keyKind: kindPod, keyName: app.Name + "-def456"},
					},
				},
				map[string]any{
					keyResult: testResultFail,
					keyResources: []any{
						map[string]any{keyKind: kindDeployment, keyName: "other-app"},
					},
				},
			},
		},
	}
	report.SetGroupVersionKind(gvk)

	cleanClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(report, pod1, pod2).Build()
	ps, cond := CheckPolicyReports(context.Background(), cleanClient, app)
	if ps == nil || !ps.Compliant || ps.PassCount != 1 || ps.WarnCount != 1 || ps.FailCount != 0 {
		t.Fatalf("unexpected clean policy status: %+v", ps)
	}
	if cond.Status != metav1.ConditionTrue || cond.Reason != reasonPolicyReportClean {
		t.Fatalf("unexpected clean condition: %+v", cond)
	}

	// Preserve LastChecked when counts do not change, without altering Phase or Ready.
	st := platformv1alpha1.AppStatus{Phase: platformv1alpha1.PhaseReady}
	setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionTrue, "AllReplicasReady", "ready")
	ApplyPolicyStatus(&st, app.Generation, ps, cond)
	firstChecked := st.PolicyStatus.LastChecked
	psLater := *ps
	psLater.LastChecked = metav1.NewTime(firstChecked.Add(5 * time.Minute))
	ApplyPolicyStatus(&st, app.Generation, &psLater, cond)
	if !st.PolicyStatus.LastChecked.Equal(&firstChecked) {
		t.Fatalf("expected LastChecked preserved when counts unchanged: got %v want %v", st.PolicyStatus.LastChecked, firstChecked)
	}
	if st.Phase != platformv1alpha1.PhaseReady || !meta.IsStatusConditionTrue(st.Conditions, platformv1alpha1.ConditionReady) {
		t.Fatalf("ApplyPolicyStatus must not alter Phase/Ready: %+v", st)
	}

	// Fail + error count as failures and set PolicyCompliant=False.
	failReport := report.DeepCopy()
	failReport.SetName("polr-fail")
	_ = unstructured.SetNestedSlice(failReport.Object, []any{
		map[string]any{
			keyResult:    "error",
			keyResources: []any{map[string]any{keyKind: kindDeployment, keyName: app.Name}},
		},
	}, "results")
	failClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(report, failReport).Build()
	psFail, condFail := CheckPolicyReports(context.Background(), failClient, app)
	if psFail == nil || psFail.Compliant || psFail.FailCount != 1 {
		t.Fatalf("unexpected failing policy status: %+v", psFail)
	}
	if condFail.Status != metav1.ConditionFalse || condFail.Reason != reasonPolicyViolations {
		t.Fatalf("unexpected failing condition: %+v", condFail)
	}

	// No matching entries -> Unknown / PolicyReportPending, clears PolicyStatus.
	emptyClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	psEmpty, condEmpty := CheckPolicyReports(context.Background(), emptyClient, app)
	if psEmpty != nil || condEmpty.Status != metav1.ConditionUnknown || condEmpty.Reason != reasonPolicyReportPending {
		t.Fatalf("unexpected empty policy result: ps=%+v cond=%+v", psEmpty, condEmpty)
	}
	ApplyPolicyStatus(&st, app.Generation, psEmpty, condEmpty)
	if st.PolicyStatus != nil {
		t.Fatalf("expected PolicyStatus cleared when ps is nil, got %+v", st.PolicyStatus)
	}

	// NoMatchError -> Unknown / PolicyReportCRDUnavailable.
	noMatchClient := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return &meta.NoKindMatchError{GroupKind: gvk.GroupKind(), SearchedVersions: []string{policyReportVersion}}
		},
	}).Build()
	_, condNoCRD := CheckPolicyReports(context.Background(), noMatchClient, app)
	if condNoCRD.Status != metav1.ConditionUnknown || condNoCRD.Reason != reasonPolicyReportCRDUnavailable {
		t.Fatalf("unexpected NoMatch condition: %+v", condNoCRD)
	}

	// Generic error -> Unknown / PolicyReportError.
	errClient := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("api unreachable")
		},
	}).Build()
	_, condErr := CheckPolicyReports(context.Background(), errClient, app)
	if condErr.Status != metav1.ConditionUnknown || condErr.Reason != reasonPolicyReportError {
		t.Fatalf("unexpected error condition: %+v", condErr)
	}
}

func TestPolicyReportsNoPrefixCollision(t *testing.T) {
	const (
		apiAppName = "api"
		apiPodName = "api-7f8d9b-abc12"
	)

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add app scheme: %v", err)
	}

	apiApp := &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{Name: apiAppName, Namespace: testNamespace, Generation: 1},
		Spec:       platformv1alpha1.AppSpec{Image: testImage, Port: 8080, Owner: testOwner},
	}
	apiPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      apiPodName,
			Namespace: testNamespace,
			Labels: map[string]string{
				labelAppName:      apiAppName,
				labelAppManagedBy: FieldOwner,
			},
		},
	}
	gatewayPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-gateway-7f8d9b-xyz99",
			Namespace: testNamespace,
			Labels: map[string]string{
				labelAppName:      "api-gateway",
				labelAppManagedBy: FieldOwner,
			},
		},
	}
	unmanagedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "api-unmanaged-12345",
			Namespace: testNamespace,
			Labels: map[string]string{
				labelAppName:      apiAppName,
				labelAppManagedBy: "helm",
			},
		},
	}

	gvk := schema.GroupVersionKind{Group: policyReportGroup, Version: policyReportVersion, Kind: "PolicyReport"}
	report := &unstructured.Unstructured{
		Object: map[string]any{
			"metadata": map[string]any{keyName: "polr-collision", keyNamespace: testNamespace},
			"results": []any{
				map[string]any{
					keyResult:    testResultPass,
					keyResources: []any{map[string]any{keyKind: kindDeployment, keyName: apiAppName}},
				},
				map[string]any{
					keyResult:    testResultPass,
					keyResources: []any{map[string]any{keyKind: kindPod, keyName: apiPodName}},
				},
				map[string]any{
					keyResult:    testResultFail,
					keyResources: []any{map[string]any{keyKind: kindPod, keyName: "api-gateway-7f8d9b-xyz99"}},
				},
				map[string]any{
					keyResult:    testResultFail,
					keyResources: []any{map[string]any{keyKind: kindDeployment, keyName: "api-gateway"}},
				},
				map[string]any{
					keyResult:    testResultFail,
					keyResources: []any{map[string]any{keyKind: kindPod, keyName: "api-unmanaged-12345"}},
				},
				map[string]any{
					keyResult:    testResultFail,
					keyResources: []any{map[string]any{keyKind: kindPod, keyName: "api-missing-99999"}},
				},
				map[string]any{
					keyResult:    testResultFail,
					keyResources: []any{map[string]any{keyKind: kindPod, keyName: apiPodName, keyNamespace: "other"}},
				},
			},
		},
	}
	report.SetGroupVersionKind(gvk)

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(report, apiPod, gatewayPod, unmanagedPod).Build()
	ps, cond := CheckPolicyReports(context.Background(), c, apiApp)
	if ps == nil || !ps.Compliant || ps.PassCount != 2 || ps.FailCount != 0 || ps.WarnCount != 0 {
		t.Fatalf("expected api PolicyReport to exclude api-gateway/unmanaged/missing/other-ns pods, got %+v", ps)
	}
	if cond.Status != metav1.ConditionTrue || cond.Reason != reasonPolicyReportClean {
		t.Fatalf("unexpected condition: %+v", cond)
	}
}

func TestRolloutDefaultsAndValidation(t *testing.T) {
	app := baseApp()
	app.Spec.Rollout = &platformv1alpha1.RolloutSpec{
		Strategy: platformv1alpha1.RolloutStrategyCanary,
	}
	eff := ApplyDefaults(app.Spec)
	if eff.RolloutStrategy != platformv1alpha1.RolloutStrategyCanary {
		t.Fatalf("expected canary strategy, got %q", eff.RolloutStrategy)
	}
	if len(eff.CanarySteps) != 4 {
		t.Fatalf("expected 4 default canary steps, got %d: %+v", len(eff.CanarySteps), eff.CanarySteps)
	}
	if eff.CanarySteps[0].SetWeight == nil || *eff.CanarySteps[0].SetWeight != 20 ||
		eff.CanarySteps[1].Pause == nil || eff.CanarySteps[1].Pause.Duration != DefaultMetricsInterval ||
		eff.CanarySteps[2].SetWeight == nil || *eff.CanarySteps[2].SetWeight != 50 ||
		eff.CanarySteps[3].Pause == nil || eff.CanarySteps[3].Pause.Duration != DefaultMetricsInterval {
		t.Fatalf("unexpected default canary steps: %+v", eff.CanarySteps)
	}
	if eff.AnalysisEnabled || eff.AnalysisMaxErrorRate != "" || eff.AnalysisMaxP95Latency != 0 {
		t.Fatalf("expected analysis defaults omitted when disabled, got enabled=%v rate=%q lat=%d",
			eff.AnalysisEnabled, eff.AnalysisMaxErrorRate, eff.AnalysisMaxP95Latency)
	}
	if err := ValidateEffectiveSpec(eff); err != nil {
		t.Fatalf("expected valid default canary spec, got %v", err)
	}

	// Enabled analysis populates defaults only when enabled.
	enabled := true
	app.Spec.Rollout.Analysis = &platformv1alpha1.RolloutAnalysisSpec{Enabled: &enabled}
	effAn := ApplyDefaults(app.Spec)
	if !effAn.AnalysisEnabled || effAn.AnalysisMaxErrorRate != DefaultCanaryMaxErrorRate || effAn.AnalysisMaxP95Latency != DefaultCanaryMaxP95LatencyMs {
		t.Fatalf("unexpected analysis defaults: enabled=%v rate=%q lat=%d",
			effAn.AnalysisEnabled, effAn.AnalysisMaxErrorRate, effAn.AnalysisMaxP95Latency)
	}
	if err := ValidateEffectiveSpec(effAn); err != nil {
		t.Fatalf("expected valid analysis defaults, got %v", err)
	}

	// Custom steps & analysis values preserved.
	w10 := int32(10)
	lat := int32(250)
	app.Spec.Rollout.Steps = []platformv1alpha1.CanaryStep{
		{SetWeight: &w10},
		{Pause: &platformv1alpha1.RolloutPause{}},
	}
	app.Spec.Rollout.Analysis.MaxErrorRate = "0.02"
	app.Spec.Rollout.Analysis.MaxP95LatencyMs = &lat
	effCustom := ApplyDefaults(app.Spec)
	if len(effCustom.CanarySteps) != 2 || *effCustom.CanarySteps[0].SetWeight != 10 {
		t.Fatalf("expected custom steps preserved, got %+v", effCustom.CanarySteps)
	}
	if effCustom.AnalysisMaxErrorRate != "0.02" || effCustom.AnalysisMaxP95Latency != 250 {
		t.Fatalf("expected custom analysis values preserved, got rate=%q lat=%d", effCustom.AnalysisMaxErrorRate, effCustom.AnalysisMaxP95Latency)
	}

	// Validation error cases.
	badStrategy := eff
	badStrategy.RolloutStrategy = "bluegreen"
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badStrategy)); !ok {
		t.Fatal("expected ValidationError for unsupported rollout strategy")
	}

	badStepBoth := eff
	badStepBoth.CanarySteps = []platformv1alpha1.CanaryStep{{SetWeight: &w10, Pause: &platformv1alpha1.RolloutPause{Duration: "10s"}}}
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badStepBoth)); !ok {
		t.Fatal("expected ValidationError for canary step with both setWeight and pause")
	}

	badStepEmpty := eff
	badStepEmpty.CanarySteps = []platformv1alpha1.CanaryStep{{}}
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badStepEmpty)); !ok {
		t.Fatal("expected ValidationError for empty canary step")
	}

	badWeightVal := int32(101)
	badWeight := eff
	badWeight.CanarySteps = []platformv1alpha1.CanaryStep{{SetWeight: &badWeightVal}}
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badWeight)); !ok {
		t.Fatal("expected ValidationError for setWeight > 100")
	}

	badPause := eff
	badPause.CanarySteps = []platformv1alpha1.CanaryStep{{Pause: &platformv1alpha1.RolloutPause{Duration: "invalid"}}}
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badPause)); !ok {
		t.Fatal("expected ValidationError for invalid pause duration")
	}

	badRate := effAn
	badRate.AnalysisMaxErrorRate = "1.5"
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badRate)); !ok {
		t.Fatal("expected ValidationError for maxErrorRate > 1")
	}

	badLat := effAn
	badLat.AnalysisMaxP95Latency = 0
	if _, ok := errors.AsType[*ValidationError](ValidateEffectiveSpec(badLat)); !ok {
		t.Fatal("expected ValidationError for maxP95LatencyMs < 1")
	}
}

func TestBuildRolloutAndCanaryService(t *testing.T) {
	app := baseApp()
	enabled := true
	two := int32(2)
	app.Spec.Replicas = &two
	app.Spec.Rollout = &platformv1alpha1.RolloutSpec{
		Strategy: platformv1alpha1.RolloutStrategyCanary,
		Analysis: &platformv1alpha1.RolloutAnalysisSpec{Enabled: &enabled},
	}
	eff := ApplyDefaults(app.Spec)

	dep := BuildDeployment(app, eff)
	ro, err := BuildRollout(app, eff)
	if err != nil {
		t.Fatalf("BuildRollout error: %v", err)
	}
	if ro.GroupVersionKind() != rolloutGVK() {
		t.Fatalf("unexpected Rollout GVK: %v", ro.GroupVersionKind())
	}
	if reps, found, rErr := unstructured.NestedInt64(ro.Object, "spec", "replicas"); rErr != nil || !found || reps != 2 {
		t.Fatalf("expected spec.replicas=2, got %v found=%v err=%v", reps, found, rErr)
	}
	canarySvc, found, err := unstructured.NestedString(ro.Object, "spec", "strategy", "canary", "canaryService")
	if err != nil || !found || canarySvc != canaryServiceName(app.Name) {
		t.Fatalf("unexpected canaryService: %q found=%v err=%v", canarySvc, found, err)
	}
	stableSvc, found, err := unstructured.NestedString(ro.Object, "spec", "strategy", "canary", "stableService")
	if err != nil || !found || stableSvc != app.Name {
		t.Fatalf("unexpected stableService: %q found=%v err=%v", stableSvc, found, err)
	}
	if _, found, _ = unstructured.NestedMap(ro.Object, "spec", "strategy", "canary", "trafficRouting"); found {
		t.Fatal("expected trafficRouting omitted by default for plugin-free canary")
	}
	startStep, found, err := unstructured.NestedInt64(ro.Object, "spec", "strategy", "canary", "analysis", "startingStep")
	if err != nil || !found || startStep != 1 {
		t.Fatalf("expected startingStep=1 with 4 default steps, got %v found=%v err=%v", startStep, found, err)
	}
	templates, found, err := unstructured.NestedSlice(ro.Object, "spec", "strategy", "canary", "analysis", "templates")
	if err != nil || !found || len(templates) != 1 || templates[0].(map[string]any)["templateName"] != analysisTemplateName(app.Name) {
		t.Fatalf("unexpected analysis templates: %+v err=%v", templates, err)
	}

	assertRolloutMatchesDeploymentHardening(t, dep, ro)

	// Canary Service matches stable Service except name.
	cSvc := BuildCanaryService(app, eff)
	if cSvc.Name != canaryServiceName(app.Name) || cSvc.Namespace != app.Namespace {
		t.Fatalf("unexpected canary Service metadata: %s/%s", cSvc.Namespace, cSvc.Name)
	}
	if cSvc.Spec.Selector[labelAppName] != app.Name || len(cSvc.Spec.Ports) != 1 || cSvc.Spec.Ports[0].Port != 8080 {
		t.Fatalf("unexpected canary Service spec: %+v", cSvc.Spec)
	}
}

func assertRolloutMatchesDeploymentHardening(t *testing.T, dep *appsv1.Deployment, ro *unstructured.Unstructured) {
	t.Helper()
	roContainer, found, _ := unstructured.NestedSlice(ro.Object, "spec", "template", "spec", "containers")
	if !found || len(roContainer) != 1 {
		t.Fatalf("expected 1 container in Rollout, got %+v", roContainer)
	}
	rc := roContainer[0].(map[string]any)
	dc := dep.Spec.Template.Spec.Containers[0]
	if rc["image"] != dc.Image || rc[keyName] != dc.Name {
		t.Fatalf("Rollout container mismatch: got %+v want image=%q name=%q", rc, dc.Image, dc.Name)
	}
	roSC := rc["securityContext"].(map[string]any)
	if roSC["readOnlyRootFilesystem"] != true || roSC["allowPrivilegeEscalation"] != false || roSC["runAsNonRoot"] != true {
		t.Fatalf("Rollout container securityContext mismatch: %+v", roSC)
	}
	podSC, _, _ := unstructured.NestedMap(ro.Object, "spec", "template", "spec", "securityContext")
	if podSC["runAsNonRoot"] != true || podSC["runAsUser"] != NonRootUID {
		t.Fatalf("Rollout pod securityContext mismatch: %+v", podSC)
	}
}

func TestBuildAnalysisTemplateAndCanaryHPA(t *testing.T) {
	enabled := true
	autoApp := baseApp()
	autoApp.Spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 5}
	autoApp.Spec.Rollout = &platformv1alpha1.RolloutSpec{Strategy: platformv1alpha1.RolloutStrategyCanary}
	autoEff := ApplyDefaults(autoApp.Spec)
	autoRo, err := BuildRollout(autoApp, autoEff)
	if err != nil {
		t.Fatalf("BuildRollout autoscaling error: %v", err)
	}
	if _, found, _ := unstructured.NestedInt64(autoRo.Object, "spec", "replicas"); found {
		t.Fatal("expected Rollout spec.replicas omitted when autoscaling is enabled")
	}
	hpa := BuildHPA(autoApp, autoEff)
	if hpa == nil || hpa.Spec.ScaleTargetRef.Kind != kindRollout || hpa.Spec.ScaleTargetRef.APIVersion != "argoproj.io/v1alpha1" {
		t.Fatalf("expected HPA targeting Rollout, got %+v", hpa)
	}

	// Single-step rollout omits startingStep so index is always in bounds.
	oneStep := baseApp()
	w100 := int32(100)
	oneStep.Spec.Rollout = &platformv1alpha1.RolloutSpec{
		Strategy: platformv1alpha1.RolloutStrategyCanary,
		Steps:    []platformv1alpha1.CanaryStep{{SetWeight: &w100}},
		Analysis: &platformv1alpha1.RolloutAnalysisSpec{Enabled: &enabled},
	}
	singleRo, err := BuildRollout(oneStep, ApplyDefaults(oneStep.Spec))
	if err != nil {
		t.Fatalf("BuildRollout single step error: %v", err)
	}
	if _, found, _ := unstructured.NestedInt64(singleRo.Object, "spec", "strategy", "canary", "analysis", "startingStep"); found {
		t.Fatal("expected startingStep omitted for single-step canary")
	}

	// AnalysisTemplate returns nil when disabled or deployment mode.
	if BuildAnalysisTemplate(autoApp, autoEff) != nil {
		t.Fatal("expected nil AnalysisTemplate when analysis disabled")
	}
	if BuildAnalysisTemplate(baseApp(), ApplyDefaults(baseApp().Spec)) != nil {
		t.Fatal("expected nil AnalysisTemplate for deployment strategy")
	}

	// AnalysisTemplate escapes hostile namespace/app characters safely for PromQL.
	hostileApp := baseApp()
	hostileApp.Namespace = `dev"}\nfoo\`
	hostileApp.Name = `app"name\test`
	hostileApp.Spec.Rollout = &platformv1alpha1.RolloutSpec{
		Strategy: platformv1alpha1.RolloutStrategyCanary,
		Analysis: &platformv1alpha1.RolloutAnalysisSpec{Enabled: &enabled},
	}
	at := BuildAnalysisTemplate(hostileApp, ApplyDefaults(hostileApp.Spec))
	if at == nil || at.GroupVersionKind() != analysisTemplateGVK() {
		t.Fatalf("unexpected AnalysisTemplate: %+v", at)
	}
	metrics, found, err := unstructured.NestedSlice(at.Object, "spec", "metrics")
	if err != nil || !found || len(metrics) != 2 {
		t.Fatalf("expected 2 SLO metrics, got %+v err=%v", metrics, err)
	}
	wantNS := `dev\"}\\nfoo\\`
	wantJob := `app\"name\\test`
	for _, m := range metrics {
		prom := m.(map[string]any)["provider"].(map[string]any)[keyPrometheus].(map[string]any)
		if prom["address"] != DefaultPrometheusURL {
			t.Fatalf("unexpected prometheus address: %v", prom["address"])
		}
		q := prom["query"].(string)
		if !strings.Contains(q, `namespace="`+wantNS+`"`) || !strings.Contains(q, `job="`+wantJob+`"`) {
			t.Fatalf("expected safely escaped namespace and job in PromQL query %q", q)
		}
	}
}

func TestExtractRolloutStatusAndCutover(t *testing.T) {
	if ExtractRolloutStatus(nil) != nil {
		t.Fatal("expected nil WorkloadStatus for nil Rollout")
	}

	// Fixed replicas rollout.
	ro := unstructuredStub(rolloutGVK(), testNamespace, testAppName)
	_ = unstructured.SetNestedField(ro.Object, int64(3), "spec", "replicas")
	_ = unstructured.SetNestedField(ro.Object, int64(3), "status", "replicas")
	_ = unstructured.SetNestedField(ro.Object, int64(2), "status", "availableReplicas")
	_ = unstructured.SetNestedField(ro.Object, int64(2), "status", "readyReplicas")
	_ = unstructured.SetNestedField(ro.Object, int64(1), "status", "updatedReplicas")
	ws := ExtractRolloutStatus(ro)
	if ws.DesiredReplicas != 3 || ws.AvailableReplicas != 2 || ws.ReadyReplicas != 2 || ws.UpdatedReplicas != 1 {
		t.Fatalf("unexpected extracted Rollout status: %+v", ws)
	}

	// HPA rollout omits spec.replicas and falls back to status.replicas.
	delete(ro.Object["spec"].(map[string]any), "replicas")
	_ = unstructured.SetNestedField(ro.Object, int64(3), "status", "availableReplicas")
	wsHPA := ExtractRolloutStatus(ro)
	if wsHPA.DesiredReplicas != 3 || wsHPA.AvailableReplicas != 3 {
		t.Fatalf("unexpected HPA Rollout status: %+v", wsHPA)
	}

	app := baseApp()
	app.Spec.Rollout = &platformv1alpha1.RolloutSpec{Strategy: platformv1alpha1.RolloutStrategyCanary}
	eff := ApplyDefaults(app.Spec)
	st := BuildStatusFromWorkload(app, eff, wsHPA, nil, nil, "")
	if st.Phase != platformv1alpha1.PhaseReady || st.DesiredReplicas != 3 || st.AvailableReplicas != 3 {
		t.Fatalf("unexpected status from Rollout workload: %+v", st)
	}

	// Safe cutover: Deployment -> Rollout keeps old Deployment until Rollout has >= 1 available replica.
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	_ = networkingv1.AddToScheme(scheme)
	_ = platformv1alpha1.AddToScheme(scheme)

	oldDep := BuildDeployment(app, eff)
	canarySvc := BuildCanaryService(app, eff)
	at := &unstructured.Unstructured{}
	at.SetGroupVersionKind(analysisTemplateGVK())
	at.SetNamespace(app.Namespace)
	at.SetName(analysisTemplateName(app.Name))

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(oldDep, ro, canarySvc, at).Build()
	r := &AppReconciler{Client: c, Scheme: scheme}

	requeue, err := r.pruneLegacyWorkload(context.Background(), app, eff, &WorkloadStatus{DesiredReplicas: 2, AvailableReplicas: 0})
	if err != nil || requeue != cutoverRequeueAfter {
		t.Fatalf("expected cutover requeue while Rollout unavailable, got requeue=%v err=%v", requeue, err)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(oldDep), &appsv1.Deployment{}); err != nil {
		t.Fatalf("expected old Deployment preserved during cutover, got err=%v", err)
	}

	requeue, err = r.pruneLegacyWorkload(context.Background(), app, eff, &WorkloadStatus{DesiredReplicas: 2, AvailableReplicas: 1})
	if err != nil || requeue != 0 {
		t.Fatalf("expected old Deployment pruned once Rollout available, got requeue=%v err=%v", requeue, err)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(oldDep), &appsv1.Deployment{}); err == nil {
		t.Fatal("expected old Deployment deleted after Rollout became available")
	}

	// Safe cutover: Rollout -> Deployment keeps old Rollout until Deployment has >= 1 available replica.
	depApp := baseApp()
	depEff := ApplyDefaults(depApp.Spec)
	requeue, err = r.pruneLegacyWorkload(context.Background(), depApp, depEff, &WorkloadStatus{DesiredReplicas: 1, AvailableReplicas: 0})
	if err != nil || requeue != cutoverRequeueAfter {
		t.Fatalf("expected cutover requeue while Deployment unavailable, got requeue=%v err=%v", requeue, err)
	}
	checkRo := unstructuredStub(rolloutGVK(), depApp.Namespace, depApp.Name)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(checkRo), checkRo); err != nil {
		t.Fatalf("expected old Rollout preserved during cutover, got err=%v", err)
	}

	requeue, err = r.pruneLegacyWorkload(context.Background(), depApp, depEff, &WorkloadStatus{DesiredReplicas: 1, AvailableReplicas: 1})
	if err != nil || requeue != 0 {
		t.Fatalf("expected old Rollout pruned once Deployment available, got requeue=%v err=%v", requeue, err)
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(checkRo), checkRo); err == nil {
		t.Fatal("expected old Rollout deleted after Deployment became available")
	}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(canarySvc), &corev1.Service{}); err == nil {
		t.Fatal("expected canary Service deleted after cutover back to Deployment")
	}
	checkAT := unstructuredStub(analysisTemplateGVK(), depApp.Namespace, analysisTemplateName(depApp.Name))
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(checkAT), checkAT); err == nil {
		t.Fatal("expected AnalysisTemplate deleted after cutover back to Deployment")
	}
}
