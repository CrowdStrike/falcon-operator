package common

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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

// FalconSecretProblem describes why the credentials of a resource cannot be used. Its message never holds a value from
// a Secret.
type FalconSecretProblem struct {
	Reason  string
	Message string
}

// Error implements error.
func (p *FalconSecretProblem) Error() string {
	return p.Message
}

// AsFalconSecretProblem returns the problem err wraps, or nil.
func AsFalconSecretProblem(err error) *FalconSecretProblem {
	var problem *FalconSecretProblem
	if errors.As(err, &problem) {
		return problem
	}
	return nil
}

// CheckFalconSecret verifies that the user's falconSecret exists and has each of requiredKeys. A problem is returned for
// something the user fixes by editing or creating the Secret; err is only set when the Secret cannot be read for another
// reason.
func CheckFalconSecret(ctx context.Context, c client.Client, reader client.Reader, fs falconv1alpha1.FalconSecret,
	requiredKeys ...string) (*FalconSecretProblem, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: fs.SecretName, Namespace: fs.Namespace}
	if err := pkgcommon.GetNamespacedObject(ctx, c, reader, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return &FalconSecretProblem{
				Reason:  falconv1alpha1.ReasonFalconSecretNotFound,
				Message: fmt.Sprintf("falconSecret %s/%s was not found", fs.Namespace, fs.SecretName),
			}, nil
		}
		return nil, err
	}

	var missing []string
	for _, k := range requiredKeys {
		if strings.TrimSpace(string(secret.Data[k])) == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return &FalconSecretProblem{
			Reason:  falconv1alpha1.ReasonFalconSecretInvalid,
			Message: fmt.Sprintf("falconSecret %s/%s is missing the key(s) %s", fs.Namespace, fs.SecretName, strings.Join(missing, ", ")),
		}, nil
	}
	return nil, nil
}

// FalconSecretWarner emits a Warning event once per object generation and problem. The zero value is ready to use.
type FalconSecretWarner struct {
	mu     sync.Mutex
	warned map[types.UID]string
}

// Warn emits a Warning event on obj for problem, unless it already did for this generation and problem of obj. It does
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

// setFalconSecretCondition reports problem as the Failed condition of falconObject. With no problem it removes a Failed
// condition whose reason is one of clear, and leaves one that some other step set.
func setFalconSecretCondition(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object,
	conditions *[]metav1.Condition, problem *FalconSecretProblem, clear ...string) error {
	current := meta.FindStatusCondition(*conditions, falconv1alpha1.ConditionFailed)
	want := metav1.Condition{
		Type:               falconv1alpha1.ConditionFailed,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: falconObject.GetGeneration(),
	}
	if problem != nil {
		want.Reason, want.Message = problem.Reason, problem.Message
		if current != nil && current.Status == want.Status && current.Reason == want.Reason &&
			current.Message == want.Message && current.ObservedGeneration == want.ObservedGeneration {
			return nil
		}
	} else if current == nil || !slices.Contains(clear, current.Reason) {
		return nil
	}

	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.Get(ctx, req.NamespacedName, falconObject); err != nil {
			return err
		}
		if problem != nil {
			meta.SetStatusCondition(conditions, want)
		} else if c := meta.FindStatusCondition(*conditions, falconv1alpha1.ConditionFailed); c == nil || !slices.Contains(clear, c.Reason) {
			return nil
		} else {
			meta.RemoveStatusCondition(conditions, falconv1alpha1.ConditionFailed)
		}
		return r.Status().Update(ctx, falconObject)
	})
	if err != nil {
		log.Error(err, "Failed to update the falconSecret condition")
	}
	return err
}

// FalconSecretReport is the state a reconciler keeps to report credential problems on a resource.
type FalconSecretReport struct {
	Recorder events.EventRecorder
	Warner   *FalconSecretWarner
}

// Check verifies the falconSecret of falconObject, reports a problem with it as the Failed condition and a Warning
// event, or clears one an earlier reconcile reported. It returns true when the reconcile must stop until the user fixes
// the Secret.
func (rep FalconSecretReport) Check(ctx context.Context, c client.Client, reader client.Reader, req ctrl.Request, log logr.Logger,
	falconObject client.Object, conditions *[]metav1.Condition, fs falconv1alpha1.FalconSecret, requiredKeys ...string) (bool, error) {
	var problem *FalconSecretProblem
	if fs.Enabled {
		var err error
		if problem, err = CheckFalconSecret(ctx, c, reader, fs, requiredKeys...); err != nil {
			return true, err
		}
	}
	return problem != nil, rep.Report(ctx, c, req, log, falconObject, conditions, problem,
		falconv1alpha1.ReasonFalconSecretNotFound, falconv1alpha1.ReasonFalconSecretInvalid)
}

// SecretConflictRequeue is how often a resource whose Secret name is taken checks whether the user freed it.
const SecretConflictRequeue = time.Minute

// Report records problem as the Failed condition and a Warning event, or, without one, clears a Failed condition with
// one of the reasons in clear.
func (rep FalconSecretReport) Report(ctx context.Context, c client.Client, req ctrl.Request, log logr.Logger,
	falconObject client.Object, conditions *[]metav1.Condition, problem *FalconSecretProblem, clear ...string) error {
	if problem != nil {
		log.Info("Not installing until the credentials problem is fixed", "reason", problem.Reason)
	}
	if rep.Warner != nil {
		rep.Warner.Warn(rep.Recorder, falconObject, problem)
	}
	return setFalconSecretCondition(c, ctx, req, log, falconObject, conditions, problem, clear...)
}
