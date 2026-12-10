# How to run E2E Tests

This document covers running E2E tests locally, both on KinD (KServe component) and on
OpenShift (full suite). For CI-triggered integration tests via Jenkins, see
[integration-testing.md](integration-testing.md).

## When E2E Tests are Required

E2E tests are **MANDATORY** for pull requests that modify:

- **Component Controllers** (`internal/controller/components/` changes)
- **Service Controllers** (`internal/controller/services/` changes)
- **API Definitions** (`api/` directory changes)
- **Webhook Implementations** (`internal/webhook/` changes)
- **Operator Configuration** (`config/` directory changes)

E2E tests are **RECOMMENDED** for:
- Multi-component feature implementations
- Reconciliation logic changes
- Manifest or kustomize overlay updates

## Prerequisites

- **Go** (version matching `go.mod`)
- **Podman** or **Docker**
- **kubectl**
- **Red Hat registry credentials** (for `registry.redhat.io` images) — `podman login registry.redhat.io`

For KinD tests additionally:
- **KinD** (`go install sigs.k8s.io/kind@latest`)

For OpenShift tests additionally:
- **OpenShift cluster** with `oc` CLI configured
- **Dependent operators** installed (OpenShift Service Mesh, Serverless, etc.)

## Understanding the Test Suites

The E2E test suite is organized into test groups that run sequentially. Within each group,
component tests run in parallel. The suite supports two main targets:

- **`make e2e-test-xks`** — KServe and gateway service tests on KinD / vanilla Kubernetes.
  This is the CI-equivalent E2E for KinD (see `.github/workflows/test-kind-odh-e2e.yaml`).
  Covers KServe module lifecycle, gateway infrastructure (GatewayConfig, kube-auth-proxy,
  EnvoyFilter), and xKS DAG runlevel gating.

- **`make e2e-test`** — Full suite across all components, DSC/DSCI lifecycle,
  services, webhooks, and operator resilience. Requires an OpenShift cluster.

### Conversion webhook tests

The OpenShift `All` and `Tier3` suites run conversion tests after component and
service tests. Targeted runs include them only when
`E2E_TEST_CONVERSION_WEBHOOK=true` is set. The existing `E2E_TEST_WEBHOOK` flag
still controls monitoring admission-webhook tests; it does not select conversion
tests.

The conversion subtests are grouped by the CRD whose webhook is exercised:

```text
TestOdhOperator/webhooks/conversion/
├── dsc/{dashboard,aihub,ai-gateway,data,trainingoperator,llamastackoperator}/{v2_v3,v3_v2}/...
└── platform/v1alpha1_v1alpha2
```

Both groups run by default. Set `E2E_TEST_CONVERSION_WEBHOOK_DSC=false` for
Platform-only tests, or `E2E_TEST_CONVERSION_WEBHOOK_PLATFORM=false` for DSC-only
tests. Setting both to `false` skips the conversion suite. The DSC group reuses
or creates `DSCInitialization/default-dsci` and deletes `default-dsc` during its
scenarios; on a non-disposable cluster, enable
`E2E_TEST_BACKUP_AND_RESTORE_DSCI_AND_DSC=true`. Platform-only runs do not create
a DSCI. Conversion tests are skipped on xKS clusters.

The `Tier3` component suites also include v2 DSC smoke cases for Dashboard,
ModelRegistry/AIHub, FeastOperator/Data, and AI Gateway. They use the v2 API to
change the same DSC exercised by the normal component suite, verify its v3
projection and runtime, then restore their own fields. These cases run with
normal component selection; they do not require the conversion-webhook flag.
For a targeted run after installing a new image, for example:

```bash
E2E_TEST_DSC_MANAGEMENT=true E2E_TEST_COMPONENTS=true \
  E2E_TEST_COMPONENT=dashboard E2E_TEST_TAG=Tier3 \
  E2E_TEST_CONVERSION_WEBHOOK=false make e2e-test
```

Repeat with `aihub`, `data`, or `aigateway` as the component.
The explicit `E2E_TEST_COMPONENTS=true` overrides a local `.envrc` configured
for conversion-only tests. On a clean cluster, enable `E2E_TEST_DSC_MANAGEMENT`
for the first run so the suite creates `default-dsci` and `default-dsc` before
component tests. Subsequent runs can omit it if those resources remain; with
`E2E_TEST_DELETION_POLICY=never`, the suite leaves them in place.

### Test tags

The `E2E_TEST_TAG` variable (or `--tag` flag) selects which tests run:

| Tag | Description |
|-----|-------------|
| `All` | Run every test except the upgrade-phase tests (default) |
| `Smoke` | Smoke-tier tests |
| `Tier1` | Tier 1 tests |
| `Tier2` | Tier 2 tests |
| `Tier3` | Tier 3 tests |
| `PreUpgrade` | Baseline assertions captured before a product upgrade |
| `PostUpgrade` | Assertions verified against the pre-upgrade baseline after the upgrade |

The upgrade phases exist for RHOAI product-upgrade qualification —
version-to-version upgrades of the Red Hat product operator (for example
stable-3.5 → stable-3.6), where the platform default-ingress auth stack is
deployed and must survive the upgrade. They are not part of community CI, and
on a cluster without the gateway service deployed the PreUpgrade tests fail
on the missing resources rather than skip.

`PreUpgrade` and `PostUpgrade` never run under `All`: post-upgrade assertions
are meaningless without a pre-upgrade baseline, so each phase must be invoked
with its exact tag around the upgrade:

```bash
# before the product upgrade
E2E_TEST_TAG=PreUpgrade go test ./tests/e2e/ -run 'TestPreUpgrade' -v -count=1
# ... perform the RHOAI upgrade (pipeline or OLM) ...
# after the upgrade
E2E_TEST_TAG=PostUpgrade go test ./tests/e2e/ -run 'TestPostUpgrade' -v -count=1
```

Do not use `make e2e-test` for the upgrade phases: it applies image overrides
to the OLM subscription and runs the full suite, including cluster-mutating
machinery that would corrupt the very state the baseline captures. The
upgrade phases never modify the installed product, but `PreUpgrade` does write
its baseline: it creates the `upgrade-platform-auth` namespace and ConfigMap if
missing, so the identity running it needs permission to create them. On a
rerun, `PreUpgrade` updates the existing ConfigMap, so the identity also needs
permission to update it. Proceed with the upgrade only after the PreUpgrade
capture succeeds. The `-run`
filter keeps the binary to the phase's tests only. Run both phases with the
same version of the test suite (same e2e image or same checkout) so the
baseline schema and the comparison code cannot skew.

## KinD E2E (KServe and Gateway)

### Step-by-step guide

1. **Create the KinD cluster**: `make kind-create`
   - Creates a 2-node cluster (1 control-plane + 1 worker) named `kind-odh` using
     `config/kind/kind-config.yaml`

2. **Build the operator image**: `IMG=localhost/odh-operator:e2e make image-build`
   - Always specify `IMG=localhost/odh-operator:e2e` to avoid conflicts with the
     default image tag
   - The Makefile defaults to `podman` as the image builder. If using Docker, set
     `IMAGE_BUILDER=docker`

3. **Load the image into KinD**: `make image-kind-load IMG=localhost/odh-operator:e2e KIND_CLUSTER_NAME=kind-odh`

4. **Create operator namespace**: `kubectl create namespace opendatahub-operator-system`

5. **Setup pull secrets** (required for `registry.redhat.io` images):
   `make kind-setup-pull-secrets PULL_SECRET=$XDG_RUNTIME_DIR/containers/auth.json`
   - This creates `rhai-pull-secret` in the namespaces: `cert-manager`, `cert-manager-operator`,
     `openshift-lws-operator`, `istio-system`
   - Alternative paths: `~/.docker/config.json` or `$HOME/.config/containers/auth.json`

6. **Deploy Cloud Manager** (installs cert-manager, Gateway API, LWS, Sail/Istio via Helm):
   `IMG=localhost/odh-operator:e2e make deploy-ccm-local-azure`

7. **Wait for Cloud Manager, then deploy AzureKubernetesEngine CR**:
   ```bash
   kubectl rollout status deployment -n opendatahub-cloudmanager-system \
     -l control-plane=controller-manager --timeout=180s
   kubectl apply -f config/cloudmanager/azure/samples/azurekubernetesengine_v1alpha1.yaml
   kubectl wait --for=condition=Ready azurekubernetesengine/default-azurekubernetesengine --timeout=300s
   ```

8. **Deploy operator** (rhaii-local, KServe + gateway): `IMG=localhost/odh-operator:e2e make deploy-rhaii-local`
   - Gateway service reconciliation is enabled (`RHAI_DISABLE_GATEWAY_SERVICE=false` in the rhaii overlay)

9. **Wait for operator**:
   ```bash
   kubectl wait --for=condition=Available deployment/opendatahub-operator-controller-manager \
     -n opendatahub-operator-system --timeout=600s
   ```

10. **Run E2E tests**: `make e2e-test-xks`
    - On xKS, tests bootstrap `Platform`, Dex, and `GatewayConfig` (with OIDC) automatically — see [Dex OIDC provider](#dex-oidc-provider-kind-xks-gateway) below
    - Production xKS installs create `GatewayConfig` via the `xks-gateway` Helm subchart in odh-gitops instead

11. **Cleanup**: `make kind-delete`

### Dex OIDC provider (KinD xKS gateway)

KinD gateway e2e tests deploy a minimal [Dex](https://dexidp.io/) instance so
`kube-auth-proxy` can complete OIDC discovery (`--skip-oidc-discovery=false`).

#### Automatic bootstrap (recommended)

`make e2e-test-xks` calls `EnsureGatewayConfigForXKS`, which:

1. Deploys Dex in `dex-system` (issuer: `https://dex.dex-system.svc.cluster.local:5556/dex`)
2. Creates `GatewayConfig` with matching OIDC client (`odh-gateway`) and `verifyProviderCertificate: false`

This complements step 10 above: tests bootstrap `Platform`, Dex, and `GatewayConfig` automatically on KinD. Production xKS installs create `GatewayConfig` via the `xks-gateway` Helm subchart in odh-gitops instead.

#### Manual setup

If you run gateway e2e outside the test bootstrap, ensure Dex is up first:

```bash
# Dex is created automatically when tests start; to pre-provision manually, run e2e once or
# delete/recreate GatewayConfig after wiping the cluster:
kubectl delete gatewayconfig default-gateway --ignore-not-found
kubectl delete ns dex-system --ignore-not-found
make e2e-test-xks E2E_TEST_SERVICE=gateway
```

#### Notes

- **Issuer URL** uses in-cluster DNS so `kube-auth-proxy` pods can reach Dex without CoreDNS hacks.
- **Dex config** uses a `mockCallback` connector because Dex v2.41+ requires at least one connector at startup.
- **Redirect URI** is `https://rh-ai.kind.local/oauth2/callback` (gateway hostname + OAuth callback path).
- **arm64 Mac**: Dex is multi-arch, but `odh-kube-auth-proxy` is still amd64-only; deployment readiness may fail locally even with Dex running.

## Full E2E on KinD (Experimental)

The standard `e2e-test-xks` target runs KServe, gateway, and xKS DAG ordering tests. It is possible to run the
broader component E2E suite on KinD with additional setup to bridge the gap between
KinD and OpenShift.

After completing the standard KinD setup (steps 1–8 above, using `make deploy` instead
of `make deploy-rhaii-local` — see [Deploying in full mode](#deploying-in-full-mode)):

### Required adjustments

Six adjustments bridge the gap between KinD and OpenShift. This is a high-level overview;
each adjustment requires manual implementation specific to your cluster setup:

1. **Kubelet storage isolation** — KinD disables `localStorageCapacityIsolation` by default,
   so nodes don't advertise ephemeral-storage capacity. The dashboard pod (9 containers)
   requests ephemeral-storage and won't schedule without it.

2. **Ghost CRDs** — The operator's controllers watch OpenShift-specific resource types
   (Route, ConsoleLink, Template, SCC, OperatorCondition, ImageStream, etc.). Stub CRDs
   with `x-kubernetes-preserve-unknown-fields: true` prevent controller startup failures.

3. **Fake OpenShift configs** — The gateway controller reads `ingresses.config.openshift.io/cluster`,
   `authentications.config.openshift.io/cluster`, and `apiservers.config.openshift.io/cluster` (for
   kube-auth-proxy TLS settings from `spec.tlsSecurityProfile`). Minimal stub resources satisfy these lookups.

4. **Webhook CA injection** — On OpenShift, the service-CA operator injects CA bundles into
   webhook configurations and CRD conversion webhooks. On KinD, the CA must be extracted from
   the `opendatahub-operator-controller-webhook-cert` secret and patched manually.

5. **Cert-manager Certificates** — Several operands (kuberay, model-serving-api,
   odh-model-controller, odh-notebook-controller, mlflow-operator) expect TLS secrets that
   are normally provisioned by platform services. Certificate CRs must be created manually
   using the `opendatahub-ca-issuer` ClusterIssuer.

6. **Pull secrets** — Images from `registry.redhat.io` require authentication. The pull secret
   must be present in the `opendatahub` namespace for operand pods.

### Create DSCI and DSC

After applying the adjustments, create the platform resources:

```bash
kubectl apply -f - <<EOF
apiVersion: dscinitialization.opendatahub.io/v2
kind: DSCInitialization
metadata:
  name: default-dsci
spec:
  applicationsNamespace: opendatahub
  monitoring:
    managementState: Removed
    namespace: opendatahub
  trustedCABundle:
    managementState: Removed
EOF

kubectl apply -f - <<EOF
apiVersion: datasciencecluster.opendatahub.io/v2
kind: DataScienceCluster
metadata:
  name: default-dsc
spec:
  components:
    dashboard:
      managementState: Managed
    aipipelines:
      managementState: Managed
    kserve:
      managementState: Managed
    ray:
      managementState: Managed
    workbenches:
      managementState: Managed
    trustyai:
      managementState: Managed
    sparkoperator:
      managementState: Managed
    mlflowoperator:
      managementState: Managed
    feastoperator:
      managementState: Managed
    llamastackoperator:
      managementState: Managed
    modelregistry:
      managementState: Removed
    trainer:
      managementState: Removed
    kueue:
      managementState: Removed
EOF
```

Wait for the DSC to become ready:

```bash
kubectl wait --for=jsonpath='{.status.phase}'=Ready dsc/default-dsc --timeout=600s
```

### Run the tests

```bash
E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false \
E2E_TEST_DEPENDANT_OPERATORS_MANAGEMENT=false \
E2E_TEST_SERVICES=false \
E2E_TEST_WEBHOOK=false \
E2E_TEST_OPERATOR_RESILIENCE=false \
E2E_TEST_OPERATOR_V2TOV3UPGRADE=false \
E2E_TEST_DSC_MANAGEMENT=false \
E2E_TEST_DSC_VALIDATION=false \
E2E_TEST_DELETION_POLICY=never \
E2E_TEST_OPERATOR_CONTROLLER=false \
go test ./tests/e2e/ \
  -run "TestOdhOperator/components/.*/.*/(Validate_(component_enabled|component_conditions|update_operand|operands_have|resource_deletion|argoWorkflow|component_releases))" \
  -timeout=60m -v -count=1 -tags odh
```

### Known limitations

Four components cannot reach `Managed` state on KinD:

| Component | Reason |
|-----------|--------|
| ModelRegistry | Cert-manager secret file permissions (0600) incompatible with non-root container — requires OpenShift SCC `fsGroup` injection |
| Trainer | Requires JobSet operator (not just the CRD) |
| Kueue | Webhook validator rejects `Managed` state |
| ModelsAsService | Requires AuthConfig CRD (`authorino.kuadrant.io/v1beta3`) not available on KinD |

These components should be set to `managementState: Removed` in the DSC. Their tests will
be skipped.

### Deploying in full mode

The standard KinD path uses `make deploy-rhaii-local` which restricts to KServe-only mode.
For the full E2E, use `make deploy` instead, then patch imagePullPolicy:

```bash
IMG=localhost/odh-operator:e2e make deploy

kubectl patch deployment opendatahub-operator-controller-manager \
  -n opendatahub-operator-system --type=json \
  -p='[{"op":"replace","path":"/spec/template/spec/initContainers/0/imagePullPolicy","value":"IfNotPresent"},
       {"op":"replace","path":"/spec/template/spec/containers/0/imagePullPolicy","value":"IfNotPresent"}]'
```

## Full E2E on OpenShift

### Step-by-step guide

1. **Build and push operator image**: `IMG=quay.io/<your-repo>/opendatahub-operator:dev make image-build image-push`

2. **Deploy the operator**: `IMG=quay.io/<your-repo>/opendatahub-operator:dev make deploy`

3. **Wait for operator**:
   ```bash
   oc wait --for=condition=Available deployment/opendatahub-operator-controller-manager \
     -n opendatahub-operator-system --timeout=600s
   ```

4. **Run full E2E tests**: `make e2e-test`

5. **Run a single test** (useful for debugging):
   `make e2e-test-single TEST="TestOdhOperator/Component_Tests/dashboard/Validate component enabled"`

### Running a single component

To test only one component without running the full suite:

```bash
make e2e-test \
  -e E2E_TEST_COMPONENT="dashboard" \
  -e E2E_TEST_SERVICES=false \
  -e E2E_TEST_WEBHOOK=false \
  -e E2E_TEST_OPERATOR_RESILIENCE=false \
  -e E2E_TEST_DSC_MANAGEMENT=false \
  -e E2E_TEST_DSC_VALIDATION=false
```

### Setting up cluster prerequisites only

To create DSCI and DSC resources without running component tests (useful for manual testing):
`make e2e-setup-cluster`

### Namespace defaults

The test suite inherits namespace configuration from the Makefile based on the platform
build tag (`-tags=odh` or `-tags=rhoai`):

| Variable | ODH default | RHOAI default |
|----------|-------------|---------------|
| `E2E_TEST_OPERATOR_NAMESPACE` | `opendatahub-operator-system` | `redhat-ods-operator` |
| `E2E_TEST_APPLICATIONS_NAMESPACE` | `opendatahub` | `redhat-ods-applications` |
| `E2E_TEST_WORKBENCHES_NAMESPACE` | `opendatahub` | `rhods-notebooks` |
| `E2E_TEST_DSC_MONITORING_NAMESPACE` | `opendatahub` | `redhat-ods-monitoring` |

## Troubleshooting

### Rootless Podman: KinD nodes have no internet access

**Symptoms:** Dependency operator pods stuck in `ImagePullBackOff`. `curl` from inside KinD
nodes times out.

**Root cause:** Rootless Podman requires IP forwarding and firewall masquerading to be
enabled for KinD container networking.

**Fix (run once per boot):**

```bash
sudo sysctl -w net.ipv4.ip_forward=1
```

If using `firewalld`, enable masquerading and forwarding for your active zone:

```bash
ZONE=$(firewall-cmd --get-default-zone)
sudo firewall-cmd --zone="$ZONE" --add-masquerade
sudo firewall-cmd --zone="$ZONE" --add-forward
```

To make permanent:

```bash
echo 'net.ipv4.ip_forward = 1' | sudo tee /etc/sysctl.d/99-ip-forward.conf
sudo firewall-cmd --zone="$ZONE" --add-masquerade --permanent
sudo firewall-cmd --zone="$ZONE" --add-forward --permanent
```

If using `iptables`/`nftables` directly instead of `firewalld`, ensure the `FORWARD` chain
accepts traffic and NAT masquerading is configured for the Podman network.

### Rootless Podman: DNS resolution fails inside KinD nodes

**Symptoms:** Pods can connect to IPs but DNS lookups time out. `resolv.conf` inside KinD
nodes points to Podman's `aardvark-dns` which doesn't forward external queries.

**Fix:** Override DNS on both KinD nodes:

```bash
podman exec kind-odh-control-plane bash -c 'echo "nameserver 8.8.8.8" > /etc/resolv.conf'
podman exec kind-odh-worker bash -c 'echo "nameserver 8.8.8.8" > /etc/resolv.conf'
```

> **Note:** This must be done after each cluster creation. The cluster must be created
> **after** enabling IP forwarding and firewall rules above.

### `kind load image-archive` fails with Podman

**Symptom:** `ERROR: failed to detect containerd snapshotter`

**Fix:** Load images manually via `ctr import`:

```bash
podman save -o /tmp/image.tar localhost/odh-operator:e2e
for node in kind-odh-control-plane kind-odh-worker; do
  podman cp /tmp/image.tar "$node":/tmp/img.tar
  podman exec "$node" ctr -n k8s.io images import /tmp/img.tar
  podman exec "$node" rm /tmp/img.tar
done
```

## Reference

### Makefile targets

| Target | Description |
|--------|-------------|
| `make kind-create` | Create KinD cluster (default: `kind-odh`) |
| `make kind-delete` | Delete KinD cluster |
| `make image-build` | Build operator image |
| `make image-kind-load` | Load image into KinD cluster |
| `make kind-setup-pull-secrets` | Configure pull secrets for `registry.redhat.io` |
| `make deploy-ccm-local-azure` | Deploy Cloud Manager with local image pull policy |
| `make deploy-rhaii-local` | Deploy operator in XKS mode (KServe module + gateway service enabled) |
| `make e2e-test-xks` | Run KinD E2E tests (KServe component + gateway service + xKS DAG ordering) |
| `make e2e-test` | Run full E2E tests (requires OpenShift) |
| `make e2e-test-single TEST="<path>"` | Run a single E2E test |
| `make e2e-setup-cluster` | Create DSCI/DSC without running component tests |
| `make deploy` | Deploy operator via kustomize (OpenShift) |

### Environment variables

| Variable | Default | Description |
|----------|---------|-------------|
| `IMG` | `quay.io/opendatahub/opendatahub-operator:latest` | Operator image |
| `IMAGE_BUILDER` | `podman` | Container image builder (`podman` or `docker`) |
| `CLUSTER_NAME` | `kind-odh` | KinD cluster name (used by `kind-create`) |
| `KIND_CLUSTER_NAME` | `kind-odh` | KinD cluster name (used by `image-kind-load`) |
| `KIND_CONFIG_PATH` | `config/kind/kind-config.yaml` | KinD cluster config |
| `PULL_SECRET` | *(required)* | Path to container registry auth config |
| `E2E_TEST_COMPONENT` | *(all)* | Single component to test (e.g., `kserve`) |
| `E2E_TEST_TAG` | `All` | Test tag selection: `All`, `Smoke`, `Tier1`, `Tier2`, `Tier3`, `PreUpgrade`, `PostUpgrade`. Upgrade-phase tags run only under their exact tag (see [Test tags](#test-tags)). |
| `E2E_TEST_SERVICES` | `true` | Enable/disable service tests |
| `E2E_TEST_WEBHOOK` | `true` | Enable/disable the existing monitoring admission-webhook tests when the monitoring service suite runs. |
| `E2E_TEST_CONVERSION_WEBHOOK` | auto | Conversion webhook scenarios run in full OpenShift `All`/`Tier3` suites. Set `true` to include them in a targeted run or `false` to disable them. DSC scenarios delete `default-dsc`; enable DSCI/DSC backup and restore for non-disposable clusters. |
| `E2E_TEST_CONVERSION_WEBHOOK_DSC` | `true` | Include DSC conversion scenarios when conversion tests run. Set `false` for Platform-only conversion tests. |
| `E2E_TEST_CONVERSION_WEBHOOK_PLATFORM` | `true` | Include Platform conversion scenarios when conversion tests run. Set `false` for DSC-only conversion tests. |
| `E2E_TEST_TIMEOUT` | `110m` | Timeout for the containerized E2E binary, including conversion webhook scenarios. |
| `E2E_TEST_DSC_MANAGEMENT` | `true` | Enable/disable DSC lifecycle tests |
| `E2E_TEST_DSC_VALIDATION` | `true` | Enable/disable DSC validation tests |
| `E2E_TEST_OPERATOR_RESILIENCE` | `true` | Enable/disable operator resilience tests |
| `E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES` | `true` | Clean up existing resources before tests |
| `E2E_TEST_DEPENDANT_OPERATORS_MANAGEMENT` | `true` | Enable/disable dependent operator management |
| `E2E_TEST_OPERATOR_CONTROLLER` | `true` | Enable/disable operator controller tests |
| `E2E_TEST_OPERATOR_V2TOV3UPGRADE` | `true` | Enable/disable v2-to-v3 upgrade tests |
| `E2E_TEST_COMPONENTS` | `true` | Enable/disable component tests |
| `E2E_TEST_DELETION_POLICY` | `always` | Deletion policy for test resources (`never`, `always`, `on-failure`) |
| `E2E_AUTO_RESOLVE` | `false` | When `true`, derive `E2E_TEST_COMPONENT`/`E2E_TEST_SERVICE` automatically from changed files instead of running the full suite. See [Path-based test scoping](#path-based-test-scoping). |

### Path-based test scoping

`make e2e-test` can narrow which component/service tests run for a PR to just the ones its changed files actually affect, instead of always running the full suite. This is handled by `cmd/manifest-tools`'s `resolve-e2e-scope` subcommand, which classifies each changed file against `tests/e2e/scripts/e2e-scope-rules.yaml` — the config file that maps directory conventions to component/service names, declares dependencies between them (e.g. a change to `kserve` also needs `trustyai`'s tests), and lists paths/names that never affect test selection (docs, Cloud Manager's separately-tested footprint).

The resolver always runs and logs its decision (prefixed `SELECTIVE-E2E:` in the job output) regardless of `E2E_AUTO_RESOLVE`. Only when that flag is `true` does the Makefile actually apply the resolved scope; otherwise it's a dry run, so the resolver's accuracy against real PR traffic can be confirmed in job logs before it's ever allowed to restrict what runs. Any classification that isn't unambiguous — an unrecognized name, an unattributable `manifests-config.yaml` change, code outside any known component/service directory — always falls back to running everything; this is a deliberate, non-negotiable invariant, not a gap.

The resolver's own classification/dependency-expansion/manifest-attribution logic is tested inside `cmd/manifest-tools` (`pkg/e2escope`, `pkg/scoperules`) and runs under `make unit-test`. Separately, `tests/e2e/scripts/e2e-scope-rules.yaml` must stay in sync with the real component/module/service registries (`cmd/main.go`'s `existingComponents`/`existingModules`/`existingServices`, and `tests/e2e/controller_test.go`'s `Components`/`Services` `TestGroup`) — `cmd/main_test.go` and `tests/e2e/e2e_scope_rules_registry_test.go` check this both ways (every registered name needs an entry in the config, and every entry must correspond to something real), and both run under `make unit-test` too, via the `unit-test-e2e-scope-completeness` target. Neither runs under `make e2e-test` itself; see the tracked follow-up gap for that half.
