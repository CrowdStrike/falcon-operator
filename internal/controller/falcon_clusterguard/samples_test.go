package controllers

import (
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

var _ = Describe("FalconClusterGuard samples", func() {
	ctx := context.Background()

	samples, err := filepath.Glob(filepath.Join("..", "..", "..", "config", "samples", "falcon_v1alpha1_falconclusterguard*.yaml"))
	if err != nil || len(samples) == 0 {
		Fail("no FalconClusterGuard samples found")
	}

	for _, path := range samples {
		It("accepts "+filepath.Base(path)+" under strict validation and keeps no credentials in it", func() {
			data, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			sample := &unstructured.Unstructured{}
			Expect(yaml.Unmarshal(data, &sample.Object)).To(Succeed())

			Expect(k8sClient.Create(ctx, sample, client.FieldValidation("Strict"))).To(Succeed())
			DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, sample))).To(Succeed()) })

			enabled, _, _ := unstructured.NestedBool(sample.Object, "spec", "falconSecret", "enabled")
			Expect(enabled).To(BeTrue(), "samples read their credentials from falconSecret")
			for _, field := range [][]string{
				{"spec", "falcon_api", "client_id"},
				{"spec", "falcon_api", "client_secret"},
				{"spec", "falcon", "provisioning_token"},
				{"spec", "controller", "falcon", "provisioning_token"},
				{"spec", "nodeSensor", "falcon", "provisioning_token"},
			} {
				_, found, _ := unstructured.NestedFieldNoCopy(sample.Object, field...)
				Expect(found).To(BeFalse(), "%v is set inline", field)
			}
		})
	}
})
