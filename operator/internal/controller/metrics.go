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
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	keyCostTier = "cost_tier"

	metricAppInfo                 = "kube_paas_app_info"
	metricAppReady                = "kube_paas_app_ready"
	metricAppRequestedCPUCores    = "kube_paas_app_requested_cpu_cores"
	metricAppRequestedMemoryBytes = "kube_paas_app_requested_memory_bytes"
)

var (
	registerMetricsOnce sync.Once

	appInfoGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: metricAppInfo,
			Help: "Informational metric describing each reconciled App resource.",
		},
		[]string{keyNamespace, keyApp, labelOwner, keyCostTier},
	)

	appReadyGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: metricAppReady,
			Help: "Indicates whether an App is Ready (1) or not Ready (0).",
		},
		[]string{keyNamespace, keyApp},
	)

	appRequestedCPUCoresGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: metricAppRequestedCPUCores,
			Help: "Total requested CPU cores for a reconciled App across its desired replicas.",
		},
		[]string{keyNamespace, keyApp, labelOwner, keyCostTier},
	)

	appRequestedMemoryBytesGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: metricAppRequestedMemoryBytes,
			Help: "Total requested memory in bytes for a reconciled App across its desired replicas.",
		},
		[]string{keyNamespace, keyApp, labelOwner, keyCostTier},
	)

	appDeprovisionsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "kube_paas_app_deprovisions_total",
			Help: "Total number of App deprovisioning finalizer executions.",
		},
		[]string{keyNamespace},
	)

	reconcileDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "kube_paas_reconcile_duration_seconds",
			Help:    "Duration of App reconciliations in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{keyResult},
	)
)

func init() {
	registerMetrics()
}

func registerMetrics() {
	registerMetricsOnce.Do(func() {
		ctrlmetrics.Registry.MustRegister(
			appInfoGauge,
			appReadyGauge,
			appRequestedCPUCoresGauge,
			appRequestedMemoryBytesGauge,
			appDeprovisionsTotal,
			reconcileDurationSeconds,
		)
	})
}

// RecordReconcile observes the duration of a reconcile attempt partitioned by outcome.
func RecordReconcile(result string, dur time.Duration) {
	reconcileDurationSeconds.WithLabelValues(result).Observe(dur.Seconds())
}

// RecordAppStatus updates informational, readiness, and resource cost gauges for a reconciled App.
func RecordAppStatus(app *platformv1alpha1.App, eff EffectiveAppSpec, ready bool) {
	recordAppStatus(app, eff, ready, eff.EffectiveMinReplicaNum)
}

func recordAppStatus(app *platformv1alpha1.App, eff EffectiveAppSpec, ready bool, replicas int32) {
	match := prometheus.Labels{
		keyNamespace: app.Namespace,
		keyApp:       app.Name,
	}
	appInfoGauge.DeletePartialMatch(match)
	appInfoGauge.WithLabelValues(app.Namespace, app.Name, eff.Owner, eff.CostTier).Set(1)

	readyVal := 0.0
	if ready {
		readyVal = 1.0
	}
	appReadyGauge.WithLabelValues(app.Namespace, app.Name).Set(readyVal)

	cpuCores, memBytes := requestedResources(eff, replicas)
	appRequestedCPUCoresGauge.DeletePartialMatch(match)
	appRequestedCPUCoresGauge.WithLabelValues(app.Namespace, app.Name, eff.Owner, eff.CostTier).Set(cpuCores)

	appRequestedMemoryBytesGauge.DeletePartialMatch(match)
	appRequestedMemoryBytesGauge.WithLabelValues(app.Namespace, app.Name, eff.Owner, eff.CostTier).Set(memBytes)
}

func requestedResources(eff EffectiveAppSpec, replicas int32) (cpuCores, memBytes float64) {
	if replicas <= 0 {
		return 0, 0
	}
	if qty, ok := eff.Resources.Requests[corev1.ResourceCPU]; ok {
		cpuCores = float64(qty.MilliValue()) / 1000.0 * float64(replicas)
	}
	if qty, ok := eff.Resources.Requests[corev1.ResourceMemory]; ok {
		memBytes = float64(qty.Value()) * float64(replicas)
	}
	return cpuCores, memBytes
}

// RecordDeprovision increments the deprovisioning counter for a namespace.
func RecordDeprovision(namespace string) {
	appDeprovisionsTotal.WithLabelValues(namespace).Inc()
}

// DeleteAppMetrics removes per-App gauge series after deletion completes.
func DeleteAppMetrics(app *platformv1alpha1.App) {
	match := prometheus.Labels{
		keyNamespace: app.Namespace,
		keyApp:       app.Name,
	}
	appInfoGauge.DeletePartialMatch(match)
	appReadyGauge.DeleteLabelValues(app.Namespace, app.Name)
	appRequestedCPUCoresGauge.DeletePartialMatch(match)
	appRequestedMemoryBytesGauge.DeletePartialMatch(match)
}
