//go:build e2e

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

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// TestAppE2E verifies the end-to-end App lifecycle against a live Kubernetes cluster (e.g. kind).
func TestAppE2E(t *testing.T) {
	namespace := envOrDefault("E2E_NAMESPACE", "dev")
	image := envOrDefault("E2E_IMAGE", "ghcr.io/pliauga/sample-app:e2e")
	targetURL := envOrDefault("E2E_URL", "http://127.0.0.1/")
	host := envOrDefault("E2E_HOST", "hello.local")
	metricsEnabled, _ := strconv.ParseBool(os.Getenv("E2E_METRICS_ENABLED"))

	cfg, err := ctrl.GetConfig()
	if err != nil {
		t.Fatalf("load kubeconfig: %v", err)
	}

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("register core scheme: %v", err)
	}
	if err := platformv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("register platform scheme: %v", err)
	}

	k8sClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatalf("create kubernetes client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
	if err := k8sClient.Get(ctx, types.NamespacedName{Name: namespace}, ns); apierrors.IsNotFound(err) {
		if err := k8sClient.Create(ctx, ns); err != nil && !apierrors.IsAlreadyExists(err) {
			t.Fatalf("create namespace %q: %v", namespace, err)
		}
	} else if err != nil {
		t.Fatalf("get namespace %q: %v", namespace, err)
	}

	appName := fmt.Sprintf("e2e-hello-%d", time.Now().Unix())
	one := int32(1)
	app := &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Name:      appName,
			Namespace: namespace,
		},
		Spec: platformv1alpha1.AppSpec{
			Image:    image,
			Port:     8080,
			Owner:    "e2e-team",
			Replicas: &one,
			Expose: &platformv1alpha1.ExposeSpec{
				Host: host,
				Path: "/",
			},
			Metrics: &platformv1alpha1.MetricsSpec{
				Enabled: &metricsEnabled,
			},
		},
	}

	if err := k8sClient.Create(ctx, app); err != nil {
		t.Fatalf("create App %s/%s: %v", namespace, appName, err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if err := k8sClient.Delete(cleanupCtx, app); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete App %s/%s: %v", namespace, appName, err)
		}
	}()

	key := types.NamespacedName{Name: appName, Namespace: namespace}
	waitForAppReady(t, ctx, k8sClient, key)
	assertHTTP200(t, ctx, targetURL, host)
}

func waitForAppReady(t *testing.T, ctx context.Context, k8sClient client.Client, key types.NamespacedName) {
	t.Helper()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var last platformv1alpha1.App
	for {
		if err := k8sClient.Get(ctx, key, &last); err == nil {
			if meta.IsStatusConditionTrue(last.Status.Conditions, platformv1alpha1.ConditionReady) {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for App %s Ready=True (phase=%q, conditions=%+v): %v",
				key, last.Status.Phase, last.Status.Conditions, ctx.Err())
		case <-ticker.C:
		}
	}
}

func assertHTTP200(t *testing.T, ctx context.Context, targetURL, host string) {
	t.Helper()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var lastErr string
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			t.Fatalf("build request to %s: %v", targetURL, err)
		}
		req.Host = host

		resp, err := httpClient.Do(req)
		if err == nil {
			code := resp.StatusCode
			_ = resp.Body.Close()
			if code == http.StatusOK {
				return
			}
			lastErr = fmt.Sprintf("HTTP %d", code)
		} else {
			lastErr = err.Error()
		}

		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for HTTP 200 from %s (Host: %s), last=%s", targetURL, host, lastErr)
		case <-ticker.C:
		}
	}
}
