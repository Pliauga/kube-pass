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

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

// BuildStatus computes the next AppStatus purely from observed child state and any reconcile error.
func BuildStatus(
	app *platformv1alpha1.App,
	eff EffectiveAppSpec,
	dep *appsv1.Deployment,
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
	if dep != nil {
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		} else {
			desired = dep.Status.Replicas
		}
		available = dep.Status.AvailableReplicas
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
