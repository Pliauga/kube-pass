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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

const (
	policyReportGroup   = "wgpolicyk8s.io"
	policyReportVersion = "v1alpha2"
	policyReportList    = "PolicyReportList"

	keyResult    = "result"
	keyResources = "resources"

	reasonPolicyReportCRDUnavailable = "PolicyReportCRDUnavailable"
	reasonPolicyReportError          = "PolicyReportError"
	reasonPolicyReportPending        = "PolicyReportPending"
	reasonPolicyReportClean          = "PolicyReportClean"
	reasonPolicyViolations           = "PolicyViolations"
)

// CheckPolicyReports performs an optional read-only lookup of wgpolicyk8s.io/v1alpha2
// PolicyReports in app.Namespace (ADR-0010). It never returns an error and never gates Ready.
func CheckPolicyReports(
	ctx context.Context,
	reader client.Reader,
	app *platformv1alpha1.App,
) (*platformv1alpha1.PolicyStatus, metav1.Condition) {
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   policyReportGroup,
		Version: policyReportVersion,
		Kind:    policyReportList,
	})

	if err := reader.List(ctx, &list, client.InNamespace(app.Namespace)); err != nil {
		reason := reasonPolicyReportError
		msg := fmt.Sprintf("Failed to read PolicyReports: %v", err)
		if meta.IsNoMatchError(err) {
			reason = reasonPolicyReportCRDUnavailable
			msg = "PolicyReport CRD (wgpolicyk8s.io/v1alpha2) is not installed."
		}
		return nil, metav1.Condition{
			Type:               platformv1alpha1.ConditionPolicyCompliant,
			Status:             metav1.ConditionUnknown,
			ObservedGeneration: app.Generation,
			Reason:             reason,
			Message:            msg,
		}
	}

	var passCount, failCount, warnCount int32
	var matched bool
	podCache := make(map[string]bool)

	for i := range list.Items {
		results, found, err := unstructured.NestedSlice(list.Items[i].Object, "results")
		if err != nil || !found {
			continue
		}
		for _, rawResult := range results {
			entry, ok := rawResult.(map[string]any)
			if !ok || !resultMatchesApp(ctx, reader, entry, app, podCache) {
				continue
			}
			matched = true
			outcome, _ := entry[keyResult].(string)
			switch outcome {
			case "pass":
				passCount++
			case "fail", "error":
				failCount++
			case "warn":
				warnCount++
			}
		}
	}

	if !matched {
		return nil, metav1.Condition{
			Type:               platformv1alpha1.ConditionPolicyCompliant,
			Status:             metav1.ConditionUnknown,
			ObservedGeneration: app.Generation,
			Reason:             reasonPolicyReportPending,
			Message:            "No PolicyReport results found for this App yet.",
		}
	}

	ps := &platformv1alpha1.PolicyStatus{
		Compliant:   failCount == 0,
		PassCount:   passCount,
		FailCount:   failCount,
		WarnCount:   warnCount,
		LastChecked: metav1.Now(),
	}

	if failCount == 0 {
		return ps, metav1.Condition{
			Type:               platformv1alpha1.ConditionPolicyCompliant,
			Status:             metav1.ConditionTrue,
			ObservedGeneration: app.Generation,
			Reason:             reasonPolicyReportClean,
			Message:            fmt.Sprintf("0 policy failures reported (%d pass, %d warn).", passCount, warnCount),
		}
	}

	return ps, metav1.Condition{
		Type:               platformv1alpha1.ConditionPolicyCompliant,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: app.Generation,
		Reason:             reasonPolicyViolations,
		Message:            fmt.Sprintf("%d policy failure(s) reported (%d pass, %d warn).", failCount, passCount, warnCount),
	}
}

func resultMatchesApp(
	ctx context.Context,
	reader client.Reader,
	entry map[string]any,
	app *platformv1alpha1.App,
	podCache map[string]bool,
) bool {
	resources, ok := entry[keyResources].([]any)
	if !ok {
		return false
	}
	for _, rawRes := range resources {
		res, ok := rawRes.(map[string]any)
		if !ok {
			continue
		}
		if resNs, hasNs := res[keyNamespace].(string); hasNs && resNs != "" && resNs != app.Namespace {
			continue
		}
		kind, _ := res[keyKind].(string)
		name, _ := res[keyName].(string)
		if kind == kindDeployment && name == app.Name {
			return true
		}
		if kind == kindPod && podBelongsToApp(ctx, reader, app.Namespace, name, app.Name, podCache) {
			return true
		}
	}
	return false
}

func podBelongsToApp(
	ctx context.Context,
	reader client.Reader,
	namespace, podName, appName string,
	cache map[string]bool,
) bool {
	if podName == "" {
		return false
	}
	if matched, ok := cache[podName]; ok {
		return matched
	}
	var pod corev1.Pod
	if err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: podName}, &pod); err != nil {
		cache[podName] = false
		return false
	}
	matched := pod.Labels[labelAppName] == appName && pod.Labels[labelAppManagedBy] == FieldOwner
	cache[podName] = matched
	return matched
}
