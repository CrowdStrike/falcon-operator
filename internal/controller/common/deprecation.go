package common

import (
	"strings"
	"sync"

	"github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DeprecatedInlineValueReason is the reason of the Warning event emitted for credentials set directly in a resource spec.
const DeprecatedInlineValueReason = "DeprecatedInlineValue"

// ClusterGuardInlineSecretFields returns the paths of the credentials set in a FalconClusterGuard spec, relative to
// prefix. Only the paths are returned, never the values.
func ClusterGuardInlineSecretFields(prefix string, spec *v1alpha1.FalconClusterGuardSpec) []string {
	var fields []string
	if api := spec.FalconAPI; api != nil {
		if api.ClientId != "" {
			fields = append(fields, prefix+".falcon_api.client_id")
		}
		if api.ClientSecret != "" {
			fields = append(fields, prefix+".falcon_api.client_secret")
		}
	}
	if spec.Falcon.PToken != "" {
		fields = append(fields, prefix+".falcon.provisioning_token")
	}
	if spec.ClusterGuardControllerConfig.Falcon.PToken != "" {
		fields = append(fields, prefix+".controller.falcon.provisioning_token")
	}
	if spec.NodeSensor.Falcon.PToken != "" {
		fields = append(fields, prefix+".nodeSensor.falcon.provisioning_token")
	}
	return fields
}

// FalconDeploymentClusterGuardInlineSecretFields returns the paths of the credentials set in a FalconDeployment spec that
// reach the FalconClusterGuard it creates, or none when deployClusterGuard is not set. The FalconClusterGuard does not
// warn itself, since the user wrote the values in the FalconDeployment.
func FalconDeploymentClusterGuardInlineSecretFields(spec *v1alpha1.FalconDeploymentSpec) []string {
	if spec.DeployClusterGuard == nil || !*spec.DeployClusterGuard {
		return nil
	}
	var fields []string
	if api := spec.FalconAPI; api != nil {
		if api.ClientId != "" {
			fields = append(fields, "spec.falcon_api.client_id")
		}
		if api.ClientSecret != "" {
			fields = append(fields, "spec.falcon_api.client_secret")
		}
	}
	return append(fields, ClusterGuardInlineSecretFields("spec.falconClusterGuard", &spec.FalconClusterGuard)...)
}

// DeprecationMessage is the warning for fields, which names the fields but never their values.
func DeprecationMessage(fields []string) string {
	return strings.Join(fields, ", ") + " set in the resource will be deprecated in an upcoming release and is stored " +
		"in plain text; move the values to the Secret named by falconSecret instead"
}

// DeprecationWarner emits a Warning event for credential fields set directly in a resource spec. The zero value is ready
// to use. Each reconciler owns one, so a warning is emitted once per object generation rather than on every requeue,
// and again when the user edits the spec.
type DeprecationWarner struct {
	mu     sync.Mutex
	warned map[types.UID]int64
}

// Warn emits one Warning event on obj naming the deprecated fields, unless it already did for this generation of obj.
// It reports whether it emitted one, so the caller can log it too. It does nothing when no fields are set or obj is
// controlled by a FalconDeployment, which warns about the spec it passes down instead.
func (w *DeprecationWarner) Warn(recorder events.EventRecorder, obj client.Object, fields []string) bool {
	if len(fields) == 0 || IsControlledByFalconDeployment(obj) {
		return false
	}

	w.mu.Lock()
	if gen, ok := w.warned[obj.GetUID()]; ok && gen == obj.GetGeneration() {
		w.mu.Unlock()
		return false
	}
	if w.warned == nil {
		w.warned = make(map[types.UID]int64)
	}
	w.warned[obj.GetUID()] = obj.GetGeneration()
	w.mu.Unlock()

	if recorder != nil {
		recorder.Eventf(obj, nil, corev1.EventTypeWarning, DeprecatedInlineValueReason, "Reconcile", "%s", DeprecationMessage(fields))
	}
	return true
}

// IsControlledByFalconDeployment reports whether obj is controlled by a FalconDeployment.
func IsControlledByFalconDeployment(obj client.Object) bool {
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "FalconDeployment" {
		return false
	}
	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	return err == nil && gv.Group == v1alpha1.GroupVersion.Group
}
