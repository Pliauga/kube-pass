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

package v1alpha1

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

func newTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatalf("add corev1 scheme: %v", err)
	}
	if err := platformv1alpha1.AddToScheme(s); err != nil {
		t.Fatalf("add platformv1alpha1 scheme: %v", err)
	}
	return s
}

func newApp(ns, name, host string, env ...corev1.EnvVar) *platformv1alpha1.App {
	app := &platformv1alpha1.App{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      name,
		},
		Spec: platformv1alpha1.AppSpec{
			Image: "ghcr.io/pliauga/sample-app:v1.0.0",
			Port:  8080,
			Owner: "platform",
			Env:   env,
		},
	}
	if host != "" {
		app.Spec.Expose = &platformv1alpha1.ExposeSpec{Host: host}
	}
	return app
}

func secretEnv(name, secretName string) corev1.EnvVar {
	return corev1.EnvVar{
		Name: name,
		ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  "password",
			},
		},
	}
}

const (
	testNSDev          = "dev"
	testNSProd         = "prod"
	testNSSandbox      = "sandbox"
	testDupValueSubstr = "Duplicate value"
)

func TestAppCustomValidator_HostAndPolicyRules(t *testing.T) {
	ctx := context.Background()
	scheme := newTestScheme(t)

	existingDev := newApp(testNSDev, "hello", "hello.dev.local")
	existingShared := newApp(testNSSandbox, "shared", "hello.local")
	existingNilExpose := newApp(testNSDev, "worker", "")

	nsDev := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testNSDev,
			Annotations: map[string]string{
				AllowedDomainSuffixAnnotation: ".dev.local",
			},
		},
	}
	nsProd := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testNSProd,
			Annotations: map[string]string{
				AllowedDomainSuffixAnnotation: "prod.example.com",
			},
		},
	}
	nsUnannotated := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: testNSSandbox},
	}

	baseObjects := []client.Object{existingDev, existingShared, existingNilExpose, nsDev, nsProd, nsUnannotated}

	tests := []struct {
		name                         string
		candidate                    *platformv1alpha1.App
		oldApp                       *platformv1alpha1.App
		isUpdate                     bool
		enforceSecretOwnership       bool
		requireNamespaceDomainSuffix bool
		wantErr                      bool
		wantInvalid                  bool
		wantErrSubstr                string
	}{
		{
			name:          "duplicate host in same namespace denied",
			candidate:     newApp(testNSDev, "other", "hello.dev.local"),
			wantErr:       true,
			wantInvalid:   true,
			wantErrSubstr: testDupValueSubstr,
		},
		{
			name:          "duplicate host in different namespace denied",
			candidate:     newApp(testNSProd, "hello-prod", "hello.local"),
			wantErr:       true,
			wantInvalid:   true,
			wantErrSubstr: testDupValueSubstr,
		},
		{
			name:          "case-insensitive and trailing dot duplicate denied",
			candidate:     newApp(testNSProd, "hello-upper", " Hello.Local. "),
			wantErr:       true,
			wantInvalid:   true,
			wantErrSubstr: testDupValueSubstr,
		},
		{
			name:      "self-update keeping own expose.host allowed",
			candidate: newApp(testNSDev, "hello", "hello.dev.local"),
			oldApp:    existingDev,
			isUpdate:  true,
			wantErr:   false,
		},
		{
			name:      "unique expose.host in unannotated namespace allowed",
			candidate: newApp(testNSSandbox, "api", "api.local"),
			wantErr:   false,
		},
		{
			name:      "nil expose allowed",
			candidate: newApp(testNSDev, "batch", ""),
			wantErr:   false,
		},
		{
			name:      "namespace domain suffix subdomain match allowed",
			candidate: newApp(testNSDev, "web", "web.dev.local"),
			wantErr:   false,
		},
		{
			name:      "namespace domain suffix exact match allowed",
			candidate: newApp(testNSProd, "root", "prod.example.com"),
			wantErr:   false,
		},
		{
			name:          "namespace domain suffix mismatch denied",
			candidate:     newApp(testNSDev, "bad", "bad.prod.example.com"),
			wantErr:       true,
			wantInvalid:   true,
			wantErrSubstr: "must match namespace domain suffix",
		},
		{
			name:          "namespace domain suffix lookalike denied",
			candidate:     newApp(testNSDev, "spoof", "evildev.local"),
			wantErr:       true,
			wantInvalid:   true,
			wantErrSubstr: "must match namespace domain suffix",
		},
		{
			name:                         "missing namespace annotation denied when required",
			candidate:                    newApp(testNSSandbox, "api", "api.sandbox.local"),
			requireNamespaceDomainSuffix: true,
			wantErr:                      true,
			wantInvalid:                  true,
			wantErrSubstr:                "missing required annotation",
		},
		{
			name:                         "missing namespace errors when suffix required",
			candidate:                    newApp("nonexistent", "api", "api.local"),
			requireNamespaceDomainSuffix: true,
			wantErr:                      true,
		},
		{
			name:                         "missing namespace allowed when suffix optional",
			candidate:                    newApp("nonexistent", "api", "api.local"),
			requireNamespaceDomainSuffix: false,
			wantErr:                      false,
		},
		{
			name:                   "secretKeyRef with app prefix allowed",
			candidate:              newApp(testNSDev, "orders", "orders.dev.local", secretEnv("DB_PASS", "orders-db")),
			enforceSecretOwnership: true,
			wantErr:                false,
		},
		{
			name:                   "plain env var allowed when secret ownership enforced",
			candidate:              newApp(testNSDev, "orders", "orders.dev.local", corev1.EnvVar{Name: "MODE", Value: "prod"}),
			enforceSecretOwnership: true,
			wantErr:                false,
		},
		{
			name:                   "secretKeyRef with foreign secret denied",
			candidate:              newApp(testNSDev, "orders", "orders.dev.local", secretEnv("DB_PASS", "foreign-secret")),
			enforceSecretOwnership: true,
			wantErr:                true,
			wantInvalid:            true,
			wantErrSubstr:          "must use prefix",
		},
		{
			name:                   "secretKeyRef with foreign secret allowed when disabled",
			candidate:              newApp(testNSDev, "orders", "orders.dev.local", secretEnv("DB_PASS", "foreign-secret")),
			enforceSecretOwnership: false,
			wantErr:                false,
		},
		{
			name:      "empty namespace skips namespace lookup",
			candidate: newApp("", "clusterless", "unique.local"),
			wantErr:   false,
		},
		{
			name:      "nil app allowed",
			candidate: nil,
			wantErr:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fc := fake.NewClientBuilder().WithScheme(scheme).WithObjects(baseObjects...).Build()
			v := &AppCustomValidator{
				Client:                       fc,
				EnforceSecretOwnership:       tc.enforceSecretOwnership,
				RequireNamespaceDomainSuffix: tc.requireNamespaceDomainSuffix,
			}

			var err error
			if tc.isUpdate {
				_, err = v.ValidateUpdate(ctx, tc.oldApp, tc.candidate)
			} else {
				_, err = v.ValidateCreate(ctx, tc.candidate)
			}

			if tc.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantInvalid && !apierrors.IsInvalid(err) {
				t.Fatalf("expected Invalid status error, got: %v", err)
			}
			if tc.wantErrSubstr != "" && !strings.Contains(err.Error(), tc.wantErrSubstr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErrSubstr, err)
			}
		})
	}
}

func TestAppCustomValidator_ValidateDelete(t *testing.T) {
	v := &AppCustomValidator{}
	warnings, err := v.ValidateDelete(context.Background(), newApp(testNSDev, "hello", "hello.local"))
	if err != nil {
		t.Fatalf("unexpected delete error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", warnings)
	}
}

func TestAppCustomValidator_ClientErrors(t *testing.T) {
	ctx := context.Background()
	scheme := newTestScheme(t)

	t.Run("nil client returns error", func(t *testing.T) {
		v := &AppCustomValidator{}
		if _, err := v.ValidateCreate(ctx, newApp(testNSDev, "api", "api.local")); err == nil {
			t.Fatal("expected error for nil client")
		}
	})

	t.Run("list error propagates", func(t *testing.T) {
		fc := fake.NewClientBuilder().
			WithScheme(scheme).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					return errors.New("boom list")
				},
			}).Build()
		v := &AppCustomValidator{Client: fc}
		if _, err := v.ValidateCreate(ctx, newApp(testNSDev, "api", "api.local")); err == nil {
			t.Fatal("expected list error")
		}
	})

	t.Run("namespace get error propagates", func(t *testing.T) {
		fc := fake.NewClientBuilder().
			WithScheme(scheme).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return errors.New("forbidden ns get")
				},
			}).Build()
		v := &AppCustomValidator{Client: fc}
		if _, err := v.ValidateCreate(ctx, newApp(testNSDev, "api", "api.local")); err == nil {
			t.Fatal("expected namespace get error")
		}
	})
}

func TestAppCustomValidator_SetupWithManagerEnvtest(t *testing.T) {
	scheme := newTestScheme(t)
	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	if dir := firstEnvtestBinaryDir(); dir != "" && os.Getenv("KUBEBUILDER_ASSETS") == "" {
		testEnv.BinaryAssetsDirectory = dir
	}

	cfg, err := testEnv.Start()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() {
		if stopErr := testEnv.Stop(); stopErr != nil {
			t.Errorf("stop envtest: %v", stopErr)
		}
	})

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:        scheme,
		Metrics:       metricsserver.Options{BindAddress: "0"},
		WebhookServer: webhook.NewServer(webhook.Options{Port: 0}),
	})
	if err != nil {
		t.Fatalf("create manager: %v", err)
	}

	validator := &AppCustomValidator{EnforceSecretOwnership: true}
	if err := validator.SetupWithManager(mgr); err != nil {
		t.Fatalf("setup webhook with manager: %v", err)
	}
	if validator.Client == nil || validator.NamespaceReader == nil {
		t.Fatal("expected SetupWithManager to populate Client and NamespaceReader")
	}

	ctx := context.Background()
	k8sClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	for _, ns := range []*corev1.Namespace{
		{ObjectMeta: metav1.ObjectMeta{Name: testNSDev}},
		{ObjectMeta: metav1.ObjectMeta{Name: testNSProd}},
	} {
		if err := k8sClient.Create(ctx, ns); err != nil {
			t.Fatalf("create namespace %s: %v", ns.Name, err)
		}
	}

	first := newApp(testNSDev, "hello", "hello.local")
	if err := k8sClient.Create(ctx, first); err != nil {
		t.Fatalf("create first app: %v", err)
	}

	apiValidator := &AppCustomValidator{
		Client:                 k8sClient,
		NamespaceReader:        k8sClient,
		EnforceSecretOwnership: true,
	}

	if _, err := apiValidator.ValidateCreate(ctx, newApp(testNSProd, "hello-dup", "hello.local")); !apierrors.IsInvalid(err) {
		t.Fatalf("expected cross-namespace duplicate to be Invalid, got: %v", err)
	}

	var stored platformv1alpha1.App
	if err := k8sClient.Get(ctx, types.NamespacedName{Namespace: testNSDev, Name: "hello"}, &stored); err != nil {
		t.Fatalf("get stored app: %v", err)
	}
	if _, err := apiValidator.ValidateUpdate(ctx, &stored, &stored); err != nil {
		t.Fatalf("expected self-update to succeed, got: %v", err)
	}
}

func firstEnvtestBinaryDir() string {
	basePath := filepath.Join("..", "..", "..", "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}
