package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/test/utils"

	//nolint:golint
	//nolint:revive
	. "github.com/onsi/ginkgo/v2"

	//nolint:golint
	//nolint:revive
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"
)

type tokenRequest struct {
	Status struct {
		Token string `json:"token"`
	} `json:"status"`
}

func serviceAccountToken() (string, error) {
	const tokenRequestRawString = `{
		"apiVersion": "authentication.k8s.io/v1",
		"kind": "TokenRequest"
	}`

	// Temporary file to store the token request
	secretName := fmt.Sprintf("%s-token-request", serviceAccountName)
	tokenRequestFile := filepath.Join("/tmp", secretName)
	err := os.WriteFile(tokenRequestFile, []byte(tokenRequestRawString), os.FileMode(0o644))
	if err != nil {
		return "", err
	}

	var out string
	verifyTokenCreation := func(g Gomega) {
		// Execute kubectl command to create the token
		cmd := exec.Command("kubectl", "create", "--raw", fmt.Sprintf(
			"/api/v1/namespaces/%s/serviceaccounts/%s/token",
			namespace,
			serviceAccountName,
		), "-f", tokenRequestFile)

		output, err := cmd.CombinedOutput()
		g.Expect(err).NotTo(HaveOccurred())

		// Parse the JSON output to extract the token
		var token tokenRequest
		err = json.Unmarshal(output, &token)
		g.Expect(err).NotTo(HaveOccurred())

		out = token.Status.Token
	}
	Eventually(verifyTokenCreation).Should(Succeed())

	return out, err
}

// getMetricsOutput retrieves and returns the logs from the curl pod used to access the metrics endpoint.
func getMetricsOutput() string {
	By("getting the curl-metrics logs")
	cmd := exec.Command("kubectl", "logs", "curl-metrics", "-n", namespace)
	metricsOutput, err := utils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "Failed to retrieve logs from curl pod")
	Expect(metricsOutput).To(ContainSubstring("< HTTP/1.1 200 OK"))
	return string(metricsOutput)
}

func getCredentials() (client_id string, client_secret string) {
	if clientID, ok := os.LookupEnv("FALCON_CLIENT_ID"); ok {
		client_id = clientID
	}

	if clientSecret, ok := os.LookupEnv("FALCON_CLIENT_SECRET"); ok {
		client_secret = clientSecret
	}
	return client_id, client_secret
}

// ensureFalconSecret creates the Falcon API credentials secret in namespace, and the namespace, from FALCON_CLIENT_ID and
// FALCON_CLIENT_SECRET. The workloads read the secret, so it lives in the namespace they are installed in. It reports
// false without creating anything when the credentials are not set. Applying instead of creating lets every test that
// needs the secret call it, whichever ran before. The credentials reach kubectl through its environment, never its
// arguments.
func ensureFalconSecret(namespace string) (bool, error) {
	return ensureFalconSecretNamed(namespace, falconSecretName)
}

// ensureFalconSecretNamed is ensureFalconSecret for a secret with a name other than falconSecretName, such as the
// name GKE Autopilot requires.
func ensureFalconSecretNamed(namespace, secretName string) (bool, error) {
	falconClientID, falconClientSecret := getCredentials()
	if falconClientID == "" || falconClientSecret == "" {
		return false, nil
	}
	namespaceCmd := exec.Command("sh", "-c",
		fmt.Sprintf("kubectl create ns %s --dry-run=client -o yaml | kubectl apply -f -", namespace))
	if _, err := utils.Run(namespaceCmd); err != nil {
		return false, err
	}
	secretCmd := exec.Command("sh", "-c",
		fmt.Sprintf("kubectl create secret generic %s -n %s --from-literal=falcon-client-id=\"$FALCON_CLIENT_ID\" --from-literal=falcon-client-secret=\"$FALCON_CLIENT_SECRET\" --dry-run=client -o yaml | kubectl apply -f -",
			secretName, namespace))
	if _, err := utils.Run(secretCmd); err != nil {
		return false, err
	}
	return true, nil
}

// addFalconSecretToManifest creates the Falcon API credentials secret in installNamespace, the namespace the manifest
// installs to, and points the falconSecret of the manifest at it. The credentials are never written to the manifest.
func addFalconSecretToManifest(manifest, installNamespace string) {
	addNamedFalconSecretToManifest(manifest, installNamespace, falconSecretName, true)
}

// addNamedFalconSecretToManifest is addFalconSecretToManifest for a secret named secretName. Set replaceSecretName to
// false when the manifest already holds the secret name, as the GKE Autopilot sample does.
func addNamedFalconSecretToManifest(manifest, installNamespace, secretName string, replaceSecretName bool) {
	By("creating a k8s secret with Falcon API credentials")
	created, err := ensureFalconSecretNamed(installNamespace, secretName)
	ExpectWithOffset(2, err).NotTo(HaveOccurred())
	if created {
		if replaceSecretName {
			err = utils.ReplaceInFile(filepath.Join(projectDir, manifest),
				"secretName: PLEASE_FILL_IN", fmt.Sprintf("secretName: %s", secretName))
			ExpectWithOffset(2, err).NotTo(HaveOccurred())
		}
	}
}

// aitapSecretName is the AI-DR secret the e2e tests create for a FalconContainer that uses useExistingSecret.
const aitapSecretName = "e2e-aitap-aidr-secret"

// aitapSecretNamespace is the namespace the AITap sample enables AITap for.
const aitapSecretNamespace = "default"

// createAITapSecret creates the AI-DR secret the AITap sample references with useExistingSecret, with the token in the
// `.collector-aidr-token` key the injector reads, and points the manifest's aidrSecretName at it. The token comes from
// FALCON_AIDR_TOKEN and reaches kubectl through its stdin, never its arguments.
func createAITapSecret(manifest string) {
	aidrToken := os.Getenv("FALCON_AIDR_TOKEN")
	if aidrToken == "" {
		aidrToken = "test-aidr-token-placeholder"
		By("FALCON_AIDR_TOKEN not set, using placeholder token for testing")
	}

	By("creating the AITap AI-DR secret")
	cmd := exec.Command("sh", "-c",
		fmt.Sprintf("kubectl create secret generic %s -n %s --from-file=.collector-aidr-token=/dev/stdin --dry-run=client -o yaml | kubectl apply -f -",
			aitapSecretName, aitapSecretNamespace))
	cmd.Stdin = strings.NewReader(aidrToken)
	_, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())

	err = utils.ReplaceInFile(filepath.Join(projectDir, manifest),
		"aidrSecretName: PLEASE_FILL_IN", fmt.Sprintf("aidrSecretName: %s", aitapSecretName))
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
}

func deleteAITapSecret() {
	cmd := exec.Command("kubectl", "delete", "secret", aitapSecretName, "-n", aitapSecretNamespace, "--ignore-not-found=true")
	_, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
}

func updateManifestWithAITapBaseURL(manifest string) {
	aidrBaseUrl := os.Getenv("FALCON_AIDR_BASE_URL")
	if aidrBaseUrl == "" {
		aidrBaseUrl = "https://test.aidr-base-url.com"
		By("FALCON_AIDR_BASE_URL not set, using placeholder base URL for testing")
	}

	By("updating manifest with AITap AI-DR base URL")
	err := utils.ReplaceInFile(filepath.Join(projectDir, manifest),
		"aidrCollectorBaseApiUrl: PLEASE_FILL_IN", fmt.Sprintf("aidrCollectorBaseApiUrl: %s", aidrBaseUrl))
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
}

// validateAITapSecrets checks the AI-DR secret created by createAITapSecret is in place and that the injector is
// configured to read it, rather than a secret the operator would have created from an inline token.
func validateAITapSecrets() {
	By("validating AITap AI-DR secret exists in default namespace")
	cmd := exec.Command("kubectl", "get", "secret", aitapSecretName, "-n", aitapSecretNamespace)
	output, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, string(output)).To(ContainSubstring(aitapSecretName))

	By("validating AITap AI-DR secret contains .collector-aidr-token key")
	cmd = exec.Command("kubectl", "get", "secret", aitapSecretName, "-n", aitapSecretNamespace, "-o", "jsonpath={.data.\\.collector-aidr-token}")
	output, err = utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, len(output)).To(BeNumerically(">", 0))

	By("validating the operator did not create its default AI-DR secret")
	cmd = exec.Command("kubectl", "get", "secret", "falcon-aitap-aidr-secret", "-n", aitapSecretNamespace, "--ignore-not-found=true", "-o", "name")
	output, err = utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, strings.TrimSpace(string(output))).To(BeEmpty())

	By("validating ConfigMap contains AITap environment variables")
	cmd = exec.Command("kubectl", "get", "configmap", "falcon-sidecar-injector-config", "-n", "falcon-system", "-o", "jsonpath={.data.FALCON_AITAP_AIDR_SECRET_NAME}")
	output, err = utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, string(output)).To(Equal(aitapSecretName))
}

func (c crConfig) validateInitContainerReadOnlyRootFilesystem() {
	By("validating that the init container has readOnlyRootFilesystem set to true")
	cmd := exec.Command("kubectl", "get", "daemonset", "falcon-node-sensor", "-n", c.namespace, "-o", "jsonpath={.spec.template.spec.initContainers[0].securityContext.readOnlyRootFilesystem}")
	output, err := utils.Run(cmd)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	ExpectWithOffset(1, string(output)).To(Equal("true"))
}

// nodeSensorMaxUnavailable speeds up FalconClusterGuard node sensor rollouts in e2e. The default of one pod at a
// time makes every DaemonSet change take a minute or more on a multi-node cluster.
const nodeSensorMaxUnavailable = "25%"

// fcgBuildStage returns the FalconClusterGuard internal.buildStage from FCG_BUILD_STAGE, or "" to keep the default
// release stage. Set it to stage to discover the Cluster Guard image from the stage registry before a release exists.
func fcgBuildStage() falconv1alpha1.FalconBuildStage {
	return falconv1alpha1.FalconBuildStage(os.Getenv("FCG_BUILD_STAGE"))
}

// loadManifest reads a manifest file, unmarshals it into the provided object, and points its falconSecret at a secret
// created here with the Falcon API credentials.
func loadManifest(manifest string, obj any) error {
	manifestPath := filepath.Join(projectDir, manifest)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}

	if err := yaml.Unmarshal(data, obj); err != nil {
		return err
	}

	if fcg, ok := obj.(*falconv1alpha1.FalconClusterGuard); ok {
		maxUnavailable := intstr.FromString(nodeSensorMaxUnavailable)
		fcg.Spec.NodeSensor.DSUpdateStrategy.RollingUpdate.MaxUnavailable = &maxUnavailable
		if stage := fcgBuildStage(); stage != "" {
			fcg.Spec.Internal.BuildStage = stage
		}
		// FalconClusterGuard reads credentials only from a falconSecret; it has no inline credential fields.
		created, err := ensureFalconSecret(fcg.Spec.InstallNamespace)
		if err != nil {
			return err
		}
		if created {
			fcg.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: fcg.Spec.InstallNamespace, SecretName: falconSecretName}
		}
		return nil
	}

	// The workloads read the secret, so it is created in the namespace each resource is installed in.
	installNamespace := ""
	switch v := obj.(type) {
	case *falconv1alpha1.FalconImageAnalyzer:
		installNamespace = v.Spec.InstallNamespace
	case *falconv1alpha1.FalconAdmission:
		installNamespace = v.Spec.InstallNamespace
	case *falconv1alpha1.FalconNodeSensor:
		installNamespace = v.Spec.InstallNamespace
	case *falconv1alpha1.FalconContainer:
		installNamespace = v.Spec.InstallNamespace
	case *falconv1alpha1.FalconDeployment:
		installNamespace = v.Spec.FalconNodeSensor.InstallNamespace
	}
	if installNamespace == "" {
		return nil
	}
	created, err := ensureFalconSecret(installNamespace)
	if err != nil {
		return err
	}
	if !created {
		return nil
	}

	falconSecret := falconv1alpha1.FalconSecret{Enabled: true, Namespace: installNamespace, SecretName: falconSecretName}
	switch v := obj.(type) {
	case *falconv1alpha1.FalconImageAnalyzer:
		v.Spec.FalconSecret = falconSecret
	case *falconv1alpha1.FalconAdmission:
		v.Spec.FalconSecret = falconSecret
	case *falconv1alpha1.FalconNodeSensor:
		v.Spec.FalconSecret = falconSecret
	case *falconv1alpha1.FalconContainer:
		v.Spec.FalconSecret = falconSecret
	case *falconv1alpha1.FalconDeployment:
		v.Spec.FalconSecret = falconSecret
	}

	return nil
}

// applyManifest marshals the object to YAML and applies it via kubectl
func applyManifest(obj any, namespace string) error {
	// Marshal to YAML
	data, err := yaml.Marshal(obj)
	if err != nil {
		return err
	}

	// Apply via kubectl
	cmd := exec.Command("kubectl", "apply", "-f", "-", "-n", namespace)
	cmd.Stdin = strings.NewReader(string(data))
	_, err = utils.Run(cmd)
	return err
}

// applyManifestFile reads a manifest file, points its falconSecret at a secret with the Falcon API credentials in
// the raw YAML map (avoiding Go struct round-trip which zeroes unset enum fields), and
// applies it via kubectl. Use this instead of loadManifest+applyManifest when the
// manifest contains enum fields that must not be serialized as empty strings.
func applyManifestFile(manifest string) error {
	manifestPath := filepath.Join(projectDir, manifest)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}

	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}

	setFCGNodeSensorMaxUnavailable(raw)
	setFCGBuildStage(raw)

	// The workloads read the secret, so one is created in the install namespace of every component the manifest deploys.
	created, err := ensureFalconSecretInInstallNamespaces(raw)
	if err != nil {
		return err
	}
	if created {
		spec, _ := raw["spec"].(map[string]any)
		if spec == nil {
			spec = map[string]any{}
			raw["spec"] = spec
		}
		falconSecret := nestedMap(spec, "falconSecret")
		falconSecret["enabled"] = true
		falconSecret["secretName"] = falconSecretName
		if _, ok := falconSecret["namespace"]; !ok {
			falconSecret["namespace"] = defaultInstallNamespace(raw)
		}
	}

	out, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}

	cmd := exec.Command("kubectl", "apply", "-f", "-")
	cmd.Stdin = strings.NewReader(string(out))
	_, err = utils.Run(cmd)
	return err
}

// defaultInstallNamespaces are the install namespaces of the FalconDeployment components when a manifest does not set one.
var defaultInstallNamespaces = map[string]string{
	"falconClusterGuard":    "falcon-system",
	"falconNodeSensor":      "falcon-system",
	"falconContainerSensor": "falcon-system",
	"falconAdmission":       "falcon-kac",
	"falconImageAnalyzer":   "falcon-iar",
}

// installNamespacesOf returns the namespaces the resources in a raw manifest are installed in. A FalconDeployment
// installs each component it deploys in its own namespace; any other kind has a single installNamespace.
func installNamespacesOf(raw map[string]any) []string {
	spec, _ := raw["spec"].(map[string]any)
	if spec == nil {
		return nil
	}
	var namespaces []string
	add := func(ns string) {
		for _, have := range namespaces {
			if have == ns {
				return
			}
		}
		namespaces = append(namespaces, ns)
	}
	if kind, _ := raw["kind"].(string); kind == "FalconDeployment" {
		deploys := map[string]string{
			"falconClusterGuard": "deployClusterGuard", "falconNodeSensor": "deployNodeSensor", "falconContainerSensor": "deployContainerSensor",
			"falconAdmission": "deployAdmissionController", "falconImageAnalyzer": "deployImageAnalyzer",
		}
		// A deploy flag left out of the manifest takes its CRD default: container sensor off, the others on.
		for section, flag := range deploys {
			enabled := section != "falconContainerSensor"
			if v, ok := spec[flag].(bool); ok {
				enabled = v
			}
			if !enabled {
				continue
			}
			ns := defaultInstallNamespaces[section]
			if sec, _ := spec[section].(map[string]any); sec != nil {
				if v, ok := sec["installNamespace"].(string); ok && v != "" {
					ns = v
				}
			}
			add(ns)
		}
		return namespaces
	}
	if ns, ok := spec["installNamespace"].(string); ok && ns != "" {
		add(ns)
	}
	return namespaces
}

// defaultInstallNamespace returns the namespace falconSecret.namespace takes when a manifest does not set one: the
// first install namespace of the manifest.
func defaultInstallNamespace(raw map[string]any) string {
	if namespaces := installNamespacesOf(raw); len(namespaces) > 0 {
		return namespaces[0]
	}
	return "falcon-system"
}

// ensureFalconSecretInInstallNamespaces creates the Falcon API credentials secret in every install namespace of a raw
// manifest. It reports false without creating anything when the credentials are not set.
func ensureFalconSecretInInstallNamespaces(raw map[string]any) (bool, error) {
	namespaces := installNamespacesOf(raw)
	if len(namespaces) == 0 {
		namespaces = []string{"falcon-system"}
	}
	created := false
	for _, ns := range namespaces {
		ok, err := ensureFalconSecret(ns)
		if err != nil {
			return false, err
		}
		created = ok
	}
	return created, nil
}

// setFCGNodeSensorMaxUnavailable sets nodeSensorMaxUnavailable on a raw FalconClusterGuard manifest, or on a
// FalconDeployment manifest that deploys FalconClusterGuard.
func setFCGNodeSensorMaxUnavailable(raw map[string]any) {
	spec := fcgSpec(raw)
	if spec == nil {
		return
	}
	nestedMap(nestedMap(nestedMap(spec, "nodeSensor"), "updateStrategy"), "rollingUpdate")["maxUnavailable"] =
		nodeSensorMaxUnavailable
}

// setFCGBuildStage sets fcgBuildStage on a raw FalconClusterGuard manifest, or on a FalconDeployment manifest that
// deploys FalconClusterGuard.
func setFCGBuildStage(raw map[string]any) {
	stage := fcgBuildStage()
	spec := fcgSpec(raw)
	if stage == "" || spec == nil {
		return
	}
	nestedMap(spec, "internal")["buildStage"] = string(stage)
}

// fcgSpec returns the FalconClusterGuard spec of a raw FalconClusterGuard manifest, or of a FalconDeployment manifest
// that deploys FalconClusterGuard, and nil for any other manifest.
func fcgSpec(raw map[string]any) map[string]any {
	spec, _ := raw["spec"].(map[string]any)
	if spec == nil {
		return nil
	}
	switch raw["kind"] {
	case "FalconClusterGuard":
		return spec
	case "FalconDeployment":
		if deploy, _ := spec["deployClusterGuard"].(bool); !deploy {
			return nil
		}
		return nestedMap(spec, "falconClusterGuard")
	default:
		return nil
	}
}

// nestedMap returns m[key] as a map, creating it when missing.
func nestedMap(m map[string]any, key string) map[string]any {
	child, _ := m[key].(map[string]any)
	if child == nil {
		child = map[string]any{}
		m[key] = child
	}
	return child
}

// applyFalconDeploymentWithFalconSecret creates the Falcon API credentials secret in the install namespace of each
// component the FalconDeployment manifest deploys, and applies the manifest with its falconSecret pointing at it.
func applyFalconDeploymentWithFalconSecret(manifest string) {
	By("creating k8s secrets with Falcon API credentials in the install namespaces")
	err := applyManifestFile(manifest)
	ExpectWithOffset(2, err).NotTo(HaveOccurred())
}

// validateDefaultValues checks that CRD schema defaults are applied correctly
// when fields are not explicitly set in the manifest. These defaults are enforced
// by the Kubernetes API server from the kubebuilder:default annotations in the types.
func (cr crConfig) validateDefaultValues() {
	By(fmt.Sprintf("validating default spec values for %s", cr.kind))

	// Collect all validation failures instead of stopping at first failure
	var failures []string

	validateField := func(fieldPath, expectedValue, description string) {
		cmd := exec.Command("kubectl", "get", strings.ToLower(cr.kind), cr.metadataName,
			"-o", fmt.Sprintf("jsonpath={%s}", fieldPath))
		output, err := utils.Run(cmd)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: failed to get value - %v", description, err))
			return
		}
		actualValue := string(output)
		if actualValue != expectedValue {
			failures = append(failures, fmt.Sprintf("%s: expected '%s', got '%s'", description, expectedValue, actualValue))
		}
	}

	validateContains := func(fieldPath, expectedSubstring, description string) {
		cmd := exec.Command("kubectl", "get", strings.ToLower(cr.kind), cr.metadataName,
			"-o", fmt.Sprintf("jsonpath={%s}", fieldPath))
		output, err := utils.Run(cmd)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: failed to get value - %v", description, err))
			return
		}
		actualValue := string(output)
		if !strings.Contains(actualValue, expectedSubstring) {
			failures = append(failures, fmt.Sprintf("%s: expected to contain '%s', got '%s'", description, expectedSubstring, actualValue))
		}
	}

	// Shared across all CRD kinds (except FalconImageAnalyzer which has no falcon sensor config)
	if cr.kind != "FalconImageAnalyzer" {
		validateField(".spec.falcon.trace", "none", "spec.falcon.trace")
		validateField(".spec.falcon.apd", "false", "spec.falcon.apd")
	}

	switch cr.kind {
	case "FalconNodeSensor":
		validateField(".spec.installNamespace", "falcon-system", "spec.installNamespace")
		validateField(".spec.node.backend", "bpf", "spec.node.backend")
		validateField(".spec.node.imagePullPolicy", "Always", "spec.node.imagePullPolicy")
		validateField(".spec.node.terminationGracePeriod", "60", "spec.node.terminationGracePeriod")
		validateField(".spec.node.disableCleanup", "false", "spec.node.disableCleanup")
		validateField(".spec.node.updateStrategy.type", "RollingUpdate", "spec.node.updateStrategy.type")
		validateContains(".spec.node.tolerations[*].key", "node-role.kubernetes.io/master", "spec.node.tolerations[master]")
		validateContains(".spec.node.tolerations[*].key", "node-role.kubernetes.io/control-plane", "spec.node.tolerations[control-plane]")

	case "FalconContainer":
		validateField(".spec.installNamespace", "falcon-system", "spec.installNamespace")
		validateField(".spec.injector.listenPort", "4433", "spec.injector.listenPort")
		validateField(".spec.injector.imagePullPolicy", "Always", "spec.injector.imagePullPolicy")
		validateField(".spec.injector.imagePullSecret", "crowdstrike-falcon-pull-secret", "spec.injector.imagePullSecret")
		validateField(".spec.injector.replicas", "2", "spec.injector.replicas")
		validateField(".spec.injector.disableDefaultNamespaceInjection", "false", "spec.injector.disableDefaultNamespaceInjection")
		validateField(".spec.injector.disableDefaultPodInjection", "false", "spec.injector.disableDefaultPodInjection")

	case "FalconAdmission":
		validateField(".spec.installNamespace", "falcon-kac", "spec.installNamespace")
		validateField(".spec.admissionConfig.servicePort", "443", "spec.admissionConfig.servicePort")
		validateField(".spec.admissionConfig.containerPort", "4443", "spec.admissionConfig.containerPort")
		validateField(".spec.admissionConfig.failurePolicy", "Ignore", "spec.admissionConfig.failurePolicy")
		validateField(".spec.admissionConfig.imagePullPolicy", "Always", "spec.admissionConfig.imagePullPolicy")
		validateField(".spec.admissionConfig.deployWatcher", "true", "spec.admissionConfig.deployWatcher")
		validateField(".spec.admissionConfig.watcherEnabled", "true", "spec.admissionConfig.watcherEnabled")
		validateField(".spec.admissionConfig.snapshotsEnabled", "true", "spec.admissionConfig.snapshotsEnabled")
		validateField(".spec.admissionConfig.admissionControlEnabled", "true", "spec.admissionConfig.admissionControlEnabled")
		validateField(".spec.admissionConfig.configMapWatcherEnabled", "true", "spec.admissionConfig.configMapWatcherEnabled")
		validateField(".spec.admissionConfig.snapshotsInterval", "22h", "spec.admissionConfig.snapshotsInterval")
		validateField(".spec.admissionConfig.falconImageAnalyzerNamespace", "falcon-iar", "spec.admissionConfig.falconImageAnalyzerNamespace")
		validateField(".spec.admissionConfig.replicas", "2", "spec.admissionConfig.replicas")
		validateField(".spec.resourcequota.pods", "2", "spec.resourcequota.pods")
		validateField(".spec.admissionConfig.updateStrategy.rollingUpdate.maxUnavailable", "0", "spec.admissionConfig.updateStrategy.rollingUpdate.maxUnavailable")
		validateField(".spec.admissionConfig.updateStrategy.rollingUpdate.maxSurge", "1", "spec.admissionConfig.updateStrategy.rollingUpdate.maxSurge")

	case "FalconImageAnalyzer":
		validateField(".spec.installNamespace", "falcon-iar", "spec.installNamespace")
		validateField(".spec.imageAnalyzerConfig.imagePullPolicy", "Always", "spec.imageAnalyzerConfig.imagePullPolicy")
		validateField(".spec.imageAnalyzerConfig.sizeLimit", "20Gi", "spec.imageAnalyzerConfig.sizeLimit")
		validateField(".spec.imageAnalyzerConfig.mountPath", "/tmp", "spec.imageAnalyzerConfig.mountPath")
		validateField(".spec.imageAnalyzerConfig.registryConfig.autoDiscoverCredentials", "true", "spec.imageAnalyzerConfig.registryConfig.autoDiscoverCredentials")
		validateField(".spec.imageAnalyzerConfig.iarAgentService.port", "8001", "spec.imageAnalyzerConfig.iarAgentService.port")
		validateField(".spec.imageAnalyzerConfig.kac.namespace", "falcon-kac", "spec.imageAnalyzerConfig.kac.namespace")
		validateField(".spec.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxUnavailable", "0", "spec.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxUnavailable")
		validateField(".spec.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxSurge", "1", "spec.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxSurge")
		validateField(".spec.imageAnalyzerConfig.logVerbosity", "info", "spec.imageAnalyzerConfig.logVerbosity")

	case "FalconDeployment":
		// FalconDeployment level defaults
		validateField(".spec.registry.type", "crowdstrike", "spec.registry.type")
		validateField(".spec.deployAdmissionController", "true", "spec.deployAdmissionController")
		validateField(".spec.deployNodeSensor", "true", "spec.deployNodeSensor")
		validateField(".spec.deployImageAnalyzer", "true", "spec.deployImageAnalyzer")
		validateField(".spec.deployContainerSensor", "false", "spec.deployContainerSensor")

		// Nested FalconAdmission defaults (only if deployAdmissionController is true)
		validateField(".spec.falconAdmission.installNamespace", "falcon-kac", "spec.falconAdmission.installNamespace")
		validateField(".spec.falconAdmission.admissionConfig.servicePort", "443", "spec.falconAdmission.admissionConfig.servicePort")
		validateField(".spec.falconAdmission.admissionConfig.containerPort", "4443", "spec.falconAdmission.admissionConfig.containerPort")
		validateField(".spec.falconAdmission.admissionConfig.failurePolicy", "Ignore", "spec.falconAdmission.admissionConfig.failurePolicy")
		validateField(".spec.falconAdmission.admissionConfig.imagePullPolicy", "Always", "spec.falconAdmission.admissionConfig.imagePullPolicy")
		validateField(".spec.falconAdmission.admissionConfig.deployWatcher", "true", "spec.falconAdmission.admissionConfig.deployWatcher")
		validateField(".spec.falconAdmission.admissionConfig.watcherEnabled", "true", "spec.falconAdmission.admissionConfig.watcherEnabled")
		validateField(".spec.falconAdmission.admissionConfig.snapshotsEnabled", "true", "spec.falconAdmission.admissionConfig.snapshotsEnabled")
		validateField(".spec.falconAdmission.admissionConfig.snapshotsInterval", "22h", "spec.falconAdmission.admissionConfig.snapshotsInterval")
		validateField(".spec.falconAdmission.admissionConfig.admissionControlEnabled", "true", "spec.falconAdmission.admissionConfig.admissionControlEnabled")
		validateField(".spec.falconAdmission.admissionConfig.configMapWatcherEnabled", "true", "spec.falconAdmission.admissionConfig.configMapWatcherEnabled")
		validateField(".spec.falconAdmission.admissionConfig.falconImageAnalyzerNamespace", "falcon-iar", "spec.falconAdmission.admissionConfig.falconImageAnalyzerNamespace")
		validateField(".spec.falconAdmission.admissionConfig.replicas", "2", "spec.falconAdmission.admissionConfig.replicas")
		validateField(".spec.falconAdmission.resourcequota.pods", "2", "spec.falconAdmission.resourcequota.pods")
		validateField(".spec.falconAdmission.admissionConfig.updateStrategy.rollingUpdate.maxUnavailable", "0", "spec.falconAdmission.admissionConfig.updateStrategy.rollingUpdate.maxUnavailable")
		validateField(".spec.falconAdmission.admissionConfig.updateStrategy.rollingUpdate.maxSurge", "1", "spec.falconAdmission.admissionConfig.updateStrategy.rollingUpdate.maxSurge")

		// Nested FalconNodeSensor defaults (only if deployNodeSensor is true)
		validateField(".spec.falconNodeSensor.installNamespace", "falcon-system", "spec.falconNodeSensor.installNamespace")
		validateField(".spec.falconNodeSensor.node.backend", "bpf", "spec.falconNodeSensor.node.backend")
		validateField(".spec.falconNodeSensor.node.imagePullPolicy", "Always", "spec.falconNodeSensor.node.imagePullPolicy")
		validateField(".spec.falconNodeSensor.node.terminationGracePeriod", "60", "spec.falconNodeSensor.node.terminationGracePeriod")
		validateField(".spec.falconNodeSensor.node.disableCleanup", "false", "spec.falconNodeSensor.node.disableCleanup")
		validateField(".spec.falconNodeSensor.node.updateStrategy.type", "RollingUpdate", "spec.falconNodeSensor.node.updateStrategy.type")
		validateContains(".spec.falconNodeSensor.node.tolerations[*].key", "node-role.kubernetes.io/master", "spec.falconNodeSensor.node.tolerations[master]")
		validateContains(".spec.falconNodeSensor.node.tolerations[*].key", "node-role.kubernetes.io/control-plane", "spec.falconNodeSensor.node.tolerations[control-plane]")

		// Nested FalconImageAnalyzer defaults (only if deployImageAnalyzer is true)
		validateField(".spec.falconImageAnalyzer.installNamespace", "falcon-iar", "spec.falconImageAnalyzer.installNamespace")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.imagePullPolicy", "Always", "spec.falconImageAnalyzer.imageAnalyzerConfig.imagePullPolicy")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.sizeLimit", "20Gi", "spec.falconImageAnalyzer.imageAnalyzerConfig.sizeLimit")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.mountPath", "/tmp", "spec.falconImageAnalyzer.imageAnalyzerConfig.mountPath")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.registryConfig.autoDiscoverCredentials", "true", "spec.falconImageAnalyzer.imageAnalyzerConfig.registryConfig.autoDiscoverCredentials")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.iarAgentService.port", "8001", "spec.falconImageAnalyzer.imageAnalyzerConfig.iarAgentService.port")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.kac.namespace", "falcon-kac", "spec.falconImageAnalyzer.imageAnalyzerConfig.kac.namespace")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxUnavailable", "0", "spec.falconImageAnalyzer.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxUnavailable")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxSurge", "1", "spec.falconImageAnalyzer.imageAnalyzerConfig.updateStrategy.rollingUpdate.maxSurge")
		validateField(".spec.falconImageAnalyzer.imageAnalyzerConfig.logVerbosity", "info", "spec.falconImageAnalyzer.imageAnalyzerConfig.logVerbosity")

		// Nested FalconContainerSensor defaults (only if deployContainerSensor is true)
		validateField(".spec.falconContainerSensor.installNamespace", "falcon-system", "spec.falconContainerSensor.installNamespace")
		validateField(".spec.falconContainerSensor.injector.listenPort", "4433", "spec.falconContainerSensor.injector.listenPort")
		validateField(".spec.falconContainerSensor.injector.imagePullPolicy", "Always", "spec.falconContainerSensor.injector.imagePullPolicy")
		validateField(".spec.falconContainerSensor.injector.imagePullSecret", "crowdstrike-falcon-pull-secret", "spec.falconContainerSensor.injector.imagePullSecret")
		validateField(".spec.falconContainerSensor.injector.replicas", "2", "spec.falconContainerSensor.injector.replicas")
		validateField(".spec.falconContainerSensor.injector.disableDefaultNamespaceInjection", "false", "spec.falconContainerSensor.injector.disableDefaultNamespaceInjection")
		validateField(".spec.falconContainerSensor.injector.disableDefaultPodInjection", "false", "spec.falconContainerSensor.injector.disableDefaultPodInjection")

		// Shared falcon sensor config defaults for nested specs
		validateField(".spec.falconAdmission.falcon.trace", "none", "spec.falconAdmission.falcon.trace")
		validateField(".spec.falconAdmission.falcon.apd", "false", "spec.falconAdmission.falcon.apd")
		validateField(".spec.falconNodeSensor.falcon.trace", "none", "spec.falconNodeSensor.falcon.trace")
		validateField(".spec.falconNodeSensor.falcon.apd", "false", "spec.falconNodeSensor.falcon.apd")
		validateField(".spec.falconContainerSensor.falcon.trace", "none", "spec.falconContainerSensor.falcon.trace")
		validateField(".spec.falconContainerSensor.falcon.apd", "false", "spec.falconContainerSensor.falcon.apd")

	case "FalconClusterGuard":
		validateField(".spec.installNamespace", "falcon-system", "spec.installNamespace")
		validateField(".spec.registry.type", "crowdstrike", "spec.registry.type")
		validateField(".spec.imagePullPolicy", "IfNotPresent", "spec.imagePullPolicy")
		// controller defaults
		validateField(".spec.controller.containerPort", "4443", "spec.controller.containerPort")
		validateField(".spec.controller.failurePolicy", "Ignore", "spec.controller.failurePolicy")
		validateField(".spec.controller.imagePullPolicy", "Always", "spec.controller.imagePullPolicy")
		validateField(".spec.controller.watcherEnabled", "true", "spec.controller.watcherEnabled")
		validateField(".spec.controller.snapshotsEnabled", "true", "spec.controller.snapshotsEnabled")
		validateField(".spec.controller.admissionControlEnabled", "false", "spec.controller.admissionControlEnabled")
		validateField(".spec.controller.configMapWatcherEnabled", "true", "spec.controller.configMapWatcherEnabled")
		validateField(".spec.controller.snapshotsInterval", "22h", "spec.controller.snapshotsInterval")
		validateField(".spec.controller.replicas", "2", "spec.controller.replicas")
		validateField(".spec.controller.updateStrategy.rollingUpdate.maxUnavailable", "0", "spec.controller.updateStrategy.rollingUpdate.maxUnavailable")
		validateField(".spec.controller.updateStrategy.rollingUpdate.maxSurge", "1", "spec.controller.updateStrategy.rollingUpdate.maxSurge")
		// nodeSensor defaults (inherited from FalconNodeBaseConfig)
		validateField(".spec.nodeSensor.terminationGracePeriod", "60", "spec.nodeSensor.terminationGracePeriod")
		validateField(".spec.nodeSensor.disableCleanup", "false", "spec.nodeSensor.disableCleanup")
		validateField(".spec.nodeSensor.updateStrategy.type", "RollingUpdate", "spec.nodeSensor.updateStrategy.type")
		validateContains(".spec.nodeSensor.tolerations[*].key", "node-role.kubernetes.io/master", "spec.nodeSensor.tolerations[master]")
		validateContains(".spec.nodeSensor.tolerations[*].key", "node-role.kubernetes.io/control-plane", "spec.nodeSensor.tolerations[control-plane]")
	}

	// Report all failures at once
	if len(failures) > 0 {
		failureMsg := fmt.Sprintf("\n❌ Default value validation failed for %s:\n", cr.kind)
		for _, failure := range failures {
			failureMsg += fmt.Sprintf("  • %s\n", failure)
		}
		fmt.Fprint(GinkgoWriter, failureMsg)
		Fail(failureMsg)
	} else {
		By(fmt.Sprintf("✓ All %s default values validated successfully", cr.kind))
	}
}
