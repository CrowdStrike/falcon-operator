package image_analyzer

import (
	"testing"

	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
)

// Every image analyzer resource carries the image analyzer app.kubernetes.io labels.
func TestImageAnalyzerResourcesHaveHelmAppLabels(t *testing.T) {
	ia := New(nil, Config{
		BaseConfig: components.BaseConfig{
			Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: "my-fcg"}},
			InstallNamespace: "falcon-clusterguard",
		},
	})

	want := map[string]string{
		pkgcommon.KubernetesNameKey:      "falcon-clusterguard",
		pkgcommon.KubernetesInstanceKey:  "my-fcg",
		pkgcommon.KubernetesManagedByKey: "falcon-operator",
		pkgcommon.KubernetesComponentKey: "iar",
	}

	dep, err := ia.deployment()
	if err != nil {
		t.Fatalf("deployment() error: %v", err)
	}
	cm, err := ia.buildConfigMap()
	if err != nil {
		t.Fatalf("buildConfigMap returned error: %v", err)
	}
	objs := map[string]map[string]string{
		"Deployment":              dep.Labels,
		"Deployment pod template": dep.Spec.Template.Labels,
		"ConfigMap":               cm.Labels,
		"Service":                 ia.service().Labels,
	}
	for obj, got := range objs {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: expected label %s=%q, got %q", obj, k, v, got[k])
			}
		}
	}

	for obj, got := range map[string]map[string]string{"Deployment": dep.Labels, "Deployment pod template": dep.Spec.Template.Labels} {
		if v := got[pkgcommon.ClusterGuardInstallGuardTargetLabelKey]; v != pkgcommon.ClusterGuardImageAnalyzerInstallGuardTargetLabelValue {
			t.Errorf("%s: expected label %s=%q, got %q", obj, pkgcommon.ClusterGuardInstallGuardTargetLabelKey, pkgcommon.ClusterGuardImageAnalyzerInstallGuardTargetLabelValue, v)
		}
	}

	if _, ok := dep.Spec.Selector.MatchLabels[pkgcommon.KubernetesInstanceKey]; ok {
		t.Errorf("Deployment selector must not include %s: %v", pkgcommon.KubernetesInstanceKey, dep.Spec.Selector.MatchLabels)
	}
}
