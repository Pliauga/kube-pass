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
	"regexp"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	// NonRootUID is the default unprivileged UID/GID applied to every App container.
	NonRootUID int64 = 65532

	// GatewayName is the name of the shared Envoy Gateway resource.
	GatewayName = "platform-gateway"
	// GatewayNamespace is the namespace hosting the shared Envoy Gateway data plane.
	GatewayNamespace = "envoy-gateway-system"
	// MonitoringNamespace is the namespace hosting Prometheus.
	MonitoringNamespace = "monitoring"
	// ObservabilityNamespace is the namespace hosting the OpenTelemetry Collector.
	ObservabilityNamespace = "observability"
	// KubeSystemNamespace is the namespace hosting CoreDNS.
	KubeSystemNamespace = "kube-system"

	labelAppName       = "app.kubernetes.io/name"
	labelAppInstance   = "app.kubernetes.io/instance"
	labelAppVersion    = "app.kubernetes.io/version"
	labelAppManagedBy  = "app.kubernetes.io/managed-by"
	labelAppComponent  = "app.kubernetes.io/component"
	labelK8sApp        = "k8s-app"
	labelOwner         = "owner"
	labelCostTier      = "platform.pliauga.dev/cost-tier"
	labelNamespaceName = "kubernetes.io/metadata.name"

	kindDeployment       = "Deployment"
	kindRollout          = "Rollout"
	kindAnalysisTemplate = "AnalysisTemplate"
	kindPod              = "Pod"
	keyApp               = "app"
	keyName              = "name"
	keyNamespace         = "namespace"
	keyKind              = "kind"
	keyPrometheus        = "prometheus"
	keyMetadata          = "metadata"
	keyLabels            = "labels"
	keySpec              = "spec"
	keyInterval          = "interval"
	argoRolloutsGroup    = "argoproj.io"
	argoRolloutsVersion  = "v1alpha1"
)

// SelectorLabels returns the immutable selector labels shared across Deployment, Service, and NetworkPolicy.
func SelectorLabels(app *platformv1alpha1.App) map[string]string {
	return map[string]string{
		labelAppName:     app.Name,
		labelAppInstance: app.Name,
	}
}

// StandardLabels returns the full label set required by Kyverno policies and dashboards.
func StandardLabels(app *platformv1alpha1.App, eff EffectiveAppSpec) map[string]string {
	labels := SelectorLabels(app)
	labels[labelAppVersion] = imageVersionLabel(eff.Image)
	labels[labelAppManagedBy] = "kube-paas-operator"
	labels[labelOwner] = eff.Owner
	labels[labelCostTier] = eff.CostTier
	return labels
}

var (
	nonLabelChars = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)
	edgeNonAlnum  = regexp.MustCompile(`^[^A-Za-z0-9]+|[^A-Za-z0-9]+$`)
)

func imageVersionLabel(image string) string {
	raw := ""
	if idx := strings.LastIndex(image, "@sha256:"); idx != -1 {
		raw = image[idx+8:]
		if len(raw) > 12 {
			raw = raw[:12]
		}
	} else if idx := strings.LastIndex(image, ":"); idx != -1 && idx > strings.LastIndex(image, "/") {
		raw = image[idx+1:]
	}
	return sanitizeLabelValue(raw)
}

func sanitizeLabelValue(raw string) string {
	s := nonLabelChars.ReplaceAllString(raw, "-")
	s = edgeNonAlnum.ReplaceAllString(s, "")
	if len(s) > 63 {
		s = s[:63]
		s = edgeNonAlnum.ReplaceAllString(s, "")
	}
	if s == "" {
		return "unknown"
	}
	return s
}

func buildContainerEnv(app *platformv1alpha1.App, eff EffectiveAppSpec) []corev1.EnvVar {
	env := make([]corev1.EnvVar, 0, len(eff.Env)+3)
	env = append(env, eff.Env...)
	if eff.TracingEnabled {
		existing := make(map[string]struct{}, len(env))
		for _, v := range env {
			existing[v.Name] = struct{}{}
		}
		defaults := []corev1.EnvVar{
			{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: eff.TracingEndpoint},
			{Name: "OTEL_SERVICE_NAME", Value: app.Name},
			{Name: "OTEL_RESOURCE_ATTRIBUTES", Value: fmt.Sprintf("service.namespace=%s,owner=%s", app.Namespace, eff.Owner)},
		}
		for _, d := range defaults {
			if _, ok := existing[d.Name]; !ok {
				env = append(env, d)
			}
		}
	}
	return env
}

func buildPodTemplateSpec(app *platformv1alpha1.App, eff EffectiveAppSpec, labels map[string]string) corev1.PodTemplateSpec {
	nonRoot := true
	readOnlyRootFS := true
	allowPrivEsc := false
	automountToken := false
	uid := NonRootUID

	tmpMount := corev1.VolumeMount{Name: "tmp", MountPath: "/tmp"}
	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels: labels,
		},
		Spec: corev1.PodSpec{
			ServiceAccountName:           eff.ServiceAccountName,
			AutomountServiceAccountToken: &automountToken,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: &nonRoot,
				RunAsUser:    &uid,
				RunAsGroup:   &uid,
				FSGroup:      &uid,
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers: []corev1.Container{
				{
					Name:            keyApp,
					Image:           eff.Image,
					ImagePullPolicy: corev1.PullIfNotPresent,
					Ports: []corev1.ContainerPort{
						{
							Name:          "http",
							ContainerPort: eff.Port,
							Protocol:      corev1.ProtocolTCP,
						},
					},
					Env:          buildContainerEnv(app, eff),
					Resources:    eff.Resources,
					VolumeMounts: []corev1.VolumeMount{tmpMount},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: &allowPrivEsc,
						ReadOnlyRootFilesystem:   &readOnlyRootFS,
						RunAsNonRoot:             &nonRoot,
						RunAsUser:                &uid,
						Capabilities: &corev1.Capabilities{
							Drop: []corev1.Capability{"ALL"},
						},
					},
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							HTTPGet: &corev1.HTTPGetAction{
								Path: eff.ReadinessPath,
								Port: intstr.FromString("http"),
							},
						},
						InitialDelaySeconds: 5,
						PeriodSeconds:       10,
					},
					LivenessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							HTTPGet: &corev1.HTTPGetAction{
								Path: eff.LivenessPath,
								Port: intstr.FromString("http"),
							},
						},
						InitialDelaySeconds: 10,
						PeriodSeconds:       15,
					},
				},
			},
			Volumes: []corev1.Volume{
				{
					Name: "tmp",
					VolumeSource: corev1.VolumeSource{
						EmptyDir: &corev1.EmptyDirVolumeSource{},
					},
				},
			},
		},
	}
}

// BuildDeployment constructs the hardened Deployment for an App.
// When eff.Autoscaling is set, Spec.Replicas is left nil so HPA owns replica scaling without conflict.
func BuildDeployment(app *platformv1alpha1.App, eff EffectiveAppSpec) *appsv1.Deployment {
	labels := StandardLabels(app, eff)
	selector := SelectorLabels(app)

	dep := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       kindDeployment,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name,
			Namespace: app.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: selector,
			},
			Template: buildPodTemplateSpec(app, eff, labels),
		},
	}

	if eff.Autoscaling == nil && eff.Replicas != nil {
		r := *eff.Replicas
		dep.Spec.Replicas = &r
	}
	return dep
}

// BuildService constructs the ClusterIP Service fronting an App.
func BuildService(app *platformv1alpha1.App, eff EffectiveAppSpec) *corev1.Service {
	return buildServiceWithName(app, eff, app.Name)
}

// BuildCanaryService constructs the canary ClusterIP Service referenced by an Argo Rollout.
func BuildCanaryService(app *platformv1alpha1.App, eff EffectiveAppSpec) *corev1.Service {
	return buildServiceWithName(app, eff, canaryServiceName(app.Name))
}

func buildServiceWithName(app *platformv1alpha1.App, eff EffectiveAppSpec, name string) *corev1.Service {
	labels := StandardLabels(app, eff)
	return &corev1.Service{
		TypeMeta: metav1.TypeMeta{
			APIVersion: corev1.SchemeGroupVersion.String(),
			Kind:       "Service",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: app.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: SelectorLabels(app),
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       eff.Port,
					TargetPort: intstr.FromString("http"),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
}

// BuildNetworkPolicy constructs a default-deny ingress/egress NetworkPolicy allowing only
// Envoy Gateway traffic, Prometheus scraping, DNS resolution, and OTel Collector export.
func BuildNetworkPolicy(app *platformv1alpha1.App, eff EffectiveAppSpec) *networkingv1.NetworkPolicy {
	tcp := corev1.ProtocolTCP
	udp := corev1.ProtocolUDP
	appPort := intstr.FromInt32(eff.Port)
	dnsPort := intstr.FromInt32(53)
	otelGRPCPort := intstr.FromInt32(4317)
	otelHTTPPort := intstr.FromInt32(4318)

	egressRules := []networkingv1.NetworkPolicyEgressRule{
		{
			To: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{labelNamespaceName: KubeSystemNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{labelK8sApp: "kube-dns"},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &udp, Port: &dnsPort},
				{Protocol: &tcp, Port: &dnsPort},
			},
		},
	}
	if eff.TracingEnabled {
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			To: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{labelNamespaceName: ObservabilityNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{labelAppName: "opentelemetry-collector"},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcp, Port: &otelGRPCPort},
				{Protocol: &tcp, Port: &otelHTTPPort},
			},
		})
	}

	return &networkingv1.NetworkPolicy{
		TypeMeta: metav1.TypeMeta{
			APIVersion: networkingv1.SchemeGroupVersion.String(),
			Kind:       "NetworkPolicy",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name,
			Namespace: app.Namespace,
			Labels:    StandardLabels(app, eff),
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: SelectorLabels(app),
			},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeIngress,
				networkingv1.PolicyTypeEgress,
			},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{
					From: []networkingv1.NetworkPolicyPeer{
						{
							NamespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{labelNamespaceName: GatewayNamespace},
							},
							PodSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									labelAppName:      "envoy",
									labelAppComponent: "proxy",
								},
							},
						},
						{
							NamespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{labelNamespaceName: MonitoringNamespace},
							},
							PodSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{labelAppName: keyPrometheus},
							},
						},
					},
					Ports: []networkingv1.NetworkPolicyPort{
						{Protocol: &tcp, Port: &appPort},
					},
				},
			},
			Egress: egressRules,
		},
	}
}

func httpRouteGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "HTTPRoute",
	}
}

func serviceMonitorGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group:   "monitoring.coreos.com",
		Version: "v1",
		Kind:    "ServiceMonitor",
	}
}

func rolloutGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group:   argoRolloutsGroup,
		Version: argoRolloutsVersion,
		Kind:    kindRollout,
	}
}

func analysisTemplateGVK() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group:   argoRolloutsGroup,
		Version: argoRolloutsVersion,
		Kind:    kindAnalysisTemplate,
	}
}

func canaryServiceName(appName string) string {
	return appName + "-canary"
}

func analysisTemplateName(appName string) string {
	return appName + "-slo"
}

func isCanary(eff EffectiveAppSpec) bool {
	return eff.RolloutStrategy == platformv1alpha1.RolloutStrategyCanary
}

var promQLLabelEscaper = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
	"\n", `\n`,
	"\r", `\r`,
)

func escapePromQLLabelValue(val string) string {
	return promQLLabelEscaper.Replace(val)
}

func toAnyMap(in map[string]string) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// BuildHPA constructs the autoscaling/v2 HorizontalPodAutoscaler targeting the App Deployment.
func BuildHPA(app *platformv1alpha1.App, eff EffectiveAppSpec) *autoscalingv2.HorizontalPodAutoscaler {
	if eff.Autoscaling == nil {
		return nil
	}
	minReplicas := eff.Autoscaling.MinReplicas
	targetCPU := int32(70)
	if eff.Autoscaling.TargetCPUUtilization != nil {
		targetCPU = *eff.Autoscaling.TargetCPUUtilization
	}

	targetRef := autoscalingv2.CrossVersionObjectReference{
		APIVersion: appsv1.SchemeGroupVersion.String(),
		Kind:       kindDeployment,
		Name:       app.Name,
	}
	if isCanary(eff) {
		targetRef.APIVersion = argoRolloutsGroup + "/" + argoRolloutsVersion
		targetRef.Kind = kindRollout
	}

	return &autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta: metav1.TypeMeta{
			APIVersion: autoscalingv2.SchemeGroupVersion.String(),
			Kind:       "HorizontalPodAutoscaler",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name,
			Namespace: app.Namespace,
			Labels:    StandardLabels(app, eff),
		},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: targetRef,
			MinReplicas:    &minReplicas,
			MaxReplicas:    eff.Autoscaling.MaxReplicas,
			Metrics: []autoscalingv2.MetricSpec{
				{
					Type: autoscalingv2.ResourceMetricSourceType,
					Resource: &autoscalingv2.ResourceMetricSource{
						Name: corev1.ResourceCPU,
						Target: autoscalingv2.MetricTarget{
							Type:               autoscalingv2.UtilizationMetricType,
							AverageUtilization: &targetCPU,
						},
					},
				},
			},
		},
	}
}

// BuildPDB constructs the policy/v1 PodDisruptionBudget keeping at least one Pod available.
func BuildPDB(app *platformv1alpha1.App, eff EffectiveAppSpec) *policyv1.PodDisruptionBudget {
	minAvailable := intstr.FromInt32(1)
	return &policyv1.PodDisruptionBudget{
		TypeMeta: metav1.TypeMeta{
			APIVersion: policyv1.SchemeGroupVersion.String(),
			Kind:       "PodDisruptionBudget",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      app.Name,
			Namespace: app.Namespace,
			Labels:    StandardLabels(app, eff),
		},
		Spec: policyv1.PodDisruptionBudgetSpec{
			MinAvailable: &minAvailable,
			Selector: &metav1.LabelSelector{
				MatchLabels: SelectorLabels(app),
			},
		},
	}
}

// BuildHTTPRoute constructs an unstructured Gateway API v1 HTTPRoute attached to platform-gateway.
func BuildHTTPRoute(app *platformv1alpha1.App, eff EffectiveAppSpec) *unstructured.Unstructured {
	if eff.Expose == nil {
		return nil
	}
	u := &unstructured.Unstructured{
		Object: map[string]any{
			keyMetadata: map[string]any{
				keyName:      app.Name,
				keyNamespace: app.Namespace,
				keyLabels:    toAnyMap(StandardLabels(app, eff)),
			},
			keySpec: map[string]any{
				"parentRefs": []any{
					map[string]any{
						keyName:      GatewayName,
						keyNamespace: GatewayNamespace,
					},
				},
				"hostnames": []any{
					eff.Expose.Host,
				},
				"rules": []any{
					map[string]any{
						"matches": []any{
							map[string]any{
								"path": map[string]any{
									"type":  "PathPrefix",
									"value": eff.Expose.Path,
								},
							},
						},
						"backendRefs": []any{
							map[string]any{
								keyKind: "Service",
								keyName: app.Name,
								"port":  int64(eff.Port),
							},
						},
					},
				},
			},
		},
	}
	u.SetGroupVersionKind(httpRouteGVK())
	return u
}

// BuildServiceMonitor constructs an unstructured Prometheus Operator v1 ServiceMonitor.
func BuildServiceMonitor(app *platformv1alpha1.App, eff EffectiveAppSpec) *unstructured.Unstructured {
	u := &unstructured.Unstructured{
		Object: map[string]any{
			keyMetadata: map[string]any{
				keyName:      app.Name,
				keyNamespace: app.Namespace,
				keyLabels:    toAnyMap(StandardLabels(app, eff)),
			},
			keySpec: map[string]any{
				"selector": map[string]any{
					"matchLabels": toAnyMap(SelectorLabels(app)),
				},
				"endpoints": []any{
					map[string]any{
						"port":      eff.MetricsPortName,
						"path":      eff.MetricsPath,
						keyInterval: eff.MetricsInterval,
					},
				},
			},
		},
	}
	u.SetGroupVersionKind(serviceMonitorGVK())
	return u
}

// BuildRollout constructs an unstructured argoproj.io/v1alpha1 Rollout matching
// the exact pod security context, probes, resources, env, and labels of BuildDeployment.
// When eff.Autoscaling is set, spec.replicas is omitted so HPA owns scaling.
// Traffic routing plugin config is intentionally omitted by default so basic replica-ratio
// canary rollouts work without installing external traffic-router binaries.
func BuildRollout(app *platformv1alpha1.App, eff EffectiveAppSpec) (*unstructured.Unstructured, error) {
	labels := StandardLabels(app, eff)
	tpl := buildPodTemplateSpec(app, eff, labels)
	tplMap, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&tpl)
	if err != nil {
		return nil, fmt.Errorf("convert rollout pod template to unstructured: %w", err)
	}
	if metaMap, ok := tplMap[keyMetadata].(map[string]any); ok {
		delete(metaMap, "creationTimestamp")
	}

	steps := make([]any, 0, len(eff.CanarySteps))
	for _, s := range eff.CanarySteps {
		switch {
		case s.SetWeight != nil:
			steps = append(steps, map[string]any{
				"setWeight": int64(*s.SetWeight),
			})
		case s.Pause != nil:
			pauseMap := map[string]any{}
			if s.Pause.Duration != "" {
				pauseMap["duration"] = s.Pause.Duration
			}
			steps = append(steps, map[string]any{
				"pause": pauseMap,
			})
		}
	}

	canary := map[string]any{
		"canaryService": canaryServiceName(app.Name),
		"stableService": app.Name,
		"steps":         steps,
	}
	if eff.AnalysisEnabled {
		analysis := map[string]any{
			"templates": []any{
				map[string]any{
					"templateName": analysisTemplateName(app.Name),
				},
			},
		}
		if len(eff.CanarySteps) > 1 {
			analysis["startingStep"] = int64(1)
		}
		canary["analysis"] = analysis
	}

	spec := map[string]any{
		"selector": map[string]any{
			"matchLabels": toAnyMap(SelectorLabels(app)),
		},
		"template": tplMap,
		"strategy": map[string]any{
			"canary": canary,
		},
	}
	if eff.Autoscaling == nil && eff.Replicas != nil {
		spec["replicas"] = int64(*eff.Replicas)
	}

	u := &unstructured.Unstructured{
		Object: map[string]any{
			keyMetadata: map[string]any{
				keyName:      app.Name,
				keyNamespace: app.Namespace,
				keyLabels:    toAnyMap(labels),
			},
			keySpec: spec,
		},
	}
	u.SetGroupVersionKind(rolloutGVK())
	return u, nil
}

// BuildAnalysisTemplate constructs an unstructured argoproj.io/v1alpha1 AnalysisTemplate
// querying Prometheus for namespace+app scoped 5xx error rate and p95 latency SLOs.
func BuildAnalysisTemplate(app *platformv1alpha1.App, eff EffectiveAppSpec) *unstructured.Unstructured {
	if !isCanary(eff) || !eff.AnalysisEnabled {
		return nil
	}

	ns := escapePromQLLabelValue(app.Namespace)
	job := escapePromQLLabelValue(app.Name)

	// Queries direct sample-app metrics (matching observability/alerts/slo-rules.yaml definitions)
	// so analysis works even when standalone recording rules are not installed.
	errQuery := fmt.Sprintf(
		`1 - (sum(rate(http_requests_total{namespace="%s",job="%s",status!~"5.."}[5m])) / (sum(rate(http_requests_total{namespace="%s",job="%s"}[5m])) > 0))`,
		ns, job, ns, job,
	)
	latQuery := fmt.Sprintf(
		`histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{namespace="%s",job="%s"}[5m]))) * 1000`,
		ns, job,
	)

	u := &unstructured.Unstructured{
		Object: map[string]any{
			keyMetadata: map[string]any{
				keyName:      analysisTemplateName(app.Name),
				keyNamespace: app.Namespace,
				keyLabels:    toAnyMap(StandardLabels(app, eff)),
			},
			keySpec: map[string]any{
				"metrics": []any{
					map[string]any{
						keyName:            "error-rate",
						keyInterval:        DefaultMetricsInterval,
						"count":            int64(3),
						"failureLimit":     int64(1),
						"successCondition": fmt.Sprintf("len(result) == 0 || isNaN(result[0]) || result[0] <= %s", eff.AnalysisMaxErrorRate),
						"provider": map[string]any{
							keyPrometheus: map[string]any{
								"address": DefaultPrometheusURL,
								"query":   errQuery,
							},
						},
					},
					map[string]any{
						keyName:            "p95-latency-ms",
						keyInterval:        DefaultMetricsInterval,
						"count":            int64(3),
						"failureLimit":     int64(1),
						"successCondition": fmt.Sprintf("len(result) == 0 || isNaN(result[0]) || result[0] <= %d", eff.AnalysisMaxP95Latency),
						"provider": map[string]any{
							keyPrometheus: map[string]any{
								"address": DefaultPrometheusURL,
								"query":   latQuery,
							},
						},
					},
				},
			},
		},
	}
	u.SetGroupVersionKind(analysisTemplateGVK())
	return u
}
