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
	"cmp"
	"fmt"
	"slices"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

// WorkloadStatus captures normalized replica status from a Deployment or an Argo Rollout.
type WorkloadStatus struct {
	DesiredReplicas   int32
	AvailableReplicas int32
	ReadyReplicas     int32
	UpdatedReplicas   int32
}

// ExtractRolloutStatus reads replica counters from an unstructured argoproj.io/v1alpha1 Rollout.
func ExtractRolloutStatus(ro *unstructured.Unstructured) *WorkloadStatus {
	if ro == nil {
		return nil
	}
	specReplicas, hasSpecReplicas, _ := unstructured.NestedInt64(ro.Object, "spec", "replicas")
	statusReplicas, _, _ := unstructured.NestedInt64(ro.Object, "status", "replicas")
	available, _, _ := unstructured.NestedInt64(ro.Object, "status", "availableReplicas")
	ready, _, _ := unstructured.NestedInt64(ro.Object, "status", "readyReplicas")
	updated, _, _ := unstructured.NestedInt64(ro.Object, "status", "updatedReplicas")

	desired := statusReplicas
	if hasSpecReplicas {
		desired = specReplicas
	}
	return &WorkloadStatus{
		DesiredReplicas:   int32(desired),
		AvailableReplicas: int32(available),
		ReadyReplicas:     int32(ready),
		UpdatedReplicas:   int32(updated),
	}
}

// BuildStatus computes the next AppStatus purely from observed Deployment state and any reconcile error.
func BuildStatus(
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	dep *appsv1.Deployment,
	managed []platformv1alpha1.ManagedResource,
	reconcileErr error,
	errReason string,
) platformv1alpha1.AppStatus {
	var ws *WorkloadStatus
	if dep != nil {
		desired := dep.Status.Replicas
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		ws = &WorkloadStatus{
			DesiredReplicas:   desired,
			AvailableReplicas: dep.Status.AvailableReplicas,
			ReadyReplicas:     dep.Status.ReadyReplicas,
			UpdatedReplicas:   dep.Status.UpdatedReplicas,
		}
	}
	return BuildStatusFromWorkload(app, eff, ws, managed, reconcileErr, errReason)
}

// BuildStatusFromWorkload computes the next AppStatus from normalized Deployment/Rollout replica status.
func BuildStatusFromWorkload(
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	ws *WorkloadStatus,
	managed []platformv1alpha1.ManagedResource,
	reconcileErr error,
	errReason string,
) platformv1alpha1.AppStatus {
	st := *app.Status.DeepCopy()
	st.ObservedGeneration = app.Generation

	sorted := make([]platformv1alpha1.ManagedResource, len(managed))
	copy(sorted, managed)
	slices.SortFunc(sorted, func(a, b platformv1alpha1.ManagedResource) int {
		if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	st.ManagedResources = sorted

	if eff.Expose != nil {
		st.URL = fmt.Sprintf("http://%s%s", eff.Expose.Host, eff.Expose.Path)
	} else {
		st.URL = ""
	}

	if !app.DeletionTimestamp.IsZero() {
		st.Phase = platformv1alpha1.PhaseTerminating
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionFalse, "Terminating", "App is executing finalizer cleanup.")
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionProgressing, metav1.ConditionFalse, "Terminating", "App is terminating.")
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionDegraded, metav1.ConditionFalse, "Terminating", "App is terminating.")
		return st
	}

	if reconcileErr != nil {
		if errReason == "" {
			errReason = "ReconcileError"
		}
		st.Phase = platformv1alpha1.PhaseDegraded
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionFalse, errReason, reconcileErr.Error())
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionProgressing, metav1.ConditionFalse, errReason, "Reconciliation halted due to error.")
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionDegraded, metav1.ConditionTrue, errReason, reconcileErr.Error())
		return st
	}

	var desired, available int32
	if ws != nil {
		desired = ws.DesiredReplicas
		available = ws.AvailableReplicas
	}
	st.DesiredReplicas = desired
	st.AvailableReplicas = available

	if desired == 0 && eff.Replicas != nil && *eff.Replicas == 0 {
		st.Phase = platformv1alpha1.PhaseReady
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionTrue, "ScaledToZero", "App intentionally scaled to 0 replicas.")
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionProgressing, metav1.ConditionFalse, "ReconcileComplete", fmt.Sprintf("All %d managed resources reconciled.", len(sorted)))
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionDegraded, metav1.ConditionFalse, "Healthy", "No reconciliation or runtime errors.")
		return st
	}

	if available >= desired && desired > 0 {
		st.Phase = platformv1alpha1.PhaseReady
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionTrue, "AllReplicasReady", fmt.Sprintf("%d/%d replicas available.", available, desired))
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionProgressing, metav1.ConditionFalse, "ReconcileComplete", fmt.Sprintf("All %d managed resources reconciled.", len(sorted)))
		setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionDegraded, metav1.ConditionFalse, "Healthy", "No reconciliation or runtime errors.")
		return st
	}

	st.Phase = platformv1alpha1.PhaseProgressing
	setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionReady, metav1.ConditionFalse, "RolloutInProgress", fmt.Sprintf("%d/%d replicas available.", available, desired))
	setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionProgressing, metav1.ConditionTrue, "RolloutInProgress", fmt.Sprintf("Waiting for %d desired replicas to become available.", desired))
	setCondition(&st.Conditions, app.Generation, platformv1alpha1.ConditionDegraded, metav1.ConditionFalse, "Healthy", "No reconciliation errors.")
	return st
}

// ApplyPolicyStatus updates the informational PolicyCompliant condition and PolicyStatus
// summary without modifying Phase, Ready, Progressing, or Degraded (ADR-0010).
func ApplyPolicyStatus(
	st *platformv1alpha1.AppStatus,
	gen int64,
	ps *platformv1alpha1.PolicyStatus,
	cond metav1.Condition,
) {
	if ps != nil {
		updated := *ps
		if st.PolicyStatus != nil &&
			st.PolicyStatus.Compliant == updated.Compliant &&
			st.PolicyStatus.PassCount == updated.PassCount &&
			st.PolicyStatus.FailCount == updated.FailCount &&
			st.PolicyStatus.WarnCount == updated.WarnCount &&
			!st.PolicyStatus.LastChecked.IsZero() {
			updated.LastChecked = st.PolicyStatus.LastChecked
		}
		st.PolicyStatus = &updated
	} else {
		st.PolicyStatus = nil
	}
	cond.Type = platformv1alpha1.ConditionPolicyCompliant
	cond.ObservedGeneration = gen
	meta.SetStatusCondition(&st.Conditions, cond)
}

func setCondition(conditions *[]metav1.Condition, gen int64, condType string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(conditions, metav1.Condition{
		Type:               condType,
		Status:             status,
		ObservedGeneration: gen,
		Reason:             reason,
		Message:            message,
	})
}
