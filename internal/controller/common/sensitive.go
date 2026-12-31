package common

import (
	"context"
	"fmt"
	"reflect"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SyncSensitiveSecret creates or updates the Secret holding the sensitive keys split from the ConfigMap configMapName,
// and returns its resourceVersion. The Secret is created even without data, since the workloads always load it.
//
// Callers record the returned version on the pod template to roll the pods when the Secret changes. The version is used
// rather than a hash of the data, which would let anyone who can read the workload brute-force a short token.
func SyncSensitiveSecret(ctx context.Context, c client.Client, reader client.Reader, scheme *runtime.Scheme, owner client.Object,
	configMapName, namespace, component string, data map[string][]byte) (string, error) {
	return SyncSecret(ctx, c, reader, scheme, owner, pkgcommon.SensitiveSecretName(configMapName), namespace, component, data)
}

// SyncSecret is SyncSensitiveSecret for a Secret named secretName, for a workload whose Secret name is fixed rather
// than derived from its ConfigMap, such as the node sensor on GKE Autopilot.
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

	// A Secret of the same name that owner does not control may be the user's, so it is never taken over or written.
	if !metav1.IsControlledBy(existing, owner) {
		return "", &FalconSecretProblem{
			Reason: falconv1alpha1.ReasonSecretConflict,
			Message: fmt.Sprintf("secret %s/%s already exists and is not managed by %s %s; the operator creates it to hold "+
				"the credentials the workload loads: rename or remove it", namespace, desired.Name,
				owner.GetObjectKind().GroupVersionKind().Kind, owner.GetName()),
		}
	}

	// The labels put the Secret in the manager cache, so they are restored if they were removed.
	labelsChanged := false
	for k, v := range desired.Labels {
		if existing.Labels[k] != v {
			if existing.Labels == nil {
				existing.Labels = map[string]string{}
			}
			existing.Labels[k] = v
			labelsChanged = true
		}
	}

	// An empty Data and a nil Data are the same Secret.
	dataChanged := !(len(existing.Data) == 0 && len(data) == 0) && !reflect.DeepEqual(existing.Data, data)
	if !dataChanged && !labelsChanged {
		return existing.ResourceVersion, nil
	}
	if dataChanged {
		existing.Data = data
	}
	if err := c.Update(ctx, existing); err != nil {
		return "", fmt.Errorf("unable to update Secret %s: %w", existing.Name, err)
	}
	return existing.ResourceVersion, nil
}

// SensitiveVersionAnnotation records the resourceVersion of a workload's sensitive Secret on its pod template, so a
// credential change rolls the pods. It holds the version rather than the credentials, which anyone who can read the
// workload could see. Since the version is stored on the workload, a rollout that fails is retried on the next
// reconcile instead of being lost.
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
