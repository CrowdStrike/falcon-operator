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

// FalconSecretProblem describes why the credentials of a resource cannot be used, for the user to fix. Its message
// never holds a value from a Secret.
type FalconSecretProblem struct {
	Reason  string
	Message string
}

// Error makes a problem an error, so it can be returned through code that reports errors; see AsFalconSecretProblem.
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

// CheckFalconSecret verifies that the user's falconSecret exists and has each of requiredKeys, and returns its
// resourceVersion. The operator copies the values each workload uses into a Secret it manages, so the Secret may be in
// any namespace.
//
// A problem is returned for something the user fixes by editing or creating the Secret; err is only set when the
// Secret cannot be read for another reason, which the caller retries.
func CheckFalconSecret(ctx context.Context, c client.Client, reader client.Reader, fs falconv1alpha1.FalconSecret,
	requiredKeys ...string) (version string, problem *FalconSecretProblem, err error) {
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

// FalconSecretReasons are the reasons of a falconSecret that cannot be read. A reconcile clears them once it reads the
// Secret, before it copies the values.
var FalconSecretReasons = []string{falconv1alpha1.ReasonFalconSecretNotFound, falconv1alpha1.ReasonFalconSecretInvalid}

// SecretConflictReasons are the reasons of a Secret the operator cannot write. A reconcile clears them once it writes
// the Secret.
var SecretConflictReasons = []string{falconv1alpha1.ReasonSecretConflict}

// SetFalconSecretCondition reports problem as the Failed condition of falconObject, so the user sees why the workload
// was not created or rolled. With no problem it removes a Failed condition whose reason is one of clear, and leaves one
// that some other step set. conditions points into falconObject's status; like ConditionsSet, it re-fetches
// falconObject before writing, so it runs before the reconcile reads values injected into falconObject.
func SetFalconSecretCondition(r client.Client, ctx context.Context, req ctrl.Request, log logr.Logger, falconObject client.Object,
	conditions *[]metav1.Condition, generation int64, problem *FalconSecretProblem, clear ...string) error {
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
			// Another step set a Failed condition since it was read; it is not this one to clear.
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

// HasFailedReason reports whether conditions hold a Failed condition with one of reasons.
func HasFailedReason(conditions []metav1.Condition, reasons ...string) bool {
	c := meta.FindStatusCondition(conditions, falconv1alpha1.ConditionFailed)
	return c != nil && slices.Contains(reasons, c.Reason)
}

// FalconSecretReport is the state a reconciler keeps to report credential problems on a resource.
type FalconSecretReport struct {
	Recorder events.EventRecorder
	Warner   *FalconSecretWarner
}

// Check verifies the falconSecret of falconObject before its values are read, reports a problem with it as the Failed
// condition and a Warning event, or clears one an earlier reconcile reported. It returns true when the reconcile must
// stop until the user fixes the Secret. requiredKeys are the keys the workload cannot run without.
//
// Reporting re-fetches falconObject, so Check runs before the falconSecret values are injected into it.
func (rep FalconSecretReport) Check(ctx context.Context, c client.Client, reader client.Reader, req ctrl.Request, log logr.Logger,
	falconObject client.Object, conditions *[]metav1.Condition, fs falconv1alpha1.FalconSecret, requiredKeys ...string) (bool, error) {
	var problem *FalconSecretProblem
	if fs.Enabled {
		var err error
		if _, problem, err = CheckFalconSecret(ctx, c, reader, fs, requiredKeys...); err != nil {
			return true, err
		}
	}
	return problem != nil, rep.Report(ctx, c, req, log, falconObject, conditions, problem, FalconSecretReasons...)
}

// SecretConflictRequeue is how often a resource whose Secret name is taken checks whether the user freed it.
const SecretConflictRequeue = time.Minute

// SyncResult is what a reconcile does after writing the operator's Secret.
type SyncResult int

const (
	// SyncContinue means the Secret was written and the reconcile goes on.
	SyncContinue SyncResult = iota
	// SyncStop means the reconcile stops because the write failed, returned for a retry.
	SyncStop
	// SyncConflict means a Secret the operator does not manage holds the name, reported on the resource. No watch sees
	// the user remove that Secret, so the caller retries after SecretConflictRequeue.
	SyncConflict
	// SyncRequeue means the reconcile starts over: it cleared a conflict an earlier reconcile reported, which re-fetched
	// the resource and dropped the values injected into it.
	SyncRequeue
)

// Synced handles the error of writing the operator's Secret.
func (rep FalconSecretReport) Synced(ctx context.Context, c client.Client, req ctrl.Request, log logr.Logger,
	falconObject client.Object, conditions *[]metav1.Condition, syncErr error) (SyncResult, error) {
	if problem := AsFalconSecretProblem(syncErr); problem != nil {
		return SyncConflict, rep.Report(ctx, c, req, log, falconObject, conditions, problem)
	} else if syncErr != nil {
		return SyncStop, syncErr
	}
	if !HasFailedReason(*conditions, SecretConflictReasons...) {
		return SyncContinue, nil
	}
	return SyncRequeue, rep.Report(ctx, c, req, log, falconObject, conditions, nil, SecretConflictReasons...)
}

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
	return SetFalconSecretCondition(c, ctx, req, log, falconObject, conditions, falconObject.GetGeneration(), problem, clear...)
}

// Result returns the ctrl.Result for a reconcile that stops after Synced reported result.
func (result SyncResult) Result() ctrl.Result {
	switch result {
	case SyncRequeue:
		return ctrl.Result{RequeueAfter: time.Second}
	case SyncConflict:
		return ctrl.Result{RequeueAfter: SecretConflictRequeue}
	}
	return ctrl.Result{}
}
