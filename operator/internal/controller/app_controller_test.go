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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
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

	reconcileTwice := func(r *AppReconciler, key types.NamespacedName) {
		// First pass adds finalizer; second pass applies children and patches status.
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	}

	It("creates owned resources, updates status to Ready, reverts drift, and runs finalizer on delete", func() {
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
				Expose:   &platformv1alpha1.ExposeSpec{Host: testHost, Path: "/"},
			},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		reconciler, recorder := newReconciler()
		reconcileTwice(reconciler, key)

		// Verify finalizer and child objects exist with controller owner reference.
		var created platformv1alpha1.App
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		Expect(created.Finalizers).To(ContainElement(platformv1alpha1.FinalizerName))
		Expect(created.Status.Phase).To(Equal(platformv1alpha1.PhaseProgressing))
		Expect(created.Status.URL).To(Equal("http://hello.local/"))
		Expect(created.Status.ManagedResources).To(HaveLen(3))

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

		// Update spec image -> child Deployment updates.
		Expect(k8sClient.Get(ctx, key, &created)).To(Succeed())
		created.Spec.Image = "ghcr.io/pliauga/sample-app:0.2.0"
		Expect(k8sClient.Update(ctx, &created)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, key, &dep)).To(Succeed())
		Expect(dep.Spec.Template.Spec.Containers[0].Image).To(Equal("ghcr.io/pliauga/sample-app:0.2.0"))

		// Delete runs finalizer cleanup, emits Deprovisioning event, and removes App.
		Expect(k8sClient.Delete(ctx, &created)).To(Succeed())
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key, &created))).To(BeTrue())

		Eventually(recorder.Events).Should(Receive(ContainSubstring("Deprovisioning")))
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
					{Name: "LOG_LEVEL", Value: "info"},
					{Name: "LOG_LEVEL", Value: "debug"},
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
		Eventually(recorder.Events).Should(Receive(ContainSubstring("InvalidSpec")))

		// Cleanup
		Expect(k8sClient.Delete(ctx, &got)).To(Succeed())
		_, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
	})
})
