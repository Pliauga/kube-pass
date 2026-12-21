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
	"errors"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	testAppName = "hello"
	testImage   = "ghcr.io/pliauga/sample-app:0.1.0"
	testOwner   = "platform-team"
	testHost    = "hello.local"
)

func baseApp() *platformv1alpha1.App {
	return &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Name:       testAppName,
			Namespace:  "dev",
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
	dup.Env = []corev1.EnvVar{{Name: "FOO", Value: "1"}, {Name: "FOO", Value: "2"}}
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
}

func TestApplyDefaultsOverrides(t *testing.T) {
	disabled := false
	spec := baseApp().Spec
	spec.Autoscaling = &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 6}
	spec.Expose = &platformv1alpha1.ExposeSpec{Host: testHost}
	spec.Tracing = &platformv1alpha1.TracingSpec{Enabled: &disabled, Endpoint: "http://custom:4317"}
	spec.Metrics = &platformv1alpha1.MetricsSpec{Enabled: &disabled, Path: "/prom", PortName: "metrics", Interval: "15s"}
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
	if eff.MetricsEnabled || eff.MetricsPath != "/prom" || eff.MetricsPortName != "metrics" || eff.MetricsInterval != "15s" {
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
	if len(np.Spec.Egress) != 2 {
		t.Fatalf("expected DNS + OTel egress rules when tracing enabled, got %d", len(np.Spec.Egress))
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
		{Kind: "Deployment", Name: testAppName},
	}

	// Progressing when 0/1 available.
	one := int32(1)
	dep := &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: &one}, Status: appsv1.DeploymentStatus{AvailableReplicas: 0}}
	prog := BuildStatus(app, eff, dep, managed, nil, "")
	if prog.Phase != platformv1alpha1.PhaseProgressing || prog.URL != "http://hello.local/" {
		t.Fatalf("unexpected progressing status: %+v", prog)
	}
	if prog.ManagedResources[0].Kind != "Deployment" {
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
}
