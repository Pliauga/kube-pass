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
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	// FieldOwner identifies Server-Side Apply ownership for drift reversion.
	FieldOwner = "kube-paas-operator"
)

// AppReconciler reconciles an App object and owns its generated platform resources.
type AppReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder
}

// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;list;watch;create;update;patch;delete

// Reconcile drives cluster state toward the desired App spec using Server-Side Apply.
func (r *AppReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	baseLogger := logf.FromContext(ctx)

	var app platformv1alpha1.App
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	log := baseLogger.WithValues(
		"app", app.Name,
		"namespace", app.Namespace,
		"generation", app.Generation,
	)

	eff := ApplyDefaults(app.Spec)

	if !app.DeletionTimestamp.IsZero() {
		return r.handleDeletion(ctx, &app, eff, log)
	}

	if !controllerutil.ContainsFinalizer(&app, platformv1alpha1.FinalizerName) {
		patch := client.MergeFrom(app.DeepCopy())
		controllerutil.AddFinalizer(&app, platformv1alpha1.FinalizerName)
		if err := r.Patch(ctx, &app, patch); err != nil {
			return ctrl.Result{}, err
		}
		log.Info("added finalizer", "finalizer", platformv1alpha1.FinalizerName)
		return ctrl.Result{}, nil
	}

	if err := ValidateSpec(app.Spec, eff); err != nil {
		if valErr, ok := errors.AsType[*ValidationError](err); ok {
			r.emitEvent(&app, corev1.EventTypeWarning, "InvalidSpec", "Validate", valErr.Message)
			if statusErr := r.patchStatus(ctx, &app, BuildStatus(&app, eff, nil, nil, valErr, "InvalidSpec")); statusErr != nil {
				return ctrl.Result{}, statusErr
			}
			// Do not hot-loop on deterministic user validation errors.
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	dep := BuildDeployment(&app, eff)
	svc := BuildService(&app, eff)
	np := BuildNetworkPolicy(&app, eff)

	children := []client.Object{dep, svc, np}
	managed := make([]platformv1alpha1.ManagedResource, 0, len(children))
	for _, child := range children {
		if err := controllerutil.SetControllerReference(&app, child, r.Scheme); err != nil {
			return ctrl.Result{}, fmt.Errorf("set owner reference on %T: %w", child, err)
		}
		if err := r.applyObject(ctx, child); err != nil {
			r.emitEvent(&app, corev1.EventTypeWarning, "ReconcileError", "Apply", err.Error())
			_ = r.patchStatus(ctx, &app, BuildStatus(&app, eff, nil, managed, err, "ReconcileError"))
			return ctrl.Result{}, err
		}
		managed = append(managed, platformv1alpha1.ManagedResource{
			Kind: child.GetObjectKind().GroupVersionKind().Kind,
			Name: child.GetName(),
		})
	}

	var liveDep appsv1.Deployment
	if err := r.Get(ctx, types.NamespacedName{Name: dep.Name, Namespace: dep.Namespace}, &liveDep); err != nil {
		return ctrl.Result{}, err
	}

	nextStatus := BuildStatus(&app, eff, &liveDep, managed, nil, "")
	if err := r.patchStatus(ctx, &app, nextStatus); err != nil {
		return ctrl.Result{}, err
	}

	log.Info("reconciled App", "phase", nextStatus.Phase, "managedResources", len(managed))
	return ctrl.Result{}, nil
}

func (r *AppReconciler) handleDeletion(
	ctx context.Context,
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	log interface {
		Info(msg string, keysAndValues ...any)
	},
) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(app, platformv1alpha1.FinalizerName) {
		return ctrl.Result{}, nil
	}

	// Meaningful cleanup: emit deprovisioning event and audit log before releasing GC.
	r.emitEvent(app, corev1.EventTypeNormal, "Deprovisioning", "Delete",
		"Deprovisioning App %s/%s (%d managed resources)", app.Namespace, app.Name, len(app.Status.ManagedResources))
	log.Info("deprovisioning App", "owner", eff.Owner, "managedResources", len(app.Status.ManagedResources))

	if err := r.patchStatus(ctx, app, BuildStatus(app, eff, nil, app.Status.ManagedResources, nil, "")); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}

	patch := client.MergeFrom(app.DeepCopy())
	controllerutil.RemoveFinalizer(app, platformv1alpha1.FinalizerName)
	if err := r.Patch(ctx, app, patch); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func (r *AppReconciler) applyObject(ctx context.Context, obj client.Object) error {
	data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return fmt.Errorf("convert %T to unstructured: %w", obj, err)
	}
	delete(data, "status")
	if metaMap, ok := data["metadata"].(map[string]any); ok {
		delete(metaMap, "creationTimestamp")
	}
	u := &unstructured.Unstructured{Object: data}
	u.SetGroupVersionKind(obj.GetObjectKind().GroupVersionKind())

	return r.Apply(ctx, client.ApplyConfigurationFromUnstructured(u), client.FieldOwner(FieldOwner), client.ForceOwnership)
}

func (r *AppReconciler) patchStatus(ctx context.Context, app *platformv1alpha1.App, next platformv1alpha1.AppStatus) error {
	if equality.Semantic.DeepEqual(app.Status, next) {
		return nil
	}
	base := app.DeepCopy()
	app.Status = next
	return r.Status().Patch(ctx, app, client.MergeFrom(base))
}

func (r *AppReconciler) emitEvent(obj runtime.Object, eventType, reason, action, noteFmt string, args ...any) {
	if r.Recorder == nil {
		return
	}
	r.Recorder.Eventf(obj, nil, eventType, reason, action, noteFmt, args...)
}

// SetupWithManager registers the App controller and its owned resource watches.
func (r *AppReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.App{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Named("app").
		Complete(r)
}
