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

The OpenShift E2E suite uses one shared Go harness with separate execution profiles. The default target runs dependency-free core and synthetic contracts, dependency-backed integration tests, then the production-module DAG.

- **`make e2e-test-xks`** — xKS-compatible operator and gateway service tests on KinD / vanilla Kubernetes.
  This is the CI-equivalent E2E for KinD (see `.github/workflows/test-kind-odh-e2e.yaml`).
  The OpenShift-only synthetic module suite is skipped. The DAG suite takes its xKS branch,
  enabling KServe through the `Platform` CR to exercise runlevel behavior; it does not run
  the full DSC-based OpenShift production-module DAG.

- **`make e2e-test`** — Run core/synthetic, integration, and DAG as separate invocations with a final summary.
- **`make e2e-test-core`** — Run dependency-free operator-owned coverage, including the synthetic module contract.
- **`make e2e-test-integration`** — Install prerequisites and run real-service, resilience, and deletion coverage.
- **`make e2e-test-dag`** — Run only the full production-module DAG integration against an existing core baseline.
- **`make e2e-test-run E2E_TEST_PROFILE=<profile>`** — Low-level single invocation for `core`, `integration`, `synthetic`, `dag`, or `full`.

### Gateway service fixtures

Generic Gateway authentication and additional-ingress tests deploy a temporary TLS backend, Service, and protected HTTPRoute attached to the default Gateway. This fixture validates OAuth/OIDC redirects, forwarded-token headers, and default-route continuity without enabling a production module. The Dashboard redirect suite intentionally remains Dashboard-specific: it enables Dashboard because the Gateway controller creates the legacy redirect proxy and Routes only when the Dashboard CR exists.

### Conversion webhook tests

The OpenShift `All` and `Tier3` suites run conversion tests after platform and service tests. Targeted runs include them only when `E2E_TEST_CONVERSION_WEBHOOK=true` is set.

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

The standard `e2e-test-xks` target runs xKS-compatible operator and gateway checks. It skips the
OpenShift-only synthetic suite, and its DAG coverage is the xKS-specific KServe runlevel scenario through
`Platform`, not the full DSC-based OpenShift production-module DAG. A broader operator deployment on KinD
requires additional setup to bridge the gap between KinD and OpenShift.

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

The former `TestOdhOperator/components/...` hierarchy no longer exists. Use the current `full` profile with
the xKS DAG test selector instead. All environment assignments below belong to the same `go test` command:

> [!WARNING]
> This focused test always deletes the KServe CR and sets the Platform KServe module to `Removed` during cleanup, regardless of `E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES` or `E2E_TEST_DELETION_POLICY`. Run it only on a disposable cluster or when the existing KServe installation does not need to be preserved.

```bash
E2E_TEST_PROFILE=full \
E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false \
E2E_TEST_DELETION_POLICY=never \
go test ./tests/e2e/ \
  -run '^TestOdhOperator/DAG_Ordering_E2E_Tests/Validate_Kserve_DAG_gating_unblocks_via_Platform_CR$' \
  -timeout=60m -v -count=1 -tags odh
```

On an xKS cluster, this selector exercises KServe runlevel gating through `Platform`; it is not a replacement
for the full OpenShift production-module DAG.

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

4. **Run separated core, integration, and DAG E2E tests**: `make e2e-test`
   - Core and DAG preserve the singleton DSC/DSCI; integration installs prerequisites and runs destructive deletion coverage.

5. **Run a single phase**:
   - `make e2e-test-core`
   - `make e2e-test-dag`

6. **Run a focused synthetic test**:
   `make e2e-test-single TEST="TestOdhOperator/Synthetic_Module_E2E_Tests/Validate_healthy_platform_aggregation"`

7. **Run the deletion suite separately** against a prepared OpenShift cluster:

   > [!WARNING]
   > This command deletes the singleton `DataScienceCluster/default-dsc` and `DSCInitialization/default-dsci`. Do not run it on a cluster whose DSC or DSCI must be preserved.

   ```bash
   E2E_TEST_DELETION_POLICY=always \
   E2E_TEST_CLEAN_UP_PREVIOUS_RESOURCES=false \
   make e2e-test-run \
     E2E_TEST_PROFILE=full \
     E2E_TEST_FLAGS='-run=^TestOdhOperator/DataScienceCluster/DSCInitialization_Deletion_E2E_Tests$'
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
| `make e2e-test-xks` | Run xKS-compatible checks; skip synthetic and exercise KServe runlevel behavior through `Platform` instead of the full OpenShift DAG |
| `make e2e-test` | Run core/synthetic, integration, then production DAG, with a combined summary |
| `make e2e-test-core` | Run dependency-free operator-owned core and synthetic coverage |
| `make e2e-test-integration` | Run dependency-backed services, resilience, and deletion coverage |
| `make e2e-test-dag` | Run the production-module DAG integration |
| `make e2e-test-run E2E_TEST_PROFILE=<profile>` | Run one low-level profile invocation |
| `make e2e-test-single TEST="<path>"` | Run a single E2E test |
| `make e2e-setup-cluster` | Create DSCI/DSC prerequisites |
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
| `E2E_TEST_PROFILE` | `full` | Execution profile: `core`, `integration`, `synthetic`, `dag`, or `full` |
| `E2E_TEST_SERVICES` | `true` | Enable/disable service tests |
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
| `E2E_TEST_DELETION_POLICY` | `always` | Low-level deletion policy for test resources (`never`, `always`, `on-failure`); the default flow uses `never` for core, `always` for integration, and `never` for DAG |
| `E2E_AUTO_RESOLVE` | `false` | When `true`, narrow currently supported service selection from changed files. Profile/module-aware resolution is planned with the registered-module contract runner. |

### Path-based test scoping

`make e2e-test` can narrow which component/service tests run for a PR to just the ones its changed files actually affect, instead of always running the full suite. This is handled by `cmd/manifest-tools`'s `resolve-e2e-scope` subcommand, which classifies each changed file against `tests/e2e/scripts/e2e-scope-rules.yaml` — the config file that maps directory conventions to component/service names, declares dependencies between them (e.g. a change to `kserve` also needs `trustyai`'s tests), and lists paths/names that never affect test selection (docs, Cloud Manager's separately-tested footprint).

The resolver always runs and logs its decision (prefixed `SELECTIVE-E2E:` in the job output) regardless of `E2E_AUTO_RESOLVE`. Only when that flag is `true` does the Makefile actually apply the resolved scope; otherwise it's a dry run, so the resolver's accuracy against real PR traffic can be confirmed in job logs before it's ever allowed to restrict what runs. Any classification that isn't unambiguous — an unrecognized name, an unattributable `manifests-config.yaml` change, code outside any known component/service directory — always falls back to running everything; this is a deliberate, non-negotiable invariant, not a gap.

The resolver's own classification/dependency-expansion/manifest-attribution logic is tested inside `cmd/manifest-tools` (`pkg/e2escope`, `pkg/scoperules`) and runs under `make unit-test`. Separately, `tests/e2e/scripts/e2e-scope-rules.yaml` must stay in sync with the real component/module/service registries (`cmd/main.go`'s `existingComponents`/`existingModules`/`existingServices`, and `tests/e2e/controller_test.go`'s `Components`/`Services` `TestGroup`) — `cmd/main_test.go` and `tests/e2e/e2e_scope_rules_registry_test.go` check this both ways (every registered name needs an entry in the config, and every entry must correspond to something real), and both run under `make unit-test` too, via the `unit-test-e2e-scope-completeness` target. Neither runs under `make e2e-test` itself; see the tracked follow-up gap for that half.
