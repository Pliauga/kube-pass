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
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

var (
	registerMetricsOnce sync.Once

	appInfoGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "kube_paas_app_info",
			Help: "Informational metric describing each reconciled App resource.",
		},
		[]string{keyNamespace, keyApp, "owner", "cost_tier"},
	)

	appReadyGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "kube_paas_app_ready",
			Help: "Indicates whether an App is Ready (1) or not Ready (0).",
		},
		[]string{keyNamespace, keyApp},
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
			appDeprovisionsTotal,
			reconcileDurationSeconds,
		)
	})
}

// RecordReconcile observes the duration of a reconcile attempt partitioned by outcome.
func RecordReconcile(result string, dur time.Duration) {
	reconcileDurationSeconds.WithLabelValues(result).Observe(dur.Seconds())
}

// RecordAppStatus updates informational and readiness gauges for a reconciled App.
func RecordAppStatus(app *platformv1alpha1.App, eff EffectiveAppSpec, ready bool) {
	appInfoGauge.DeletePartialMatch(prometheus.Labels{
		keyNamespace: app.Namespace,
		keyApp:       app.Name,
	})
	appInfoGauge.WithLabelValues(app.Namespace, app.Name, eff.Owner, eff.CostTier).Set(1)

	readyVal := 0.0
	if ready {
		readyVal = 1.0
	}
	appReadyGauge.WithLabelValues(app.Namespace, app.Name).Set(readyVal)
}

// RecordDeprovision increments the deprovisioning counter for a namespace.
func RecordDeprovision(namespace string) {
	appDeprovisionsTotal.WithLabelValues(namespace).Inc()
}

// DeleteAppMetrics removes per-App gauge series after deletion completes.
func DeleteAppMetrics(app *platformv1alpha1.App) {
	appInfoGauge.DeletePartialMatch(prometheus.Labels{
		keyNamespace: app.Namespace,
		keyApp:       app.Name,
	})
	appReadyGauge.DeleteLabelValues(app.Namespace, app.Name)
}
