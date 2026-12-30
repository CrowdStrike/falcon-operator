"""
Tests for migrate-to-clusterguard.py

Each test covers a distinct field mapping or behavioral concern so that a
regression in any single mapping produces a focused, easy-to-diagnose failure.
"""

import io
import sys
import os
import pytest

from ruamel.yaml import YAML
from ruamel.yaml.comments import CommentedMap

sys.path.insert(0, os.path.dirname(__file__))
from migrate_to_clusterguard import (
    migrate, migrate_node_sensor, migrate_admission, migrate_image_analyzer,
    load_files, assemble, apply_overrides, main, _peek_ac_iar_defaults, _peek_components,
    print_migration_preview,
)

SECRET_NAME_DEFAULT = "falcon-secret"
SECRET_NAMESPACE_DEFAULT = "falcon-secrets"


# ── helpers ───────────────────────────────────────────────────────────────────

yaml = YAML()


def load(text: str) -> CommentedMap:
    return yaml.load(text)


def make_deployment(spec_yaml: str = "") -> CommentedMap:
    base = f"""\
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon
spec:
{spec_yaml}
"""
    return load(base)


def run(spec_yaml: str = "") -> tuple[CommentedMap, list]:
    doc = make_deployment(spec_yaml)
    warnings = []
    migrate(doc, warnings)
    return doc["spec"], warnings


def run_secrets(spec_yaml: str = "") -> tuple[CommentedMap, list, list]:
    """Like run(), also returning the Secret manifests the migration generated."""
    doc = make_deployment(spec_yaml)
    warnings, secrets = [], []
    migrate(doc, warnings, secrets)
    return doc["spec"], warnings, secrets


def secret_data(secrets: list) -> dict:
    """The stringData of the one generated Secret."""
    assert len(secrets) == 1, f"expected one generated Secret, got {len(secrets)}"
    return dict(secrets[0]["stringData"])


# ── deploy flags ──────────────────────────────────────────────────────────────

def test_sets_deploy_cluster_guard_true():
    spec, _ = run()
    assert spec["deployClusterGuard"] is True


def test_sets_deploy_node_sensor_false():
    spec, _ = run("  deployNodeSensor: true")
    assert spec["deployNodeSensor"] is False


def test_node_sensor_enabled_false_when_deploy_node_sensor_false():
    spec, _ = run("  deployNodeSensor: false")
    assert spec["falconClusterGuard"]["nodeSensor"]["enabled"] is False


def test_node_sensor_enabled_false_when_no_node_sensor_in_input():
    crs = {"FalconAdmission": load("installNamespace: falcon-kac")}
    result = assemble(None, crs, "falcon", [])
    assert result["spec"]["falconClusterGuard"]["nodeSensor"]["enabled"] is False


def test_node_sensor_enabled_not_set_when_deploy_node_sensor_true():
    spec, _ = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert spec["falconClusterGuard"].get("nodeSensor", {}).get("enabled") is not False


def test_sets_deploy_admission_false():
    spec, _ = run("  deployAdmissionController: true")
    assert spec["deployAdmissionController"] is False


def test_wrong_kind_skipped():
    doc = load("kind: FalconNodeSensor\nmetadata:\n  name: x")
    warnings = []
    migrate(doc, warnings)
    assert any("skipping" in w for w in warnings)
    assert "deployClusterGuard" not in doc


# ── deploy flags left out of the input use the CRD defaults ─────────────────

def test_image_analyzer_enabled_when_deploy_flag_absent():
    """deployImageAnalyzer defaults to true, so a FalconDeployment without it runs an image analyzer."""
    spec, _ = run("  deployNodeSensor: true")
    assert spec["falconClusterGuard"]["imageAnalyzer"]["enabled"] is True
    assert spec["deployImageAnalyzer"] is False


def test_assemble_fd_without_image_analyzer_flag_keeps_image_analyzer():
    result = assemble(make_deployment("  deployNodeSensor: true"), {}, "falcon", [])
    assert result["spec"]["falconClusterGuard"]["imageAnalyzer"]["enabled"] is True


def test_node_sensor_enabled_when_deploy_flag_absent():
    """deployNodeSensor defaults to true, so a FalconDeployment without it runs a node sensor."""
    spec, _ = run("""\
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert spec["falconClusterGuard"].get("nodeSensor", {}).get("enabled") is not False
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-system"
    assert spec["deployNodeSensor"] is False


def test_admission_control_enabled_when_deploy_flag_absent():
    """deployAdmissionController defaults to true, so a FalconDeployment without it runs an admission controller."""
    spec, _ = run("""\
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert spec["falconClusterGuard"]["controller"]["admissionControlEnabled"] is True
    assert spec["deployAdmissionController"] is False


def test_container_sensor_stays_disabled_when_deploy_flag_absent():
    """deployContainerSensor defaults to false; enabling it would deploy the sidecar injector."""
    spec, _ = run("""\
  falconContainerSensor:
    injector:
      replicas: 2
""")
    assert spec.get("deployContainerSensor") is not True


def test_assemble_fd_container_sub_spec_without_flag_stays_disabled():
    fd_doc = make_deployment("  falconContainerSensor:\n    injector:\n      replicas: 2")
    result = assemble(fd_doc, {}, "falcon", [])
    assert result["spec"]["deployContainerSensor"] is False
    assert result["spec"]["falconContainerSensor"]["injector"]["replicas"] == 2


def test_container_sensor_stays_enabled_when_deploy_flag_true():
    spec, _ = run("  deployContainerSensor: true\n  falconContainerSensor:\n    injector:\n      replicas: 2")
    assert spec["deployContainerSensor"] is True


# ── credentials and falcon settings merge like the FalconDeployment controller ──

def test_deployed_sub_spec_falcon_secret_overrides_defaulted_top_level():
    """Exported manifests always contain falconSecret.enabled: false, which never overrides a real secret."""
    spec, warnings = run("""\
  falconSecret:
    enabled: false
  deployNodeSensor: true
  falconNodeSensor:
    falconSecret:
      enabled: true
      namespace: falcon-secrets
      secretName: creds
""")
    assert spec["falconSecret"] == {"enabled": True, "namespace": "falcon-secrets", "secretName": "creds"}
    assert not any("falconSecret" in w for w in warnings)


def test_deployed_sub_spec_falcon_api_overrides_top_level_key_by_key():
    spec, _ = run("""\
  falcon_api:
    cid: FD-CID
    cloud_region: us-2
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      cid: NODE-CID
""")
    assert spec["falcon_api"] == {"cid": "NODE-CID", "cloud_region": "us-2"}
    assert "falcon_api" not in spec["falconClusterGuard"]


def test_defaulted_sub_spec_falcon_secret_does_not_override_top_level():
    spec, warnings = run("""\
  falconSecret:
    enabled: true
    namespace: falcon-secrets
    secretName: creds
  deployNodeSensor: true
  falconNodeSensor:
    falconSecret:
      enabled: false
""")
    assert spec["falconSecret"]["enabled"] is True
    assert not any("falconSecret" in w for w in warnings)


def test_admission_falcon_secret_not_blocked_by_defaulted_node_sensor_secret():
    spec, _ = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falconSecret:
      enabled: false
  deployAdmissionController: true
  falconAdmission:
    falconSecret:
      enabled: true
      namespace: falcon-secrets
      secretName: creds
""")
    assert spec["falconSecret"] == {"enabled": True, "namespace": "falcon-secrets", "secretName": "creds"}


def test_conflicting_credentials_keep_first_component_without_leaking_values():
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      client_id: shared-id
      client_secret: node-secret-value
  deployAdmissionController: true
  falconAdmission:
    falcon_api:
      client_id: shared-id
      client_secret: admission-secret-value
""")
    assert secret_data(secrets)["falcon-client-secret"] == "node-secret-value"
    assert any("falconAdmission.falcon_api.client_secret was not copied" in w for w in warnings)
    assert not any("secret-value" in w for w in warnings)


def test_credentials_from_undeployed_component_skipped_with_warning():
    spec, warnings = run("""\
  deployAdmissionController: false
  falconAdmission:
    falcon_api:
      client_id: unused
""")
    assert "falcon_api" not in spec
    assert any("falconAdmission.falcon_api" in w and "not deployed" in w for w in warnings)


def test_container_sensor_warned_when_top_level_credentials_change():
    """The container sensor stays on the FalconDeployment and reads the same top-level credentials."""
    _, warnings = run("""\
  falcon_api:
    client_id: from-fd
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      client_id: from-node
  deployContainerSensor: true
""")
    assert any("spec.falcon_api" in w and "falconContainerSensor" in w for w in warnings)


def test_falcon_merged_key_by_key_skipping_crd_defaults():
    """Exported manifests always contain falcon.apd: false and falcon.trace: none."""
    spec, warnings = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      apd: false
      trace: none
  deployAdmissionController: true
  falconAdmission:
    falcon:
      cid: ABCD-1
      tags:
        - kac
""")
    assert spec["falconClusterGuard"]["falcon"] == {"cid": "ABCD-1"}
    assert spec["falconClusterGuard"]["controller"]["falcon"] == {"tags": ["kac"]}
    assert not any("falcon." in w for w in warnings)


def test_falcon_conflict_keeps_node_sensor_value_with_warning():
    spec, warnings = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      cid: NODE-1
  deployAdmissionController: true
  falconAdmission:
    falcon:
      cid: KAC-1
      tags:
        - kac
""")
    assert spec["falconClusterGuard"]["falcon"] == {"cid": "NODE-1"}
    assert any("falconAdmission.falcon.cid was not copied" in w for w in warnings)
    assert not any("KAC-1" in w for w in warnings)


def test_admission_falcon_overrides_only_differing_keys():
    spec, warnings = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      trace: debug
      tags: [shared]
      billing: metered
  deployAdmissionController: true
  falconAdmission:
    falcon:
      trace: none
      tags: [shared]
      billing: metered
""")
    fcg = spec["falconClusterGuard"]
    assert fcg["falcon"] == {"trace": "debug", "tags": ["shared"], "billing": "metered"}
    assert fcg["controller"]["falcon"] == {"trace": "none"}
    assert not any("falcon." in w for w in warnings)


def test_admission_falcon_unset_trace_keeps_crd_default():
    """FalconAdmission ran with trace none when it left trace unset."""
    spec, _ = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      trace: debug
  deployAdmissionController: true
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert spec["falconClusterGuard"]["controller"]["falcon"] == {"trace": "none"}


def test_admission_falcon_warns_when_inheriting_node_sensor_key():
    spec, warnings = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      aph: proxy.example.com
  deployAdmissionController: true
  falconAdmission:
    falcon:
      trace: none
""")
    assert "falcon" not in spec["falconClusterGuard"].get("controller", {})
    assert any(
        "falconClusterGuard.falcon.aph now also applies to the Cluster Guard Controller" in w for w in warnings
    )
    assert not any("proxy.example.com" in w for w in warnings)


def test_admission_falcon_merged_into_top_level_without_node_sensor():
    spec, warnings = run("""\
  deployNodeSensor: false
  deployAdmissionController: true
  falconAdmission:
    falcon:
      cid: ABCD-1
      trace: debug
      tags: [kac]
""")
    fcg = spec["falconClusterGuard"]
    assert fcg["falcon"] == {"cid": "ABCD-1", "trace": "debug", "tags": ["kac"]}
    assert "falcon" not in fcg.get("controller", {})


def test_assemble_crd_secret_not_blocked_by_defaulted_fd_secret():
    fd_doc = make_deployment("  falconSecret:\n    enabled: false\n  deployNodeSensor: false")
    crs = {"FalconNodeSensor": load("falconSecret:\n  enabled: true\n  namespace: falcon-secrets\n  secretName: creds")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconSecret"] == {"enabled": True, "namespace": "falcon-secrets", "secretName": "creds"}
    assert not any("falconSecret" in w for w in warnings)


def test_assemble_fd_top_level_credentials_win_over_crd_key_by_key():
    fd_doc = make_deployment("  falcon_api:\n    client_id: from-fd\n  deployNodeSensor: false")
    crs = {"FalconNodeSensor": load("falcon_api:\n  client_id: from-cr\n  client_secret: cr-secret-value")}
    warnings, secrets = [], []
    result = assemble(fd_doc, crs, "falcon", warnings, secrets)
    assert secret_data(secrets) == {"falcon-client-id": "from-fd", "falcon-client-secret": "cr-secret-value"}
    assert "falcon_api" not in result["spec"]
    assert any("FalconNodeSensor.falcon_api.client_id was not copied" in w for w in warnings)


def test_peek_iar_default_true_for_fd_without_image_analyzer_flag(tmp_path):
    p = tmp_path / "fd.yaml"
    p.write_text("kind: FalconDeployment\nmetadata:\n  name: fd\nspec:\n  deployNodeSensor: true\n")
    _, iar_default, _, _ = _peek_ac_iar_defaults([str(p)])
    assert iar_default is True


def test_peek_ac_default_true_for_fd_without_admission_flag(tmp_path):
    p = tmp_path / "fd.yaml"
    p.write_text("kind: FalconDeployment\nmetadata:\n  name: fd\nspec:\n  falconAdmission:\n    installNamespace: ns\n")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is True


def test_peek_components_uses_crd_defaults_for_absent_flags(tmp_path):
    p = tmp_path / "fd.yaml"
    p.write_text(
        "kind: FalconDeployment\nmetadata:\n  name: fd\nspec:\n"
        "  falconNodeSensor:\n    installNamespace: ns\n"
        "  falconContainerSensor:\n    injector:\n      replicas: 2\n"
    )
    assert _peek_components([str(p)]) == {
        "FalconNodeSensor": True,
        "FalconAdmission": True,
        "FalconContainerSensor": False,
        "FalconImageAnalyzer": True,
    }


# ── node sensor: top-level promotion ─────────────────────────────────────────

def test_node_sensor_install_namespace_promoted():
    spec, _ = run("""\
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-system"


def test_node_sensor_falcon_api_credentials_moved_to_secret():
    """The FalconDeployment controller passes its own falcon_api and falconSecret to FCG, so credentials must not be
    under falconClusterGuard, and FalconClusterGuard has no field for them."""
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      client_id: abc
      client_secret: xyz
      cloud_region: us-2
""")
    assert secret_data(secrets) == {"falcon-client-id": "abc", "falcon-client-secret": "xyz"}
    assert spec["falcon_api"] == {"cloud_region": "us-2"}
    assert "falcon_api" not in spec["falconClusterGuard"]


def test_fd_falcon_api_matching_sub_spec_no_warning():
    _, warnings = run("""\
  falcon_api:
    client_id: same
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      client_id: same
""")
    assert not any("falcon_api" in w for w in warnings)


def test_node_sensor_falcon_promoted():
    spec, _ = run("""\
  falconNodeSensor:
    falcon:
      cid: ABCD-1
""")
    assert spec["falconClusterGuard"]["falcon"]["cid"] == "ABCD-1"


def test_node_sensor_falcon_cloud_stripped_with_warning():
    """FalconNodeSensor's falcon accepts cloud; FalconClusterGuard's falcon rejects it."""
    spec, warnings = run("""\
  falconNodeSensor:
    falcon:
      cid: ABCD-1
      cloud: us-1
""")
    assert spec["falconClusterGuard"]["falcon"]["cid"] == "ABCD-1"
    assert "cloud" not in spec["falconClusterGuard"]["falcon"]
    assert any("falcon.cloud" in w and "cloud_region" in w for w in warnings)


def test_node_sensor_falcon_secret_moved_to_fd_top_level():
    spec, _ = run("""\
  deployNodeSensor: true
  falconNodeSensor:
    falconSecret:
      enabled: true
""")
    assert spec["falconSecret"]["enabled"] is True
    assert "falconSecret" not in spec["falconClusterGuard"]


# ── node sensor: node.* fields ────────────────────────────────────────────────

def test_node_image_skipped_with_warning():
    """node.image is a falcon-sensor image; FCG runs every component from one Cluster Guard image."""
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      image: my-registry/falcon:latest
""")
    assert "image" not in spec["falconClusterGuard"]
    assert any("falconNodeSensor.node.image" in w and "--fcg-image-override" in w for w in warnings)


def test_node_version_skipped_with_warning():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      version: "7.10"
""")
    assert "version" not in spec["falconClusterGuard"]
    assert "version" not in spec["falconClusterGuard"]["nodeSensor"]
    assert any("falconNodeSensor.node.version" in w for w in warnings)


def test_node_image_pull_policy_promoted_to_fcg():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      imagePullPolicy: Always
""")
    assert spec["falconClusterGuard"]["imagePullPolicy"] == "Always"


def test_node_image_pull_secrets_promoted_to_fcg():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      imagePullSecrets:
        - name: my-secret
""")
    assert spec["falconClusterGuard"]["imagePullSecrets"][0]["name"] == "my-secret"


def test_node_tolerations_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      tolerations:
        - key: node-role.kubernetes.io/master
          operator: Exists
          effect: NoSchedule
""")
    tols = spec["falconClusterGuard"]["nodeSensor"]["tolerations"]
    assert tols[0]["key"] == "node-role.kubernetes.io/master"


def test_node_affinity_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      nodeAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          nodeSelectorTerms: []
""")
    assert "nodeAffinity" in spec["falconClusterGuard"]["nodeSensor"]


def test_node_update_strategy_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      updateStrategy:
        rollingUpdate:
          maxUnavailable: 1
""")
    assert "updateStrategy" in spec["falconClusterGuard"]["nodeSensor"]


def test_node_termination_grace_period_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      terminationGracePeriod: 90
""")
    assert spec["falconClusterGuard"]["nodeSensor"]["terminationGracePeriod"] == 90


def test_node_service_account_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      serviceAccount:
        annotations:
          eks.amazonaws.com/role-arn: arn:aws:iam::123:role/role
""")
    assert "serviceAccount" in spec["falconClusterGuard"]["nodeSensor"]


def test_node_disable_cleanup_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      disableCleanup: true
""")
    assert spec["falconClusterGuard"]["nodeSensor"]["disableCleanup"] is True


@pytest.mark.parametrize("spec_yaml", [
    "",
    "  deployNodeSensor: false",
    "  deployNodeSensor: true\n  falconNodeSensor:\n    installNamespace: falcon-system",
    "  deployNodeSensor: true\n  falconNodeSensor:\n    node:\n      disableCleanup: false\n      backend: bpf",
])
def test_falcon_node_sensor_keeps_only_disable_cleanup(spec_yaml):
    spec, _ = run(spec_yaml)
    assert spec["falconNodeSensor"] == {"node": {"disableCleanup": True}}


def test_node_disable_cleanup_false_still_copied_to_clusterguard():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      disableCleanup: false
""")
    assert spec["falconClusterGuard"]["nodeSensor"]["disableCleanup"] is False


def test_node_resources_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      resources:
        limits:
          cpu: 750m
""")
    assert spec["falconClusterGuard"]["nodeSensor"]["resources"]["limits"]["cpu"] == "750m"


def test_node_backend_bpf_skipped_without_warning():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      backend: bpf
""")
    assert "backend" not in spec["falconClusterGuard"].get("nodeSensor", {})
    assert not any("backend" in w for w in warnings)


def test_node_backend_kernel_skipped_with_warning():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      backend: kernel
""")
    assert "backend" not in spec["falconClusterGuard"].get("nodeSensor", {})
    assert any("falconNodeSensor.node.backend 'kernel' has no equivalent" in w for w in warnings)


def test_node_gke_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      gke:
        autopilot: true
""")
    assert "gke" in spec["falconClusterGuard"]["nodeSensor"]


def test_node_priority_class_in_node_sensor():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      priorityClass:
        enabled: true
        name: high-priority
""")
    assert "priorityClass" in spec["falconClusterGuard"]["nodeSensor"]


def test_node_advanced_skipped_with_warning():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      advanced:
        autoUpdate: normal
""")
    assert "advanced" not in spec["falconClusterGuard"].get("nodeSensor", {})
    assert any("falconNodeSensor.node.advanced" in w for w in warnings)


def test_node_cluster_name_promoted_to_fcg():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      clusterName: my-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "my-cluster"
    assert "clusterName" not in spec["falconClusterGuard"].get("nodeSensor", {})


def test_cluster_name_same_value_from_every_component_no_warning():
    spec, warnings = run("""\
  deployImageAnalyzer: true
  falconNodeSensor:
    node:
      clusterName: my-cluster
  falconAdmission:
    clusterName: my-cluster
  falconImageAnalyzer:
    imageAnalyzerConfig:
      clusterName: my-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "my-cluster"
    assert not any("clusterName" in w for w in warnings)


def test_cluster_name_conflict_first_component_wins_with_warning():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      clusterName: node-cluster
  falconAdmission:
    clusterName: kac-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "node-cluster"
    assert any("falconAdmission.clusterName was not copied" in w for w in warnings)


def test_cluster_name_invalid_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    clusterName: my.cluster
""")
    assert "clusterName" not in spec["falconClusterGuard"]
    assert any("falconAdmission.clusterName 'my.cluster' is not a valid" in w for w in warnings)


def test_cluster_name_admission_wins_over_image_analyzer_when_node_unset():
    spec, warnings = run("""\
  deployImageAnalyzer: true
  falconAdmission:
    clusterName: kac-cluster
  falconImageAnalyzer:
    imageAnalyzerConfig:
      clusterName: iar-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "kac-cluster"
    assert any("falconImageAnalyzer.imageAnalyzerConfig.clusterName was not copied" in w for w in warnings)


def test_cluster_name_existing_fcg_value_wins_over_components():
    spec, warnings = run("""\
  falconClusterGuard:
    clusterName: fcg-cluster
  falconNodeSensor:
    node:
      clusterName: node-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "fcg-cluster"
    assert any("falconNodeSensor.node.clusterName was not copied" in w for w in warnings)


def test_cluster_name_empty_fcg_value_replaced_by_component():
    spec, warnings = run("""\
  falconClusterGuard:
    clusterName: ""
  falconNodeSensor:
    node:
      clusterName: node-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "node-cluster"
    assert not any("clusterName" in w for w in warnings)


def test_cluster_name_invalid_first_value_falls_through_to_next_component():
    spec, _ = run("""\
  falconNodeSensor:
    node:
      clusterName: bad.name
  falconAdmission:
    clusterName: kac-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "kac-cluster"


def test_cluster_name_numeric_value_written_as_string():
    spec, _ = run("""\
  falconAdmission:
    clusterName: 12345
""")
    assert spec["falconClusterGuard"]["clusterName"] == "12345"


def test_cluster_name_from_undeployed_component_not_migrated():
    spec, _ = run("""\
  deployAdmissionController: false
  falconAdmission:
    clusterName: kac-cluster
""")
    assert "clusterName" not in spec["falconClusterGuard"]


def test_assemble_cluster_name_fd_node_sensor_wins_over_standalone_image_analyzer():
    fd_doc = _make_fd_doc("""\
  deployImageAnalyzer: false
  falconNodeSensor:
    node:
      clusterName: node-cluster
""")
    crs = {"FalconImageAnalyzer": _make_cr_spec("imageAnalyzerConfig:\n  clusterName: iar-cluster")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"]["clusterName"] == "node-cluster"
    assert any("falconImageAnalyzer.imageAnalyzerConfig.clusterName was not copied" in w for w in warnings)


def test_node_internal_skipped_with_warning():
    _, warnings = run("""\
  falconNodeSensor:
    internal:
      foo: bar
""")
    assert any("internal" in w for w in warnings)


# ── admission: top-level promotion ───────────────────────────────────────────

def test_admission_install_namespace_promoted():
    spec, _ = run("""\
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-kac"


def test_admission_falcon_api_credentials_moved_to_secret():
    spec, _, secrets = run_secrets("""\
  deployAdmissionController: true
  falconAdmission:
    falcon_api:
      client_id: def
""")
    assert secret_data(secrets) == {"falcon-client-id": "def"}
    assert "client_id" not in spec.get("falcon_api", {})
    assert "falcon_api" not in spec["falconClusterGuard"]


def test_admission_image_skipped_with_warning():
    """falconAdmission.image is a falcon-kac image; FCG runs every component from one Cluster Guard image."""
    spec, warnings = run("""\
  falconAdmission:
    image: my-registry/kac:latest
""")
    assert "image" not in spec["falconClusterGuard"]
    assert any("falconAdmission.image" in w and "--fcg-image-override" in w for w in warnings)


def test_admission_version_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    version: "7.20"
""")
    assert "version" not in spec["falconClusterGuard"]
    assert any("falconAdmission.version" in w for w in warnings)


def test_admission_registry_crowdstrike_stays_crowdstrike():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: crowdstrike
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "crowdstrike"
    assert not any("mapped to" in w for w in warnings)


def test_admission_registry_acr_mapped_to_private():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: acr
      acr_name: my-acr
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert any("falconAdmission.registry.type 'acr'" in w and "mapped to 'private'" in w for w in warnings)
    assert any("falconAdmission.registry.acr_name" in w for w in warnings)


def test_admission_registry_ecr_mapped_to_private():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: ecr
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert any("ecr" in w and "mapped to 'private'" in w for w in warnings)


def test_admission_registry_gcr_mapped_to_private():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: gcr
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert any("gcr" in w and "mapped to 'private'" in w for w in warnings)


def test_admission_registry_openshift_mapped_to_private():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: openshift
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert any("openshift" in w and "mapped to 'private'" in w for w in warnings)


def test_admission_registry_tls_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    registry:
      type: ecr
      tls:
        insecure_skip_verify: true
""")
    assert "tls" not in spec["falconClusterGuard"]["registry"]
    assert any("falconAdmission.registry.tls" in w and "no equivalent" in w for w in warnings)


def test_admission_registry_acr_name_skipped_with_warning():
    _, warnings = run("""\
  falconAdmission:
    registry:
      type: acr
      acr_name: my-acr
""")
    assert any("acr_name" in w and "no equivalent" in w for w in warnings)


def test_admission_registry_not_overwritten_by_admission():
    spec, warnings = run("""\
  falconNodeSensor:
    installNamespace: falcon-system
  falconAdmission:
    registry:
      type: ecr
""")
    # node_sensor runs first but doesn't set registry, so admission should set it
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"

    # But if FCG registry already exists, it should warn
    spec2, warnings2 = run("""\
  falconAdmission:
    registry:
      type: ecr
""")
    # Manually pre-set registry on fcg to test the skip path
    from migrate_to_clusterguard import migrate, _translate_registry
    doc = make_deployment("""\
  falconAdmission:
    registry:
      type: ecr
""")
    doc["spec"].setdefault("falconClusterGuard", CommentedMap())["registry"] = CommentedMap([("type", "crowdstrike")])
    w = []
    migrate(doc, w)
    assert doc["spec"]["falconClusterGuard"]["registry"]["type"] == "crowdstrike"
    assert any("already set" in x for x in w)


def test_admission_resourcequota_pods_mapped_to_int():
    spec, warnings = run("""\
  falconAdmission:
    resourcequota:
      pods: "5"
""")
    assert spec["falconClusterGuard"]["controller"]["resourceQuotaPods"] == 5
    assert not any("resourcequota" in w for w in warnings)


def test_admission_resourcequota_pods_not_integer_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    resourcequota:
      pods: 5k
""")
    assert "resourceQuotaPods" not in spec["falconClusterGuard"].get("controller", {})
    assert any("resourcequota.pods" in w and "not an integer" in w for w in warnings)


def test_admission_resourcequota_empty_ignored():
    spec, warnings = run("""\
  falconAdmission:
    resourcequota: {}
""")
    assert "resourceQuotaPods" not in spec["falconClusterGuard"].get("controller", {})
    assert not any("resourcequota" in w for w in warnings)


def test_admission_cluster_name_promoted_to_fcg():
    spec, _ = run("""\
  falconAdmission:
    clusterName: my-cluster
""")
    assert spec["falconClusterGuard"]["clusterName"] == "my-cluster"
    assert "clusterName" not in spec["falconClusterGuard"].get("controller", {})


# ── admission: admissionConfig.* fields that promote to FCG top-level ────────

def test_admission_config_imagepullpolicy_promoted_to_fcg():
    """admissionConfig.imagePullPolicy does not exist on FalconClusterGuardAdmissionSpec;
    it must go to falconClusterGuard.imagePullPolicy."""
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      imagePullPolicy: Always
""")
    assert spec["falconClusterGuard"]["imagePullPolicy"] == "Always"
    assert "imagePullPolicy" not in spec["falconClusterGuard"].get("controller", {})


def test_admission_config_imagepullsecrets_promoted_to_fcg():
    """admissionConfig.imagePullSecrets does not exist on FalconClusterGuardAdmissionSpec;
    it must go to falconClusterGuard.imagePullSecrets."""
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      imagePullSecrets:
        - name: kac-secret
""")
    assert spec["falconClusterGuard"]["imagePullSecrets"][0]["name"] == "kac-secret"
    assert "imagePullSecrets" not in spec["falconClusterGuard"].get("controller", {})


def test_admission_config_imagepullpolicy_does_not_overwrite_node_sensor():
    """Node sensor sets imagePullPolicy first; admissionConfig must not overwrite it."""
    spec, _ = run("""\
  falconNodeSensor:
    node:
      imagePullPolicy: IfNotPresent
  falconAdmission:
    admissionConfig:
      imagePullPolicy: Always
""")
    assert spec["falconClusterGuard"]["imagePullPolicy"] == "IfNotPresent"


# ── admission: admissionConfig.* fields that stay in admissionConfig ─────────

def test_admission_config_service_account():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      serviceAccount:
        annotations:
          eks.amazonaws.com/role-arn: arn:aws:iam::123:role/role
""")
    assert "serviceAccount" in spec["falconClusterGuard"]["controller"]


def test_admission_config_service_port_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      servicePort: 8443
""")
    assert "servicePort" not in spec["falconClusterGuard"].get("controller", {})
    assert any("servicePort" in w and "no equivalent" in w for w in warnings)


def test_admission_config_default_service_port_skipped_silently():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      servicePort: 443
""")
    assert "servicePort" not in spec["falconClusterGuard"].get("controller", {})
    assert not any("servicePort" in w for w in warnings)


def test_admission_config_container_port():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      containerPort: 4443
""")
    assert spec["falconClusterGuard"]["controller"]["containerPort"] == 4443


def test_admission_config_privileged_container_port_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      containerPort: 443
""")
    assert "containerPort" not in spec["falconClusterGuard"].get("controller", {})
    assert any("containerPort" in w and "1024" in w for w in warnings)


def test_admission_config_string_container_port():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      containerPort: "5443"
""")
    assert spec["falconClusterGuard"]["controller"]["containerPort"] == 5443
    assert not any("containerPort" in w for w in warnings)


def test_admission_config_non_numeric_container_port_skipped_with_warning():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      containerPort: webhook
""")
    assert "containerPort" not in spec["falconClusterGuard"].get("controller", {})
    assert any("containerPort" in w for w in warnings)


def test_admission_config_tls():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      tls:
        validity: 365
""")
    assert "tls" in spec["falconClusterGuard"]["controller"]


def test_admission_config_failure_policy():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      failurePolicy: Ignore
""")
    assert spec["falconClusterGuard"]["controller"]["failurePolicy"] == "Ignore"


def test_admission_config_disabled_namespaces():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      disabledNamespaces:
        namespaces:
          - kube-system
""")
    ns = spec["falconClusterGuard"]["controller"]["disabledNamespaces"]["namespaces"]
    assert "kube-system" in ns


def test_admission_config_watcher_enabled():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      watcherEnabled: true
""")
    assert spec["falconClusterGuard"]["controller"]["watcherEnabled"] is True


def test_admission_config_snapshots_enabled():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      snapshotsEnabled: false
""")
    assert spec["falconClusterGuard"]["controller"]["snapshotsEnabled"] is False


def test_admission_config_snapshots_interval():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      snapshotsInterval: 12h
""")
    assert spec["falconClusterGuard"]["controller"]["snapshotsInterval"] == "12h"


def test_admission_config_admission_control_enabled():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      admissionControlEnabled: false
""")
    assert spec["falconClusterGuard"]["controller"]["admissionControlEnabled"] is False


def test_admission_config_configmap_watcher_enabled():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      configMapWatcherEnabled: false
""")
    assert spec["falconClusterGuard"]["controller"]["configMapWatcherEnabled"] is False


def test_admission_config_falcon_image_analyzer_namespace_skipped():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      falconImageAnalyzerNamespace: falcon-iar
""")
    assert "falconImageAnalyzerNamespace" not in spec["falconClusterGuard"].get("controller", {})


def test_admission_config_deploy_watcher_false_disables_watcher_features():
    """deployWatcher: false turns off every watcher feature in FalconAdmission, even explicitly enabled ones."""
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      deployWatcher: false
      watcherEnabled: true
""")
    ac = spec["falconClusterGuard"]["controller"]
    assert "deployWatcher" not in ac
    assert ac["watcherEnabled"] is False
    assert ac["snapshotsEnabled"] is False
    assert ac["configMapWatcherEnabled"] is False
    assert any("deployWatcher" in w for w in warnings)


def test_admission_config_deploy_watcher_true_dropped_silently():
    spec, warnings = run("""\
  falconAdmission:
    admissionConfig:
      deployWatcher: true
""")
    ac = spec["falconClusterGuard"]["controller"]
    assert "deployWatcher" not in ac
    assert "watcherEnabled" not in ac
    assert not any("deployWatcher" in w for w in warnings)


# ── admission: admissionControlEnabled default ───────────────────────────────

def test_admission_deployed_sets_admission_control_enabled():
    """FalconAdmission defaults admission control on; FCG defaults it off, so the migration sets it."""
    spec, _ = run("""\
  deployAdmissionController: true
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert spec["falconClusterGuard"]["controller"]["admissionControlEnabled"] is True


def test_admission_deployed_without_sub_spec_sets_admission_control_enabled():
    spec, _ = run("""\
  deployAdmissionController: true
""")
    assert spec["falconClusterGuard"]["controller"]["admissionControlEnabled"] is True


def test_admission_deployed_keeps_explicit_admission_control_disabled():
    spec, _ = run("""\
  deployAdmissionController: true
  falconAdmission:
    admissionConfig:
      admissionControlEnabled: false
""")
    assert spec["falconClusterGuard"]["controller"]["admissionControlEnabled"] is False


def test_admission_not_deployed_leaves_admission_control_unset():
    spec, _ = run("""\
  deployAdmissionController: false
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert "admissionControlEnabled" not in spec["falconClusterGuard"].get("controller", {})


# Exported manifests carry a CRD-defaulted sub-spec for every component, deployed or not.
_EXPORTED_FALCON_ADMISSION = """\
  falconAdmission:
    installNamespace: falcon-kac
    resourcequota:
      pods: "2"
    falcon:
      tags: [kac]
    admissionConfig:
      admissionControlEnabled: true
      replicas: 2
      failurePolicy: Ignore
"""


def test_undeployed_admission_sub_spec_not_migrated():
    spec, _ = run("  deployNodeSensor: true\n  deployAdmissionController: false\n" + _EXPORTED_FALCON_ADMISSION)
    fcg = spec["falconClusterGuard"]
    assert "controller" not in fcg
    assert "installNamespace" not in fcg
    assert "falcon" not in fcg
    assert "falconAdmission" not in spec


def test_undeployed_admission_sub_spec_warned():
    _, warnings = run("  deployAdmissionController: false\n" + _EXPORTED_FALCON_ADMISSION)
    assert any(
        w == "falconAdmission was not migrated because deployAdmissionController is false" for w in warnings
    )


def test_undeployed_node_sensor_sub_spec_not_migrated():
    spec, warnings = run("""\
  deployNodeSensor: false
  falconNodeSensor:
    installNamespace: falcon-system
    falcon:
      tags: [daemonset]
    node:
      backend: kernel
      tolerations:
      - key: master
        operator: Exists
""")
    fcg = spec["falconClusterGuard"]
    assert fcg["nodeSensor"] == {"enabled": False}
    assert "installNamespace" not in fcg
    assert "falcon" not in fcg
    assert spec["falconNodeSensor"] == {"node": {"disableCleanup": True}}
    assert any(w == "falconNodeSensor was not migrated because deployNodeSensor is false" for w in warnings)


def test_undeployed_image_analyzer_sub_spec_not_migrated():
    spec, warnings = run("""\
  deployImageAnalyzer: false
  falconImageAnalyzer:
    installNamespace: falcon-iar
    imageAnalyzerConfig:
      imagePullPolicy: Always
      priorityClass:
        name: iar-pc
""")
    fcg = spec["falconClusterGuard"]
    assert "imageAnalyzer" not in fcg
    assert "installNamespace" not in fcg
    assert "imagePullPolicy" not in fcg
    assert "falconImageAnalyzer" not in spec
    assert any(w == "falconImageAnalyzer was not migrated because deployImageAnalyzer is false" for w in warnings)


def test_undeployed_empty_sub_spec_not_warned():
    _, warnings = run("  deployAdmissionController: false\n  falconAdmission: {}\n")
    assert not any("falconAdmission was not migrated" in w for w in warnings)


def test_undeployed_admission_install_namespace_does_not_win_over_deployed_image_analyzer():
    spec, _ = run("""\
  deployNodeSensor: false
  deployAdmissionController: false
  falconAdmission:
    installNamespace: falcon-kac
  falconImageAnalyzer:
    installNamespace: falcon-iar
""")
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-iar"


def test_node_only_leaves_admission_control_unset():
    spec, _ = run("""\
  deployNodeSensor: true
  deployAdmissionController: false
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert "controller" not in spec["falconClusterGuard"]


def test_admission_config_replicas():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      replicas: 3
""")
    assert spec["falconClusterGuard"]["controller"]["replicas"] == 3


def test_admission_config_node_affinity():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      nodeAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          nodeSelectorTerms: []
""")
    assert "nodeAffinity" in spec["falconClusterGuard"]["controller"]


def test_admission_config_tolerations():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      tolerations:
        - key: node-role.kubernetes.io/master
          operator: Exists
          effect: NoSchedule
""")
    tols = spec["falconClusterGuard"]["controller"]["tolerations"]
    assert tols[0]["key"] == "node-role.kubernetes.io/master"


def test_admission_config_update_strategy():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      updateStrategy:
        rollingUpdate:
          maxUnavailable: 1
""")
    assert "updateStrategy" in spec["falconClusterGuard"]["controller"]


def test_admission_config_resources():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      resources:
        limits:
          cpu: 500m
""")
    assert spec["falconClusterGuard"]["controller"]["resources"]["limits"]["cpu"] == "500m"


def test_admission_config_resources_client():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      resourcesClient:
        limits:
          memory: 256Mi
""")
    assert spec["falconClusterGuard"]["controller"]["resourcesClient"]["limits"]["memory"] == "256Mi"


def test_admission_config_resources_client_no_webhook():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      resourcesClientNoWebhook:
        limits:
          cpu: 250m
""")
    assert spec["falconClusterGuard"]["controller"]["resourcesClientNoWebhook"]["limits"]["cpu"] == "250m"


def test_admission_config_resources_watcher():
    spec, _ = run("""\
  falconAdmission:
    admissionConfig:
      resourcesWatcher:
        requests:
          memory: 128Mi
""")
    assert spec["falconClusterGuard"]["controller"]["resourcesWatcher"]["requests"]["memory"] == "128Mi"


# ── conflict resolution ───────────────────────────────────────────────────────

def test_node_sensor_wins_install_namespace_conflict():
    """Node sensor sets installNamespace first; admission must not overwrite it."""
    spec, _ = run("""\
  falconNodeSensor:
    installNamespace: falcon-system
  falconAdmission:
    installNamespace: falcon-kac
""")
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-system"


def test_node_sensor_wins_falcon_api_conflict():
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon_api:
      client_id: from-node
  deployAdmissionController: true
  falconAdmission:
    falcon_api:
      client_id: from-admission
""")
    assert secret_data(secrets)["falcon-client-id"] == "from-node"
    assert "falcon_api" not in spec["falconClusterGuard"]
    assert any("falconAdmission.falcon_api.client_id was not copied" in w for w in warnings)


def test_component_images_never_set_fcg_image():
    spec, warnings = run("""\
  falconNodeSensor:
    node:
      image: node-image:1.0
  falconAdmission:
    image: admission-image:1.0
  falconImageAnalyzer:
    image: iar-image:1.0
""")
    assert "image" not in spec["falconClusterGuard"]
    assert sum(".image was skipped" in w for w in warnings) == 3


# ── load_files ────────────────────────────────────────────────────────────────

def test_load_files_single_node_sensor(tmp_path):
    p = tmp_path / "node.yaml"
    _yaml = YAML()
    _yaml.preserve_quotes = True
    cr = CommentedMap()
    cr["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
    cr["kind"] = "FalconNodeSensor"
    cr["metadata"] = CommentedMap([("name", "test")])
    cr["spec"] = CommentedMap([("installNamespace", "falcon-system")])
    with open(p, "w") as f:
        _yaml.dump(cr, f)

    fd_doc, crs = load_files([str(p)], [])
    assert fd_doc is None
    assert "FalconNodeSensor" in crs
    assert crs["FalconNodeSensor"]["installNamespace"] == "falcon-system"


def test_load_files_single_falcon_deployment(tmp_path):
    p = tmp_path / "fd.yaml"
    _yaml = YAML()
    _yaml.preserve_quotes = True
    fd = CommentedMap()
    fd["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
    fd["kind"] = "FalconDeployment"
    fd["metadata"] = CommentedMap([("name", "falcon")])
    fd["spec"] = CommentedMap([("deployNodeSensor", True)])
    with open(p, "w") as f:
        _yaml.dump(fd, f)

    fd_doc, crs = load_files([str(p)], [])
    assert fd_doc is not None
    assert fd_doc["kind"] == "FalconDeployment"
    assert crs == {}


def test_load_files_fd_plus_node_sensor(tmp_path):
    _yaml = YAML()
    _yaml.preserve_quotes = True

    fd_path = tmp_path / "fd.yaml"
    fd = CommentedMap()
    fd["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
    fd["kind"] = "FalconDeployment"
    fd["metadata"] = CommentedMap([("name", "falcon")])
    fd["spec"] = CommentedMap()
    with open(fd_path, "w") as f:
        _yaml.dump(fd, f)

    ns_path = tmp_path / "node.yaml"
    ns = CommentedMap()
    ns["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
    ns["kind"] = "FalconNodeSensor"
    ns["metadata"] = CommentedMap([("name", "test")])
    ns["spec"] = CommentedMap([("installNamespace", "falcon-system")])
    with open(ns_path, "w") as f:
        _yaml.dump(ns, f)

    fd_doc, crs = load_files([str(fd_path), str(ns_path)], [])
    assert fd_doc is not None
    assert "FalconNodeSensor" in crs


def test_load_files_duplicate_fd_exits(tmp_path):
    _yaml = YAML()
    _yaml.preserve_quotes = True
    for name in ("a.yaml", "b.yaml"):
        p = tmp_path / name
        fd = CommentedMap()
        fd["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
        fd["kind"] = "FalconDeployment"
        fd["metadata"] = CommentedMap([("name", "falcon")])
        fd["spec"] = CommentedMap()
        with open(p, "w") as f:
            _yaml.dump(fd, f)

    with pytest.raises(SystemExit):
        load_files([str(tmp_path / "a.yaml"), str(tmp_path / "b.yaml")], [])


def test_load_files_duplicate_crd_exits(tmp_path):
    _yaml = YAML()
    _yaml.preserve_quotes = True
    for name in ("a.yaml", "b.yaml"):
        p = tmp_path / name
        cr = CommentedMap()
        cr["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
        cr["kind"] = "FalconNodeSensor"
        cr["metadata"] = CommentedMap([("name", "test")])
        cr["spec"] = CommentedMap()
        with open(p, "w") as f:
            _yaml.dump(cr, f)

    with pytest.raises(SystemExit):
        load_files([str(tmp_path / "a.yaml"), str(tmp_path / "b.yaml")], [])


def test_load_files_unrecognized_kind_warns(tmp_path):
    p = tmp_path / "cm.yaml"
    p.write_text("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n")
    warnings = []
    with pytest.raises(SystemExit):
        load_files([str(p)], warnings)
    assert any("unrecognized" in w for w in warnings)


def test_load_files_file_not_found_exits():
    with pytest.raises(SystemExit):
        load_files(["/no/such/file.yaml"], [])


# ── assemble (precedence) ────────────────────────────────────────────────────

def _make_fd_doc(spec_yaml: str = "") -> CommentedMap:
    """Build a minimal FalconDeployment document for assemble() tests."""
    base = f"""\
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon
spec:
{spec_yaml}
"""
    return yaml.load(base)


def _make_cr_spec(spec_yaml: str) -> CommentedMap:
    """Parse a YAML snippet into a CommentedMap representing a CR spec."""
    return yaml.load(spec_yaml) or CommentedMap()


def test_assemble_fd_deploy_true_ignores_standalone_crd():
    fd_doc = _make_fd_doc("  deployNodeSensor: true\n  falconNodeSensor:\n    installNamespace: from-fd")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: from-standalone")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"]["installNamespace"] == "from-fd"
    assert any("ignored" in w.lower() and "FalconNodeSensor" in w for w in warnings)


def test_assemble_fd_deploy_false_accepts_standalone_crd():
    fd_doc = _make_fd_doc("  deployNodeSensor: false")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: from-standalone")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"]["installNamespace"] == "from-standalone"


def test_assemble_fd_deploy_absent_ignores_standalone_crd():
    """An absent deployNodeSensor defaults to true, so the FalconDeployment already deploys a node sensor."""
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: from-standalone")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"].get("installNamespace") != "from-standalone"
    assert any("FalconNodeSensor" in w and "ignored" in w for w in warnings)


def test_assemble_fd_shared_field_wins_over_crd():
    fd_doc = _make_fd_doc("  falcon_api:\n    client_id: from-fd")
    crs = {"FalconNodeSensor": _make_cr_spec("falcon_api:\n  client_id: from-standalone\ninstallNamespace: ns")}
    warnings = []
    secrets = []
    result = assemble(fd_doc, crs, "falcon", warnings, secrets)
    assert secret_data(secrets)["falcon-client-id"] == "from-fd"
    assert "falcon_api" not in result["spec"]["falconClusterGuard"]


def test_assemble_no_fd_creates_from_crds():
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: falcon-system")}
    warnings = []
    result = assemble(None, crs, "my-falcon", warnings)
    assert result["kind"] == "FalconDeployment"
    assert result["metadata"]["name"] == "my-falcon"
    assert result["spec"]["falconClusterGuard"]["installNamespace"] == "falcon-system"


def test_assemble_fd_only_no_crds():
    fd_doc = _make_fd_doc("  deployNodeSensor: true\n  falconNodeSensor:\n    installNamespace: ns")
    warnings = []
    result = assemble(fd_doc, {}, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"]["installNamespace"] == "ns"


def test_assemble_fd_admission_true_ignores_standalone():
    fd_doc = _make_fd_doc("  deployAdmissionController: true\n  falconAdmission:\n    installNamespace: from-fd")
    crs = {"FalconAdmission": _make_cr_spec("installNamespace: from-standalone")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconClusterGuard"]["installNamespace"] == "from-fd"
    assert any("ignored" in w.lower() and "FalconAdmission" in w for w in warnings)


def test_assemble_fd_container_true_ignores_standalone():
    fd_doc = _make_fd_doc("  deployContainerSensor: true\n  falconContainerSensor:\n    injector:\n      listenPort: 4433")
    crs = {"FalconContainer": _make_cr_spec("injector:\n  listenPort: 9999")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    assert result["spec"]["falconContainerSensor"]["injector"]["listenPort"] == 4433
    assert any("ignored" in w.lower() and "FalconContainer" in w for w in warnings)


def test_assemble_absent_kinds_get_false_flags():
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(None, crs, "falcon", warnings)
    assert result["spec"]["deployContainerSensor"] is False
    assert result["spec"]["deployImageAnalyzer"] is False


# ── apply_overrides ──────────────────────────────────────────────────────────

def test_fcg_image_override_sets_image_and_private_registry():
    fd_doc = _make_fd_doc("  deployNodeSensor: false")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override="my-registry/fcg:1.0", fcg_image_pull_policy=None)
    fcg = result["spec"]["falconClusterGuard"]
    assert fcg["image"] == "my-registry/fcg:1.0"
    assert fcg["registry"]["type"] == "private"


def test_fcg_image_override_replaces_existing_image():
    fd_doc = _make_fd_doc("  falconClusterGuard:\n    image: old-image:1.0")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override="new-image:2.0", fcg_image_pull_policy=None)
    assert result["spec"]["falconClusterGuard"]["image"] == "new-image:2.0"
    assert result["spec"]["falconClusterGuard"]["registry"]["type"] == "private"


def test_no_fcg_image_override_leaves_image_untouched():
    fd_doc = _make_fd_doc("  falconClusterGuard:\n    image: original:1.0")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override=None, fcg_image_pull_policy=None)
    assert result["spec"]["falconClusterGuard"]["image"] == "original:1.0"


def test_fcg_image_pull_policy_override():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override=None, fcg_image_pull_policy="Always")
    assert result["spec"]["falconClusterGuard"]["imagePullPolicy"] == "Always"


def test_fcg_image_pull_policy_replaces_migrated():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("node:\n  imagePullPolicy: IfNotPresent\ninstallNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override=None, fcg_image_pull_policy="Always")
    assert result["spec"]["falconClusterGuard"]["imagePullPolicy"] == "Always"


def test_no_fcg_image_pull_policy_leaves_untouched():
    fd_doc = _make_fd_doc("  deployNodeSensor: false")
    crs = {"FalconNodeSensor": _make_cr_spec("node:\n  imagePullPolicy: IfNotPresent\ninstallNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override=None, fcg_image_pull_policy=None)
    assert result["spec"]["falconClusterGuard"]["imagePullPolicy"] == "IfNotPresent"


def test_both_overrides_applied_together():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    apply_overrides(result, fcg_image_override="my-image:1.0", fcg_image_pull_policy="Never")
    fcg = result["spec"]["falconClusterGuard"]
    assert fcg["image"] == "my-image:1.0"
    assert fcg["registry"]["type"] == "private"
    assert fcg["imagePullPolicy"] == "Never"


def test_apply_overrides_admission_control_false():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    result = assemble(fd_doc, crs, "falcon", [])
    apply_overrides(result, None, None, admission_control=False)
    assert result["spec"]["falconClusterGuard"]["controller"]["admissionControlEnabled"] is False


def test_apply_overrides_admission_control_true():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    result = assemble(fd_doc, crs, "falcon", [])
    apply_overrides(result, None, None, admission_control=True)
    assert result["spec"]["falconClusterGuard"]["controller"]["admissionControlEnabled"] is True


def test_apply_overrides_admission_control_overrides_migrated():
    """CLI --admission-control wins over value already migrated from admissionConfig."""
    fd_doc = _make_fd_doc("")
    crs = {"FalconAdmission": _make_cr_spec("admissionConfig:\n  admissionControlEnabled: true")}
    result = assemble(fd_doc, crs, "falcon", [])
    apply_overrides(result, None, None, admission_control=False)
    assert result["spec"]["falconClusterGuard"]["controller"]["admissionControlEnabled"] is False


def test_apply_overrides_image_analyzer_true():
    fd_doc = _make_fd_doc("")
    crs = {"FalconNodeSensor": _make_cr_spec("installNamespace: ns")}
    result = assemble(fd_doc, crs, "falcon", [])
    apply_overrides(result, None, None, image_analyzer=True)
    assert result["spec"]["falconClusterGuard"]["imageAnalyzer"]["enabled"] is True


def test_apply_overrides_image_analyzer_false():
    fd_doc = _make_fd_doc("")
    crs = {"FalconImageAnalyzer": _make_cr_spec("installNamespace: ns")}
    result = assemble(fd_doc, crs, "falcon", [])
    apply_overrides(result, None, None, image_analyzer=False)
    assert result["spec"]["falconClusterGuard"]["imageAnalyzer"]["enabled"] is False


# ── image analyzer migration ─────────────────────────────────────────────────

def _run_with_iar(spec_yaml: str = "") -> tuple[CommentedMap, list]:
    """Helper: build a FD with falconImageAnalyzer and run migrate()."""
    doc = make_deployment(spec_yaml)
    warnings = []
    migrate(doc, warnings)
    return doc["spec"], warnings


def test_deploy_image_analyzer_set_false_after_migration():
    spec, _ = _run_with_iar("  deployImageAnalyzer: true\n  falconImageAnalyzer:\n    installNamespace: ns")
    assert spec["deployImageAnalyzer"] is False


def test_image_analyzer_enabled_true_when_deploy_flag_was_true():
    spec, _ = _run_with_iar("  deployImageAnalyzer: true\n  falconImageAnalyzer:\n    installNamespace: ns")
    assert spec["falconClusterGuard"]["imageAnalyzer"]["enabled"] is True


def test_image_analyzer_enabled_not_set_when_deploy_flag_false():
    spec, _ = _run_with_iar("  deployImageAnalyzer: false")
    assert spec["falconClusterGuard"].get("imageAnalyzer", {}).get("enabled") is not True


def test_image_analyzer_sub_spec_removed_from_fd_after_migration():
    spec, _ = _run_with_iar("  falconImageAnalyzer:\n    installNamespace: ns")
    assert "falconImageAnalyzer" not in spec


# migrate_image_analyzer: top-level promotions

def test_image_analyzer_install_namespace_promoted():
    spec, _ = _run_with_iar("  deployImageAnalyzer: true\n  falconImageAnalyzer:\n    installNamespace: falcon-iar")
    assert spec["falconClusterGuard"]["installNamespace"] == "falcon-iar"


def test_image_analyzer_falcon_api_moved_to_fd_top_level():
    spec, _, secrets = run_secrets(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    falcon_api:\n"
        "      client_id: iar-client\n"
    )
    assert secret_data(secrets) == {"falcon-client-id": "iar-client"}
    assert "falcon_api" not in spec["falconClusterGuard"]


def test_image_analyzer_falcon_api_does_not_overwrite_node_sensor():
    _, _, secrets = run_secrets(
        "  deployNodeSensor: true\n"
        "  falconNodeSensor:\n"
        "    falcon_api:\n"
        "      client_id: node-client\n"
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    falcon_api:\n"
        "      client_id: iar-client\n"
    )
    assert secret_data(secrets) == {"falcon-client-id": "node-client"}


def test_image_analyzer_image_skipped_with_warning():
    spec, warnings = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    image: my-registry/iar:latest\n"
    )
    assert "image" not in spec["falconClusterGuard"]
    assert any("falconImageAnalyzer.image" in w for w in warnings)


def test_image_analyzer_version_skipped_with_warning():
    _, warnings = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    version: 1.2.3\n"
    )
    assert any("version" in w for w in warnings)


def test_image_analyzer_node_affinity_in_image_analyzer():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    nodeAffinity:\n"
        "      requiredDuringSchedulingIgnoredDuringExecution:\n"
        "        nodeSelectorTerms: []\n"
    )
    assert "nodeAffinity" in spec["falconClusterGuard"]["imageAnalyzer"]


def test_image_analyzer_tolerations_in_image_analyzer():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    tolerations:\n"
        "      - key: node-role.kubernetes.io/master\n"
        "        operator: Exists\n"
    )
    tols = spec["falconClusterGuard"]["imageAnalyzer"]["tolerations"]
    assert tols[0]["key"] == "node-role.kubernetes.io/master"


def test_image_analyzer_registry_crowdstrike_translated():
    spec, warnings = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    registry:\n"
        "      type: crowdstrike\n"
    )
    assert spec["falconClusterGuard"]["registry"]["type"] == "crowdstrike"
    assert not any("mapped to" in w for w in warnings)


def test_image_analyzer_registry_ecr_mapped_to_private():
    spec, warnings = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    registry:\n"
        "      type: ecr\n"
    )
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert any("falconImageAnalyzer.registry.type 'ecr'" in w and "mapped to 'private'" in w for w in warnings)


def test_image_analyzer_registry_already_set_warning_names_image_analyzer():
    _, warnings = _run_with_iar(
        "  deployAdmissionController: true\n"
        "  falconAdmission:\n"
        "    registry:\n"
        "      type: crowdstrike\n"
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    registry:\n"
        "      type: ecr\n"
    )
    assert any(w.startswith("falconImageAnalyzer.registry was not copied") for w in warnings)


def test_image_analyzer_falcon_not_copied():
    """FalconImageAnalyzerSpec has no falcon field; nothing should be promoted from it."""
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    falcon:\n"
        "      cid: ABCD-1\n"
    )
    assert "falcon" not in spec["falconClusterGuard"]


# FalconDeployment spec.registry fallback

def test_fd_registry_applied_when_admission_deployed():
    spec, warnings = run("""\
  registry:
    type: ecr
    tls:
      insecure_skip_verify: true
  deployAdmissionController: true
""")
    fcg = spec["falconClusterGuard"]
    assert fcg["registry"]["type"] == "private"
    assert "tls" not in fcg["registry"]
    assert spec["registry"]["type"] == "ecr"
    assert any("FalconDeployment spec.registry.type 'ecr'" in w for w in warnings)


def test_fd_registry_applied_when_image_analyzer_deployed():
    spec, _ = _run_with_iar(
        "  registry:\n"
        "    type: crowdstrike\n"
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    installNamespace: ns\n"
    )
    assert spec["falconClusterGuard"]["registry"]["type"] == "crowdstrike"


def test_fd_registry_component_registry_wins():
    spec, warnings = run("""\
  registry:
    type: ecr
  deployAdmissionController: true
  falconAdmission:
    registry:
      type: crowdstrike
""")
    assert spec["falconClusterGuard"]["registry"]["type"] == "crowdstrike"
    assert not any("FalconDeployment spec.registry" in w for w in warnings)


def test_fd_registry_not_applied_for_node_sensor_only():
    """The node sensor never used spec.registry, so FCG keeps its default registry."""
    spec, warnings = run("""\
  registry:
    type: ecr
  deployNodeSensor: true
  deployAdmissionController: false
  deployImageAnalyzer: false
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert "registry" not in spec["falconClusterGuard"]
    assert spec["registry"]["type"] == "ecr"
    assert not any("registry" in w for w in warnings)


# migrate_image_analyzer: imageAnalyzerConfig sub-fields

def test_image_analyzer_config_image_pull_policy_promoted_to_fcg():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      imagePullPolicy: Always\n"
    )
    assert spec["falconClusterGuard"]["imagePullPolicy"] == "Always"
    assert "imagePullPolicy" not in spec["falconClusterGuard"].get("imageAnalyzer", {})


def test_image_analyzer_config_image_pull_secrets_promoted_to_fcg():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      imagePullSecrets:\n"
        "        - name: iar-secret\n"
    )
    assert spec["falconClusterGuard"]["imagePullSecrets"][0]["name"] == "iar-secret"
    assert "imagePullSecrets" not in spec["falconClusterGuard"].get("imageAnalyzer", {})


def test_image_analyzer_config_service_account():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      serviceAccount:\n"
        "        annotations:\n"
        "          eks.amazonaws.com/role-arn: arn:aws:iam::123:role/role\n"
    )
    assert "serviceAccount" in spec["falconClusterGuard"]["imageAnalyzer"]


def test_image_analyzer_config_resources():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      resources:\n"
        "        limits:\n"
        "          cpu: 500m\n"
    )
    assert spec["falconClusterGuard"]["imageAnalyzer"]["resources"]["limits"]["cpu"] == "500m"


def test_image_analyzer_config_azure_config_path():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      azureConfigPath: /etc/kubernetes/azure.json\n"
    )
    assert spec["falconClusterGuard"]["imageAnalyzer"]["azureConfigPath"] == "/etc/kubernetes/azure.json"


def test_image_analyzer_config_cluster_name():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      clusterName: my-cluster\n"
    )
    assert spec["falconClusterGuard"]["clusterName"] == "my-cluster"
    assert "clusterName" not in spec["falconClusterGuard"]["imageAnalyzer"]


def test_image_analyzer_config_size_limit():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      sizeLimit: 50Gi\n"
    )
    assert spec["falconClusterGuard"]["imageAnalyzer"]["sizeLimit"] == "50Gi"


def test_image_analyzer_config_exclusions():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      exclusions:\n"
        "        namespaces:\n"
        "          - kube-system\n"
    )
    assert "kube-system" in spec["falconClusterGuard"]["imageAnalyzer"]["exclusions"]["namespaces"]


def test_image_analyzer_config_debug():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      debug: true\n"
    )
    assert spec["falconClusterGuard"]["imageAnalyzer"]["debug"] is True


def test_image_analyzer_config_log_verbosity():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      logVerbosity: debug\n"
    )
    assert spec["falconClusterGuard"]["imageAnalyzer"]["logVerbosity"] == "debug"


def test_image_analyzer_config_iar_agent_service():
    spec, _ = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      iarAgentService:\n"
        "        port: 8080\n"
    )
    assert "iarAgentService" in spec["falconClusterGuard"]["imageAnalyzer"]


def test_image_analyzer_config_kac_skipped_with_warning():
    _, warnings = _run_with_iar(
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      kac:\n"
        "        namespace: falcon-kac\n"
    )
    assert any("kac" in w and "no equivalent" in w for w in warnings)


def test_image_analyzer_config_pull_policy_does_not_overwrite_node_sensor():
    spec, _ = _run_with_iar(
        "  deployNodeSensor: true\n"
        "  falconNodeSensor:\n"
        "    node:\n"
        "      imagePullPolicy: IfNotPresent\n"
        "  deployImageAnalyzer: true\n"
        "  falconImageAnalyzer:\n"
        "    imageAnalyzerConfig:\n"
        "      imagePullPolicy: Always\n"
    )
    assert spec["falconClusterGuard"]["imagePullPolicy"] == "IfNotPresent"


# apply_overrides: image_analyzer override wins over migrated enabled

def test_apply_overrides_image_analyzer_overrides_migrated():
    """CLI --image-analyzer false wins over IAR config already migrated."""
    fd_doc = _make_fd_doc("")
    crs = {"FalconImageAnalyzer": _make_cr_spec(
        "installNamespace: ns\nimageAnalyzerConfig:\n  clusterName: my-cluster"
    )}
    result = assemble(fd_doc, crs, "falcon", [])
    # IAR was enabled (inferred from sub-spec), so enabled=True
    assert result["spec"]["falconClusterGuard"]["imageAnalyzer"]["enabled"] is True
    apply_overrides(result, None, None, image_analyzer=False)
    assert result["spec"]["falconClusterGuard"]["imageAnalyzer"]["enabled"] is False


# assemble: standalone FalconImageAnalyzer CR

def test_assemble_standalone_iar_cr_migrated_to_fcg():
    crs = {"FalconImageAnalyzer": _make_cr_spec(
        "installNamespace: falcon-iar\n"
        "imageAnalyzerConfig:\n"
        "  clusterName: my-cluster\n"
        "  sizeLimit: 30Gi\n"
    )}
    warnings = []
    result = assemble(None, crs, "falcon", warnings)
    fcg = result["spec"]["falconClusterGuard"]
    assert fcg["installNamespace"] == "falcon-iar"
    assert fcg["clusterName"] == "my-cluster"
    assert fcg["imageAnalyzer"]["sizeLimit"] == "30Gi"
    assert fcg["imageAnalyzer"]["enabled"] is True
    assert result["spec"]["deployImageAnalyzer"] is False


def test_assemble_standalone_iar_deploy_flag_false_disables_enabled():
    """deployImageAnalyzer: false in the FD disables even if IAR sub-spec is present."""
    fd_doc = _make_fd_doc("  deployImageAnalyzer: false\n  falconImageAnalyzer:\n    installNamespace: ns")
    result = assemble(fd_doc, {}, "falcon", [])
    assert result["spec"]["falconClusterGuard"].get("imageAnalyzer", {}).get("enabled") is not True


# ── wizard defaults ──────────────────────────────────────────────────────────

def test_peek_ac_default_false_for_node_sensor_only(tmp_path):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: ns")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is False


def test_peek_ac_default_true_for_standalone_admission(tmp_path):
    p = _write_cr_file(tmp_path, "kac.yaml", "FalconAdmission", "installNamespace: falcon-kac")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is True


def test_peek_ac_default_follows_admission_config(tmp_path):
    p = _write_cr_file(tmp_path, "kac.yaml", "FalconAdmission",
                       "admissionConfig:\n  admissionControlEnabled: false")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is False


def test_peek_ac_default_true_for_fd_with_admission_deployed(tmp_path):
    p = _write_cr_file(tmp_path, "fd.yaml", "FalconDeployment", "deployAdmissionController: true")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is True


def test_peek_ac_default_false_for_fd_without_admission(tmp_path):
    p = _write_cr_file(tmp_path, "fd.yaml", "FalconDeployment",
                       "deployAdmissionController: false\nfalconAdmission:\n  installNamespace: falcon-kac")
    ac_default, _, _, _ = _peek_ac_iar_defaults([str(p)])
    assert ac_default is False


# ── main() ───────────────────────────────────────────────────────────────────

def _write_cr_file(tmp_path, filename, kind, spec_yaml=""):
    """Helper to write a CR YAML file for main() tests."""
    _yaml_helper = YAML()
    _yaml_helper.preserve_quotes = True
    cr = CommentedMap()
    cr["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
    cr["kind"] = kind
    cr["metadata"] = CommentedMap([("name", "test")])
    cr["spec"] = yaml.load(spec_yaml) if spec_yaml else CommentedMap()
    p = tmp_path / filename
    with open(p, "w") as f:
        _yaml_helper.dump(cr, f)
    return p


def test_main_writes_output(tmp_path, monkeypatch):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: falcon-system")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])
    main()
    assert out.exists()
    text = out.read_text()
    assert "FalconDeployment" in text
    assert "falconClusterGuard" in text


def test_main_with_files_does_not_prompt(tmp_path, monkeypatch, capsys):
    """Without a terminal, input() raises EOFError; file mode must write the output without asking."""
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: falcon-system")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])

    def no_input(_prompt=""):
        raise EOFError

    monkeypatch.setattr("builtins.input", no_input)
    main()
    assert out.exists()
    assert "Migration preview" in capsys.readouterr().out


def test_preview_confirm_declined_exits_without_writing(monkeypatch):
    fd = make_deployment("deployClusterGuard: true")
    monkeypatch.setattr("builtins.input", lambda _: "n")
    with pytest.raises(SystemExit) as exc:
        print_migration_preview(fd, "out.yaml", confirm=True)
    assert exc.value.code == 0


def test_main_custom_name(tmp_path, monkeypatch):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out), "--name", "my-cluster"])
    main()
    assert "my-cluster" in out.read_text()


def test_main_fcg_image_override(tmp_path, monkeypatch):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: ns")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", [
        "migrate_to_clusterguard.py", str(p), "-o", str(out),
        "--fcg-image-override", "my-registry/fcg:2.0",
    ])
    main()
    doc = yaml.load(out.read_text())
    assert doc["spec"]["falconClusterGuard"]["image"] == "my-registry/fcg:2.0"
    assert doc["spec"]["falconClusterGuard"]["registry"]["type"] == "private"


def test_main_fcg_image_pull_policy(tmp_path, monkeypatch):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: ns")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", [
        "migrate_to_clusterguard.py", str(p), "-o", str(out),
        "--fcg-image-pull-policy", "Always",
    ])
    main()
    doc = yaml.load(out.read_text())
    assert doc["spec"]["falconClusterGuard"]["imagePullPolicy"] == "Always"


def test_main_fd_only_migration(tmp_path, monkeypatch):
    p = _write_cr_file(tmp_path, "fd.yaml", "FalconDeployment",
                       "deployNodeSensor: true\nfalconNodeSensor:\n  installNamespace: falcon-system")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])
    main()
    doc = yaml.load(out.read_text())
    assert doc["spec"]["deployClusterGuard"] is True
    assert "falconClusterGuard" in doc["spec"]


# ── integration: all three scenarios ─────────────────────────────────────────

def test_e2e_scenario1_crds_only():
    """Scenario 1: Only standalone CRDs -> assemble into FD -> FCG migration."""
    crs = {
        "FalconNodeSensor": _make_cr_spec(
            "installNamespace: falcon-system\n"
            "falcon_api:\n  client_id: abc\n"
            "node:\n  backend: bpf\n  tolerations:\n    - key: master\n      operator: Exists"
        ),
        "FalconAdmission": _make_cr_spec(
            "admissionConfig:\n  failurePolicy: Ignore\n  servicePort: 8443"
        ),
    }
    warnings, secrets = [], []
    result = assemble(None, crs, "falcon", warnings, secrets)
    fcg = result["spec"]["falconClusterGuard"]
    assert result["spec"]["deployClusterGuard"] is True
    assert result["spec"]["deployNodeSensor"] is False
    assert result["spec"]["deployAdmissionController"] is False
    assert fcg["installNamespace"] == "falcon-system"
    assert secret_data(secrets) == {"falcon-client-id": "abc"}
    assert result["spec"]["falconSecret"]["enabled"] is True
    assert "falcon_api" not in fcg
    assert "backend" not in fcg["nodeSensor"]
    assert fcg["controller"]["failurePolicy"] == "Ignore"
    assert "servicePort" not in fcg["controller"]
    assert any("servicePort" in w for w in warnings)


def test_e2e_scenario2_fd_only():
    """Scenario 2: Only FalconDeployment -> FCG migration."""
    fd_doc = _make_fd_doc(
        "  deployNodeSensor: true\n"
        "  falconNodeSensor:\n"
        "    installNamespace: falcon-system\n"
        "    falcon_api:\n"
        "      client_id: from-fd\n"
        "    node:\n"
        "      backend: bpf\n"
        "  deployAdmissionController: true\n"
        "  falconAdmission:\n"
        "    admissionConfig:\n"
        "      failurePolicy: Ignore\n"
    )
    warnings, secrets = [], []
    result = assemble(fd_doc, {}, "falcon", warnings, secrets)
    fcg = result["spec"]["falconClusterGuard"]
    assert result["spec"]["deployClusterGuard"] is True
    assert secret_data(secrets) == {"falcon-client-id": "from-fd"}
    assert "falcon_api" not in fcg
    assert fcg["installNamespace"] == "falcon-system"
    assert "backend" not in fcg["nodeSensor"]
    assert fcg["controller"]["failurePolicy"] == "Ignore"
    assert fcg["controller"]["admissionControlEnabled"] is True


def test_e2e_scenario3_fd_plus_crds_precedence():
    """Scenario 3: FD + CRDs — FD takes precedence where deploy flag is true."""
    fd_doc = _make_fd_doc(
        "  deployNodeSensor: true\n"
        "  falconNodeSensor:\n"
        "    installNamespace: from-fd\n"
        "    node:\n"
        "      backend: bpf\n"
        "  falcon_api:\n"
        "    client_id: fd-api-key\n"
        "  deployAdmissionController: false\n"
    )
    crs = {
        "FalconNodeSensor": _make_cr_spec("installNamespace: from-standalone\nnode:\n  backend: kernel"),
        "FalconAdmission": _make_cr_spec("admissionConfig:\n  failurePolicy: Ignore"),
        "FalconContainer": _make_cr_spec("injector:\n  listenPort: 4433"),
    }
    warnings, secrets = [], []
    result = assemble(fd_doc, crs, "falcon", warnings, secrets)
    spec = result["spec"]
    fcg = spec["falconClusterGuard"]

    assert fcg["installNamespace"] == "from-fd"
    assert "backend" not in fcg["nodeSensor"]
    assert secret_data(secrets) == {"falcon-client-id": "fd-api-key"}
    assert "falcon_api" not in fcg
    assert fcg["controller"]["failurePolicy"] == "Ignore"
    assert spec["falconContainerSensor"]["injector"]["listenPort"] == 4433
    assert spec["deployContainerSensor"] is True
    assert any("FalconNodeSensor" in w and "ignored" in w.lower() for w in warnings)


def test_e2e_overrides_applied_last():
    """CLI overrides win over everything."""
    fd_doc = _make_fd_doc(
        "  deployNodeSensor: true\n"
        "  falconNodeSensor:\n"
        "    installNamespace: ns\n"
        "    node:\n"
        "      image: original:1.0\n"
        "      imagePullPolicy: IfNotPresent\n"
    )
    warnings = []
    result = assemble(fd_doc, {}, "falcon", warnings)
    apply_overrides(result, fcg_image_override="override:2.0", fcg_image_pull_policy="Always")
    fcg = result["spec"]["falconClusterGuard"]
    assert fcg["image"] == "override:2.0"
    assert fcg["registry"]["type"] == "private"
    assert fcg["imagePullPolicy"] == "Always"


def test_e2e_no_yaml_anchors():
    """Output must not contain YAML anchors/aliases."""
    import io as _io
    fd_doc = _make_fd_doc("")
    crs = {
        "FalconNodeSensor": _make_cr_spec("installNamespace: ns\nfalcon_api:\n  client_id: abc"),
        "FalconAdmission": _make_cr_spec("admissionConfig:\n  failurePolicy: Ignore"),
    }
    warnings = []
    result = assemble(fd_doc, crs, "falcon", warnings)
    buf = _io.StringIO()
    yaml.dump(result, buf)
    output = buf.getvalue()
    assert "&id" not in output
    assert "*id" not in output


def test_e2e_scenario4_standalone_iar_cr():
    """Scenario 1 variant: FalconImageAnalyzer standalone CR migrates into falconClusterGuard.imageAnalyzer."""
    crs = {
        "FalconNodeSensor": _make_cr_spec(
            "installNamespace: falcon-system\n"
            "falcon_api:\n  client_id: abc\n"
            "node:\n  backend: bpf\n"
        ),
        "FalconAdmission": _make_cr_spec(
            "admissionConfig:\n  failurePolicy: Ignore\n"
        ),
        "FalconImageAnalyzer": _make_cr_spec(
            "imageAnalyzerConfig:\n"
            "  clusterName: my-cluster\n"
            "  sizeLimit: 30Gi\n"
            "  debug: true\n"
        ),
    }
    warnings = []
    result = assemble(None, crs, "falcon", warnings)
    spec = result["spec"]
    fcg = spec["falconClusterGuard"]

    assert spec["deployClusterGuard"] is True
    assert spec["deployNodeSensor"] is False
    assert spec["deployAdmissionController"] is False
    assert spec["deployImageAnalyzer"] is False
    assert fcg["installNamespace"] == "falcon-system"
    assert "backend" not in fcg["nodeSensor"]
    assert fcg["controller"]["failurePolicy"] == "Ignore"
    assert fcg["imageAnalyzer"]["enabled"] is True
    assert fcg["clusterName"] == "my-cluster"
    assert fcg["imageAnalyzer"]["sizeLimit"] == "30Gi"
    assert fcg["imageAnalyzer"]["debug"] is True


# ── credentials move into a generated Secret ──────────────────────────────────
# FalconClusterGuard has no fields for the API client ID and secret or the provisioning token: they only come from
# falconSecret. The migration moves inline values into a separate Secret manifest.

def test_inline_credentials_generate_secret_and_enable_falcon_secret():
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    installNamespace: falcon-system
    falcon_api:
      client_id: abc
      client_secret: xyz
      cloud_region: us-1
""")
    secret = secrets[0]
    assert secret["apiVersion"] == "v1" and secret["kind"] == "Secret"
    assert secret["metadata"]["name"] == SECRET_NAME_DEFAULT
    assert secret["metadata"]["namespace"] == SECRET_NAMESPACE_DEFAULT
    assert dict(secret["stringData"]) == {"falcon-client-id": "abc", "falcon-client-secret": "xyz"}
    assert spec["falconSecret"] == {"enabled": True, "namespace": SECRET_NAMESPACE_DEFAULT, "secretName": SECRET_NAME_DEFAULT}
    assert spec["falcon_api"] == {"cloud_region": "us-1"}


def test_secret_is_not_placed_in_the_install_namespace_the_legacy_cr_owns():
    """The migration deletes the legacy CRs, and the namespace a CR created is garbage collected with it, so a Secret
    in that namespace would be deleted before FalconClusterGuard reads it."""
    spec, _, secrets = run_secrets("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
  deployNodeSensor: true
  falconNodeSensor:
    installNamespace: custom-ns
""")
    assert spec["falconClusterGuard"]["installNamespace"] == "custom-ns"
    assert secrets[0]["metadata"]["namespace"] == SECRET_NAMESPACE_DEFAULT
    assert spec["falconSecret"]["namespace"] == SECRET_NAMESPACE_DEFAULT


def test_generated_secret_has_no_credentials_left_in_the_manifest():
    doc = make_deployment("""\
  falcon_api:
    client_id: leak-client-id
    client_secret: leak-client-secret
    cloud_region: us-1
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      cid: ABCD-1
      provisioning_token: abcd1234
""")
    warnings, secrets = [], []
    migrate(doc, warnings, secrets)
    out = io.StringIO()
    yaml.dump(doc, out)
    dumped = out.getvalue()
    for value in ("leak-client-id", "leak-client-secret", "abcd1234"):
        assert value not in dumped, f"{value} was left in the FalconDeployment manifest"
    for field in ("client_id:", "client_secret:", "provisioning_token:"):
        assert field not in dumped
    assert secret_data(secrets) == {
        "falcon-client-id": "leak-client-id", "falcon-client-secret": "leak-client-secret",
        "falcon-provisioning-token": "abcd1234",
    }
    assert not any(v in w for w in warnings for v in ("leak-client", "abcd1234"))


def test_provisioning_token_moves_into_secret_not_fcg_falcon():
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      cid: ABCD-1
      provisioning_token: abcd1234
      trace: debug
""")
    assert secret_data(secrets) == {"falcon-provisioning-token": "abcd1234"}
    assert spec["falconClusterGuard"]["falcon"] == {"cid": "ABCD-1", "trace": "debug"}
    assert spec["falconSecret"]["enabled"] is True


def test_admission_provisioning_token_moves_into_secret_when_it_is_the_only_falcon_config():
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: false
  deployAdmissionController: true
  falconAdmission:
    falcon:
      provisioning_token: abcd1234
""")
    assert secret_data(secrets) == {"falcon-provisioning-token": "abcd1234"}
    assert "provisioning_token" not in spec["falconClusterGuard"].get("falcon", {})
    assert "provisioning_token" not in spec["falconClusterGuard"].get("controller", {}).get("falcon", {})


def test_admission_token_is_not_promoted_over_a_node_sensor_without_one():
    """Promoting it would hand the node sensor a token it never had."""
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    installNamespace: falcon-system
  deployAdmissionController: true
  falconAdmission:
    falcon:
      provisioning_token: abcd1234
""")
    assert secrets == []
    assert "provisioning_token" not in spec["falconClusterGuard"].get("controller", {}).get("falcon", {})
    assert any("falconAdmission.falcon.provisioning_token" in w and "one provisioning token" in w for w in warnings)
    assert not any("abcd1234" in w for w in warnings)


def test_component_token_differing_from_top_level_is_dropped_with_warning():
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: aaaa1111
  deployAdmissionController: true
  falconAdmission:
    falcon:
      provisioning_token: bbbb2222
""")
    assert secret_data(secrets) == {"falcon-provisioning-token": "aaaa1111"}
    assert "provisioning_token" not in spec["falconClusterGuard"].get("controller", {}).get("falcon", {})
    assert any("provisioning_token" in w and "falconSecret" in w and "one provisioning token" in w for w in warnings)
    assert not any("aaaa1111" in w or "bbbb2222" in w for w in warnings)


def test_matching_component_tokens_are_merged_without_warning():
    _, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: aaaa1111
  deployAdmissionController: true
  falconAdmission:
    falcon:
      provisioning_token: aaaa1111
""")
    assert secret_data(secrets) == {"falcon-provisioning-token": "aaaa1111"}
    assert not any("provisioning_token" in w for w in warnings)


def test_existing_falcon_secret_is_kept_and_nothing_secret_is_copied():
    spec, warnings, secrets = run_secrets("""\
  falconSecret:
    enabled: true
    namespace: my-secrets
    secretName: my-creds
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      cid: ABCD-1
""")
    assert secrets == []
    assert spec["falconSecret"] == {"enabled": True, "namespace": "my-secrets", "secretName": "my-creds"}
    assert not any("Secret" in w for w in warnings)


def test_exported_metadata_and_status_are_dropped():
    """A manifest exported with kubectl get keeps the inline credentials in last-applied-configuration."""
    doc = YAML().load("""\
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon-deployment
  labels:
    team: sec
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: '{"spec":{"falcon_api":{"client_secret":"LEAKED_SECRET"}}}'
    owner: platform
  resourceVersion: "5227863"
  uid: e195b7d2-9726-40c4-be30-9b1d1763bde0
  generation: 1
  creationTimestamp: "2026-12-30T07:01:06Z"
  managedFields:
  - manager: kubectl-client-side-apply
spec:
  falcon_api:
    client_id: abc
    client_secret: LEAKED_SECRET
  deployNodeSensor: true
status:
  conditions:
  - type: Success
""")
    warnings, secrets = [], []
    migrate(doc, warnings, secrets)

    stream = io.StringIO()
    YAML().dump(doc, stream)
    assert "LEAKED_SECRET" not in stream.getvalue()
    meta = doc["metadata"]
    assert set(meta) == {"name", "labels", "annotations"}
    assert dict(meta["annotations"]) == {"owner": "platform"}
    assert dict(meta["labels"]) == {"team": "sec"}
    assert "status" not in doc


def test_inline_aidr_token_on_the_container_sensor_is_warned():
    """The container sensor stays on the FalconDeployment, so its AI-DR token is not moved; never print the value."""
    spec, warnings, _ = run_secrets("""\
  deployNodeSensor: true
  deployContainerSensor: true
  falconContainerSensor:
    injector:
      aitap:
        aidrCollectorApiToken: AIDR_TOKEN_VALUE
""")
    assert spec["falconContainerSensor"]["injector"]["aitap"]["aidrCollectorApiToken"] == "AIDR_TOKEN_VALUE"
    assert any("falconContainerSensor.injector.aitap.aidrCollectorApiToken" in w and "useExistingSecret" in w for w in warnings)
    assert not any("AIDR_TOKEN_VALUE" in w for w in warnings)


def test_kept_falcon_secret_in_a_legacy_install_namespace_is_warned():
    """Deleting the legacy resource deletes its install namespace, and the Secret in it."""
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconSecret:
    enabled: true
    namespace: falcon-system
    secretName: falcon-node-sensor-secret
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert secrets == []
    assert spec["falconSecret"]["namespace"] == "falcon-system"
    assert any("falcon-system/falcon-node-sensor-secret" in w and "deleting the legacy resource deletes" in w for w in warnings)


def test_kept_falcon_secret_in_a_default_legacy_install_namespace_is_warned():
    """A legacy component left at its default install namespace still owns it."""
    _, warnings, _ = run_secrets("""\
  deployAdmissionController: true
  falconSecret:
    enabled: true
    namespace: falcon-kac
    secretName: creds
""")
    assert any("falcon-kac/creds" in w and "deleting the legacy resource deletes" in w for w in warnings)


def test_kept_falcon_secret_elsewhere_is_not_warned():
    _, warnings, _ = run_secrets("""\
  deployNodeSensor: true
  falconSecret:
    enabled: true
    namespace: falcon-secrets
    secretName: creds
""")
    assert not any("deleting the legacy resource deletes" in w for w in warnings)


def test_existing_falcon_secret_with_inline_credentials_keeps_the_secret_and_drops_inline_values():
    spec, warnings, secrets = run_secrets("""\
  falconSecret:
    enabled: true
    namespace: my-secrets
    secretName: my-creds
  falcon_api:
    client_id: inline-id
    client_secret: inline-secret
    cloud_region: eu-1
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: abcd1234
""")
    assert secrets == []
    assert spec["falconSecret"] == {"enabled": True, "namespace": "my-secrets", "secretName": "my-creds"}
    assert spec["falcon_api"] == {"cloud_region": "eu-1"}
    assert "provisioning_token" not in spec["falconClusterGuard"].get("falcon", {})
    assert any("inline" in w.lower() and "falconSecret" in w for w in warnings)
    assert not any("inline-id" in w or "inline-secret" in w or "abcd1234" in w for w in warnings)


def test_no_credentials_means_no_secret_and_no_falcon_secret_change():
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    installNamespace: falcon-system
""")
    assert secrets == []
    assert "falconSecret" not in spec


def test_no_credentials_warns_that_falcon_secret_is_needed():
    spec, warnings, _ = run_secrets("""\
  deployNodeSensor: true
""")
    assert "falconSecret" not in spec
    assert any("falconSecret is not enabled" in w for w in warnings)


def test_no_credentials_with_private_registry_and_no_image_analyzer_needs_no_falcon_secret():
    """A FalconClusterGuard pulling from a private registry without the image analyzer never calls the Falcon API."""
    spec, warnings, secrets = run_secrets("""\
  deployAdmissionController: true
  deployImageAnalyzer: false
  falconAdmission:
    registry:
      type: acr
""")
    assert spec["falconClusterGuard"].get("imageAnalyzer", {}).get("enabled") is not True
    assert spec["falconClusterGuard"]["registry"]["type"] == "private"
    assert secrets == []
    assert not any("falconSecret is not enabled" in w for w in warnings)


def test_empty_falcon_api_is_removed_once_credentials_move():
    spec, _, _ = run_secrets("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
  deployNodeSensor: true
""")
    assert "falcon_api" not in spec


def test_container_sensor_keeps_working_credentials_get_a_warning():
    """The container sensor stays on the FalconDeployment and reads falcon_api, which no longer holds the credentials."""
    _, warnings, secrets = run_secrets("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
  deployNodeSensor: true
  deployContainerSensor: true
""")
    assert secret_data(secrets) == {"falcon-client-id": "abc", "falcon-client-secret": "xyz"}
    assert any("container sensor" in w and "falconSecret" in w for w in warnings)


def test_secret_name_and_namespace_are_overridable():
    doc = make_deployment("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
  deployNodeSensor: true
""")
    secrets = []
    migrate(doc, [], secrets, secret_name="my-falcon-creds", secret_namespace="creds-ns")
    assert secrets[0]["metadata"] == {"name": "my-falcon-creds", "namespace": "creds-ns"}
    assert doc["spec"]["falconSecret"] == {"enabled": True, "namespace": "creds-ns", "secretName": "my-falcon-creds"}


def test_fcg_cloud_region_and_cid_stay_in_falcon_api():
    spec, _, _ = run_secrets("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
    cloud_region: us-2
    cid: 0123456789ABCDEF0123456789ABCDEF-01
  deployNodeSensor: true
""")
    assert spec["falcon_api"] == {"cloud_region": "us-2", "cid": "0123456789ABCDEF0123456789ABCDEF-01"}


# ── main(): the Secret manifest is written and the notice does not echo credentials ──

def _fd_with_credentials(tmp_path):
    return _write_cr_file(tmp_path, "fd.yaml", "FalconDeployment",
                          "deployNodeSensor: true\n"
                          "falcon_api:\n  client_id: main-client-id\n  client_secret: main-client-secret\n"
                          "falconNodeSensor:\n  installNamespace: falcon-system\n"
                          "  falcon:\n    provisioning_token: abcd1234")


def test_main_writes_secret_manifest_next_to_output(tmp_path, monkeypatch):
    p = _fd_with_credentials(tmp_path)
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])
    main()

    secret_path = tmp_path / "out-secret.yaml"
    assert secret_path.exists()
    docs = list(YAML(typ="safe").load_all(secret_path.read_text()))
    assert len(docs) == 1 and docs[0]["kind"] == "Secret"
    assert docs[0]["stringData"] == {
        "falcon-client-id": "main-client-id", "falcon-client-secret": "main-client-secret",
        "falcon-provisioning-token": "abcd1234",
    }
    assert oct(secret_path.stat().st_mode & 0o777) == "0o600"

    fd_text = out.read_text()
    for value in ("main-client-id", "main-client-secret", "abcd1234"):
        assert value not in fd_text


def test_main_prints_secret_notice_without_credential_values(tmp_path, monkeypatch, capsys):
    p = _fd_with_credentials(tmp_path)
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])
    main()
    captured = capsys.readouterr()
    combined = captured.out + captured.err
    assert "out-secret.yaml" in combined
    assert "credentials" in combined.lower() and "securely" in combined.lower()
    for value in ("main-client-id", "main-client-secret", "abcd1234"):
        assert value not in combined


def test_main_without_credentials_writes_no_secret_manifest(tmp_path, monkeypatch, capsys):
    p = _write_cr_file(tmp_path, "node.yaml", "FalconNodeSensor", "installNamespace: falcon-system")
    out = tmp_path / "out.yaml"
    monkeypatch.setattr(sys, "argv", ["migrate_to_clusterguard.py", str(p), "-o", str(out)])
    main()
    assert not (tmp_path / "out-secret.yaml").exists()
    assert "securely" not in capsys.readouterr().out.lower()


def test_main_secret_flags_and_output_path(tmp_path, monkeypatch):
    p = _fd_with_credentials(tmp_path)
    out = tmp_path / "out.yaml"
    secret_out = tmp_path / "creds.yaml"
    monkeypatch.setattr(sys, "argv", [
        "migrate_to_clusterguard.py", str(p), "-o", str(out),
        "--secret-name", "my-creds", "--secret-namespace", "creds-ns", "--secret-output", str(secret_out),
    ])
    main()
    secret = YAML(typ="safe").load(secret_out.read_text())
    assert secret["metadata"] == {"name": "my-creds", "namespace": "creds-ns"}
    fd = YAML(typ="safe").load(out.read_text())
    assert fd["spec"]["falconSecret"] == {"enabled": True, "namespace": "creds-ns", "secretName": "my-creds"}
    assert not (tmp_path / "out-secret.yaml").exists()


def test_preview_does_not_print_credentials(capsys):
    doc = make_deployment("""\
  falcon_api:
    client_id: preview-client-id
    client_secret: preview-client-secret
  deployNodeSensor: true
""")
    migrate(doc, [], [])
    print_migration_preview(doc, "out.yaml", confirm=False)
    out = capsys.readouterr().out
    assert "preview-client" not in out


def test_missing_falcon_secret_is_warned_because_the_falcon_deployment_requires_it():
    """deployClusterGuard needs falconSecret.enabled, so a manifest without credentials would be rejected."""
    spec, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      cid: 0123456789ABCDEF0123456789ABCDEF-01
""")
    assert secrets == []
    assert "falconSecret" not in spec
    assert any("spec.falconSecret" in w and "deployClusterGuard" in w for w in warnings)


def test_generated_secret_without_client_credentials_is_warned():
    _, warnings, secrets = run_secrets("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: abcd1234
""")
    assert secret_data(secrets) == {"falcon-provisioning-token": "abcd1234"}
    assert any("falcon-client-id" in w and "falcon-client-secret" in w for w in warnings)


def test_generated_secret_with_client_credentials_has_no_such_warning():
    _, warnings, _ = run_secrets("""\
  falcon_api:
    client_id: abc
    client_secret: xyz
  deployNodeSensor: true
""")
    assert not any("falcon-client-id" in w for w in warnings)


def test_existing_falcon_secret_drops_component_token_with_warning():
    _, warnings, secrets = run_secrets("""\
  falconSecret:
    enabled: true
    namespace: my-secrets
    secretName: my-creds
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: abcd1234
""")
    assert secrets == []
    assert any("provisioning_token" in w and "falcon-provisioning-token" in w for w in warnings)
    assert not any("abcd1234" in w for w in warnings)


def test_inline_credentials_already_under_falcon_cluster_guard_move_to_the_secret():
    """A FalconDeployment that already has a falconClusterGuard section from the unreleased CRD."""
    spec, _, secrets = run_secrets("""\
  deployNodeSensor: false
  falconClusterGuard:
    falcon_api:
      client_id: fcg-id
      client_secret: fcg-secret
      cloud_region: us-1
    falcon:
      provisioning_token: abcd1234
      trace: debug
    controller:
      falcon:
        provisioning_token: abcd1234
""")
    fcg = spec["falconClusterGuard"]
    assert secret_data(secrets) == {
        "falcon-client-id": "fcg-id", "falcon-client-secret": "fcg-secret", "falcon-provisioning-token": "abcd1234",
    }
    assert fcg["falcon_api"] == {"cloud_region": "us-1"}
    assert fcg["falcon"] == {"trace": "debug"}
    assert "falcon" not in fcg.get("controller", {})


def test_secret_values_are_always_quoted_strings():
    """A token such as 12345678 would otherwise be dumped as a YAML integer, which stringData rejects."""
    doc = make_deployment("""\
  deployNodeSensor: true
  falconNodeSensor:
    falcon:
      provisioning_token: "12345678"
""")
    secrets = []
    migrate(doc, [], secrets)
    out = io.StringIO()
    yaml.dump(secrets[0], out)
    assert 'falcon-provisioning-token: "12345678"' in out.getvalue()
