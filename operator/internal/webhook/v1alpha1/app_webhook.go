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
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	platformv1alpha1 "github.com/Pliauga/kube-paas/operator/api/v1alpha1"
)

// AllowedDomainSuffixAnnotation configures the permitted DNS domain suffix
// for App expose.host values within a namespace (OPR-03).
const AllowedDomainSuffixAnnotation = "platform.pliauga.dev/allowed-domain-suffix"

// AppCustomValidator validates App resources on admission for rules that CRD
// CEL expressions cannot express (cross-namespace host uniqueness, namespace
// domain affinity, and secretKeyRef ownership).
type AppCustomValidator struct {
	Client                       client.Reader
	NamespaceReader              client.Reader
	RequireNamespaceDomainSuffix bool
	EnforceSecretOwnership       bool
}

var _ admission.Validator[*platformv1alpha1.App] = &AppCustomValidator{}

// SetupWithManager registers the App validating webhook with the manager.
func (v *AppCustomValidator) SetupWithManager(mgr ctrl.Manager) error {
	if v.Client == nil {
		v.Client = mgr.GetClient()
	}
	if v.NamespaceReader == nil {
		v.NamespaceReader = mgr.GetAPIReader()
	}
	return ctrl.NewWebhookManagedBy(mgr, &platformv1alpha1.App{}).
		WithValidator(v).
		Complete()
}

// ValidateCreate implements admission.Validator for App creation.
func (v *AppCustomValidator) ValidateCreate(ctx context.Context, app *platformv1alpha1.App) (admission.Warnings, error) {
	return v.validateApp(ctx, app)
}

// ValidateUpdate implements admission.Validator for App updates.
func (v *AppCustomValidator) ValidateUpdate(
	ctx context.Context,
	_, newApp *platformv1alpha1.App,
) (admission.Warnings, error) {
	return v.validateApp(ctx, newApp)
}

// ValidateDelete implements admission.Validator for App deletion.
func (v *AppCustomValidator) ValidateDelete(_ context.Context, _ *platformv1alpha1.App) (admission.Warnings, error) {
	return nil, nil
}

func (v *AppCustomValidator) validateApp(ctx context.Context, app *platformv1alpha1.App) (admission.Warnings, error) {
	if app == nil {
		return nil, nil
	}
	if v.Client == nil {
		return nil, errors.New("webhook client must not be nil")
	}

	var allErrs field.ErrorList

	if app.Spec.Expose != nil {
		host := normalizeHost(app.Spec.Expose.Host)
		if host != "" {
			dupErr, err := v.validateHostUniqueness(ctx, app, host)
			if err != nil {
				return nil, err
			}
			if dupErr != nil {
				allErrs = append(allErrs, dupErr)
			}

			suffixErr, err := v.validateNamespaceDomainSuffix(ctx, app, host)
			if err != nil {
				return nil, err
			}
			if suffixErr != nil {
				allErrs = append(allErrs, suffixErr)
			}
		}
	}

	if v.EnforceSecretOwnership {
		allErrs = append(allErrs, validateSecretOwnership(app)...)
	}

	if len(allErrs) > 0 {
		return nil, apierrors.NewInvalid(
			platformv1alpha1.GroupVersion.WithKind("App").GroupKind(),
			app.Name,
			allErrs,
		)
	}
	return nil, nil
}

func (v *AppCustomValidator) validateHostUniqueness(
	ctx context.Context,
	app *platformv1alpha1.App,
	host string,
) (*field.Error, error) {
	var list platformv1alpha1.AppList
	if err := v.Client.List(ctx, &list); err != nil {
		return nil, fmt.Errorf("list apps for expose.host uniqueness check: %w", err)
	}

	for i := range list.Items {
		other := &list.Items[i]
		if other.Namespace == app.Namespace && other.Name == app.Name {
			continue
		}
		if other.Spec.Expose == nil {
			continue
		}
		if normalizeHost(other.Spec.Expose.Host) == host {
			return field.Duplicate(
				field.NewPath("spec", "expose", "host"),
				fmt.Sprintf("%s (already claimed by %s/%s)", host, other.Namespace, other.Name),
			), nil
		}
	}
	return nil, nil
}

func (v *AppCustomValidator) validateNamespaceDomainSuffix(
	ctx context.Context,
	app *platformv1alpha1.App,
	host string,
) (*field.Error, error) {
	if app.Namespace == "" {
		return nil, nil
	}

	nsReader := v.NamespaceReader
	if nsReader == nil {
		nsReader = v.Client
	}

	var ns corev1.Namespace
	if err := nsReader.Get(ctx, types.NamespacedName{Name: app.Namespace}, &ns); err != nil {
		if apierrors.IsNotFound(err) && !v.RequireNamespaceDomainSuffix {
			return nil, nil
		}
		return nil, fmt.Errorf("get namespace %q for domain suffix check: %w", app.Namespace, err)
	}

	rawSuffix := ns.Annotations[AllowedDomainSuffixAnnotation]
	suffix := strings.TrimPrefix(normalizeHost(rawSuffix), ".")
	if suffix == "" {
		if v.RequireNamespaceDomainSuffix {
			return field.Forbidden(
				field.NewPath("spec", "expose", "host"),
				fmt.Sprintf("namespace %q is missing required annotation %q", app.Namespace, AllowedDomainSuffixAnnotation),
			), nil
		}
		return nil, nil
	}

	if host == suffix || strings.HasSuffix(host, "."+suffix) {
		return nil, nil
	}
	return field.Forbidden(
		field.NewPath("spec", "expose", "host"),
		fmt.Sprintf("host %q must match namespace domain suffix %q", host, suffix),
	), nil
}

func validateSecretOwnership(app *platformv1alpha1.App) field.ErrorList {
	var errs field.ErrorList
	prefix := app.Name + "-"
	for i, envVar := range app.Spec.Env {
		if envVar.ValueFrom == nil || envVar.ValueFrom.SecretKeyRef == nil {
			continue
		}
		secretName := envVar.ValueFrom.SecretKeyRef.Name
		if !strings.HasPrefix(secretName, prefix) {
			errs = append(errs, field.Forbidden(
				field.NewPath("spec", "env").Index(i).Child("valueFrom", "secretKeyRef", "name"),
				fmt.Sprintf("secret %q must use prefix %q owned by App %q", secretName, prefix, app.Name),
			))
		}
	}
	return errs
}

func normalizeHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}
