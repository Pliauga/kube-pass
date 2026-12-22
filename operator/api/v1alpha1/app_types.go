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

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	// FinalizerName ensures meaningful cleanup executes before an App is garbage-collected.
	FinalizerName = "platform.pliauga.dev/finalizer"

	// ConditionReady indicates whether the App workload is available and reconciled.
	ConditionReady = "Ready"
	// ConditionProgressing indicates whether changes are actively rolling out.
	ConditionProgressing = "Progressing"
	// ConditionDegraded indicates whether reconciliation or runtime health has failed.
	ConditionDegraded = "Degraded"
	// ConditionPolicyCompliant is an optional informational condition populated from Kyverno PolicyReports.
	ConditionPolicyCompliant = "PolicyCompliant"

	// PhasePending indicates the App has been accepted but has not reconciled yet.
	PhasePending = "Pending"
	// PhaseProgressing indicates the App rollout is in progress.
	PhaseProgressing = "Progressing"
	// PhaseReady indicates the App is healthy and available.
	PhaseReady = "Ready"
	// PhaseDegraded indicates the App encountered a validation, reconciliation, or runtime error.
	PhaseDegraded = "Degraded"
	// PhaseTerminating indicates the App is executing finalizer cleanup.
	PhaseTerminating = "Terminating"

	// RolloutStrategyDeployment uses a standard Kubernetes Deployment (default).
	RolloutStrategyDeployment = "deployment"
	// RolloutStrategyCanary uses an Argo Rollouts canary Rollout.
	RolloutStrategyCanary = "canary"
)

// RolloutPause configures a pause step in a canary rollout.
type RolloutPause struct {
	// Duration is how long to pause before continuing (e.g. "30s", "5m").
	// Omit to pause indefinitely until manually promoted.
	// +kubebuilder:validation:Pattern=`^([1-9][0-9]*[smh])$`
	// +optional
	Duration string `json:"duration,omitempty"`
}

// CanaryStep defines a single progressive delivery step for a canary Rollout.
// +kubebuilder:validation:XValidation:rule="has(self.setWeight) != has(self.pause)",message="each canary step must specify exactly one of setWeight or pause"
type CanaryStep struct {
	// SetWeight sets the percentage of canary traffic/replicas (1-100).
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +optional
	SetWeight *int32 `json:"setWeight,omitempty"`

	// Pause halts the rollout for the given duration (or indefinitely if duration is empty).
	// +optional
	Pause *RolloutPause `json:"pause,omitempty"`
}

// RolloutAnalysisSpec configures Prometheus-backed SLO analysis during canary rollouts.
type RolloutAnalysisSpec struct {
	// Enabled toggles AnalysisTemplate creation and attachment to the canary Rollout.
	// +kubebuilder:default=false
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// MaxErrorRate is the maximum allowed 5xx error ratio (decimal in [0, 1], e.g. "0.05").
	// +kubebuilder:validation:Pattern=`^(0(\.[0-9]+)?|1(\.0+)?)$`
	// +optional
	MaxErrorRate string `json:"maxErrorRate,omitempty"`

	// MaxP95LatencyMs is the maximum allowed p95 HTTP request latency in milliseconds.
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxP95LatencyMs *int32 `json:"maxP95LatencyMs,omitempty"`
}

// RolloutSpec configures progressive delivery strategy for an App.
// +kubebuilder:validation:XValidation:rule="!has(self.strategy) || self.strategy in ['deployment', 'canary']",message="rollout.strategy must be deployment or canary"
type RolloutSpec struct {
	// Strategy selects standard Deployment ("deployment") or Argo Rollouts canary ("canary").
	// +kubebuilder:validation:Enum=deployment;canary
	// +kubebuilder:default="deployment"
	// +optional
	Strategy string `json:"strategy,omitempty"`

	// Steps defines ordered canary steps; platform supplies defaults when strategy is "canary" and steps are empty.
	// +optional
	Steps []CanaryStep `json:"steps,omitempty"`

	// Analysis configures optional Prometheus SLO analysis for canary rollback.
	// +optional
	Analysis *RolloutAnalysisSpec `json:"analysis,omitempty"`
}

// AutoscalingSpec configures horizontal pod autoscaling for an App.
// +kubebuilder:validation:XValidation:rule="self.maxReplicas >= self.minReplicas",message="maxReplicas must be greater than or equal to minReplicas"
type AutoscalingSpec struct {
	// MinReplicas is the lower bound for autoscaled replicas.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=50
	// +required
	MinReplicas int32 `json:"minReplicas"`

	// MaxReplicas is the upper bound for autoscaled replicas.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=50
	// +required
	MaxReplicas int32 `json:"maxReplicas"`

	// TargetCPUUtilization is the target average CPU utilization percentage.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=70
	// +optional
	TargetCPUUtilization *int32 `json:"targetCPUUtilization,omitempty"`
}

// ExposeSpec configures HTTP routing through the platform Gateway API Gateway.
type ExposeSpec struct {
	// Host is the HTTP hostname routed to this App.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	// +required
	Host string `json:"host"`

	// Path is the HTTP path prefix routed to this App.
	// +kubebuilder:validation:Pattern=`^/`
	// +kubebuilder:default="/"
	// +optional
	Path string `json:"path,omitempty"`
}

// TracingSpec configures OpenTelemetry trace export environment variables.
type TracingSpec struct {
	// Enabled toggles OTel environment variable injection.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Endpoint overrides the default OTel Collector OTLP endpoint.
	// +kubebuilder:validation:Pattern=`^https?://`
	// +optional
	Endpoint string `json:"endpoint,omitempty"`
}

// MetricsSpec configures Prometheus ServiceMonitor generation.
type MetricsSpec struct {
	// Enabled toggles ServiceMonitor creation.
	// +kubebuilder:default=true
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Path is the HTTP path scraped by Prometheus.
	// +kubebuilder:validation:Pattern=`^/`
	// +kubebuilder:default="/metrics"
	// +optional
	Path string `json:"path,omitempty"`

	// PortName is the named Service port scraped by Prometheus.
	// +kubebuilder:default="http"
	// +optional
	PortName string `json:"portName,omitempty"`

	// Interval is the Prometheus scrape interval.
	// +kubebuilder:validation:Pattern=`^([1-9][0-9]*[smh])$`
	// +kubebuilder:default="30s"
	// +optional
	Interval string `json:"interval,omitempty"`
}

// ProbesSpec configures HTTP readiness and liveness probes.
type ProbesSpec struct {
	// ReadinessPath is the HTTP path used for the readiness probe.
	// +kubebuilder:validation:Pattern=`^/`
	// +kubebuilder:default="/readyz"
	// +optional
	ReadinessPath string `json:"readinessPath,omitempty"`

	// LivenessPath is the HTTP path used for the liveness probe.
	// +kubebuilder:validation:Pattern=`^/`
	// +kubebuilder:default="/healthz"
	// +optional
	LivenessPath string `json:"livenessPath,omitempty"`
}

// AppSpec defines the desired state of App.
// +kubebuilder:validation:XValidation:rule="!(has(self.replicas) && has(self.autoscaling))",message="replicas and autoscaling are mutually exclusive"
type AppSpec struct {
	// Image is the immutable container image reference (must include tag or sha256 digest; ':latest' is forbidden).
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:XValidation:rule="!self.matches('(?i):latest$') && self.matches('(:[^/:]+|@sha256:[a-f0-9]{64})$')",message="image must specify a non-latest tag or sha256 digest"
	// +required
	Image string `json:"image"`

	// Port is the container HTTP port and Service targetPort.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +required
	Port int32 `json:"port"`

	// Owner identifies the team or individual responsible for this App (propagated as label and metric label).
	// +kubebuilder:validation:MinLength=2
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +required
	Owner string `json:"owner"`

	// Replicas sets a fixed Deployment replica count when autoscaling is unset.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=50
	// +optional
	Replicas *int32 `json:"replicas,omitempty"`

	// Env lists extra environment variables passed to the container.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// Resources defines CPU and memory requests/limits; platform supplies safe defaults when omitted.
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// Autoscaling enables a HorizontalPodAutoscaler and omits fixed Deployment replicas.
	// +optional
	Autoscaling *AutoscalingSpec `json:"autoscaling,omitempty"`

	// Expose configures a Gateway API HTTPRoute when set.
	// +optional
	Expose *ExposeSpec `json:"expose,omitempty"`

	// Tracing configures OpenTelemetry environment injection.
	// +optional
	Tracing *TracingSpec `json:"tracing,omitempty"`

	// Metrics configures Prometheus scraping via ServiceMonitor.
	// +optional
	Metrics *MetricsSpec `json:"metrics,omitempty"`

	// Probes overrides default HTTP readiness/liveness probe paths.
	// +optional
	Probes *ProbesSpec `json:"probes,omitempty"`

	// ServiceAccountName sets the Pod serviceAccountName; empty uses default with automountServiceAccountToken=false.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self == '' || self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="serviceAccountName must be a valid DNS subdomain name"
	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// CostTier classifies the App for cost allocation metrics and labels.
	// +kubebuilder:validation:Enum=standard;burst;batch
	// +kubebuilder:default="standard"
	// +optional
	CostTier string `json:"costTier,omitempty"`

	// Rollout configures optional Argo Rollouts progressive canary delivery.
	// +optional
	Rollout *RolloutSpec `json:"rollout,omitempty"`
}

// ManagedResource identifies a child resource owned and reconciled by the operator.
type ManagedResource struct {
	// Kind is the Kubernetes resource kind.
	// +required
	Kind string `json:"kind"`
	// Name is the resource name in the App namespace.
	// +required
	Name string `json:"name"`
}

// PolicyStatus summarizes optional read-only Kyverno PolicyReport results for this App.
type PolicyStatus struct {
	Compliant   bool        `json:"compliant"`
	PassCount   int32       `json:"passCount"`
	FailCount   int32       `json:"failCount"`
	WarnCount   int32       `json:"warnCount"`
	LastChecked metav1.Time `json:"lastChecked,omitempty"`
}

// AppStatus defines the observed state of App.
type AppStatus struct {
	// ObservedGeneration is the most recent generation observed by the controller.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// Phase is a high-level summary of the App lifecycle state.
	// +kubebuilder:validation:Enum=Pending;Progressing;Ready;Degraded;Terminating
	// +optional
	Phase string `json:"phase,omitempty"`

	// URL is the externally routable HTTP URL when spec.expose is configured.
	// +optional
	URL string `json:"url,omitempty"`

	// AvailableReplicas is the number of available replicas reported by the owned Deployment.
	// +optional
	AvailableReplicas int32 `json:"availableReplicas,omitempty"`

	// DesiredReplicas is the desired replica count reported by the owned Deployment.
	// +optional
	DesiredReplicas int32 `json:"desiredReplicas,omitempty"`

	// ManagedResources lists the child resources currently reconciled for this App.
	// +optional
	ManagedResources []ManagedResource `json:"managedResources,omitempty"`

	// PolicyStatus summarizes optional read-only Kyverno PolicyReport checks.
	// +optional
	PolicyStatus *PolicyStatus `json:"policyStatus,omitempty"`

	// Conditions represent the current state of the App resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=kapp;kapps
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.status.availableReplicas`
// +kubebuilder:printcolumn:name="URL",type=string,JSONPath=`.status.url`
// +kubebuilder:printcolumn:name="Policy",type=string,JSONPath=`.status.conditions[?(@.type=="PolicyCompliant")].status`,priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// App is the Schema for the apps API.
type App struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of App.
	// +required
	Spec AppSpec `json:"spec"`

	// status defines the observed state of App.
	// +optional
	Status AppStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// AppList contains a list of App.
type AppList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []App `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &App{}, &AppList{})
		return nil
	})
}
