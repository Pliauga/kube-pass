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
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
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

	reasonInvalidSpec    = "InvalidSpec"
	reasonReconcileError = "ReconcileError"
	reasonMissingCRD     = "MissingCRD"

	resultSuccess    = "success"
	resultError      = "error"
	resultMissingCRD = "missing_crd"
	resultInvalid    = "invalid_spec"
	resultDeleted    = "deleted"
	resultNotFound   = "not_found"

	missingCRDRequeueAfter   = 30 * time.Second
	cutoverRequeueAfter      = 10 * time.Second
	policyReportRequeueAfter = 2 * time.Minute
)

// AppReconciler reconciles an App object and owns its generated platform resources.
type AppReconciler struct {
	client.Client
	Scheme             *runtime.Scheme
	Recorder           events.EventRecorder
	WatchPolicyReports bool
}

// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=platform.pliauga.dev,resources=apps/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=autoscaling,resources=horizontalpodautoscalers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=policy,resources=poddisruptionbudgets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=gateway.networking.k8s.io,resources=httproutes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=monitoring.coreos.com,resources=servicemonitors,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=argoproj.io,resources=rollouts,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=argoproj.io,resources=analysistemplates,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=wgpolicyk8s.io,resources=policyreports,verbs=get;list;watch
// +kubebuilder:rbac:groups=coordination.k8s.io,resources=leases,verbs=get;list;watch;create;update;patch;delete

// Reconcile drives cluster state toward the desired App spec using Server-Side Apply.
func (r *AppReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	resultLabel := resultSuccess
	defer func() {
		RecordReconcile(resultLabel, time.Since(start))
	}()

	baseLogger := logf.FromContext(ctx)

	var app platformv1alpha1.App
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		if apierrors.IsNotFound(err) {
			resultLabel = resultNotFound
			return ctrl.Result{}, nil
		}
		resultLabel = resultError
		return ctrl.Result{}, err
	}

	log := baseLogger.WithValues(
		keyApp, app.Name,
		keyNamespace, app.Namespace,
		"generation", app.Generation,
	)

	eff := ApplyDefaults(app.Spec)

	if !app.DeletionTimestamp.IsZero() {
		if err := r.handleDeletion(ctx, &app, eff, log); err != nil {
			resultLabel = resultError
			return ctrl.Result{}, err
		}
		resultLabel = resultDeleted
		return ctrl.Result{}, nil
	}

	if !controllerutil.ContainsFinalizer(&app, platformv1alpha1.FinalizerName) {
		patch := client.MergeFrom(app.DeepCopy())
		controllerutil.AddFinalizer(&app, platformv1alpha1.FinalizerName)
		if err := r.Patch(ctx, &app, patch); err != nil {
			resultLabel = resultError
			return ctrl.Result{}, err
		}
		log.Info("added finalizer", "finalizer", platformv1alpha1.FinalizerName)
		return ctrl.Result{}, nil
	}

	if err := ValidateSpec(app.Spec, eff); err != nil {
		if valErr, ok := errors.AsType[*ValidationError](err); ok {
			resultLabel = resultInvalid
			r.emitEvent(&app, corev1.EventTypeWarning, reasonInvalidSpec, "Validate", valErr.Message)
			if statusErr := r.patchStatus(ctx, &app, BuildStatus(&app, eff, nil, nil, valErr, reasonInvalidSpec)); statusErr != nil {
				resultLabel = resultError
				return ctrl.Result{}, statusErr
			}
			RecordAppStatus(&app, eff, false)
			// Do not hot-loop on deterministic user validation errors.
			return ctrl.Result{}, nil
		}
		resultLabel = resultError
		return ctrl.Result{}, err
	}

	var workloadObj client.Object
	if isCanary(eff) {
		ro, buildErr := BuildRollout(&app, eff)
		if buildErr != nil {
			resultLabel = resultError
			return ctrl.Result{}, buildErr
		}
		workloadObj = ro
	} else {
		workloadObj = BuildDeployment(&app, eff)
	}

	managed, res, err := r.reconcileChildren(ctx, &app, eff, workloadObj)
	if res.RequeueAfter > 0 {
		resultLabel = resultMissingCRD
		return res, nil
	}
	if err != nil {
		resultLabel = resultError
		return ctrl.Result{}, err
	}

	ws, err := r.readWorkloadStatus(ctx, &app, eff)
	if err != nil {
		resultLabel = resultError
		return ctrl.Result{}, err
	}

	cutoverRequeue, err := r.pruneLegacyWorkload(ctx, &app, eff, ws)
	if err != nil {
		resultLabel = resultError
		r.emitEvent(&app, corev1.EventTypeWarning, reasonReconcileError, "Prune", err.Error())
		if statusErr := r.patchStatus(ctx, &app, BuildStatusFromWorkload(&app, eff, ws, managed, err, reasonReconcileError)); statusErr != nil {
			log.Error(statusErr, "failed to patch App status after workload cutover prune error")
		}
		RecordAppStatus(&app, eff, false)
		return ctrl.Result{}, err
	}

	nextStatus := BuildStatusFromWorkload(&app, eff, ws, managed, nil, "")
	var requeueAfter time.Duration
	if cutoverRequeue > 0 {
		requeueAfter = cutoverRequeue
	}
	if r.WatchPolicyReports {
		ps, pCond := CheckPolicyReports(ctx, r.Client, &app)
		ApplyPolicyStatus(&nextStatus, app.Generation, ps, pCond)
		if pCond.Status == metav1.ConditionUnknown && pCond.Reason == reasonPolicyReportError {
			if requeueAfter == 0 || policyReportRequeueAfter < requeueAfter {
				requeueAfter = policyReportRequeueAfter
			}
		}
	}

	if err := r.patchStatus(ctx, &app, nextStatus); err != nil {
		resultLabel = resultError
		return ctrl.Result{}, err
	}

	replicas := nextStatus.DesiredReplicas
	if replicas == 0 && eff.EffectiveMinReplicaNum > 0 {
		replicas = eff.EffectiveMinReplicaNum
	}
	recordAppStatus(&app, eff, nextStatus.Phase == platformv1alpha1.PhaseReady, replicas)
	log.Info("reconciled App", "phase", nextStatus.Phase, "managedResources", len(managed))
	return ctrl.Result{RequeueAfter: requeueAfter}, nil
}

func (r *AppReconciler) readWorkloadStatus(
	ctx context.Context,
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
) (*WorkloadStatus, error) {
	key := types.NamespacedName{Name: app.Name, Namespace: app.Namespace}
	if isCanary(eff) {
		liveRollout := unstructuredStub(rolloutGVK(), app.Namespace, app.Name)
		if err := r.Get(ctx, key, liveRollout); err != nil {
			return nil, err
		}
		return ExtractRolloutStatus(liveRollout), nil
	}

	var liveDep appsv1.Deployment
	if err := r.Get(ctx, key, &liveDep); err != nil {
		return nil, err
	}
	desired := liveDep.Status.Replicas
	if liveDep.Spec.Replicas != nil {
		desired = *liveDep.Spec.Replicas
	}
	return &WorkloadStatus{
		DesiredReplicas:   desired,
		AvailableReplicas: liveDep.Status.AvailableReplicas,
		ReadyReplicas:     liveDep.Status.ReadyReplicas,
		UpdatedReplicas:   liveDep.Status.UpdatedReplicas,
	}, nil
}

// pruneLegacyWorkload enforces safe zero-downtime cutover between Deployment and Rollout:
// the previous workload kind is deleted only after the new workload reports availableReplicas >= 1
// (or when intentionally scaled to 0).
func (r *AppReconciler) pruneLegacyWorkload(
	ctx context.Context,
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	ws *WorkloadStatus,
) (time.Duration, error) {
	readyForCutover := ws != nil && (ws.AvailableReplicas >= 1 || (eff.Replicas != nil && *eff.Replicas == 0))
	key := types.NamespacedName{Name: app.Name, Namespace: app.Namespace}

	if isCanary(eff) {
		var oldDep appsv1.Deployment
		if err := r.Get(ctx, key, &oldDep); err != nil {
			if apierrors.IsNotFound(err) {
				return 0, nil
			}
			return 0, err
		}
		if !readyForCutover {
			return cutoverRequeueAfter, nil
		}
		return 0, r.deleteIfExists(ctx, &oldDep)
	}

	oldRollout := unstructuredStub(rolloutGVK(), app.Namespace, app.Name)
	err := r.Get(ctx, key, oldRollout)
	if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
		return 0, r.pruneCanaryExtras(ctx, app)
	}
	if err != nil {
		return 0, err
	}
	if !readyForCutover {
		return cutoverRequeueAfter, nil
	}
	if delErr := r.deleteIfExists(ctx, oldRollout); delErr != nil {
		return 0, delErr
	}
	return 0, r.pruneCanaryExtras(ctx, app)
}

func (r *AppReconciler) pruneCanaryExtras(ctx context.Context, app *platformv1alpha1.App) error {
	if err := r.deleteIfExists(ctx, unstructuredStub(analysisTemplateGVK(), app.Namespace, analysisTemplateName(app.Name))); err != nil {
		return err
	}
	return r.deleteIfExists(ctx, &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: canaryServiceName(app.Name), Namespace: app.Namespace},
	})
}

func (r *AppReconciler) reconcileChildren(
	ctx context.Context,
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	workload client.Object,
) ([]platformv1alpha1.ManagedResource, ctrl.Result, error) {
	desired := make([]client.Object, 0, 9)
	var toPrune []client.Object

	if isCanary(eff) {
		if eff.AnalysisEnabled {
			desired = append(desired, BuildAnalysisTemplate(app, eff))
		} else {
			toPrune = append(toPrune, unstructuredStub(analysisTemplateGVK(), app.Namespace, analysisTemplateName(app.Name)))
		}
		desired = append(desired,
			workload,
			BuildService(app, eff),
			BuildCanaryService(app, eff),
			BuildNetworkPolicy(app, eff),
		)
	} else {
		desired = append(desired,
			workload,
			BuildService(app, eff),
			BuildNetworkPolicy(app, eff),
		)
	}

	if eff.Expose != nil {
		desired = append(desired, BuildHTTPRoute(app, eff))
	} else {
		toPrune = append(toPrune, unstructuredStub(httpRouteGVK(), app.Namespace, app.Name))
	}

	if eff.Autoscaling != nil {
		desired = append(desired, BuildHPA(app, eff))
	} else {
		toPrune = append(toPrune, &autoscalingv2.HorizontalPodAutoscaler{
			ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: app.Namespace},
		})
	}

	if eff.EffectiveMinReplicaNum >= 2 {
		desired = append(desired, BuildPDB(app, eff))
	} else {
		toPrune = append(toPrune, &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: app.Name, Namespace: app.Namespace},
		})
	}

	if eff.MetricsEnabled {
		desired = append(desired, BuildServiceMonitor(app, eff))
	} else {
		toPrune = append(toPrune, unstructuredStub(serviceMonitorGVK(), app.Namespace, app.Name))
	}

	log := logf.FromContext(ctx).WithValues(keyApp, app.Name, keyNamespace, app.Namespace)
	managed := make([]platformv1alpha1.ManagedResource, 0, len(desired))
	for _, child := range desired {
		if err := controllerutil.SetControllerReference(app, child, r.Scheme); err != nil {
			return managed, ctrl.Result{}, fmt.Errorf("set owner reference on %T: %w", child, err)
		}
		if err := r.applyObject(ctx, child); err != nil {
			if meta.IsNoMatchError(err) {
				r.emitEvent(app, corev1.EventTypeWarning, reasonMissingCRD, "Apply", err.Error())
				if statusErr := r.patchStatus(ctx, app, BuildStatus(app, eff, nil, managed, err, reasonMissingCRD)); statusErr != nil {
					log.Error(statusErr, "failed to patch App status after missing CRD")
				}
				RecordAppStatus(app, eff, false)
				return managed, ctrl.Result{RequeueAfter: missingCRDRequeueAfter}, nil
			}
			r.emitEvent(app, corev1.EventTypeWarning, reasonReconcileError, "Apply", err.Error())
			if statusErr := r.patchStatus(ctx, app, BuildStatus(app, eff, nil, managed, err, reasonReconcileError)); statusErr != nil {
				log.Error(statusErr, "failed to patch App status after apply error")
			}
			RecordAppStatus(app, eff, false)
			return managed, ctrl.Result{}, err
		}
		managed = append(managed, platformv1alpha1.ManagedResource{
			Kind: child.GetObjectKind().GroupVersionKind().Kind,
			Name: child.GetName(),
		})
	}

	for _, obj := range toPrune {
		if err := r.deleteIfExists(ctx, obj); err != nil {
			r.emitEvent(app, corev1.EventTypeWarning, reasonReconcileError, "Prune", err.Error())
			if statusErr := r.patchStatus(ctx, app, BuildStatus(app, eff, nil, managed, err, reasonReconcileError)); statusErr != nil {
				log.Error(statusErr, "failed to patch App status after prune error")
			}
			RecordAppStatus(app, eff, false)
			return managed, ctrl.Result{}, err
		}
	}

	return managed, ctrl.Result{}, nil
}

func unstructuredStub(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

func (r *AppReconciler) deleteIfExists(ctx context.Context, obj client.Object) error {
	err := r.Delete(ctx, obj)
	if err == nil || apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return nil
	}
	return err
}

func (r *AppReconciler) handleDeletion(
	ctx context.Context,
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	log interface {
		Info(msg string, keysAndValues ...any)
	},
) error {
	if !controllerutil.ContainsFinalizer(app, platformv1alpha1.FinalizerName) {
		return nil
	}

	// Meaningful cleanup: emit deprovisioning event, record metrics, and audit log before releasing GC.
	r.emitEvent(app, corev1.EventTypeNormal, "Deprovisioning", "Delete",
		"Deprovisioning App %s/%s (%d managed resources)", app.Namespace, app.Name, len(app.Status.ManagedResources))
	log.Info("deprovisioning App", "owner", eff.Owner, "managedResources", len(app.Status.ManagedResources))
	RecordDeprovision(app.Namespace)
	DeleteAppMetrics(app)

	if err := r.deleteIfExists(ctx, unstructuredStub(rolloutGVK(), app.Namespace, app.Name)); err != nil {
		return err
	}
	if err := r.pruneCanaryExtras(ctx, app); err != nil {
		return err
	}

	if err := r.patchStatus(ctx, app, BuildStatus(app, eff, nil, app.Status.ManagedResources, nil, "")); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	patch := client.MergeFrom(app.DeepCopy())
	controllerutil.RemoveFinalizer(app, platformv1alpha1.FinalizerName)
	return r.Patch(ctx, app, patch)
}

func (r *AppReconciler) applyObject(ctx context.Context, obj client.Object) error {
	var u *unstructured.Unstructured
	if existing, ok := obj.(*unstructured.Unstructured); ok {
		u = existing.DeepCopy()
		delete(u.Object, "status")
		if metaMap, ok := u.Object["metadata"].(map[string]any); ok {
			delete(metaMap, "creationTimestamp")
		}
		u.SetGroupVersionKind(existing.GroupVersionKind())
	} else {
		data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return fmt.Errorf("convert %T to unstructured: %w", obj, err)
		}
		delete(data, "status")
		if metaMap, ok := data["metadata"].(map[string]any); ok {
			delete(metaMap, "creationTimestamp")
		}
		u = &unstructured.Unstructured{Object: data}
		u.SetGroupVersionKind(obj.GetObjectKind().GroupVersionKind())
	}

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
		Owns(&autoscalingv2.HorizontalPodAutoscaler{}).
		Owns(&policyv1.PodDisruptionBudget{}).
		Named("app").
		Complete(r)
}
