#!/usr/bin/env python3
"""
migrate_to_clusterguard.py — Migrate Falcon CRD manifests to FalconClusterGuard.

Accepts any mix of YAML files:
  - FalconDeployment (base document, takes precedence)
  - FalconNodeSensor, FalconAdmission, FalconContainer, FalconImageAnalyzer (standalone CRs)

Three scenarios:
  1. Only standalone CRDs → assembles into a FalconDeployment, then migrates to FCG
  2. Only a FalconDeployment → migrates to FCG
  3. FalconDeployment + standalone CRDs → FD takes precedence, CRDs fill gaps, then FCG migration

FalconDeployment always takes precedence:
  - A standalone CRD is only merged when the FD does not already deploy that component
  - FD's shared fields (falcon_api, falconSecret) win over standalone CRD values key by key

Deploy flags:
  A deploy* flag left out of a FalconDeployment takes its CRD default: deployContainerSensor is
  false, the others are true. A FalconDeployment assembled only from standalone CRs deploys just
  those CRs. The sub-spec of a component that is not deployed is dropped with a warning instead of
  migrated, since exported manifests fill it with CRD defaults.

Credentials:
  FalconClusterGuard has no fields for the API client ID and secret or the provisioning token: it reads
  them only from falconSecret. The migration removes falcon_api.client_id, falcon_api.client_secret and
  falcon.provisioning_token from the manifest and writes them to a separate Secret manifest (default
  <output>-secret.yaml, see --secret-output), then points falconSecret at it. The Secret holds the keys
  falcon-client-id, falcon-client-secret and falcon-provisioning-token, whichever the source had.
  A source that already enables falconSecret keeps it and nothing is copied into a new Secret; a warning says
  when it names a Secret in a legacy install namespace, which is deleted with the legacy resource. The Secret
  goes in --secret-namespace (default falcon-secrets), not the install namespace, for the same reason. The
  operator copies the values each component uses from it into a Secret it manages, so it may be in any
  namespace. The Secret manifest contains the credentials in clear text, so store it securely and delete it
  once it is applied. FalconClusterGuard supports one provisioning token for every component, so a
  per-component provisioning_token that differs from it is dropped with a warning. The container sensor stays
  on the FalconDeployment, so an inline aitap.aidrCollectorApiToken is left in place with a warning.

Shared credentials:
  falcon_api and falconSecret from a deployed component's sub-spec merge key by key over the
  FalconDeployment top level, as the FalconDeployment controller does; between two deployed
  components the first one wins (node sensor, then admission, then image analyzer). Credentials
  from a component that was not deployed are skipped with a warning. CRD defaults that exported
  manifests always contain (falconSecret.enabled: false, falcon_api.cloud_region: autodiscover)
  never replace a configured value.
  They are never written under falconClusterGuard: the FalconDeployment controller passes its own
  top-level values to FalconClusterGuard, and a copy there would override them. Only falcon_api.cloud_region
  and falcon_api.cid stay in falcon_api once the credentials move to the Secret.

Cluster name:
  Every component shares falconClusterGuard.clusterName. A value already in the manifest wins,
  then the first deployed component that sets a valid one (node sensor, then admission, then
  image analyzer). A different later value is skipped with a warning.

Field mapping notes:
  falconNodeSensor:
    installNamespace            -> falconClusterGuard.installNamespace
    falcon                      -> falconClusterGuard.falcon      (merged key by key; apd: false and trace: none are skipped;
                                   provisioning_token goes to the generated Secret instead)
    falcon.cloud                -> (no equivalent, skipped with warning — use spec.falcon_api.cloud_region)
    node.tolerations            -> falconClusterGuard.nodeSensor.tolerations
    node.nodeAffinity           -> falconClusterGuard.nodeSensor.nodeAffinity
    node.imagePullPolicy        -> falconClusterGuard.imagePullPolicy
    node.imagePullSecrets       -> falconClusterGuard.imagePullSecrets
    node.image                  -> (no equivalent, skipped with warning — FCG uses one shared Cluster Guard image)
    node.version                -> (no equivalent, skipped with warning)
    node.updateStrategy         -> falconClusterGuard.nodeSensor.updateStrategy
    node.terminationGracePeriod -> falconClusterGuard.nodeSensor.terminationGracePeriod
    node.serviceAccount         -> falconClusterGuard.nodeSensor.serviceAccount
    node.disableCleanup         -> falconClusterGuard.nodeSensor.disableCleanup
    node.resources              -> falconClusterGuard.nodeSensor.resources
    node.backend                -> (no equivalent, skipped; warning unless bpf — the sensor always uses eBPF)
    node.gke                    -> falconClusterGuard.nodeSensor.gke
    node.priorityClass          -> falconClusterGuard.nodeSensor.priorityClass
    node.advanced               -> (no equivalent, skipped with warning)
    node.clusterName            -> falconClusterGuard.clusterName (shared by every component; skipped with warning if invalid or already set to a different value)
    internal                    -> (no equivalent, skipped with warning — falconClusterGuard.internal only has buildStage)

  deployNodeSensor:
    true (or absent)            -> falconClusterGuard.nodeSensor.enabled is left unset (defaults to true)
    false                       -> falconClusterGuard.nodeSensor.enabled = false

  falconNodeSensor (output):
    always replaced by node.disableCleanup = true, so deleting the FalconNodeSensor
    skips node cleanup and FalconClusterGuard reuses the existing agent IDs

  falconAdmission:
    installNamespace            -> falconClusterGuard.installNamespace (skipped if already set)
    falcon                      -> falconClusterGuard.falcon           (node sensor not deployed: merged key by key)
    falcon.cid                  -> falconClusterGuard.falcon.cid       (node sensor deployed: merged; the node sensor's value wins)
    falcon (other keys)         -> falconClusterGuard.controller.falcon (node sensor deployed: only keys that differ from
                                   falconClusterGuard.falcon; warning for a falconClusterGuard.falcon key the admission
                                   controller did not set, since the controller now inherits it)
    image                       -> (no equivalent, skipped with warning — FCG uses one shared Cluster Guard image)
    version                     -> (no equivalent, skipped with warning)
    registry                    -> falconClusterGuard.registry         (skipped if already set, type differs — verify manually)
    resourcequota.pods          -> falconClusterGuard.controller.resourceQuotaPods (string -> int; warning if not an integer)
    clusterName                 -> falconClusterGuard.clusterName (skipped with warning if invalid or already set to a different value)
    admissionConfig.serviceAccount         -> falconClusterGuard.controller.serviceAccount
    admissionConfig.servicePort            -> (no equivalent, skipped; warning unless 443 — the controller Service always listens on 443)
    admissionConfig.containerPort          -> falconClusterGuard.controller.containerPort (string -> int; warning and skipped below 1024)
    admissionConfig.tls                    -> falconClusterGuard.controller.tls
    admissionConfig.failurePolicy          -> falconClusterGuard.controller.failurePolicy
    admissionConfig.disabledNamespaces     -> falconClusterGuard.controller.disabledNamespaces
    admissionConfig.watcherEnabled         -> falconClusterGuard.controller.watcherEnabled
    admissionConfig.snapshotsEnabled       -> falconClusterGuard.controller.snapshotsEnabled
    admissionConfig.snapshotsInterval      -> falconClusterGuard.controller.snapshotsInterval
    admissionConfig.admissionControlEnabled  -> falconClusterGuard.controller.admissionControlEnabled
    admissionConfig.configMapWatcherEnabled  -> falconClusterGuard.controller.configMapWatcherEnabled
    admissionConfig.imagePullPolicy          -> falconClusterGuard.imagePullPolicy              (skipped if already set)
    admissionConfig.imagePullSecrets         -> falconClusterGuard.imagePullSecrets             (skipped if already set)
    admissionConfig.replicas                 -> falconClusterGuard.controller.replicas
    admissionConfig.nodeAffinity             -> falconClusterGuard.controller.nodeAffinity
    admissionConfig.tolerations              -> falconClusterGuard.controller.tolerations
    admissionConfig.updateStrategy           -> falconClusterGuard.controller.updateStrategy
    admissionConfig.resources                -> falconClusterGuard.controller.resources
    admissionConfig.resourcesClient          -> falconClusterGuard.controller.resourcesClient
    admissionConfig.resourcesClientNoWebhook -> falconClusterGuard.controller.resourcesClientNoWebhook
    admissionConfig.resourcesWatcher         -> falconClusterGuard.controller.resourcesWatcher
    admissionConfig.deployWatcher: false     -> falconClusterGuard.controller.{watcherEnabled,snapshotsEnabled,configMapWatcherEnabled} = false
                                                (with warning — FCG always deploys the watcher container)
    admissionConfig.falconImageAnalyzerNamespace -> (no equivalent, skipped)

  deployAdmissionController:
    true (or absent)                  -> falconClusterGuard.controller.admissionControlEnabled = true unless set
                                         (FalconAdmission defaults admission control on, FalconClusterGuard off)

  falconImageAnalyzer:
    installNamespace                     -> falconClusterGuard.installNamespace                   (skipped if already set)
    image                                -> (no equivalent, skipped with warning — FCG uses one shared Cluster Guard image)
    registry                             -> falconClusterGuard.registry                           (skipped if already set, type differs — verify manually)
    version                              -> (no equivalent, skipped with warning)
    nodeAffinity                         -> falconClusterGuard.imageAnalyzer.nodeAffinity
    tolerations                          -> falconClusterGuard.imageAnalyzer.tolerations
    imageAnalyzerConfig.imagePullPolicy  -> falconClusterGuard.imagePullPolicy                   (skipped if already set)
    imageAnalyzerConfig.imagePullSecrets -> falconClusterGuard.imagePullSecrets                  (skipped if already set)
    imageAnalyzerConfig.serviceAccount   -> falconClusterGuard.imageAnalyzer.serviceAccount
    imageAnalyzerConfig.resources        -> falconClusterGuard.imageAnalyzer.resources
    imageAnalyzerConfig.azureConfigPath  -> falconClusterGuard.imageAnalyzer.azureConfigPath
    imageAnalyzerConfig.priorityClass    -> falconClusterGuard.imageAnalyzer.priorityClass
    imageAnalyzerConfig.updateStrategy   -> falconClusterGuard.imageAnalyzer.updateStrategy
    imageAnalyzerConfig.sizeLimit        -> falconClusterGuard.imageAnalyzer.sizeLimit
    imageAnalyzerConfig.mountPath        -> falconClusterGuard.imageAnalyzer.mountPath
    imageAnalyzerConfig.clusterName      -> falconClusterGuard.clusterName                        (skipped with warning if invalid or already set to a different value)
    imageAnalyzerConfig.exclusions       -> falconClusterGuard.imageAnalyzer.exclusions
    imageAnalyzerConfig.registryConfig   -> falconClusterGuard.imageAnalyzer.registryConfig
    imageAnalyzerConfig.debug            -> falconClusterGuard.imageAnalyzer.debug
    imageAnalyzerConfig.logVerbosity     -> falconClusterGuard.imageAnalyzer.logVerbosity
    imageAnalyzerConfig.iarAgentService  -> falconClusterGuard.imageAnalyzer.iarAgentService
    imageAnalyzerConfig.kac              -> (no equivalent, skipped with warning)

  deployImageAnalyzer:
    true (or absent)                  -> falconClusterGuard.imageAnalyzer.enabled = true; spec.deployImageAnalyzer = false
    false                             -> falconClusterGuard.imageAnalyzer.enabled is left unset (defaults to false)

  deployContainerSensor:
    kept as is (false when absent); the container sensor stays on the FalconDeployment. A warning names
    any top-level falcon_api or falconSecret key the migration changed, since the container sensor reads them too.

  FalconDeployment spec.registry:
    -> falconClusterGuard.registry when the admission controller or image analyzer was deployed and neither
       set its own registry (it was their base registry). spec.registry is kept for the container sensor.

Usage:
  python3 scripts/migration/migrate_to_clusterguard.py node-sensor.yaml admission.yaml -o falcon-deployment.yaml
  python3 scripts/migration/migrate_to_clusterguard.py falcon-deployment.yaml -o migrated.yaml
  python3 scripts/migration/migrate_to_clusterguard.py fd.yaml node.yaml container.yaml -o migrated.yaml
  python3 scripts/migration/migrate_to_clusterguard.py fd.yaml --fcg-image-override my-registry/fcg:1.0 -o out.yaml
  python3 scripts/migration/migrate_to_clusterguard.py fd.yaml --fcg-image-pull-policy Always -o out.yaml
  python3 scripts/migration/migrate_to_clusterguard.py fd.yaml --secret-name my-creds --secret-namespace my-ns -o out.yaml
  python3 scripts/migration/migrate_to_clusterguard.py --interactive
  python3 scripts/migration/migrate_to_clusterguard.py -i
"""

from __future__ import annotations

import argparse
import copy
import glob
import os
import re
import subprocess
import sys

from ruamel.yaml import YAML
from ruamel.yaml.comments import CommentedMap, CommentedSeq
from ruamel.yaml.scalarstring import DoubleQuotedScalarString


# ---------------------------------------------------------------------------
# Core migration logic
# ---------------------------------------------------------------------------

# kind -> (FalconDeployment sub-spec key, deploy flag)
_KINDS = {
    "FalconNodeSensor":    ("falconNodeSensor",       "deployNodeSensor"),
    "FalconAdmission":     ("falconAdmission",        "deployAdmissionController"),
    "FalconContainer":     ("falconContainerSensor",  "deployContainerSensor"),
    "FalconImageAnalyzer": ("falconImageAnalyzer",    "deployImageAnalyzer"),
}

# CRD defaults of the install namespace of each legacy kind the migration removes. Each of them owns its install
# namespace, which is deleted along with it.
_LEGACY_INSTALL_NAMESPACES = {
    "falconNodeSensor":    "falcon-system",
    "falconAdmission":     "falcon-kac",
    "falconImageAnalyzer": "falcon-iar",
}

# FalconDeployment CRD defaults for deploy flags left out of a manifest.
_DEPLOY_DEFAULTS = {
    "deployNodeSensor":          True,
    "deployAdmissionController": True,
    "deployContainerSensor":     False,
    "deployImageAnalyzer":       True,
}

# Fields promoted to FalconDeployment top level.
# A tuple so that promoted fields land in the output in a stable order.
_SHARED_FIELDS = ("falcon_api", "falconSecret")

# CRD defaults that exported manifests always contain. They never replace a configured value.
_SHARED_DEFAULTS = {"falcon_api": {"cloud_region": "autodiscover"}, "falconSecret": {}}
_FALCON_DEFAULTS = {"apd": False, "trace": "none"}
# falcon keys only set at the FalconClusterGuard top level; the rest can be overridden per component.
_FALCON_TOP_LEVEL_ONLY = ("cid",)
# provisioning_token is not overridable: FalconClusterGuard reads it only from falconSecret, for every component.
_FALCON_OVERRIDES = ("apd", "aph", "app", "billing", "tags", "trace")

# The generated Secret. It is not in the install namespace, which a legacy resource owns and deletes with itself.
_SECRET_NAME = "falcon-secret"
_SECRET_NAMESPACE = "falcon-secrets"
# Inline credential field -> key FalconClusterGuard reads from falconSecret.
_API_SECRET_KEYS = {"client_id": "falcon-client-id", "client_secret": "falcon-client-secret"}
_TOKEN_SECRET_KEY = "falcon-provisioning-token"

_PULL_POLICIES = ("Always", "IfNotPresent", "Never")


def _deployed(spec: CommentedMap, flag: str) -> bool:
    """Return the deploy flag, falling back to the FalconDeployment CRD default when it is absent."""
    val = spec.get(flag)
    return _DEPLOY_DEFAULTS[flag] if val is None else bool(val)


def _parse_bool(value: str) -> bool:
    """Parse 'true'/'false'/'yes'/'no'/'1'/'0' string into bool."""
    if value.lower() in ("true", "1", "yes"):
        return True
    if value.lower() in ("false", "0", "no"):
        return False
    raise ValueError(f"Expected true/false, got: {value!r}")


def _strip_comments(obj) -> None:
    """Recursively remove all YAML comments from a ruamel.yaml document."""
    if isinstance(obj, CommentedMap):
        obj.ca.items.clear()
        obj.ca.comment = None
        obj.ca.end = None
        for v in obj.values():
            _strip_comments(v)
    elif isinstance(obj, CommentedSeq):
        obj.ca.items.clear()
        obj.ca.comment = None
        obj.ca.end = None
        for item in obj:
            _strip_comments(item)


def _copy(src: CommentedMap, src_key: str, dst: CommentedMap, dst_key: str = None, overwrite: bool = True) -> bool:
    """Copy src[src_key] to dst[dst_key]. Returns True if copied."""
    if dst_key is None:
        dst_key = src_key
    val = src.get(src_key)
    if val is None:
        return False
    if not overwrite and dst_key in dst:
        return False
    dst[dst_key] = copy.deepcopy(val)
    return True


# Registry types that map to "private" in FalconClusterGuard.
_PRIVATE_REGISTRY_TYPES = {"acr", "ecr", "gcr", "openshift"}


def _translate_registry(src_registry: CommentedMap, fcg: CommentedMap, warnings: list, source: str) -> None:
    """Translate RegistrySpec to FalconClusterGuardRegistrySpec.

    Old types: crowdstrike, acr, ecr, gcr, openshift  (+ tls, acr_name)
    New types: crowdstrike, private

    source is the path of the registry being translated (e.g. "falconAdmission.registry") and
    is used in warnings.
    """
    if "registry" in fcg:
        warnings.append(
            f"{source} was not copied because falconClusterGuard.registry is already set"
        )
        return

    dst = CommentedMap()
    old_type = str(src_registry.get("type", ""))

    if old_type == "crowdstrike":
        dst["type"] = "crowdstrike"
    elif old_type in _PRIVATE_REGISTRY_TYPES:
        dst["type"] = "private"
        warnings.append(
            f"{source}.type '{old_type}' was mapped to 'private'; "
            "FalconClusterGuard does not manage cloud-specific registries (ACR/ECR/GCR/OpenShift) — "
            "set falconClusterGuard.image (or --fcg-image-override) to a mirrored falcon-clusterguard "
            "image and falconClusterGuard.imagePullSecrets to pull from your registry"
        )
    elif old_type:
        dst["type"] = "private"
        warnings.append(
            f"{source}.type '{old_type}' is unrecognized and was mapped to 'private'"
        )

    for field in ("tls", "acr_name"):
        if src_registry.get(field):
            warnings.append(
                f"{source}.{field} has no equivalent in FalconClusterGuard and was skipped"
            )

    fcg["registry"] = dst


def _skip_image(src: CommentedMap, path: str, warnings: list) -> None:
    """Warn about a per-component image or version that FCG cannot carry over.

    FalconClusterGuard runs every component from one falcon-clusterguard image, so a falcon-sensor,
    falcon-kac or falcon-imageanalyzer image reference is not valid there.
    """
    if src.get("image"):
        warnings.append(
            f"{path}.image was skipped: FalconClusterGuard runs every component from one Cluster Guard image; "
            "set falconClusterGuard.image (or --fcg-image-override) to a mirrored falcon-clusterguard image if needed"
        )
    if src.get("version"):
        warnings.append(
            f"{path}.version was skipped: FalconClusterGuard selects one Cluster Guard image for every component; "
            "set falconClusterGuard.version if needed"
        )


def _is_unset(val) -> bool:
    """Whether a value is empty. The FalconDeployment controller's merge never copies one over a set value."""
    return val is None or val is False or val == "" or (isinstance(val, (dict, list)) and not val)


# FalconClusterGuard spec.clusterName validation pattern. FalconAdmission and FalconImageAnalyzer do not validate theirs.
_CLUSTER_NAME_PATTERN = re.compile(r"[0-9a-zA-Z][0-9a-zA-Z_-]{1,99}")


def _copy_cluster_name(val, src_path: str, fcg: CommentedMap, warnings: list) -> None:
    """Copy a component cluster name to the falconClusterGuard.clusterName shared by every component.

    A falconClusterGuard.clusterName already in the manifest wins, then the first component migrated; a different
    value from a later one is skipped with a warning.
    """
    if _is_unset(val):
        return
    # An unquoted numeric name loads as an int, which the string field rejects.
    val = str(val)
    if not _CLUSTER_NAME_PATTERN.fullmatch(val):
        warnings.append(
            f"{src_path} {val!r} is not a valid falconClusterGuard.clusterName and was skipped "
            "(it must start with a letter or digit and contain 2-100 letters, digits, '-' or '_')"
        )
        return
    existing = fcg.get("clusterName")
    if _is_unset(existing):
        fcg["clusterName"] = val
    elif str(existing) != val:
        warnings.append(
            f"{src_path} was not copied because falconClusterGuard.clusterName is already set; "
            "every Falcon Cluster Guard component uses one cluster name"
        )


def _merge_keys(src: dict, dst: CommentedMap, src_path: str, dst_path: str, warnings: list,
                override: bool = False, defaults: dict | None = None, sources: dict | None = None) -> None:
    """Merge src into dst key by key, as the FalconDeployment controller's merge does.

    Unset values and the CRD defaults in defaults never replace a set value. When both are set and differ,
    src wins if override is true; otherwise dst is kept and a warning names the key, never its value.
    sources, when given, records which path set each key so that the warning can name it.
    """
    defaults = defaults or {}

    def _blank(key, val) -> bool:
        return _is_unset(val) or (key in defaults and defaults[key] == val)

    for key, val in src.items():
        if _blank(key, val) or dst.get(key) == val:
            continue
        if override or _blank(key, dst.get(key)):
            dst[key] = copy.deepcopy(val)
            if sources is not None:
                sources[key] = f"{src_path}.{key}"
            continue
        owner = sources.get(key, f"{dst_path}.{key}") if sources is not None else f"{dst_path}.{key}"
        warnings.append(f"{src_path}.{key} was not copied because {owner} is already set")


def _merge_into(parent: CommentedMap, field: str, src: dict, src_path: str, dst_path: str, warnings: list,
                defaults: dict | None = None, sources: dict | None = None) -> None:
    """Merge src key by key into parent[field], keeping values parent[field] already sets."""
    dst = parent.get(field)
    if not isinstance(dst, CommentedMap):
        dst = CommentedMap()
    _merge_keys(src, dst, src_path, dst_path, warnings, defaults=defaults, sources=sources)
    if dst:
        parent[field] = dst


def _promote_credentials(spec: CommentedMap, deployed: dict[str, bool], warnings: list) -> None:
    """Move falcon_api and falconSecret from the component sub-specs to the FalconDeployment top level.

    The FalconDeployment controller passes its top-level falcon_api and falconSecret to FalconClusterGuard.
    A copy under falconClusterGuard would override them, including the cloud region the controller
    resolves, so the credentials are kept only at the top level.

    The controller merges a deployed component's values over the top level key by key, so those win
    here too; when two deployed components set different values, the first one wins. A component
    that was not deployed never used its credentials, so they are skipped.
    """
    components = []
    for kind, (sub_key, flag) in _KINDS.items():
        sub = spec.get(sub_key)
        if kind == "FalconContainer" or not isinstance(sub, CommentedMap):
            continue
        if deployed[flag]:
            components.append((sub_key, sub))
            continue
        for field in _SHARED_FIELDS:
            if isinstance(sub.get(field), dict) and any(
                not _is_unset(v) and _SHARED_DEFAULTS[field].get(k) != v for k, v in sub[field].items()
            ):
                warnings.append(f"{sub_key}.{field} was not copied because {kind} was not deployed ({flag} is false)")

    for field in _SHARED_FIELDS:
        defaults = _SHARED_DEFAULTS[field]
        top = spec.get(field)
        if not isinstance(top, CommentedMap):
            top = CommentedMap()
        before = copy.deepcopy(top)

        from_deployed = CommentedMap()
        sources: dict[str, str] = {}
        for sub_key, sub in components:
            if isinstance(sub.get(field), dict):
                _merge_keys(sub[field], from_deployed, f"{sub_key}.{field}", "", warnings,
                            defaults=defaults, sources=sources)
        _merge_keys(from_deployed, top, "", "", warnings, override=True, defaults=defaults)

        if top:
            spec[field] = top

        # The container sensor stays on the FalconDeployment and still merges its own values over the top level.
        if deployed["deployContainerSensor"]:
            own = (spec.get("falconContainerSensor") or {}).get(field) or {}
            changed = [k for k in top if top.get(k) != before.get(k) and _is_unset(own.get(k))]
            if changed:
                warnings.append(
                    f"FalconDeployment spec.{field} changed ({', '.join(changed)}) to match the migrated components; "
                    f"the container sensor also reads it, so set falconContainerSensor.{field} if it needs the previous values"
                )


def _pop_credentials(src, keys: dict, data: dict) -> bool:
    """Move the credential fields in keys (field -> Secret key) out of src into data. True if any was set."""
    if not isinstance(src, CommentedMap):
        return False
    found = False
    for field, secret_key in keys.items():
        val = src.pop(field, None)
        if not _is_unset(val):
            data[secret_key] = str(val)
            found = True
    return found


def _drop_empty(parent: CommentedMap, key: str) -> None:
    if isinstance(parent.get(key), CommentedMap) and not parent[key]:
        del parent[key]


def _needs_falcon_api(fcg: CommentedMap) -> bool:
    """Whether the FalconClusterGuard needs the Falcon API credentials, mirroring the CRD validation rule.

    It does unless it pulls from a private registry and the image analyzer is disabled, which defaults to disabled.
    """
    registry = fcg.get("registry")
    private = isinstance(registry, dict) and registry.get("type") == "private"
    image_analyzer = fcg.get("imageAnalyzer")
    iar_enabled = isinstance(image_analyzer, dict) and image_analyzer.get("enabled") is True
    return not private or iar_enabled


def _legacy_install_namespaces(spec: CommentedMap, deployed: dict[str, bool]) -> set[str]:
    """The install namespaces of the deployed legacy components the migration removes. Each is deleted with its CR."""
    namespaces = set()
    for kind, (sub_key, flag) in _KINDS.items():
        if kind == "FalconContainer" or not deployed[flag]:
            continue
        sub = spec.get(sub_key)
        ns = sub.get("installNamespace") if isinstance(sub, dict) else None
        namespaces.add(ns if not _is_unset(ns) else _LEGACY_INSTALL_NAMESPACES[sub_key])
    return namespaces


def _warn_falcon_secret_in_legacy_namespace(spec: CommentedMap, legacy_namespaces: set[str], warnings: list) -> None:
    """Warn when falconSecret names a Secret in a namespace that deleting a legacy CR deletes."""
    falcon_secret = spec.get("falconSecret")
    if not (isinstance(falcon_secret, dict) and falcon_secret.get("enabled") is True):
        return
    namespace = falcon_secret.get("namespace")
    if namespace not in legacy_namespaces:
        return
    warnings.append(
        f"falconSecret names the Secret {namespace}/{falcon_secret.get('secretName')}, in a namespace that deleting the "
        f"legacy resource deletes along with the Secret; copy the Secret to another namespace and set "
        f"spec.falconSecret.namespace to it before you delete the legacy resources"
    )


def _warn_inline_aidr_token(spec: CommentedMap, warnings: list) -> None:
    """Warn about an AI-DR collector token set in the container sensor, which stays on the FalconDeployment unchanged.

    The warning names the field, never the value.
    """
    aitap = ((spec.get("falconContainerSensor") or {}).get("injector") or {}).get("aitap")
    if isinstance(aitap, dict) and not _is_unset(aitap.get("aidrCollectorApiToken")):
        warnings.append(
            "falconContainerSensor.injector.aitap.aidrCollectorApiToken is set in the manifest and was left in place, "
            "since the container sensor stays on the FalconDeployment; to keep it out of the resource, create the AI-DR "
            "Secret yourself and set aitap.useExistingSecret with aitap.aidrSecretName instead"
        )


def _move_credentials_to_secret(spec: CommentedMap, fcg: CommentedMap, deployed: dict[str, bool], warnings: list,
                                secrets: list, secret_name: str, secret_namespace: str) -> None:
    """Move the credentials out of the manifest into a generated Secret and point falconSecret at it.

    FalconClusterGuard has no fields for the API client ID and secret or the provisioning token, so they are removed
    from falcon_api and falconClusterGuard.falcon. Warnings never contain the values.
    """
    data: dict[str, str] = {}

    # FalconDeployment top level, then falconClusterGuard, which the FalconDeployment controller merges over it.
    _pop_credentials(spec.get("falcon_api"), _API_SECRET_KEYS, data)
    _drop_empty(spec, "falcon_api")
    _pop_credentials(fcg.get("falcon_api"), _API_SECRET_KEYS, data)
    _drop_empty(fcg, "falcon_api")

    _pop_credentials(fcg.get("falcon"), {"provisioning_token": _TOKEN_SECRET_KEY}, data)
    _drop_empty(fcg, "falcon")
    # The per-component overrides of a manifest that already has a falconClusterGuard section.
    for component, path in (("controller", "falconClusterGuard.controller.falcon"),
                            ("nodeSensor", "falconClusterGuard.nodeSensor.falcon")):
        section = fcg.get(component)
        if isinstance(section, CommentedMap):
            override = {}
            if _pop_credentials(section.get("falcon"), {"provisioning_token": _TOKEN_SECRET_KEY}, override):
                if override[_TOKEN_SECRET_KEY] != data.get(_TOKEN_SECRET_KEY):
                    warnings.append(_TOKEN_DROPPED.format(f"{path}.provisioning_token"))
                data.setdefault(_TOKEN_SECRET_KEY, override[_TOKEN_SECRET_KEY])
            _drop_empty(section, "falcon")

    falcon_secret = spec.get("falconSecret")
    if isinstance(falcon_secret, dict) and falcon_secret.get("enabled") is True:
        if data:
            dropped = [field for field, key in {**_API_SECRET_KEYS, "provisioning_token": _TOKEN_SECRET_KEY}.items()
                       if key in data]
            warnings.append(
                f"inline {', '.join(dropped)} was removed and not copied into a new Secret because falconSecret is "
                f"already enabled; make sure the Secret {falcon_secret.get('namespace')}/{falcon_secret.get('secretName')} "
                f"has the matching keys ({', '.join(k for k in data)})"
            )
        return

    if not data:
        if _needs_falcon_api(fcg):
            warnings.append(
                "spec.falconSecret is not enabled and there were no credentials to move: FalconClusterGuard reads the "
                "Falcon API credentials only from falconSecret, and deployClusterGuard requires falconSecret.enabled "
                "unless the images come from a private mirror and the image analyzer is disabled; create a Secret "
                "with falcon-client-id and falcon-client-secret and set spec.falconSecret to it"
            )
        return

    secret = CommentedMap()
    secret["apiVersion"] = "v1"
    secret["kind"] = "Secret"
    secret["metadata"] = CommentedMap([("name", secret_name), ("namespace", secret_namespace)])
    secret["type"] = "Opaque"
    # Quoted so a numeric-looking token is not dumped as a YAML integer, which stringData rejects.
    secret["stringData"] = CommentedMap((k, DoubleQuotedScalarString(v)) for k, v in data.items())
    secrets.append(secret)

    spec["falconSecret"] = CommentedMap([("enabled", True), ("namespace", secret_namespace), ("secretName", secret_name)])

    if not all(k in data for k in _API_SECRET_KEYS.values()):
        warnings.append(
            "the generated Secret has no falcon-client-id and falcon-client-secret: add them, or FalconClusterGuard "
            "cannot reach the Falcon API (registry.type crowdstrike and the image analyzer need them)"
        )
    if deployed["deployContainerSensor"]:
        warnings.append(
            "the container sensor stays on the FalconDeployment and now reads its credentials from falconSecret "
            "too; falconSecret replaces its falcon_api.client_id, client_secret, falcon.cid and "
            "provisioning_token, so add falcon-cid to the Secret if the container sensor relies on its own CID"
        )


def migrate_node_sensor(node_sensor: CommentedMap, fcg: CommentedMap, warnings: list) -> None:
    # Top-level fields promote to FCG spec
    _copy(node_sensor, "installNamespace", fcg, overwrite=False)
    falcon = node_sensor.get("falcon")
    if isinstance(falcon, dict):
        # FalconNodeSensor's falcon also accepts cloud; FalconClusterGuard's falcon does not.
        if "cloud" in falcon:
            falcon = {k: v for k, v in falcon.items() if k != "cloud"}
            warnings.append(
                "falconNodeSensor.falcon.cloud has no equivalent in FalconClusterGuard.falcon and was skipped "
                "(set FalconDeployment spec.falcon_api.cloud_region to select the Falcon cloud)"
            )
        _merge_into(fcg, "falcon", falcon, "falconNodeSensor.falcon", "falconClusterGuard.falcon", warnings,
                    defaults=_FALCON_DEFAULTS)

    if node_sensor.get("internal"):
        warnings.append("falconNodeSensor.internal has no equivalent in FalconClusterGuard and was skipped")

    node = node_sensor.get("node")
    if not node:
        return

    ns = fcg.setdefault("nodeSensor", CommentedMap())

    _skip_image(node, "falconNodeSensor.node", warnings)

    # node.* fields that promote to FCG spec level
    _copy(node, "imagePullPolicy", fcg, overwrite=False)
    _copy(node, "imagePullSecrets", fcg, overwrite=False)

    # node.* fields that stay in nodeSensor
    for field in (
        "tolerations",
        "nodeAffinity",
        "updateStrategy",
        "terminationGracePeriod",
        "serviceAccount",
        "disableCleanup",
        "resources",
        "gke",
        "priorityClass",
    ):
        _copy(node, field, ns)

    _copy_cluster_name(node.get("clusterName"), "falconNodeSensor.node.clusterName", fcg, warnings)

    # Exported manifests always contain the bpf default, which is what FalconClusterGuard runs.
    if node.get("backend") not in (None, "", "bpf"):
        warnings.append(
            f"falconNodeSensor.node.backend {node['backend']!r} has no equivalent in FalconClusterGuard and was "
            "skipped (the sensor always uses eBPF)"
        )

    if node.get("advanced"):
        warnings.append(
            "falconNodeSensor.node.advanced has no equivalent in FalconClusterGuard and was skipped "
            "(set falconClusterGuard.version to pin a sensor version)"
        )


_TOKEN_DROPPED = (
    "{} was not migrated: FalconClusterGuard supports one provisioning token for every component, "
    "read from the falcon-provisioning-token key of falconSecret"
)


def _migrate_admission_falcon(falcon, fcg: CommentedMap, warnings: list, node_sensor_deployed: bool) -> None:
    """Migrate FalconAdmission falcon settings, keeping them apart from the node sensor's.

    A deployed node sensor reads falconClusterGuard.falcon, so the admission controller's settings that differ
    land in falconClusterGuard.controller.falcon. The CID only exists at the top level.
    """
    falcon = falcon if isinstance(falcon, dict) else {}
    if not node_sensor_deployed:
        _merge_into(fcg, "falcon", falcon, "falconAdmission.falcon", "falconClusterGuard.falcon", warnings,
                    defaults=_FALCON_DEFAULTS)
        return
    top_level_only = {k: v for k, v in falcon.items() if k in _FALCON_TOP_LEVEL_ONLY}
    _merge_into(fcg, "falcon", top_level_only, "falconAdmission.falcon", "falconClusterGuard.falcon", warnings)

    top = fcg.get("falcon") or {}
    token = falcon.get("provisioning_token")
    if not _is_unset(token) and token != top.get("provisioning_token"):
        warnings.append(_TOKEN_DROPPED.format("falconAdmission.falcon.provisioning_token"))
    overrides = CommentedMap()
    for key in _FALCON_OVERRIDES:
        # FalconAdmission and FalconClusterGuard fill in the same CRD defaults for an unset apd or trace.
        val = falcon.get(key)
        if _is_unset(val) and key in _FALCON_DEFAULTS:
            val = _FALCON_DEFAULTS[key]
        inherited = top.get(key)
        if _is_unset(inherited) and key in _FALCON_DEFAULTS:
            inherited = _FALCON_DEFAULTS[key]
        if val == inherited:
            continue
        if _is_unset(val):
            warnings.append(
                f"falconClusterGuard.falcon.{key} now also applies to the Cluster Guard Controller; "
                f"falconAdmission.falcon did not set it"
            )
            continue
        overrides[key] = copy.deepcopy(val)
    if overrides:
        fcg.setdefault("controller", CommentedMap())["falcon"] = overrides


def migrate_admission(admission: CommentedMap, fcg: CommentedMap, warnings: list,
                      node_sensor_deployed: bool = False) -> None:
    # Top-level fields that promote to FCG spec (don't overwrite if node sensor already set them)
    _copy(admission, "installNamespace", fcg, overwrite=False)
    _migrate_admission_falcon(admission.get("falcon"), fcg, warnings, node_sensor_deployed)

    _skip_image(admission, "falconAdmission", warnings)

    if admission.get("registry"):
        _translate_registry(admission["registry"], fcg, warnings, "falconAdmission.registry")

    # Both quotas limit system-cluster-critical pods in the install namespace.
    pods = (admission.get("resourcequota") or {}).get("pods")
    if pods is not None:
        try:
            fcg.setdefault("controller", CommentedMap())["resourceQuotaPods"] = int(str(pods))
        except ValueError:
            warnings.append(
                f"falconAdmission.resourcequota.pods {str(pods)!r} is not an integer and was skipped "
                "(set falconClusterGuard.controller.resourceQuotaPods manually)"
            )

    # clusterName lives on FalconAdmissionSpec directly (not in admissionConfig)
    _copy_cluster_name(admission.get("clusterName"), "falconAdmission.clusterName", fcg, warnings)

    ac_src = admission.get("admissionConfig")
    if not ac_src:
        return

    ac_dst = fcg.setdefault("controller", CommentedMap())


    # These admissionConfig fields promote to FCG top-level (they don't exist on
    # FalconClusterGuardAdmissionSpec, only on FalconClusterGuardSpec).
    for field in (
        "imagePullPolicy",
        "imagePullSecrets",
    ):
        _copy(ac_src, field, fcg, overwrite=False)

    # These admissionConfig fields stay in admissionConfig.
    for field in (
        "serviceAccount",
        "tls",
        "failurePolicy",
        "disabledNamespaces",
        "watcherEnabled",
        "snapshotsEnabled",
        "snapshotsInterval",
        "admissionControlEnabled",
        "configMapWatcherEnabled",
        "replicas",
        "nodeAffinity",
        "tolerations",
        "updateStrategy",
        "resources",
        "resourcesClient",
        "resourcesClientNoWebhook",
        "resourcesWatcher",
    ):
        _copy(ac_src, field, ac_dst)

    # FalconAdmission accepts a string port; FalconClusterGuard takes an integer of at least 1024.
    container_port = ac_src.get("containerPort")
    if container_port is not None:
        try:
            port = int(str(container_port))
        except ValueError:
            port = None
        if port is None or port < 1024:
            warnings.append(
                f"falconAdmission.admissionConfig.containerPort {str(container_port)!r} is not an integer of at "
                "least 1024 and was skipped (the default 4443 is used)"
            )
        else:
            ac_dst["containerPort"] = port

    service_port = ac_src.get("servicePort")
    if service_port is not None and str(service_port) != "443":
        warnings.append(
            f"falconAdmission.admissionConfig.servicePort {str(service_port)!r} has no equivalent in "
            "FalconClusterGuard and was skipped (the Cluster Guard Controller Service always listens on 443)"
        )

    # FalconAdmission turns off every watcher feature when the watcher container is not deployed.
    # FalconClusterGuard always deploys the container, so turn the features off explicitly instead.
    if ac_src.get("deployWatcher") is False:
        for field in ("watcherEnabled", "snapshotsEnabled", "configMapWatcherEnabled"):
            ac_dst[field] = False
        warnings.append(
            "falconAdmission.admissionConfig.deployWatcher: false has no equivalent in FalconClusterGuard; "
            "the Cluster Guard Controller always runs the watcher container, so controller.watcherEnabled, "
            "snapshotsEnabled and configMapWatcherEnabled were set to false instead"
        )


def migrate_image_analyzer(image_analyzer: CommentedMap, fcg: CommentedMap, warnings: list) -> None:
    # Top-level fields that promote to FCG spec (don't overwrite earlier CRDs)
    _copy(image_analyzer, "installNamespace", fcg, overwrite=False)

    _skip_image(image_analyzer, "falconImageAnalyzer", warnings)

    if image_analyzer.get("registry"):
        _translate_registry(image_analyzer["registry"], fcg, warnings, "falconImageAnalyzer.registry")

    ia_dst = fcg.setdefault("imageAnalyzer", CommentedMap())

    for field in ("nodeAffinity", "tolerations"):
        _copy(image_analyzer, field, ia_dst)

    iac_src = image_analyzer.get("imageAnalyzerConfig")
    if not iac_src:
        return

    # These imageAnalyzerConfig fields promote to FCG top-level
    for field in ("imagePullPolicy", "imagePullSecrets"):
        _copy(iac_src, field, fcg, overwrite=False)

    # These stay in imageAnalyzer
    for field in (
        "serviceAccount",
        "resources",
        "azureConfigPath",
        "priorityClass",
        "updateStrategy",
        "sizeLimit",
        "mountPath",
        "exclusions",
        "registryConfig",
        "debug",
        "logVerbosity",
        "iarAgentService",
    ):
        _copy(iac_src, field, ia_dst)

    _copy_cluster_name(iac_src.get("clusterName"), "falconImageAnalyzer.imageAnalyzerConfig.clusterName", fcg, warnings)

    if iac_src.get("kac"):
        warnings.append(
            "falconImageAnalyzer.imageAnalyzerConfig.kac has no equivalent in FalconClusterGuard "
            "and was skipped (FalconClusterGuard connects the image analyzer to the Cluster Guard Controller)"
        )


def load_files(file_paths: list[str], warnings: list[str]) -> tuple[CommentedMap | None, dict[str, CommentedMap]]:
    _yaml = YAML()
    _yaml.preserve_quotes = True
    _yaml.width = 4096

    fd_doc: CommentedMap | None = None
    fd_path: str | None = None
    crs: dict[str, CommentedMap] = {}
    seen_crs: dict[str, str] = {}  # kind -> file path

    for path in file_paths:
        if not os.path.exists(path):
            print(f"error: file not found: {path!r}", file=sys.stderr)
            sys.exit(1)
        with open(path) as f:
            doc = _yaml.load(f)
        if not isinstance(doc, CommentedMap):
            warnings.append(f"{path}: not a YAML mapping, skipped")
            continue

        kind = doc.get("kind", "")

        if kind == "FalconDeployment":
            if fd_doc is not None:
                print(f"error: duplicate FalconDeployment in {path!r} and {fd_path!r}", file=sys.stderr)
                sys.exit(1)
            fd_doc = doc
            fd_path = path
            continue

        if kind not in _KINDS:
            warnings.append(f"{path}: unrecognized kind {kind!r}, skipped")
            continue

        if kind in seen_crs:
            print(f"error: duplicate kind {kind!r} in {path!r} and {seen_crs[kind]!r}", file=sys.stderr)
            sys.exit(1)
        seen_crs[kind] = path
        spec = doc.get("spec")
        crs[kind] = spec if isinstance(spec, CommentedMap) else CommentedMap()

    if fd_doc is None and not crs:
        print("error: no recognized kinds found in input files", file=sys.stderr)
        sys.exit(1)

    return fd_doc, crs


def _promote_shared(src: CommentedMap, fd_spec: CommentedMap, kind: str,
                    sources: dict[str, dict[str, str]], warnings: list[str]) -> None:
    """Merge shared fields from a CRD spec into the FD spec top level key by key.

    Keys the FalconDeployment or an earlier CRD already sets are kept.
    """
    for field in _SHARED_FIELDS:
        val = src.get(field)
        if isinstance(val, dict):
            _merge_into(fd_spec, field, val, f"{kind}.{field}", f"FalconDeployment spec.{field}", warnings,
                        defaults=_SHARED_DEFAULTS[field], sources=sources.setdefault(field, {}))


def _assemble_component(kind: str, cr_spec: CommentedMap, fd_spec: CommentedMap,
                        sources: dict[str, dict[str, str]], warnings: list[str]) -> None:
    """Merge a single standalone CRD into the FalconDeployment spec."""
    sub_key, deploy_flag = _KINDS[kind]
    _promote_shared(cr_spec, fd_spec, kind, sources, warnings)
    sub = fd_spec.setdefault(sub_key, CommentedMap())
    for key, val in cr_spec.items():
        if key not in _SHARED_FIELDS:
            sub[key] = copy.deepcopy(val)
    fd_spec[deploy_flag] = True


def assemble(fd_doc: CommentedMap | None, crs: dict[str, CommentedMap],
             name: str, warnings: list[str], secrets: list | None = None,
             secret_name: str = _SECRET_NAME, secret_namespace: str = _SECRET_NAMESPACE) -> CommentedMap:
    """Combine FD (if any) with standalone CRDs, applying precedence. Returns FD document.

    The Secret manifest for the credentials is appended to secrets, see migrate().
    """
    fd_given = fd_doc is not None
    if fd_doc is None:
        fd_doc = CommentedMap()
        fd_doc["apiVersion"] = "falcon.crowdstrike.com/v1alpha1"
        fd_doc["kind"] = "FalconDeployment"
        fd_doc["metadata"] = CommentedMap([("name", name)])
        fd_doc["spec"] = CommentedMap()

    spec = fd_doc.get("spec")
    if not isinstance(spec, CommentedMap):
        spec = CommentedMap()
        fd_doc["spec"] = spec

    sources: dict[str, dict[str, str]] = {}

    # Without a FalconDeployment, only the standalone CRs run.
    if not fd_given:
        for _, deploy_flag in _KINDS.values():
            spec[deploy_flag] = False

    # Merge standalone CRDs where the FalconDeployment does not already deploy the component
    for kind in _KINDS:
        if kind not in crs:
            continue
        _, deploy_flag = _KINDS[kind]
        if _deployed(spec, deploy_flag):
            warnings.append(
                f"{kind} manifest was ignored because {deploy_flag} is already true "
                f"in the FalconDeployment"
            )
            continue
        _assemble_component(kind, crs[kind], spec, sources, warnings)

    # Write out the deploy flags the FalconDeployment left to the CRD defaults.
    for _, deploy_flag in _KINDS.values():
        spec[deploy_flag] = _deployed(spec, deploy_flag)

    # Run FCG migration
    migrate(fd_doc, warnings, secrets, secret_name, secret_namespace)

    return fd_doc


def apply_overrides(fd_doc: CommentedMap, fcg_image_override: str | None,
                    fcg_image_pull_policy: str | None,
                    admission_control: bool | None = None,
                    image_analyzer: bool | None = None) -> None:
    """Apply CLI overrides to falconClusterGuard. Called AFTER assemble() and migrate()."""
    spec = fd_doc.get("spec")
    if not isinstance(spec, CommentedMap):
        return
    fcg = spec.get("falconClusterGuard")
    if fcg is None:
        return

    if fcg_image_override is not None:
        fcg["image"] = fcg_image_override
        registry = fcg.get("registry")
        if not isinstance(registry, CommentedMap):
            registry = CommentedMap()
            fcg["registry"] = registry
        registry["type"] = "private"

    if fcg_image_pull_policy is not None:
        fcg["imagePullPolicy"] = fcg_image_pull_policy

    if admission_control is not None:
        ac = fcg.setdefault("controller", CommentedMap())
        ac["admissionControlEnabled"] = admission_control

    if image_analyzer is not None:
        ia = fcg.setdefault("imageAnalyzer", CommentedMap())
        ia["enabled"] = image_analyzer


def _group_deploy_flags(spec: CommentedMap) -> None:
    """Reposition deployClusterGuard to sit right after the other deploy* fields."""
    _siblings = frozenset({
        "deployNodeSensor", "deployAdmissionController",
        "deployContainerSensor", "deployImageAnalyzer",
    })
    if "deployClusterGuard" in spec:
        del spec["deployClusterGuard"]
    keys = list(spec.keys())
    last_sibling = max((i for i, k in enumerate(keys) if k in _siblings), default=-1)
    insert_at = last_sibling + 1 if last_sibling >= 0 else len(keys)
    spec.insert(insert_at, "deployClusterGuard", True)


# metadata fields the API server or kubectl set on an exported object. They describe the object they were read from,
# and last-applied-configuration repeats its spec, inline credentials included.
_SERVER_METADATA = ("resourceVersion", "uid", "generation", "creationTimestamp", "managedFields", "selfLink",
                    "deletionTimestamp", "deletionGracePeriodSeconds")
_LAST_APPLIED = "kubectl.kubernetes.io/last-applied-configuration"


def _drop_exported_state(doc: CommentedMap) -> None:
    """Remove what an exported manifest holds that is not part of the desired object: status, the metadata the API
    server sets, and the last-applied-configuration annotation, which would carry the removed credentials."""
    doc.pop("status", None)
    metadata = doc.get("metadata")
    if not isinstance(metadata, dict):
        return
    for field in _SERVER_METADATA:
        metadata.pop(field, None)
    annotations = metadata.get("annotations")
    if isinstance(annotations, dict):
        annotations.pop(_LAST_APPLIED, None)
        if not annotations:
            del metadata["annotations"]


def migrate(doc: CommentedMap, warnings: list, secrets: list | None = None,
            secret_name: str = _SECRET_NAME, secret_namespace: str = _SECRET_NAMESPACE) -> None:
    """Migrate a FalconDeployment document in place.

    The Secret manifest generated for inline credentials is appended to secrets. Without one, the credentials
    are still removed from the document, so a warning says they are gone.
    """
    kind = doc.get("kind", "")
    if kind != "FalconDeployment":
        warnings.append(f"expected kind FalconDeployment, got {kind!r} — skipping document")
        return
    _drop_exported_state(doc)

    spec = doc.get("spec")
    if not isinstance(spec, CommentedMap):
        spec = CommentedMap()
        doc["spec"] = spec

    deployed = {flag: _deployed(spec, flag) for _, flag in _KINDS.values()}
    legacy_namespaces = _legacy_install_namespaces(spec, deployed)
    node_sensor_enabled = deployed["deployNodeSensor"]
    admission_enabled = deployed["deployAdmissionController"]
    image_analyzer_enabled = deployed["deployImageAnalyzer"]

    spec["deployNodeSensor"] = False
    spec["deployAdmissionController"] = False
    spec["deployImageAnalyzer"] = False
    spec["deployContainerSensor"] = deployed["deployContainerSensor"]

    fcg = spec.setdefault("falconClusterGuard", CommentedMap())

    # Credentials stay at the FalconDeployment top level; the controller passes them to FalconClusterGuard.
    _promote_credentials(spec, deployed, warnings)

    # Skip undeployed sub-specs: the controller ignores them and the CRD fills them with defaults.
    # _promote_credentials already warns about their credentials.
    for kind, (sub_key, flag) in _KINDS.items():
        sub = spec.get(sub_key)
        if kind == "FalconContainer" or deployed[flag] or not isinstance(sub, dict):
            continue
        if any(k not in _SHARED_FIELDS for k in sub):
            warnings.append(f"{sub_key} was not migrated because {flag} is false")
        del spec[sub_key]

    node_sensor = spec.get("falconNodeSensor")
    if node_sensor:
        migrate_node_sensor(node_sensor, fcg, warnings)

    # Deleting the FalconNodeSensor runs node cleanup, which removes the agent ID the FalconClusterGuard node sensor
    # would otherwise reuse. The operator sets this on the FalconNodeSensor before deleting it.
    spec["falconNodeSensor"] = CommentedMap({"node": CommentedMap({"disableCleanup": True})})

    if not node_sensor_enabled:
        ns = fcg.setdefault("nodeSensor", CommentedMap())
        ns["enabled"] = False

    admission = spec.get("falconAdmission")
    if admission:
        migrate_admission(admission, fcg, warnings, node_sensor_deployed=node_sensor_enabled)
        del spec["falconAdmission"]

    # FalconAdmission enables admission control by default; FalconClusterGuard does not.
    if admission_enabled:
        ac = fcg.setdefault("controller", CommentedMap())
        ac.setdefault("admissionControlEnabled", True)

    image_analyzer = spec.get("falconImageAnalyzer")
    if image_analyzer:
        migrate_image_analyzer(image_analyzer, fcg, warnings)
        del spec["falconImageAnalyzer"]

    if image_analyzer_enabled:
        ia = fcg.setdefault("imageAnalyzer", CommentedMap())
        ia["enabled"] = True

    # The FalconDeployment registry is the base registry for the admission controller and image analyzer;
    # their own registry overrides it. The node sensor never used it, so a node-only FalconDeployment keeps
    # FalconClusterGuard on its default registry. spec.registry itself stays for the container sensor.
    if spec.get("registry") and "registry" not in fcg and (admission_enabled or image_analyzer_enabled):
        _translate_registry(spec["registry"], fcg, warnings, "FalconDeployment spec.registry")

    if secrets is None:
        secrets = []
        has_credentials = any(
            isinstance(src, dict) and any(not _is_unset(src.get(f)) for f in (*_API_SECRET_KEYS, "provisioning_token"))
            for src in (spec.get("falcon_api"), fcg.get("falcon_api"), fcg.get("falcon"))
        )
        if has_credentials:
            warnings.append("inline credentials were removed from the manifest and no Secret was generated")
    _move_credentials_to_secret(spec, fcg, deployed, warnings, secrets, secret_name, secret_namespace)
    _warn_falcon_secret_in_legacy_namespace(spec, legacy_namespaces, warnings)
    _warn_inline_aidr_token(spec, warnings)

    _group_deploy_flags(spec)


# ---------------------------------------------------------------------------
# Interactive wizard — style matches migrate.py (Helm version)
# ---------------------------------------------------------------------------

def _prompt(question: str, default: str = "") -> str:
    """Print a question and return stripped input. Returns default on empty."""
    suffix = f" [{default}]" if default else ""
    try:
        answer = input(f"\n{question}{suffix}: ").strip()
    except (EOFError, KeyboardInterrupt):
        print("\nAborted.", file=sys.stderr)
        sys.exit(1)
    return answer if answer else default


def _choose(question: str, choices: list[tuple[str, str]]) -> tuple[str, str]:
    """Present a numbered menu and return the chosen (label, value) tuple."""
    print(f"\n{question}")
    for i, (label, _) in enumerate(choices, 1):
        print(f"  {i}) {label}")
    while True:
        try:
            raw = input("Enter number: ").strip()
        except (EOFError, KeyboardInterrupt):
            print("\nAborted.", file=sys.stderr)
            sys.exit(1)
        if raw.isdigit() and 1 <= int(raw) <= len(choices):
            return choices[int(raw) - 1]
        print(f"  Please enter a number between 1 and {len(choices)}.")


def _discover_yaml_files() -> list[str]:
    return sorted(glob.glob("*.yaml") + glob.glob("*.yml"))


def _peek_kind(path: str) -> str:
    try:
        _yaml = YAML()
        with open(path) as f:
            doc = _yaml.load(f)
        if isinstance(doc, CommentedMap):
            return str(doc.get("kind", ""))
    except Exception:
        pass
    return ""


def _resolve_file_tokens(tokens: list[str], discovered: list[str]) -> list[str]:
    paths: list[str] = []
    for token in tokens:
        if token.isdigit():
            idx = int(token) - 1
            if 0 <= idx < len(discovered):
                paths.append(discovered[idx])
            else:
                print(f"  warning: index {token} out of range, skipped")
        else:
            paths.append(token)
    return paths


def _peek_ac_iar_defaults(file_paths: list[str]) -> tuple[bool, bool, str, bool]:
    """Peek at input files to derive defaults for the wizard prompts.

    Returns (ac_default, iar_default, name_default, name_from_fd).
    Mirrors the Helm migrate.py approach of reading the current state from the source
    values before asking the user to confirm or change it.
    """
    _yaml = YAML()
    # FalconAdmission enables admission control by default and FalconClusterGuard does not, so
    # default to on only when an admission controller is deployed today.
    ac_default = False
    iar_default = False
    name_default = "falcon"
    name_from_fd = False

    for path in file_paths:
        try:
            with open(path) as f:
                doc = _yaml.load(f)
            if not isinstance(doc, CommentedMap):
                continue
            kind = doc.get("kind", "")
            spec = doc.get("spec") or CommentedMap()

            if kind == "FalconDeployment":
                # Inherit metadata.name as the default name
                fd_name = (doc.get("metadata") or {}).get("name", "")
                if fd_name:
                    name_default = fd_name
                    name_from_fd = True
                iar_default = _deployed(spec, "deployImageAnalyzer")
                # Already-migrated FCG config
                fcg_ac = ((spec.get("falconClusterGuard") or {})
                          .get("controller") or {}).get("admissionControlEnabled")
                if fcg_ac is not None:
                    ac_default = bool(fcg_ac)
                elif _deployed(spec, "deployAdmissionController"):
                    # Pre-migration: read from falconAdmission sub-spec
                    fa_ac = ((spec.get("falconAdmission") or {})
                             .get("admissionConfig") or {}).get("admissionControlEnabled")
                    ac_default = True if fa_ac is None else bool(fa_ac)

            elif kind == "FalconAdmission":
                fa_ac = (spec.get("admissionConfig") or {}).get("admissionControlEnabled")
                ac_default = True if fa_ac is None else bool(fa_ac)

            elif kind == "FalconImageAnalyzer":
                iar_default = True

        except Exception:
            pass

    return ac_default, iar_default, name_default, name_from_fd


def _peek_components(file_paths: list[str]) -> dict[str, bool]:
    """Return enabled state of each Falcon component from the input files."""
    _yaml = YAML()
    states: dict[str, bool] = {
        "FalconNodeSensor":    False,
        "FalconAdmission":     False,
        "FalconContainerSensor": False,
        "FalconImageAnalyzer": False,
    }

    for path in file_paths:
        try:
            with open(path) as f:
                doc = _yaml.load(f)
            if not isinstance(doc, CommentedMap):
                continue
            kind = doc.get("kind", "")
            spec = doc.get("spec") or CommentedMap()

            if kind == "FalconDeployment":
                states["FalconNodeSensor"]     = _deployed(spec, "deployNodeSensor")
                states["FalconAdmission"]      = _deployed(spec, "deployAdmissionController")
                states["FalconContainerSensor"]= _deployed(spec, "deployContainerSensor")
                states["FalconImageAnalyzer"]  = _deployed(spec, "deployImageAnalyzer")
            elif kind == "FalconNodeSensor":
                states["FalconNodeSensor"] = True
            elif kind == "FalconAdmission":
                states["FalconAdmission"] = True
            elif kind == "FalconContainer":
                states["FalconContainerSensor"] = True
            elif kind == "FalconImageAnalyzer":
                states["FalconImageAnalyzer"] = True
        except Exception:
            pass

    return states


def print_migration_preview(fd_doc: CommentedMap, output_path: str, confirm: bool) -> None:
    """Print a summary of the migrated manifest; when confirm is true, ask before it is written."""
    sep = "─" * 60
    print(f"\n{sep}")
    print("  Migration preview")
    print(sep)

    spec = fd_doc.get("spec") or CommentedMap()
    name = (fd_doc.get("metadata") or {}).get("name", "")

    print(f"\n  Output:  {output_path}  (name: {name})")

    print("\n  Components:")
    flags = [
        ("deployClusterGuard",        "FalconClusterGuard"),
        ("deployNodeSensor",          "FalconNodeSensor"),
        ("deployAdmissionController", "FalconAdmissionController"),
        ("deployContainerSensor",     "FalconContainerSensor"),
        ("deployImageAnalyzer",       "FalconImageAnalyzer"),
    ]
    for flag, label in flags:
        enabled = bool(spec.get(flag))
        mark = "✓" if enabled else "✗"
        state = "enabled" if enabled else "disabled"
        note = "  (replaced by FalconClusterGuard)" if flag in ("deployAdmissionController", "deployNodeSensor", "deployImageAnalyzer") and not enabled else ""
        print(f"    {mark}  {label:<30}  {state}{note}")

    fcg = spec.get("falconClusterGuard") or CommentedMap()
    if fcg:
        print("\n  falconClusterGuard fields to be written:")
        for key in fcg:
            print(f"    •  {key}")

        ac = fcg.get("controller") or CommentedMap()
        ac_enabled = ac.get("admissionControlEnabled")
        if ac_enabled is not None:
            mark = "✓" if ac_enabled else "✗"
            print(f"\n  {mark}  falconClusterGuard.controller.admissionControlEnabled = {str(bool(ac_enabled)).lower()}")

    print(f"\n{sep}")

    if not confirm:
        return

    try:
        answer = input("\n  Proceed? [Y/n]: ").strip().lower()
    except (EOFError, KeyboardInterrupt):
        print("\nAborted.", file=sys.stderr)
        sys.exit(1)
    if answer and answer not in ("y", "yes"):
        print("Aborted.", file=sys.stderr)
        sys.exit(0)
    print()


def _default_secret_path(output_path: str) -> str:
    root, ext = os.path.splitext(output_path)
    return f"{root}-secret{ext or '.yaml'}"


def _write_secret_manifest(secrets: list, path: str, _yaml: YAML) -> None:
    """Write the generated Secret manifests, readable by the owner only, since they hold credentials."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    # O_CREAT keeps the mode of a file that already exists.
    os.chmod(path, 0o600)
    with os.fdopen(fd, "w") as f:
        for i, secret in enumerate(secrets):
            if i:
                f.write("---\n")
            _yaml.dump(secret, f)


def print_secret_notice(secret_path: str, secrets: list) -> None:
    """Tell the user where the Secret manifest is. Names the keys only, never the values."""
    sep = "─" * 60
    secret = secrets[0]
    name, namespace = secret["metadata"]["name"], secret["metadata"]["namespace"]
    print(f"\n{sep}")
    print("  Credentials moved to a Secret")
    print(sep)
    print(f"""
  FalconClusterGuard reads its credentials only from falconSecret. The inline values were
  removed from the migrated manifest and written to:

    {secret_path}   (Secret {namespace}/{name}, keys: {", ".join(secret["stringData"])})

  WARNING: this file contains credentials in clear text. Store and apply it securely, do not
  commit it to source control, and delete it once it is applied. Create the namespace first if
  it does not exist, and apply the Secret before the migrated manifest:

    kubectl create namespace {namespace}
    kubectl apply -f {secret_path}""")
    print(sep)


def print_next_steps(output_path: str, input_files: list[str], secret_path: str | None = None) -> None:
    sep = "─" * 60
    print(f"\n{sep}")
    print("  Next steps")
    print(sep)
    secret_step = (
        f"\n   The migration moved your credentials into {secret_path}. Apply it first, as described above,\n"
        "   and keep it out of source control.\n"
        if secret_path else ""
    )
    print(f"""
1) Review the migrated manifest:

   diff {input_files[0]} {output_path}
{secret_step}
2) Deploy the new operator (if not already done):

   kubectl apply -f https://github.com/crowdstrike/falcon-operator/releases/latest/download/falcon-operator.yaml
   kubectl -n falcon-operator rollout status deploy/falcon-operator-controller-manager --timeout=120s

3) Apply the migrated FalconDeployment:

   kubectl apply -f {output_path}

   The operator deletes the FalconNodeSensor without running node cleanup, since the
   migrated manifest sets falconNodeSensor.node.disableCleanup, so the FalconClusterGuard
   node sensor reuses the existing agent IDs. FalconClusterGuard waits until the
   FalconNodeSensor and the namespace it owns are gone; until then its Success condition
   names what it is waiting for:

   kubectl get falconclusterguard -o jsonpath='{{.items[*].status.conditions[?(@.type=="Success")].message}}'

4) Verify FalconClusterGuard is running:

   kubectl get falconclusterguard
   kubectl get falconclusterguard -o yaml
""")
    print(sep)


def run_wizard(
    cli_admission_control: bool | None = None,
    cli_image_analyzer: bool | None = None,
) -> tuple[list[str], str, str, str | None, str | None, bool | None, bool | None]:
    """
    Interactive migration wizard. Style matches the Helm migrate.py wizard.

    Returns (file_paths, output_path, name, fcg_image_override, fcg_image_pull_policy,
             admission_control, image_analyzer).
    """
    print("=" * 60)
    print("  FalconDeployment → FalconClusterGuard  Migration Wizard")
    print("=" * 60)

    # ------------------------------------------------------------------
    # Step 1: Migration path
    # ------------------------------------------------------------------
    print("\n── Step 1: Migration path ──")

    path_label, path_key = _choose(
        "Which migration path?",
        [
            ("Path A — migrate an existing FalconDeployment", "A"),
            ("Path B — assemble individual CRs (FalconNodeSensor, FalconAdmission, etc.)", "B"),
        ],
    )
    print(f"  ✓ {path_label}")

    # ------------------------------------------------------------------
    # Step 2: Input files
    # ------------------------------------------------------------------
    print("\n── Step 2: Input files ──")

    discovered = _discover_yaml_files()
    recognized = {"FalconDeployment"} | set(_KINDS.keys())

    if discovered:
        print("\n  YAML files found in the current directory:")
        for i, f in enumerate(discovered, 1):
            kind = _peek_kind(f)
            kind_tag = f"  ({kind})" if kind else ""
            marker = " *" if kind in recognized else ""
            print(f"    {i:2}. {f}{kind_tag}{marker}")
        print("         (* recognized Falcon CRD)")

    if path_key == "A":
        raw = _prompt(
            "FalconDeployment file (number or path)",
            default=next((f for f in discovered if _peek_kind(f) == "FalconDeployment"), ""),
        )
    else:
        raw = _prompt("Input files — numbers or paths, space-separated")

    file_paths = _resolve_file_tokens(raw.split(), discovered) if raw.strip() else []
    if not file_paths:
        print("  ERROR: no input files specified", file=sys.stderr)
        sys.exit(1)
    print(f"  ✓ Using: {', '.join(file_paths)}")

    _comp_states = _peek_components(file_paths)
    # Apply CLI overrides to the display
    if cli_admission_control is not None:
        _comp_states["FalconAdmission"] = cli_admission_control
    if cli_image_analyzer is not None:
        _comp_states["FalconImageAnalyzer"] = cli_image_analyzer

    _FCG_DEST = {
        "FalconNodeSensor":     "migrates to falconClusterGuard.nodeSensor",
        "FalconAdmission":      "migrates to falconClusterGuard.controller",
        "FalconContainerSensor":"preserved in falconContainerSensor",
        "FalconImageAnalyzer":  "migrates to falconClusterGuard.imageAnalyzer",
    }
    print()
    for comp, enabled in _comp_states.items():
        mark = "✓" if enabled else "✗"
        note = f"  →  {_FCG_DEST[comp]}" if enabled else ""
        override_note = ""
        if comp == "FalconAdmission" and cli_admission_control is not None:
            override_note = f"  (--admission-control {str(cli_admission_control).lower()})"
        if comp == "FalconImageAnalyzer" and cli_image_analyzer is not None:
            override_note = f"  (--image-analyzer {str(cli_image_analyzer).lower()})"
        print(f"    {mark}  {comp:<26}{note}{override_note}")

    # Derive defaults for Steps 3, 5 & 6 from the input files (mirrors Helm migrate.py behaviour)
    _ac_default, _iar_default, _name_default, _name_from_fd = _peek_ac_iar_defaults(file_paths)

    # ------------------------------------------------------------------
    # Step 3: Output
    # ------------------------------------------------------------------
    print("\n── Step 3: Output ──")

    output_path = _prompt("Output file path", default="falcon-deployment.yaml")
    name_question = (
        "FalconDeployment metadata.name (inherited from existing FalconDeployment)"
        if _name_from_fd else
        "FalconDeployment metadata.name"
    )
    name = _prompt(name_question, default=_name_default)
    print(f"  ✓ Output: {output_path}  (name: {name})")

    # ------------------------------------------------------------------
    # Step 4: FCG image
    # ------------------------------------------------------------------
    print("\n── Step 4: FCG image ──")

    img_label, img_key = _choose(
        "Image source for falconClusterGuard:",
        [
            ("CrowdStrike registry (no override needed)", "crowdstrike"),
            ("Override image — local or air-gapped environment", "override"),
        ],
    )

    fcg_image_override: str | None = None
    fcg_image_pull_policy: str | None = None

    if img_key == "override":
        fcg_image_override = _prompt("  Full image reference (e.g. my-registry/fcg:1.0)")
        if not fcg_image_override:
            print("  Empty value — no image override will be applied.")
            fcg_image_override = None
        else:
            _, policy_val = _choose(
                "  Image pull policy:",
                [(p, p) for p in _PULL_POLICIES],
            )
            fcg_image_pull_policy = policy_val
            print(f"  ✓ Image: {fcg_image_override}  pull policy: {fcg_image_pull_policy}")
    else:
        print(f"  ✓ {img_label}")

    # ------------------------------------------------------------------
    # Step 5: Admission control
    # ------------------------------------------------------------------
    print("\n── Step 5: Admission control ──")

    if cli_admission_control is not None:
        admission_control: bool | None = cli_admission_control
        print(f"  ✓ admissionControlEnabled = {str(admission_control).lower()} (from --admission-control flag)")
    else:
        ac_prompt_default = "true" if _ac_default else "false"
        print(f"  Current: admissionControlEnabled = {ac_prompt_default}")
        ac_raw = _prompt("Enable Cluster Guard Controller admission control? (true/false)", default=ac_prompt_default)
        try:
            admission_control = _parse_bool(ac_raw)
        except ValueError:
            print(f"  Invalid value '{ac_raw}' — keeping current ({ac_prompt_default})", file=sys.stderr)
            admission_control = _ac_default
        print(f"  ✓ admissionControlEnabled = {str(admission_control).lower()}")

    # ------------------------------------------------------------------
    # Step 6: Image Analyzer
    # ------------------------------------------------------------------
    print("\n── Step 6: Image Analyzer ──")

    if cli_image_analyzer is not None:
        image_analyzer: bool | None = cli_image_analyzer
        print(f"  ✓ imageAnalyzer.enabled = {str(image_analyzer).lower()} (from --image-analyzer flag)")
    else:
        iar_prompt_default = "true" if _iar_default else "false"
        print(f"  Current: imageAnalyzer.enabled = {iar_prompt_default}")
        iar_raw = _prompt("Enable the image analyzer in FalconClusterGuard? (true/false)", default=iar_prompt_default)
        try:
            image_analyzer = _parse_bool(iar_raw)
        except ValueError:
            print(f"  Invalid value '{iar_raw}' — keeping current ({iar_prompt_default})", file=sys.stderr)
            image_analyzer = _iar_default
        print(f"  ✓ imageAnalyzer.enabled = {str(image_analyzer).lower()}")

    print("\n" + "=" * 60)
    return file_paths, output_path, name, fcg_image_override, fcg_image_pull_policy, admission_control, image_analyzer


_CLUSTER_RESOURCES = [
    ("FalconDeployment",    "falcondeployments"),
    ("FalconAdmission",     "falconadmissions"),
    ("FalconNodeSensor",    "falconnodesensors"),
    ("FalconContainer",     "falconcontainers"),
    ("FalconImageAnalyzer", "falconimageanalyzers"),
]

# These must be removed before the new FalconDeployment manifest can be applied.
_MUST_UNINSTALL = {"falconadmissions", "falconnodesensors", "falconimageanalyzers"}


def show_cluster_resources() -> None:
    """Print existing Falcon CRs found in the cluster (all namespaces)."""
    sep = "─" * 60
    print(f"\n{sep}")
    print("  Existing Falcon resources in the cluster")
    print(sep)

    try:
        subprocess.run(["kubectl", "version", "--client"], capture_output=True, check=True)
    except (FileNotFoundError, subprocess.CalledProcessError):
        print("  (kubectl not found or not configured — skipping cluster query)")
        print(sep)
        return

    found_any = False
    must_remove: list[str] = []

    for kind, plural in _CLUSTER_RESOURCES:
        result = subprocess.run(
            ["kubectl", "get", plural, "-A", "--no-headers", "--ignore-not-found"],
            capture_output=True, text=True,
        )
        lines = [ln for ln in result.stdout.splitlines() if ln.strip()]
        if lines:
            found_any = True
            print(f"\n  {kind}:")
            for line in lines:
                print(f"    {line}")
            if plural in _MUST_UNINSTALL:
                must_remove.append(kind)

    if not found_any:
        print("\n  (no existing Falcon resources found)")

    if must_remove:
        print(f"\n  ⚠  The following resources must be uninstalled before applying")
        print(f"     the migrated FalconDeployment manifest:")
        for kind in must_remove:
            print(f"       • {kind}")
        print(f"\n     Delete each CR and wait for the operator to clean up, e.g.:")
        for kind in must_remove:
            print(f"       kubectl delete {kind.lower()}s --all -A")
        print(f"\n     Then verify they are gone before proceeding:")
        for kind in must_remove:
            print(f"       kubectl get {kind.lower()}s -A")

    print(f"\n{sep}\n")


# ---------------------------------------------------------------------------
# Entry point
# ---------------------------------------------------------------------------

def main() -> None:
    parser = argparse.ArgumentParser(
        description=(
            "Migrate Falcon CRD manifests to FalconClusterGuard. "
            "Accepts any mix of FalconDeployment and individual CRs "
            "(FalconNodeSensor, FalconAdmission, FalconContainer, FalconImageAnalyzer). "
            "Run without arguments (or with -i/--interactive) for guided interactive mode."
        )
    )
    parser.add_argument(
        "files", nargs="*",
        help="YAML files containing Falcon CRDs (any mix of kinds)",
    )
    parser.add_argument(
        "-i", "--interactive", action="store_true",
        help="Run the interactive migration wizard (default when no files are given)",
    )
    parser.add_argument("--output", "-o", help="Output file path (default: falcon-deployment.yaml)")
    parser.add_argument("--name", default="falcon",
                        help="metadata.name for the FalconDeployment (default: falcon)")
    parser.add_argument("--fcg-image-override",
                        help="Override falconClusterGuard.image and set registry.type to private")
    parser.add_argument("--fcg-image-pull-policy",
                        help="Override falconClusterGuard.imagePullPolicy (Always, IfNotPresent, Never)")
    parser.add_argument("--admission-control", metavar="BOOL",
                        help="Override falconClusterGuard.controller.admissionControlEnabled (true/false)")
    parser.add_argument("--image-analyzer", metavar="BOOL",
                        help="Override falconClusterGuard.imageAnalyzer.enabled (true/false)")
    parser.add_argument("--secret-name", default=_SECRET_NAME,
                        help=f"Name of the Secret generated for inline credentials (default: {_SECRET_NAME})")
    parser.add_argument("--secret-namespace", default=_SECRET_NAMESPACE,
                        help=f"Namespace of the generated Secret; must exist before it is applied "
                             f"(default: {_SECRET_NAMESPACE})")
    parser.add_argument("--secret-output", metavar="PATH",
                        help="Where to write the generated Secret manifest, which contains credentials "
                             "(default: <output>-secret.yaml)")
    args = parser.parse_args()

    # Parse bool flags early so errors surface before any work begins
    admission_control_override: bool | None = None
    image_analyzer_override: bool | None = None
    if args.admission_control is not None:
        try:
            admission_control_override = _parse_bool(args.admission_control)
        except ValueError as e:
            parser.error(f"--admission-control: {e}")
    if args.image_analyzer is not None:
        try:
            image_analyzer_override = _parse_bool(args.image_analyzer)
        except ValueError as e:
            parser.error(f"--image-analyzer: {e}")

    interactive = args.interactive or not args.files
    if interactive:
        (file_paths, output_path, name, fcg_image_override, fcg_image_pull_policy,
         admission_control_override, image_analyzer_override) = run_wizard(
            cli_admission_control=admission_control_override,
            cli_image_analyzer=image_analyzer_override,
        )
    else:
        file_paths = args.files
        output_path = args.output or "falcon-deployment.yaml"
        name = args.name
        fcg_image_override = args.fcg_image_override
        fcg_image_pull_policy = args.fcg_image_pull_policy

    warnings: list[str] = []
    secrets: list[CommentedMap] = []
    fd_doc, crs = load_files(file_paths, warnings)
    fd = assemble(fd_doc, crs, name, warnings, secrets, args.secret_name, args.secret_namespace)
    apply_overrides(fd, fcg_image_override, fcg_image_pull_policy,
                    admission_control=admission_control_override,
                    image_analyzer=image_analyzer_override)

    if warnings:
        print("\nMIGRATION WARNINGS — review these before applying:", file=sys.stderr)
        for w in warnings:
            print(f"  ⚠  {w}", file=sys.stderr)
        print(file=sys.stderr)

    print_migration_preview(fd, output_path, confirm=interactive)

    _strip_comments(fd)
    _yaml = YAML()
    _yaml.preserve_quotes = True
    _yaml.width = 4096
    with open(output_path, "w") as f:
        _yaml.dump(fd, f)

    print(f"\nMigrated manifest written to: {output_path}")

    secret_path = None
    if secrets:
        secret_path = args.secret_output or _default_secret_path(output_path)
        _write_secret_manifest(secrets, secret_path, _yaml)
        print_secret_notice(secret_path, secrets)

    show_cluster_resources()

    if interactive:
        print_next_steps(output_path, file_paths, secret_path)


if __name__ == "__main__":
    main()
