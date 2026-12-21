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
	"math"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	costMetricsNamespace = "cost-metrics-test"
	ownerFinops          = "team-finops"
	ownerPlatform        = "team-platform"
	costTierBatch        = "batch"
)

type gatheredGauge struct {
	labels map[string]string
	value  float64
}

func gatherAppGauges(t *testing.T, metricName, appName string) []gatheredGauge {
	t.Helper()
	families, err := ctrlmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather metrics: %v", err)
	}
	var out []gatheredGauge
	for _, mf := range families {
		if mf.GetName() != metricName {
			continue
		}
		for _, m := range mf.GetMetric() {
			labels := make(map[string]string, len(m.GetLabel()))
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels[keyNamespace] == costMetricsNamespace && labels[keyApp] == appName {
				out = append(out, gatheredGauge{
					labels: labels,
					value:  m.GetGauge().GetValue(),
				})
			}
		}
	}
	return out
}

func assertApprox(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s: got %v, want %v", label, got, want)
	}
}

func TestAppCostAllocationMetrics(t *testing.T) {
	replicas := int32(3)
	app := &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "billing-api",
			Namespace: costMetricsNamespace,
		},
		Spec: platformv1alpha1.AppSpec{
			Image:    testImage,
			Port:     8080,
			Owner:    ownerFinops,
			Replicas: &replicas,
			Resources: corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("250m"),
					corev1.ResourceMemory: resource.MustParse("512Mi"),
				},
			},
			CostTier: DefaultCostTier,
		},
	}
	otherApp := &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "other-api",
			Namespace: costMetricsNamespace,
		},
		Spec: platformv1alpha1.AppSpec{
			Image: testImage,
			Port:  8080,
			Owner: "team-core",
		},
	}
	t.Cleanup(func() {
		DeleteAppMetrics(app)
		DeleteAppMetrics(otherApp)
	})

	eff := ApplyDefaults(app.Spec)
	otherEff := ApplyDefaults(otherApp.Spec)

	RecordAppStatus(app, eff, true)
	RecordAppStatus(otherApp, otherEff, true)

	cpuSeries := gatherAppGauges(t, metricAppRequestedCPUCores, app.Name)
	memSeries := gatherAppGauges(t, metricAppRequestedMemoryBytes, app.Name)
	if len(cpuSeries) != 1 || len(memSeries) != 1 {
		t.Fatalf("expected 1 series each for cpu/mem, got cpu=%d mem=%d", len(cpuSeries), len(memSeries))
	}
	assertApprox(t, "cpu default 3x250m", cpuSeries[0].value, 0.75)
	assertApprox(t, "mem default 3x512Mi", memSeries[0].value, 3*512*1024*1024)
	if cpuSeries[0].labels[labelOwner] != ownerFinops || cpuSeries[0].labels[keyCostTier] != DefaultCostTier {
		t.Fatalf("unexpected cpu labels: %+v", cpuSeries[0].labels)
	}
	if memSeries[0].labels[labelOwner] != ownerFinops || memSeries[0].labels[keyCostTier] != DefaultCostTier {
		t.Fatalf("unexpected mem labels: %+v", memSeries[0].labels)
	}

	// Default resources (100m CPU, 128Mi memory) with default 1 replica.
	otherCPU := gatherAppGauges(t, metricAppRequestedCPUCores, otherApp.Name)
	otherMem := gatherAppGauges(t, metricAppRequestedMemoryBytes, otherApp.Name)
	if len(otherCPU) != 1 || len(otherMem) != 1 {
		t.Fatalf("expected 1 series each for otherApp, got cpu=%d mem=%d", len(otherCPU), len(otherMem))
	}
	assertApprox(t, "other cpu 1x100m", otherCPU[0].value, 0.1)
	assertApprox(t, "other mem 1x128Mi", otherMem[0].value, 128*1024*1024)

	// Changing owner/cost_tier and scaling live replicas must replace stale label series.
	eff.Owner = ownerPlatform
	eff.CostTier = costTierBatch
	recordAppStatus(app, eff, true, 4)

	cpuSeries = gatherAppGauges(t, metricAppRequestedCPUCores, app.Name)
	memSeries = gatherAppGauges(t, metricAppRequestedMemoryBytes, app.Name)
	if len(cpuSeries) != 1 || len(memSeries) != 1 {
		t.Fatalf("expected stale label series removed leaving 1 each, got cpu=%d mem=%d", len(cpuSeries), len(memSeries))
	}
	assertApprox(t, "cpu scaled 4x250m", cpuSeries[0].value, 1.0)
	assertApprox(t, "mem scaled 4x512Mi", memSeries[0].value, 4*512*1024*1024)
	if cpuSeries[0].labels[labelOwner] != ownerPlatform || cpuSeries[0].labels[keyCostTier] != costTierBatch {
		t.Fatalf("unexpected updated cpu labels: %+v", cpuSeries[0].labels)
	}

	// Scaled to zero reports 0 requested resources.
	recordAppStatus(app, eff, true, 0)
	cpuSeries = gatherAppGauges(t, metricAppRequestedCPUCores, app.Name)
	memSeries = gatherAppGauges(t, metricAppRequestedMemoryBytes, app.Name)
	if len(cpuSeries) != 1 || len(memSeries) != 1 {
		t.Fatalf("expected 1 series each at zero replicas, got cpu=%d mem=%d", len(cpuSeries), len(memSeries))
	}
	assertApprox(t, "cpu 0 replicas", cpuSeries[0].value, 0)
	assertApprox(t, "mem 0 replicas", memSeries[0].value, 0)

	// DeleteAppMetrics removes all series for app without touching otherApp.
	DeleteAppMetrics(app)
	for _, metricName := range []string{
		metricAppInfo,
		metricAppReady,
		metricAppRequestedCPUCores,
		metricAppRequestedMemoryBytes,
	} {
		if got := gatherAppGauges(t, metricName, app.Name); len(got) != 0 {
			t.Fatalf("expected %s series deleted for app, got %+v", metricName, got)
		}
	}
	if len(gatherAppGauges(t, metricAppRequestedCPUCores, otherApp.Name)) != 1 {
		t.Fatalf("expected otherApp cpu series preserved after deleting app")
	}
	if len(gatherAppGauges(t, metricAppRequestedMemoryBytes, otherApp.Name)) != 1 {
		t.Fatalf("expected otherApp mem series preserved after deleting app")
	}
}
