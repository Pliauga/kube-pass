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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

var _ = Describe("App Controller", func() {
	const namespace = "default"
	var counter int

	nextName := func(prefix string) string {
		counter++
		return fmt.Sprintf("%s-%d", prefix, counter)
	}

	newReconciler := func() (*AppReconciler, *events.FakeRecorder) {
		rec := events.NewFakeRecorder(10)
		return &AppReconciler{
			Client:   k8sClient,
			Scheme:   k8sClient.Scheme(),
			Recorder: rec,
		}, rec
	}

	reconcileTwice := func(r *AppReconciler, key types.NamespacedName) reconcile.Result {
		// First pass adds finalizer; second pass applies children and patches status.
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		return res
	}

	It("creates owned resources, updates status to Ready, reverts drift, prunes PDB, and runs finalizer on delete", func() {
		name := nextName("hello")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		replicas := int32(2)
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
			},
			Spec: platformv1alpha1.AppSpec{
				Image:    testImage,
				Port:     8080,
				Owner:    testOwner,
				Replicas: &replicas,
				Metrics:  &platformv1alpha1.MetricsSpec{Enabled: new(false)},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, recorder := newReconciler()
		reconcileTwice(reconciler, key)

		// Verify finalizer and child objects (Deployment, Service, NetworkPolicy, PDB) exist with owner refs.
		var created platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		Expect(created.Finalizers).To(ContainElement(platformv1alpha1.FinalizerName))
		Expect(created.Status.Phase).To(Equal(platformv1alpha1.PhaseProgressing))
		Expect(created.Status.ManagedResources).To(HaveLen(4))

		var dep appsv1.Deployment
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		Expect(*dep.Spec.Replicas).To(Equal(int32(2)))
		Expect(metav1.IsControlledBy(&dep, &created)).To(BeTrue())

		var svc corev1.Service
		Expect(k8sClient.Get(ctx, key, &svc)).To(Succeed())
		Expect(metav1.IsControlledBy(&svc, &created)).To(BeTrue())

		var np networkingv1.NetworkPolicy
		Expect(k8sClient.Get(ctx, key, &np)).To(Succeed())
		Expect(metav1.IsControlledBy(&np, &created)).To(BeTrue())

		var pdb policyv1.PodDisruptionBudget
		Expect(k8sClient.Get(ctx, key, &pdb)).To(Succeed())
		Expect(metav1.IsControlledBy(&pdb, &created)).To(BeTrue())
		Expect(pdb.Spec.MinAvailable.IntVal).To(Equal(int32(1)))

		// Simulate kubelet reporting 2/2 available replicas -> App becomes Ready.
		dep.Status.Replicas = 2
		dep.Status.ReadyReplicas = 2
		dep.Status.UpdatedReplicas = 2
		dep.Status.AvailableReplicas = 2
		Expect(k8sClient.Status().Update(ctx, &dep)).To(Succeed())

		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		Expect(created.Status.Phase).To(Equal(platformv1alpha1.PhaseReady))
		Expect(meta.IsStatusConditionTrue(created.Status.Conditions, platformv1alpha1.ConditionReady)).To(BeTrue())

		// Drift test: manually mutate Deployment replicas and image, reconcile must revert both.
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		driftedReplicas := int32(5)
		dep.Spec.Replicas = &driftedReplicas
		dep.Spec.Template.Spec.Containers[0].Image = "ghcr.io/pliauga/drifted:9.9.9"
		Expect(k8sClient.Update(ctx, &dep)).To(Succeed())

		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		Expect(*dep.Spec.Replicas).To(Equal(int32(2)))
		Expect(dep.Spec.Template.Spec.Containers[0].Image).To(Equal(testImage))

		// Scale down to 1 replica and update image -> child Deployment updates and PDB is pruned.
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		one := int32(1)
		created.Spec.Replicas = &one
		created.Spec.Image = "ghcr.io/pliauga/sample-app:0.2.0"
		Expect(k8sClient.Update(ctx, &created)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		Expect(dep.Spec.Template.Spec.Containers[0].Image).To(Equal("ghcr.io/pliauga/sample-app:0.2.0"))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &pdb))).To(BeTrue())

		// Delete runs finalizer cleanup, emits Deprovisioning event, and removes App.
		Expect(k8sClient.Delete(ctx, &created)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &created))).To(BeTrue())

		Eventually(recorder.Events).Should(Receive(ContainSubstring("Deprovisioning")))
	})

	It("manages HPA and PDB when autoscaling is enabled and prunes them when disabled", func() {
		name := nextName("hpa-app")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		targetCPU := int32(75)
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Autoscaling: &platformv1alpha1.AutoscalingSpec{
					MinReplicas:          2,
					MaxReplicas:          5,
					TargetCPUUtilization: &targetCPU,
				},
				Metrics: &platformv1alpha1.MetricsSpec{Enabled: new(false)},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, _ := newReconciler()
		reconcileTwice(reconciler, key)

		var created platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		Expect(created.Status.ManagedResources).To(HaveLen(5))

		var hpa autoscalingv2.HorizontalPodAutoscaler
		Expect(k8sClient.Get(ctx, key, &hpa)).To(Succeed())
		Expect(metav1.IsControlledBy(&hpa, &created)).To(BeTrue())
		Expect(*hpa.Spec.MinReplicas).To(Equal(int32(2)))
		Expect(hpa.Spec.MaxReplicas).To(Equal(int32(5)))

		var pdb policyv1.PodDisruptionBudget
		Expect(k8sClient.Get(ctx, key, &pdb)).To(Succeed())
		Expect(metav1.IsControlledBy(&pdb, &created)).To(BeTrue())

		// Simulate HPA scaling Deployment to 4 replicas; reconcile must not revert replicas.
		var dep appsv1.Deployment
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		scaled := int32(4)
		dep.Spec.Replicas = &scaled
		Expect(k8sClient.Update(ctx, &dep)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		Expect(*dep.Spec.Replicas).To(Equal(int32(4)))

		// Disable autoscaling -> switch to fixed 1 replica -> HPA and PDB are pruned.
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		one := int32(1)
		created.Spec.Autoscaling = nil
		created.Spec.Replicas = &one
		Expect(k8sClient.Update(ctx, &created)).To(Succeed())

		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &hpa))).To(BeTrue())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &pdb))).To(BeTrue())

		Expect(k8sClient.Delete(ctx, &created)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})

	It("marks App Degraded with MissingCRD and requeues after 30s when HTTPRoute CRD is absent", func() {
		name := nextName("missing-crd")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:   testImage,
				Port:    8080,
				Owner:   testOwner,
				Expose:  &platformv1alpha1.ExposeSpec{Host: testHost, Path: "/"},
				Metrics: &platformv1alpha1.MetricsSpec{Enabled: new(false)},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, recorder := newReconciler()
		res := reconcileTwice(reconciler, key)
		Expect(res.RequeueAfter).To(Equal(30 * time.Second))

		var got platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseDegraded))
		deg := meta.FindStatusCondition(got.Status.Conditions, platformv1alpha1.ConditionDegraded)
		Expect(deg).NotTo(BeNil())
		Expect(deg.Status).To(Equal(metav1.ConditionTrue))
		Expect(deg.Reason).To(Equal(reasonMissingCRD))
		Eventually(recorder.Events).Should(Receive(ContainSubstring(reasonMissingCRD)))

		Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})

	It("sets PolicyCompliant=Unknown without blocking Ready when WatchPolicyReports is enabled and CRD is absent", func() {
		name := nextName("policy-opt")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		one := int32(1)
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:    testImage,
				Port:     8080,
				Owner:    testOwner,
				Replicas: &one,
				Metrics:  &platformv1alpha1.MetricsSpec{Enabled: new(false)},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, _ := newReconciler()
		reconciler.WatchPolicyReports = true
		reconcileTwice(reconciler, key)

		var dep appsv1.Deployment
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		dep.Status.Replicas = 1
		dep.Status.ReadyReplicas = 1
		dep.Status.UpdatedReplicas = 1
		dep.Status.AvailableReplicas = 1
		Expect(k8sClient.Status().Update(ctx, &dep)).To(Succeed())

		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		var got platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseReady))
		Expect(meta.IsStatusConditionTrue(got.Status.Conditions, platformv1alpha1.ConditionReady)).To(BeTrue())
		pol := meta.FindStatusCondition(got.Status.Conditions, platformv1alpha1.ConditionPolicyCompliant)
		Expect(pol).NotTo(BeNil())
		Expect(pol.Status).To(Equal(metav1.ConditionUnknown))
		Expect(pol.Reason).To(Equal(reasonPolicyReportCRDUnavailable))

		Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects invalid specs via CRD CEL validation", func() {
		latest := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-latest"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: "ghcr.io/pliauga/sample-app:latest",
				Port:  8080,
				Owner: testOwner,
			},
		}
		Expect(k8sClient.Create(ctx, latest)).NotTo(Succeed())

		untagged := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-untagged"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: "ghcr.io/pliauga/sample-app",
				Port:  8080,
				Owner: testOwner,
			},
		}
		Expect(k8sClient.Create(ctx, untagged)).NotTo(Succeed())

		r := int32(2)
		both := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-both"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:       testImage,
				Port:        8080,
				Owner:       testOwner,
				Replicas:    &r,
				Autoscaling: &platformv1alpha1.AutoscalingSpec{MinReplicas: 2, MaxReplicas: 4},
			},
		}
		Expect(k8sClient.Create(ctx, both)).NotTo(Succeed())

		inverted := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-hpa"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:       testImage,
				Port:        8080,
				Owner:       testOwner,
				Autoscaling: &platformv1alpha1.AutoscalingSpec{MinReplicas: 5, MaxReplicas: 2},
			},
		}
		Expect(k8sClient.Create(ctx, inverted)).NotTo(Succeed())

		upperLatest := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-latest-upper"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: "ghcr.io/pliauga/sample-app:LATEST",
				Port:  8080,
				Owner: testOwner,
			},
		}
		Expect(k8sClient.Create(ctx, upperLatest)).NotTo(Succeed())

		badSA := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-sa"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:              testImage,
				Port:               8080,
				Owner:              testOwner,
				ServiceAccountName: "INVALID_SA",
			},
		}
		Expect(k8sClient.Create(ctx, badSA)).NotTo(Succeed())

		badInterval := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-interval"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:   testImage,
				Port:    8080,
				Owner:   testOwner,
				Metrics: &platformv1alpha1.MetricsSpec{Interval: "5x"},
			},
		}
		Expect(k8sClient.Create(ctx, badInterval)).NotTo(Succeed())
	})

	It("marks App Degraded without hot-looping on deterministic runtime validation errors", func() {
		name := nextName("dup-env")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Env: []corev1.EnvVar{
					{Name: testEnvLogLevel, Value: "info"},
					{Name: testEnvLogLevel, Value: "debug"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, recorder := newReconciler()
		reconcileTwice(reconciler, key)

		var got platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseDegraded))
		Expect(meta.IsStatusConditionTrue(got.Status.Conditions, platformv1alpha1.ConditionDegraded)).To(BeTrue())
		Eventually(recorder.Events).Should(Receive(ContainSubstring(reasonInvalidSpec)))

		// Cleanup
		Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})

	It("degrades gracefully with MissingCRD when strategy=canary and Rollouts CRD is absent, preserving existing Deployment", func() {
		name := nextName("canary-missing-crd")
		key := types.NamespacedName{Name: name, Namespace: namespace}
		enabled := true
		app := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:   testImage,
				Port:    8080,
				Owner:   testOwner,
				Metrics: &platformv1alpha1.MetricsSpec{Enabled: new(false)},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, recorder := newReconciler()
		reconcileTwice(reconciler, key)

		var dep appsv1.Deployment
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())

		// Switch existing App from Deployment to canary without Rollouts CRD installed.
		var got platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &got)).To(Succeed())
		got.Spec.Rollout = &platformv1alpha1.RolloutSpec{
			Strategy: platformv1alpha1.RolloutStrategyCanary,
			Analysis: &platformv1alpha1.RolloutAnalysisSpec{Enabled: &enabled},
		}
		Expect(k8sClient.Update(ctx, &got)).To(Succeed())

		res, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(Equal(30 * time.Second))

		Expect(k8sClient.Get(ctx, key, &got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal(platformv1alpha1.PhaseDegraded))
		deg := meta.FindStatusCondition(got.Status.Conditions, platformv1alpha1.ConditionDegraded)
		Expect(deg).NotTo(BeNil())
		Expect(deg.Status).To(Equal(metav1.ConditionTrue))
		Expect(deg.Reason).To(Equal(reasonMissingCRD))
		Eventually(recorder.Events).Should(Receive(ContainSubstring(reasonMissingCRD)))

		// Existing Deployment must remain intact when Rollout CRD is unavailable.
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())

		Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects invalid rollout specs via CRD CEL and schema validation", func() {
		badStrategy := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-rollout-strategy"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image:   testImage,
				Port:    8080,
				Owner:   testOwner,
				Rollout: &platformv1alpha1.RolloutSpec{Strategy: "bluegreen"},
			},
		}
		Expect(k8sClient.Create(ctx, badStrategy)).NotTo(Succeed())

		w101 := int32(101)
		badWeight := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-rollout-weight"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Rollout: &platformv1alpha1.RolloutSpec{
					Strategy: platformv1alpha1.RolloutStrategyCanary,
					Steps:    []platformv1alpha1.CanaryStep{{SetWeight: &w101}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, badWeight)).NotTo(Succeed())

		w20 := int32(20)
		bothStep := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-rollout-step-both"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Rollout: &platformv1alpha1.RolloutSpec{
					Strategy: platformv1alpha1.RolloutStrategyCanary,
					Steps: []platformv1alpha1.CanaryStep{{
						SetWeight: &w20,
						Pause:     &platformv1alpha1.RolloutPause{Duration: "10s"},
					}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, bothStep)).NotTo(Succeed())

		badErrRate := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-rollout-err"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Rollout: &platformv1alpha1.RolloutSpec{
					Strategy: platformv1alpha1.RolloutStrategyCanary,
					Analysis: &platformv1alpha1.RolloutAnalysisSpec{
						Enabled:      new(true),
						MaxErrorRate: "1.5",
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, badErrRate)).NotTo(Succeed())

		zeroLat := int32(0)
		badLat := &platformv1alpha1.App{
			ObjectMeta: metav1.ObjectMeta{Name: nextName("bad-rollout-lat"), Namespace: namespace},
			Spec: platformv1alpha1.AppSpec{
				Image: testImage,
				Port:  8080,
				Owner: testOwner,
				Rollout: &platformv1alpha1.RolloutSpec{
					Strategy: platformv1alpha1.RolloutStrategyCanary,
					Analysis: &platformv1alpha1.RolloutAnalysisSpec{
						Enabled:         new(true),
						MaxP95LatencyMs: &zeroLat,
					},
				},
			},
		}
		Expect(k8sClient.Create(ctx, badLat)).NotTo(Succeed())
	})
})
