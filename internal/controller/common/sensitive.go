package common

import (
	"context"
	"fmt"
	"maps"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SyncSecret creates or updates the operator-owned Secret secretName holding data, and returns its resourceVersion. The
// Secret is created even without data, since the workloads always load it. Callers record the version on the pod
// template so a Secret change rolls the pods.
func SyncSecret(ctx context.Context, c client.Client, reader client.Reader, scheme *runtime.Scheme, owner client.Object,
	secretName, namespace, component string, data map[string][]byte) (string, error) {
	desired := assets.Secret(secretName, namespace, component, data, corev1.SecretTypeOpaque)

	existing := &corev1.Secret{}
	err := pkgcommon.GetNamespacedObject(ctx, c, reader, types.NamespacedName{Name: desired.Name, Namespace: namespace}, existing)
	if apierrors.IsNotFound(err) {
		if err := ctrl.SetControllerReference(owner, desired, scheme); err != nil {
			return "", fmt.Errorf("unable to set controller reference on Secret %s: %w", desired.Name, err)
		}
		if err := c.Create(ctx, desired); err != nil {
			return "", fmt.Errorf("unable to create Secret %s: %w", desired.Name, err)
		}
		return desired.ResourceVersion, nil
	} else if err != nil {
		return "", fmt.Errorf("unable to get Secret %s: %w", desired.Name, err)
	}

	if !metav1.IsControlledBy(existing, owner) {
		return "", &FalconSecretProblem{
			Reason: falconv1alpha1.ReasonSecretConflict,
			Message: fmt.Sprintf("secret %s/%s already exists and is not managed by the operator; rename or remove it",
				namespace, desired.Name),
		}
	}

	// Restore the labels that put the Secret in the manager cache.
	if equality.Semantic.DeepEqual(existing.Data, data) &&
		labels.SelectorFromSet(desired.Labels).Matches(labels.Set(existing.Labels)) {
		return existing.ResourceVersion, nil
	}
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	maps.Copy(existing.Labels, desired.Labels)
	existing.Data = data
	if err := c.Update(ctx, existing); err != nil {
		return "", fmt.Errorf("unable to update Secret %s: %w", existing.Name, err)
	}
	return existing.ResourceVersion, nil
}

// SensitiveVersionAnnotation records the resourceVersion of a workload's sensitive Secret on its pod template, so a
// credential change rolls the pods.
const SensitiveVersionAnnotation = "falcon.sensitive.version"

// SetSensitiveVersion records version on template and reports whether it differed from the recorded one.
func SetSensitiveVersion(template *corev1.PodTemplateSpec, version string) bool {
	if template.Annotations[SensitiveVersionAnnotation] == version {
		return false
	}
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	template.Annotations[SensitiveVersionAnnotation] = version
	return true
}
