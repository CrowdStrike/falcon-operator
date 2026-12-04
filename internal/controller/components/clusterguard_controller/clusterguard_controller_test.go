package clusterguard_controller

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
)

func TestClusterGuardDeploymentReturnsDeployment(t *testing.T) {
	name := common.ClusterGuardControllerDeploymentName
	namespace := "falcon-clusterguard"
	imageUri := "quay.io/crowdstrike/falcon-clusterguard:latest"
	imagePullPolicy := corev1.PullIfNotPresent
	imagePullSecrets := []corev1.LocalObjectReference{{Name: "mysecret"}}

	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: namespace,
			Image:            imageUri,
			ImagePullPolicy:  imagePullPolicy,
			ImagePullSecrets: imagePullSecrets,
		},
	})
	dep := a.Deployment()

	if dep == nil {
		t.Fatal("expected non-nil Deployment")
	}
	if dep.Name != name {
		t.Errorf("expected name %q, got %q", name, dep.Name)
	}
	if dep.Namespace != namespace {
		t.Errorf("expected namespace %q, got %q", namespace, dep.Namespace)
	}
	if len(dep.Spec.Template.Spec.Containers) != 3 {
		t.Errorf("expected 3 containers, got %d", len(dep.Spec.Template.Spec.Containers))
	}
	if dep.Spec.Template.Spec.Containers[0].Image != imageUri {
		t.Errorf("expected image %q, got %q", imageUri, dep.Spec.Template.Spec.Containers[0].Image)
	}
	var names []string
	for _, c := range dep.Spec.Template.Spec.Containers {
		names = append(names, c.Name)
	}
	if want := []string{"falcon-ac", "falcon-client", "falcon-watcher"}; !slices.Equal(names, want) {
		t.Errorf("expected containers %v, got %v", want, names)
	}
	if got := dep.Spec.Template.Labels["app"]; got != "falcon-clusterguard" {
		t.Errorf("expected pod label app=falcon-clusterguard, got %q", got)
	}
}

func TestClusterGuardDeploymentWatcherPort(t *testing.T) {
	for _, tc := range []struct {
		name string
		port *int32
		want int32
	}{
		{"default", nil, falconv1alpha1.ClusterGuardWatcherPortDefault},
		{"custom", ptr.To(int32(4081)), 4081},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(nil, Config{ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{WatcherPort: tc.port}})
			containers := a.Deployment().Spec.Template.Spec.Containers
			i := slices.IndexFunc(containers, func(c corev1.Container) bool { return c.Name == "falcon-watcher" })
			if i < 0 {
				t.Fatal("expected a falcon-watcher container")
			}
			watcher := containers[i]

			if arg := fmt.Sprintf("-http-port=%d", tc.want); !slices.Contains(watcher.Args, arg) {
				t.Errorf("expected arg %q, got %v", arg, watcher.Args)
			}
			p := slices.IndexFunc(watcher.Ports, func(p corev1.ContainerPort) bool { return p.Name == "healthcheck" })
			if p < 0 || watcher.Ports[p].ContainerPort != tc.want {
				t.Errorf("expected healthcheck port %d, got %v", tc.want, watcher.Ports)
			}
			for probe, got := range map[string]*corev1.Probe{"startup": watcher.StartupProbe, "liveness": watcher.LivenessProbe} {
				if got == nil || got.HTTPGet == nil || got.HTTPGet.Port.IntVal != tc.want {
					t.Errorf("expected %s probe on port %d, got %+v", probe, tc.want, got)
				}
			}
		})
	}
}

// falcon-client uses resourcesClient only when admission control is enabled, and resourcesClientNoWebhook otherwise,
// including when admissionControlEnabled is unset.
func TestClusterGuardDeploymentClientResources(t *testing.T) {
	client := corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")}}
	noWebhook := corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("64Mi")}}
	for _, tc := range []struct {
		name             string
		admissionControl *bool
		want             corev1.ResourceRequirements
	}{
		{"unset", nil, noWebhook},
		{"disabled", ptr.To(false), noWebhook},
		{"enabled", ptr.To(true), client},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(nil, Config{ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
				AdmissionControlEnabled:  tc.admissionControl,
				ResourcesClient:          &client,
				ResourcesClientNoWebhook: &noWebhook,
			}})
			containers := a.Deployment().Spec.Template.Spec.Containers
			i := slices.IndexFunc(containers, func(c corev1.Container) bool { return c.Name == "falcon-client" })
			if i < 0 {
				t.Fatal("expected a falcon-client container")
			}
			if got := containers[i].Resources; !equality.Semantic.DeepEqual(got, tc.want) {
				t.Errorf("expected resources %v, got %v", tc.want, got)
			}
		})
	}
}

func TestClusterGuardDeploymentRunAsUser(t *testing.T) {
	for _, tc := range []struct {
		name      string
		openShift bool
		want      *int64
	}{
		{"kubernetes sets a fixed non-root UID", false, ptr.To(common.ClusterGuardControllerRunAsUser)},
		{"openshift leaves the UID to the SCC", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(nil, Config{BaseConfig: components.BaseConfig{OpenShift: tc.openShift}})
			sc := a.Deployment().Spec.Template.Spec.SecurityContext
			if sc == nil || sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot {
				t.Fatalf("expected runAsNonRoot=true, got %+v", sc)
			}
			if !equality.Semantic.DeepEqual(sc.RunAsUser, tc.want) {
				t.Errorf("expected runAsUser %v, got %v", ptr.Deref(tc.want, -1), ptr.Deref(sc.RunAsUser, -1))
			}
		})
	}
}

func TestClusterGuardValidatingWebhookReturnsWebhook(t *testing.T) {
	namespace := "falcon-clusterguard"
	caBundle := []byte("fake-ca")
	extraDisabledNamespaces := []string{"kube-system"}

	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: namespace,
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			DisabledNamespaces: falconv1alpha1.FalconClusterGuardControllerNamespace{
				Namespaces: extraDisabledNamespaces,
			},
		},
	})
	webhook := a.ValidatingWebhook(caBundle)

	if webhook == nil {
		t.Fatal("expected non-nil ValidatingWebhookConfiguration")
	}
	if webhook.Name != common.ClusterGuardControllerValidatingWebhookName {
		t.Errorf("expected name %q, got %q", common.ClusterGuardControllerValidatingWebhookName, webhook.Name)
	}
	if len(webhook.Webhooks) != 2 {
		t.Errorf("expected 2 webhooks, got %d", len(webhook.Webhooks))
	}
}

func TestClusterGuardValidatingWebhookClientConfig(t *testing.T) {
	namespace := "falcon-clusterguard"
	port := int32(8443)

	t.Run("service", func(t *testing.T) {
		a := New(nil, Config{
			BaseConfig:                   components.BaseConfig{InstallNamespace: namespace},
			ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{Port: &port},
		})
		for _, w := range a.ValidatingWebhook(nil).Webhooks {
			svc := w.ClientConfig.Service
			if w.ClientConfig.URL != nil || svc == nil {
				t.Fatalf("%s: expected a Service reference and no URL, got %+v", w.Name, w.ClientConfig)
			}
			if svc.Name != common.ClusterGuardControllerWebhookServiceName || svc.Namespace != namespace ||
				*svc.Path != "/validate" || *svc.Port != port {
				t.Errorf("%s: unexpected Service reference %+v", w.Name, svc)
			}
		}
	})

	t.Run("domainName", func(t *testing.T) {
		a := New(nil, Config{
			BaseConfig: components.BaseConfig{InstallNamespace: namespace},
			ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
				Port:       &port,
				DomainName: "testing.io",
			},
		})
		want := "https://webhook.falcon-clusterguard.svc.testing.io:8443/validate"
		for _, w := range a.ValidatingWebhook(nil).Webhooks {
			if w.ClientConfig.Service != nil || w.ClientConfig.URL == nil || *w.ClientConfig.URL != want {
				t.Errorf("%s: expected URL %q and no Service reference, got %+v", w.Name, want, w.ClientConfig)
			}
		}
	})
}

// KAC reads the timeout from the first webhook entry and applies it to every review, so all entries must match.
func TestClusterGuardValidatingWebhookTimeoutSeconds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout *int32
		want    int32
	}{
		{"default", nil, falconv1alpha1.ClusterGuardAdmissionControlTimeoutDefault},
		{"from spec", ptr.To(int32(25)), 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(nil, Config{ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
				AdmissionControlTimeoutSeconds: tc.timeout,
			}})
			for _, w := range a.ValidatingWebhook(nil).Webhooks {
				if got := ptr.Deref(w.TimeoutSeconds, 0); got != tc.want {
					t.Errorf("%s: expected timeoutSeconds %d, got %d", w.Name, tc.want, got)
				}
			}
		})
	}
}

func TestClusterGuardValidatingWebhookDeduplicatesNamespaces(t *testing.T) {
	namespace := "falcon-clusterguard"
	caBundle := []byte("fake-ca")
	// Pass a duplicate of a default disabled namespace
	extraDisabledNamespaces := []string{namespace, namespace}

	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: namespace,
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			DisabledNamespaces: falconv1alpha1.FalconClusterGuardControllerNamespace{
				Namespaces: extraDisabledNamespaces,
			},
		},
	})
	webhook := a.ValidatingWebhook(caBundle)

	if webhook == nil {
		t.Fatal("expected non-nil ValidatingWebhookConfiguration")
	}
	// The main webhook's namespace selector values should not have duplicates
	nsSelector := webhook.Webhooks[0].NamespaceSelector
	if nsSelector == nil || len(nsSelector.MatchExpressions) == 0 {
		t.Fatal("expected namespace selector with match expressions")
	}
	values := nsSelector.MatchExpressions[0].Values
	seen := map[string]int{}
	for _, v := range values {
		seen[v]++
		if seen[v] > 1 {
			t.Errorf("duplicate namespace %q found in selector values", v)
		}
	}
}

// configMap builder tests

func TestAdmissionConfigMapHasRequiredKeys(t *testing.T) {
	trueVal := true
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
			Cid:              "abc123",
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			AdmissionControlEnabled: &trueVal,
		},
	})
	cm := a.configMap()

	if cm == nil {
		t.Fatal("expected non-nil ConfigMap")
	}

	requiredKeys := []string{
		"FALCON_MODE",
		"__CS_ADMISSION_CONTROL_ENABLED",
		"__CS_WATCH_EVENTS_ENABLED",
		"__CS_SNAPSHOTS_ENABLED",
		"__CS_SNAPSHOT_INTERVAL",
		"FALCONCTL_OPT_CID",
	}
	for _, k := range requiredKeys {
		if _, ok := cm.Data[k]; !ok {
			t.Errorf("expected ConfigMap key %q to be present", k)
		}
	}

	if cm.Data["FALCON_MODE"] != "fcg_controller" {
		t.Errorf("expected FALCON_MODE=fcg_controller, got %q", cm.Data["FALCON_MODE"])
	}
}

func TestAdmissionConfigMapAdmissionControlEnabled(t *testing.T) {
	trueVal := true
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{AdmissionControlEnabled: &trueVal},
	})
	cm := a.configMap()

	if cm.Data["__CS_ADMISSION_CONTROL_ENABLED"] != "true" {
		t.Errorf("expected __CS_ADMISSION_CONTROL_ENABLED=true, got %q", cm.Data["__CS_ADMISSION_CONTROL_ENABLED"])
	}
}

func TestAdmissionConfigMapAdmissionControlDisabled(t *testing.T) {
	falseVal := false
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{AdmissionControlEnabled: &falseVal},
	})
	cm := a.configMap()

	if cm.Data["__CS_ADMISSION_CONTROL_ENABLED"] != "false" {
		t.Errorf("expected __CS_ADMISSION_CONTROL_ENABLED=false, got %q", cm.Data["__CS_ADMISSION_CONTROL_ENABLED"])
	}
}

func TestAdmissionConfigMapAdmissionControlNilIsFalse(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{AdmissionControlEnabled: nil},
	})
	cm := a.configMap()

	if cm.Data["__CS_ADMISSION_CONTROL_ENABLED"] != "false" {
		t.Errorf("expected __CS_ADMISSION_CONTROL_ENABLED=false when nil (default disabled), got %q", cm.Data["__CS_ADMISSION_CONTROL_ENABLED"])
	}
}

func TestAdmissionConfigMapCidIsSet(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
			Cid:              "asdfasdf00000000000000000000000000000000-ab",
		},
	})
	cm := a.configMap()

	if cm.Data["FALCONCTL_OPT_CID"] != "asdfasdf00000000000000000000000000000000-ab" {
		t.Errorf("expected FALCONCTL_OPT_CID to match, got %q", cm.Data["FALCONCTL_OPT_CID"])
	}
}

func TestAdmissionConfigMapIARNamespaceIsInstallNamespace(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
	})
	cm := a.configMap()

	if cm.Data["__CS_IAR_NAMESPACE"] != "falcon-clusterguard" {
		t.Errorf("expected __CS_IAR_NAMESPACE=falcon-clusterguard, got %q", cm.Data["__CS_IAR_NAMESPACE"])
	}
}

func TestAdmissionConfigMapTLSVersionMinimumWhenSet(t *testing.T) {
	tlsMin := "TLS1.3"
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			TLSVersionMinimum: &tlsMin,
		},
	})
	cm := a.configMap()

	if cm.Data["__CS_TLS_PROTOCOL_MIN"] != "TLS1.3" {
		t.Errorf("expected __CS_TLS_PROTOCOL_MIN=TLS1.3, got %q", cm.Data["__CS_TLS_PROTOCOL_MIN"])
	}
}

func TestAdmissionConfigMapTLSVersionMinimumAbsentWhenUnset(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
	})
	cm := a.configMap()

	if _, ok := cm.Data["__CS_TLS_PROTOCOL_MIN"]; ok {
		t.Errorf("expected __CS_TLS_PROTOCOL_MIN to be absent when TLSVersionMinimum is nil, got %q", cm.Data["__CS_TLS_PROTOCOL_MIN"])
	}
}

func TestClusterNameConfigMapHasClusterName(t *testing.T) {
	clusterName := "my-cluster"
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
		ClusterName: &clusterName,
	})
	cm := a.clusterNameConfigMap()

	if cm == nil {
		t.Fatal("expected non-nil ClusterName ConfigMap")
	}
	if cm.Data["ClusterName"] != clusterName {
		t.Errorf("expected ClusterName=%q, got %q", clusterName, cm.Data["ClusterName"])
	}
}

// ServiceAccount builder tests

// assets.ServiceAccount is covered in the assets package; this only checks which
// config fields the controller feeds into it.
func TestAdmissionServiceAccountWiring(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
			ImagePullSecrets: []corev1.LocalObjectReference{{Name: "my-pull-secret"}},
		},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			ServiceAccount: falconv1alpha1.FalconClusterGuardControllerServiceAccount{
				Annotations: map[string]string{"iam.amazonaws.com/role": "arn:aws:iam::123:role/my-role"},
			},
		},
	})
	sa := a.serviceAccount()

	if len(sa.ImagePullSecrets) != 1 || sa.ImagePullSecrets[0].Name != "my-pull-secret" {
		t.Errorf("expected ImagePullSecrets [my-pull-secret], got %v", sa.ImagePullSecrets)
	}
	if sa.Annotations["iam.amazonaws.com/role"] != "arn:aws:iam::123:role/my-role" {
		t.Errorf("expected ClusterGuardController.ServiceAccount annotations to be propagated, got %v", sa.Annotations)
	}
}

// ClusterRoleBinding / RoleBinding builder tests

// assets.ClusterRoleBinding and assets.RoleBinding are covered in the assets package;
// these only check the role, ServiceAccount and namespace the controller passes in.
func TestAdmissionClusterRoleBindingWiring(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "test-ns",
		},
	})
	crb := a.clusterRoleBinding()

	if crb.RoleRef.Name != common.ClusterGuardControllerClusterRoleName {
		t.Errorf("expected RoleRef.Name=%q, got %q", common.ClusterGuardControllerClusterRoleName, crb.RoleRef.Name)
	}
	if len(crb.Subjects) != 1 {
		t.Fatalf("expected 1 subject, got %d", len(crb.Subjects))
	}
	if crb.Subjects[0].Name != common.ClusterGuardControllerServiceAccountName {
		t.Errorf("expected subject Name=%q, got %q", common.ClusterGuardControllerServiceAccountName, crb.Subjects[0].Name)
	}
	if crb.Subjects[0].Namespace != "test-ns" {
		t.Errorf("expected subject Namespace=%q, got %q", "test-ns", crb.Subjects[0].Namespace)
	}
}

func TestAdmissionRoleBindingWiring(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "test-ns",
		},
	})
	rb := a.roleBinding()

	if rb.RoleRef.Name != common.ClusterGuardControllerNamespaceRoleName {
		t.Errorf("expected RoleRef.Name=%q, got %q", common.ClusterGuardControllerNamespaceRoleName, rb.RoleRef.Name)
	}
	if len(rb.Subjects) != 1 {
		t.Fatalf("expected 1 subject, got %d", len(rb.Subjects))
	}
	if rb.Subjects[0].Name != common.ClusterGuardControllerServiceAccountName {
		t.Errorf("expected subject Name=%q, got %q", common.ClusterGuardControllerServiceAccountName, rb.Subjects[0].Name)
	}
	if rb.Subjects[0].Namespace != "test-ns" {
		t.Errorf("expected subject Namespace=%q, got %q", "test-ns", rb.Subjects[0].Namespace)
	}
}

// The clusterguard controller may create any Secret in its namespace, but update or delete only the install guard
// Secret.
func TestAdmissionRoleSecretRules(t *testing.T) {
	a := New(nil, Config{BaseConfig: components.BaseConfig{InstallNamespace: "test-ns"}})
	role := a.role()

	if role.Namespace != "test-ns" {
		t.Errorf("expected namespace %q, got %q", "test-ns", role.Namespace)
	}
	var unrestricted, named []string
	for _, rule := range role.Rules {
		if !slices.Contains(rule.Resources, "secrets") {
			continue
		}
		if len(rule.ResourceNames) == 0 {
			unrestricted = append(unrestricted, rule.Verbs...)
			continue
		}
		if !slices.Equal(rule.ResourceNames, []string{common.ClusterGuardInstallGuardSecretName}) {
			t.Errorf("unexpected secrets resourceNames %v", rule.ResourceNames)
		}
		named = append(named, rule.Verbs...)
	}
	if want := []string{"create"}; !slices.Equal(unrestricted, want) {
		t.Errorf("unrestricted secrets verbs = %v, want %v", unrestricted, want)
	}
	if want := []string{"update", "delete"}; !slices.Equal(named, want) {
		t.Errorf("install guard Secret verbs = %v, want %v", named, want)
	}
}

// WebhookService builder tests

func TestAdmissionWebhookServiceSelectorUsesClusterGuardApp(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "test-ns",
		},
	})
	svc := a.webhookService()

	if svc.Spec.Selector["app"] != common.ClusterGuardServiceApp {
		t.Errorf("expected selector app=%q, got %q", common.ClusterGuardServiceApp, svc.Spec.Selector["app"])
	}
}

func TestAdmissionWebhookServicePort(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
	})
	svc := a.webhookService()

	if len(svc.Spec.Ports) != 1 {
		t.Fatalf("expected 1 port, got %d", len(svc.Spec.Ports))
	}
	if svc.Spec.Ports[0].Port != common.FalconServiceHTTPSPort {
		t.Errorf("expected port %d, got %d", common.FalconServiceHTTPSPort, svc.Spec.Ports[0].Port)
	}
}

// APIService builder tests

func TestAdmissionAPIServiceSelectorUsesClusterGuardApp(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "test-ns",
		},
	})
	svc := a.apiService()

	if svc.Spec.Selector["app"] != common.ClusterGuardServiceApp {
		t.Errorf("expected selector app=%q, got %q", common.ClusterGuardServiceApp, svc.Spec.Selector["app"])
	}
}

func TestAdmissionAPIServicePort(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
	})
	svc := a.apiService()

	if len(svc.Spec.Ports) != 1 {
		t.Fatalf("expected 1 port, got %d", len(svc.Spec.Ports))
	}
	if svc.Spec.Ports[0].Port != common.FalconServiceHTTPSPort {
		t.Errorf("expected port %d, got %d", common.FalconServiceHTTPSPort, svc.Spec.Ports[0].Port)
	}
}

func TestAdmissionWebhookAndAPIServiceHaveDifferentPortNames(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: "falcon-clusterguard",
		},
	})
	webhook := a.webhookService()
	api := a.apiService()

	if webhook.Spec.Ports[0].Name == api.Spec.Ports[0].Name {
		t.Errorf("expected webhook and API service port names to differ, both are %q",
			webhook.Spec.Ports[0].Name)
	}
}

// ResourceQuota builder tests

func TestResourceQuotaDefaultPods(t *testing.T) {
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{InstallNamespace: "falcon-clusterguard"},
	})
	rq := a.resourceQuota()

	pods, ok := rq.Spec.Hard[corev1.ResourcePods]
	if !ok {
		t.Fatal("expected ResourcePods in Hard limits")
	}
	if pods.Value() != int64(defaultResourceQuotaPods) {
		t.Errorf("expected %d pods, got %d", defaultResourceQuotaPods, pods.Value())
	}
}

func TestResourceQuotaCustomPods(t *testing.T) {
	custom := int32(5)
	a := New(nil, Config{
		BaseConfig: components.BaseConfig{InstallNamespace: "falcon-clusterguard"},
		ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
			ResourceQuotaPods: &custom,
		},
	})
	rq := a.resourceQuota()

	pods, ok := rq.Spec.Hard[corev1.ResourcePods]
	if !ok {
		t.Fatal("expected ResourcePods in Hard limits")
	}
	if pods.Value() != int64(custom) {
		t.Errorf("expected %d pods, got %d", custom, pods.Value())
	}
}

func TestClusterGuardDeploymentAPICAVolume(t *testing.T) {
	for _, tt := range []struct {
		name        string
		certManager bool
		wantSecret  string
		wantItems   []corev1.KeyToPath
	}{
		{name: "self-signed", wantSecret: common.ClusterGuardControllerAPICASecretName},
		{name: "cert-manager", certManager: true, wantSecret: common.ClusterGuardControllerAPITLSSecretName,
			wantItems: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := New(nil, Config{BaseConfig: components.BaseConfig{
				InstallNamespace:     "falcon-clusterguard",
				CertManagerInstalled: tt.certManager,
				CertManager:          falconv1alpha1.FalconClusterGuardCertManager{Enabled: ptr.To(tt.certManager)},
			}})
			var found bool
			for _, v := range a.Deployment().Spec.Template.Spec.Volumes {
				if v.Secret != nil && (v.Secret.DefaultMode == nil || *v.Secret.DefaultMode != 420) {
					t.Errorf("volume %s DefaultMode = %v, want 420", v.Name, v.Secret.DefaultMode)
				}
				if v.Name != "falcon-api-ca" {
					continue
				}
				found = true
				if v.Secret.SecretName != tt.wantSecret || !reflect.DeepEqual(v.Secret.Items, tt.wantItems) {
					t.Errorf("falcon-api-ca = %s %v, want %s %v", v.Secret.SecretName, v.Secret.Items, tt.wantSecret, tt.wantItems)
				}
			}
			if !found {
				t.Fatal("no falcon-api-ca volume")
			}
		})
	}
}
