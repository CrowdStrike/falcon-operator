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

const (
	// DeprecatedInlineValueReason is the reason of the Warning event emitted for values set directly in the resource spec.
	DeprecatedInlineValueReason = "DeprecatedInlineValue"

	deprecationAction = "Reconcile"

	// AITapTokenField is the path of the AI-DR collector token, which has useExistingSecret as its replacement instead of falconSecret.
	AITapTokenField = "spec.injector.aitap.aidrCollectorApiToken"
)

// InlineSecretFields returns the paths of the credentials set in the spec of a legacy resource. It must be called on
// the spec as read from the API server: injecting the falconSecret values overwrites these fields in memory.
// Only the paths are returned, never the values.
func InlineSecretFields(api *v1alpha1.FalconAPI, sensor *v1alpha1.FalconSensor) []string {
	var fields []string
	if api != nil {
		if api.ClientId != "" {
			fields = append(fields, "spec.falcon_api.client_id")
		}
		if api.ClientSecret != "" {
			fields = append(fields, "spec.falcon_api.client_secret")
		}
	}
	if sensor != nil && sensor.PToken != "" {
		fields = append(fields, "spec.falcon.provisioning_token")
	}
	return fields
}

// AITapInlineSecretFields returns the path of the AI-DR collector token if it is set in the spec.
func AITapInlineSecretFields(aitap v1alpha1.AITapSpec) []string {
	if aitap.AidrCollectorApiToken == "" {
		return nil
	}
	return []string{AITapTokenField}
}

// FalconDeploymentInlineSecretFields returns the paths of the credentials set anywhere in a FalconDeployment spec: its
// own falcon_api and the specs it passes to the resources it creates. Those resources do not warn themselves, since
// the user wrote the values here.
func FalconDeploymentInlineSecretFields(spec *v1alpha1.FalconDeploymentSpec) []string {
	fields := InlineSecretFields(spec.FalconAPI, nil)
	for _, child := range []struct {
		section string
		fields  []string
	}{
		{"falconAdmission", InlineSecretFields(spec.FalconAdmission.FalconAPI, &spec.FalconAdmission.Falcon)},
		{"falconNodeSensor", InlineSecretFields(spec.FalconNodeSensor.FalconAPI, &spec.FalconNodeSensor.Falcon.FalconSensor)},
		{"falconImageAnalyzer", InlineSecretFields(spec.FalconImageAnalyzer.FalconAPI, nil)},
		{"falconContainerSensor", append(InlineSecretFields(spec.FalconContainerSensor.FalconAPI, &spec.FalconContainerSensor.Falcon),
			AITapInlineSecretFields(spec.FalconContainerSensor.Injector.AITap)...)},
	} {
		for _, f := range child.fields {
			fields = append(fields, "spec."+child.section+"."+strings.TrimPrefix(f, "spec."))
		}
	}
	return fields
}

// DeprecationWarner emits a Warning event for credential fields set directly in a resource spec. The zero value is ready
// to use. Each reconciler owns one, so a warning is emitted once per object generation rather than on every requeue,
// and again when the user edits the spec.
type DeprecationWarner struct {
	mu     sync.Mutex
	warned map[types.UID]int64
}

// Warn emits one Warning event on obj naming the deprecated fields, unless it already did for this generation of obj.
// It does nothing when the recorder is nil, no fields are set, or obj is controlled by a FalconDeployment, which
// warns about its own spec instead.
func (w *DeprecationWarner) Warn(recorder events.EventRecorder, obj client.Object, fields []string) {
	if recorder == nil || len(fields) == 0 || isControlledByFalconDeployment(obj) {
		return
	}

	w.mu.Lock()
	if gen, ok := w.warned[obj.GetUID()]; ok && gen == obj.GetGeneration() {
		w.mu.Unlock()
		return
	}
	if w.warned == nil {
		w.warned = make(map[types.UID]int64)
	}
	w.warned[obj.GetUID()] = obj.GetGeneration()
	w.mu.Unlock()

	var replacements []string
	var legacy, aitap []string
	for _, f := range fields {
		if strings.HasSuffix(f, ".aidrCollectorApiToken") {
			aitap = append(aitap, f)
		} else {
			legacy = append(legacy, f)
		}
	}
	if len(legacy) > 0 {
		replacements = append(replacements, "falconSecret")
	}
	if len(aitap) > 0 {
		replacements = append(replacements, "aitap.useExistingSecret with aitap.aidrSecretName")
	}

	recorder.Eventf(obj, nil, corev1.EventTypeWarning, DeprecatedInlineValueReason, deprecationAction,
		"%s set in the resource will be deprecated in an upcoming release; use %s instead",
		strings.Join(fields, ", "), strings.Join(replacements, " and "))
}

func isControlledByFalconDeployment(obj client.Object) bool {
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "FalconDeployment" {
		return false
	}
	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	return err == nil && gv.Group == v1alpha1.GroupVersion.Group
}
