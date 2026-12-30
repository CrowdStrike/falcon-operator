package common

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// FalconSecretProblem describes why a falconSecret cannot be used by a workload. Its message never holds a value from
// the Secret.
type FalconSecretProblem struct {
	Reason  string
	Message string
}

// CheckFalconSecret verifies that the user-supplied falconSecret can be read by a workload installed in
// installNamespace, and returns the resourceVersion of the Secret. Pods read Secrets of their own namespace only, so
// falconSecret.namespace must be installNamespace. Each of requiredKeys must be present and not blank.
//
// A problem is returned for something the user fixes by editing or creating the Secret; err is only set when the
// Secret cannot be read for another reason, which the caller retries.
func CheckFalconSecret(ctx context.Context, c client.Client, reader client.Reader, fs falconv1alpha1.FalconSecret,
	installNamespace string, requiredKeys ...string) (version string, problem *FalconSecretProblem, err error) {
	if fs.Namespace != installNamespace {
		return "", &FalconSecretProblem{
			Reason: falconv1alpha1.ReasonFalconSecretNamespace,
			Message: fmt.Sprintf("falconSecret.namespace is %q but the workload is installed in %q: pods read Secrets of their own "+
				"namespace only, so create Secret %q in %q and set falconSecret.namespace to it",
				fs.Namespace, installNamespace, fs.SecretName, installNamespace),
		}, nil
	}

	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: fs.SecretName, Namespace: fs.Namespace}
	if err := pkgcommon.GetNamespacedObject(ctx, c, reader, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return "", &FalconSecretProblem{
				Reason:  falconv1alpha1.ReasonFalconSecretNotFound,
				Message: fmt.Sprintf("falconSecret %s/%s was not found", fs.Namespace, fs.SecretName),
			}, nil
		}
		return "", nil, err
	}

	var missing []string
	for _, k := range requiredKeys {
		if strings.TrimSpace(string(secret.Data[k])) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return "", &FalconSecretProblem{
			Reason:  falconv1alpha1.ReasonFalconSecretInvalid,
			Message: fmt.Sprintf("falconSecret %s/%s is missing the key(s) %s", fs.Namespace, fs.SecretName, strings.Join(missing, ", ")),
		}, nil
	}
	return secret.ResourceVersion, nil, nil
}

// CheckAutopilotSecretName returns a problem when falconSecret is enabled with a name that the GKE Autopilot
// WorkloadAllowlist does not list for the sensor container's secretRef. allowed are the names it lists.
func CheckAutopilotSecretName(fs falconv1alpha1.FalconSecret, allowed ...string) *FalconSecretProblem {
	if !fs.Enabled || slices.Contains(allowed, fs.SecretName) {
		return nil
	}
	quoted := make([]string, len(allowed))
	for i, a := range allowed {
		quoted[i] = fmt.Sprintf("%q", a)
	}
	return &FalconSecretProblem{
		Reason: falconv1alpha1.ReasonFalconSecretInvalid,
		Message: fmt.Sprintf("falconSecret.secretName is %q: on GKE Autopilot the WorkloadAllowlist accepts only %s",
			fs.SecretName, strings.Join(quoted, " or ")),
	}
}

// FalconSecretWarner emits a Warning event for a falconSecret problem. The zero value is ready to use. Each reconciler
// owns one, so the event is emitted once per object generation and problem rather than on every retry.
type FalconSecretWarner struct {
	mu     sync.Mutex
	warned map[types.UID]string
}

// Warn emits a Warning event on obj for problem, unless it already did for this generation and reason of obj. It does
// nothing when the recorder or problem is nil.
func (w *FalconSecretWarner) Warn(recorder events.EventRecorder, obj client.Object, problem *FalconSecretProblem) {
	if recorder == nil || problem == nil {
		return
	}
	marker := fmt.Sprintf("%d/%s/%s", obj.GetGeneration(), problem.Reason, problem.Message)
	w.mu.Lock()
	if w.warned[obj.GetUID()] == marker {
		w.mu.Unlock()
		return
	}
	if w.warned == nil {
		w.warned = make(map[types.UID]string)
	}
	w.warned[obj.GetUID()] = marker
	w.mu.Unlock()
	recorder.Eventf(obj, nil, corev1.EventTypeWarning, problem.Reason, "Reconcile", "%s", problem.Message)
}

// DeleteControlledSecret deletes the operator-owned Secret named after configMapName in namespace when owner controls
// it. It removes the Secret an earlier operator version created for the workload, which the user's falconSecret
// replaces. A Secret that owner does not control is never touched.
func DeleteControlledSecret(ctx context.Context, c client.Client, reader client.Reader, owner client.Object, configMapName, namespace string) error {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: pkgcommon.SensitiveSecretName(configMapName), Namespace: namespace}
	if err := pkgcommon.GetNamespacedObject(ctx, c, reader, key, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(secret, owner) {
		return nil
	}
	return client.IgnoreNotFound(c.Delete(ctx, secret))
}

// falconSecretReasons are the condition reasons SetFalconSecretCondition owns.
var falconSecretReasons = []string{
	falconv1alpha1.ReasonFalconSecretNamespace,
	falconv1alpha1.ReasonFalconSecretNotFound,
	falconv1alpha1.ReasonFalconSecretInvalid,
}

// SetFalconSecretCondition reports problem as the Failed condition of falconObject, so the user sees why the workload
// was not created or rolled. With no problem it removes a Failed condition that an earlier problem set, and leaves one
// that some other step set. conditions points into falconObject's status; like ConditionsSet, it re-fetches
// falconObject before writing.
func SetFalconSecretCondition(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object,
	conditions *[]metav1.Condition, generation int64, problem *FalconSecretProblem) error {
	current := meta.FindStatusCondition(*conditions, falconv1alpha1.ConditionFailed)
	want := metav1.Condition{
		Type:               falconv1alpha1.ConditionFailed,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: generation,
	}
	if problem != nil {
		want.Reason, want.Message = problem.Reason, problem.Message
		if current != nil && current.Status == want.Status && current.Reason == want.Reason &&
			current.Message == want.Message && current.ObservedGeneration == want.ObservedGeneration {
			return nil
		}
	} else if current == nil || !slices.Contains(falconSecretReasons, current.Reason) {
		return nil
	}

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.Get(ctx, req.NamespacedName, falconObject); err != nil {
			return err
		}
		if problem != nil {
			meta.SetStatusCondition(conditions, want)
		} else if !meta.RemoveStatusCondition(conditions, falconv1alpha1.ConditionFailed) {
			return nil
		}
		return r.Status().Update(ctx, falconObject)
	})
	if err != nil {
		log.Error(err, "Failed to update the falconSecret condition")
	}
	return err
}
