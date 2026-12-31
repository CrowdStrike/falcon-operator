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

// FalconDeploymentInlineSecretFields returns the paths of the credentials set in a FalconDeployment's falcon_api, and in
// falconClusterGuard when deployClusterGuard is set.
func FalconDeploymentInlineSecretFields(spec *v1alpha1.FalconDeploymentSpec) []string {
	var fields []string
	if api := spec.FalconAPI; api != nil {
		if api.ClientId != "" {
			fields = append(fields, "spec.falcon_api.client_id")
		}
		if api.ClientSecret != "" {
			fields = append(fields, "spec.falcon_api.client_secret")
		}
	}
	if spec.DeployClusterGuard != nil && *spec.DeployClusterGuard {
		fields = append(fields, ClusterGuardInlineSecretFields("spec.falconClusterGuard", &spec.FalconClusterGuard)...)
	}
	return fields
}

// DeprecationMessage is the warning for fields, which names the fields but never their values.
func DeprecationMessage(fields []string) string {
	return strings.Join(fields, ", ") + " set in the resource will be deprecated in an upcoming release and is stored " +
		"in plain text; move the values to the Secret named by falconSecret"
}

// DeprecationWarner emits a Warning event once per object generation. The zero value is ready to use.
type DeprecationWarner struct {
	mu     sync.Mutex
	warned map[types.UID]int64
}

// Warn emits a Warning event on obj naming fields and reports whether it did. It skips objects controlled by a
// FalconDeployment, which warns instead.
func (w *DeprecationWarner) Warn(recorder events.EventRecorder, obj client.Object, fields []string) bool {
	if len(fields) == 0 || isControlledByFalconDeployment(obj) {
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

func isControlledByFalconDeployment(obj client.Object) bool {
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "FalconDeployment" {
		return false
	}
	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	return err == nil && gv.Group == v1alpha1.GroupVersion.Group
}
