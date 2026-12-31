package common

import (
	"strconv"
	"strings"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
)

func MakeSensorEnvMap(falconSensor falconv1alpha1.FalconSensor) map[string]string {
	sensorConfig := make(map[string]string)
	proxy := NewProxyInfo()

	// Set proxy values from environment variables if they exist
	if proxy.Host() != "" {
		sensorConfig["FALCONCTL_OPT_APH"] = strings.TrimPrefix(proxy.Host(), "https://")
		sensorConfig["FALCONCTL_OPT_APH"] = strings.TrimPrefix(proxy.Host(), "http://")
	}
	if proxy.Port() != "" {
		sensorConfig["FALCONCTL_OPT_APP"] = proxy.Port()
	}

	// Set sensor values from CRD
	if falconSensor.APD != nil {
		sensorConfig["FALCONCTL_OPT_APD"] = strconv.FormatBool(*falconSensor.APD)
	}
	if falconSensor.APH != "" {
		sensorConfig["FALCONCTL_OPT_APH"] = falconSensor.APH
	}
	if falconSensor.APP != nil {
		sensorConfig["FALCONCTL_OPT_APP"] = strconv.Itoa(*falconSensor.APP)
	}
	if falconSensor.Billing != "" {
		sensorConfig["FALCONCTL_OPT_BILLING"] = falconSensor.Billing
	}
	if falconSensor.PToken != "" {
		sensorConfig["FALCONCTL_OPT_PROVISIONING_TOKEN"] = falconSensor.PToken
	}
	if len(falconSensor.Tags) > 0 {
		sensorConfig["FALCONCTL_OPT_TAGS"] = strings.Join(falconSensor.Tags, ",")
	}
	if falconSensor.Trace != "" {
		sensorConfig["FALCONCTL_OPT_TRACE"] = falconSensor.Trace
	}

	return sensorConfig
}

// sensitiveEnvKeys are the sensor environment variables that carry credentials. They are kept out of the sensor
// ConfigMaps and written to a Secret that the workloads load alongside them.
var sensitiveEnvKeys = []string{
	"FALCONCTL_OPT_PROVISIONING_TOKEN",
	"AGENT_CLIENT_ID",
	"AGENT_CLIENT_SECRET",
}

// SplitSensitiveEnv removes the sensitive keys from data and returns them as Secret data. The returned map is never
// nil, so a Secret built from it compares equal to an existing empty Secret.
func SplitSensitiveEnv(data map[string]string) map[string][]byte {
	sensitive := map[string][]byte{}
	for _, k := range sensitiveEnvKeys {
		if v, ok := data[k]; ok {
			sensitive[k] = []byte(v)
			delete(data, k)
		}
	}
	return sensitive
}

// SensitiveSecretName returns the name of the Secret holding the sensitive keys split from the ConfigMap configMapName.
func SensitiveSecretName(configMapName string) string {
	return configMapName + "-secret"
}

// SensitiveEnvFrom returns the envFrom source that loads the sensitive keys split from the ConfigMap configMapName. It
// is required, like the ConfigMap source, so a missing Secret blocks the pod rather than starting the sensor without
// its credentials.
func SensitiveEnvFrom(configMapName string) corev1.EnvFromSource {
	return SecretEnvFrom(SensitiveSecretName(configMapName))
}

// SecretEnvFrom is SensitiveEnvFrom for the Secret secretName.
func SecretEnvFrom(secretName string) corev1.EnvFromSource {
	return corev1.EnvFromSource{
		SecretRef: &corev1.SecretEnvSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
		},
	}
}
