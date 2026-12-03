#!/bin/bash
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT
RESULTS_DIR="$TMP_DIR/results with spaces"
NO_TEST_RETRY_BIN="$TMP_DIR/no-test-retry-bin"
mkdir -p "$TMP_DIR/bin" "$RESULTS_DIR" "$NO_TEST_RETRY_BIN"

cat > "$TMP_DIR/bin/gotestsum" <<'EOF'
#!/bin/bash
set -eu
if [ -n "${FAKE_GOTESTSUM_ARGS:-}" ]; then
  printf '%s\n' "$@" > "$FAKE_GOTESTSUM_ARGS"
fi
while [ "$#" -gt 0 ]; do
  case "$1" in
    --junitfile)
      printf '<testsuite><failure/></testsuite>\n' > "$2"
      shift 2
      ;;
    --jsonfile)
      printf '{}\n' > "$2"
      shift 2
      ;;
    *) shift ;;
  esac
done
case "${E2E_TEST_PROFILE:-}" in
  core) exit "${FAKE_CORE_EXIT:-${FAKE_TEST_EXIT:-0}}" ;;
  dag) exit "${FAKE_DAG_EXIT:-${FAKE_TEST_EXIT:-0}}" ;;
  *) exit "${FAKE_TEST_EXIT:-0}" ;;
esac
EOF

cat > "$TMP_DIR/bin/jq" <<'EOF'
#!/bin/bash
set -eu
if [ "${FAKE_JQ_EXIT:-0}" -ne 0 ]; then
  exit "${FAKE_JQ_EXIT}"
fi
last_arg="${!#}"
cat "$last_arg"
EOF

cat > "$TMP_DIR/bin/go-junit-report" <<'EOF'
#!/bin/bash
set -eu
output=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -out)
      output=$2
      shift 2
      ;;
    *) shift ;;
  esac
done
printf '<testsuite></testsuite>\n' > "$output"
EOF

cat > "$TMP_DIR/bin/test-retry" <<'EOF'
#!/bin/bash
case "${1:-}" in
  verdict)
    shift
    printf '%s\n' "$@" > "${FAKE_VERDICT_ARGS}"
    exit 1
    ;;
  filter-gate-skips)
    exit 0
    ;;
  *)
    echo "unexpected test-retry subcommand: ${1:-}" >&2
    exit 2
    ;;
esac
EOF

chmod +x "$TMP_DIR/bin/gotestsum" "$TMP_DIR/bin/jq" "$TMP_DIR/bin/go-junit-report" "$TMP_DIR/bin/test-retry"

for tool in cat cp date dirname grep mkdir rm; do
  ln -s "$(command -v "$tool")" "$NO_TEST_RETRY_BIN/$tool"
done
for tool in gotestsum jq go-junit-report; do
  ln -s "$TMP_DIR/bin/$tool" "$NO_TEST_RETRY_BIN/$tool"
done
if (PATH="$NO_TEST_RETRY_BIN"; command -v test-retry >/dev/null 2>&1); then
  echo "isolated PATH unexpectedly resolves test-retry" >&2
  exit 1
fi

status=0
PATH="$TMP_DIR/bin:$PATH" \
FAKE_TEST_EXIT=7 \
FAKE_JQ_EXIT=9 \
FAKE_VERDICT_ARGS="$TMP_DIR/verdict-args" \
FAKE_GOTESTSUM_ARGS="$TMP_DIR/gotestsum-args" \
E2E_RESULTS_DIR="$RESULTS_DIR" \
E2E_RUN_ID=runner-core-id \
E2E_DAG_REPORT_PATH="$RESULTS_DIR/dag-report-runner-core-id.json" \
E2E_SUMMARY_PATH="$RESULTS_DIR/e2e-summary-runner-core-id.json" \
E2E_TEST_WORKBENCHES_NAMESPACE=opendatahub \
USE_TEST_RETRY=false \
"$SCRIPT_DIR/run_e2e_tests.sh" core --tag=Smoke --test-profile=full || status=$?

if [ "$status" -ne 7 ]; then
  echo "expected underlying test exit 7, got $status" >&2
  exit 1
fi
if [ ! -s "$TMP_DIR/verdict-args" ]; then
  echo "expected final verdict to be attempted" >&2
  exit 1
fi
if ! grep -q -- '--core-exit=7' "$TMP_DIR/verdict-args" || ! grep -q -- '--core-only' "$TMP_DIR/verdict-args"; then
  echo "unexpected verdict arguments: $(cat "$TMP_DIR/verdict-args")" >&2
  exit 1
fi
if ! grep -Fxq -- "--output=$RESULTS_DIR/e2e-summary-runner-core-id.json" "$TMP_DIR/verdict-args"; then
  echo "expected run-specific summary path to remain one argument: $(cat "$TMP_DIR/verdict-args")" >&2
  exit 1
fi
if [ ! -s "$RESULTS_DIR/junit-core-runner-core-id.xml" ] || \
   [ ! -s "$RESULTS_DIR/junit-core-runner-core-id.unfiltered" ] || \
   [ ! -s "$RESULTS_DIR/test-events-core-runner-core-id.json" ] || \
   [ ! -e "$RESULTS_DIR/test-events-core-runner-core-id-reordered.json" ]; then
  echo "expected run-specific core JUnit and intermediate artifacts" >&2
  exit 1
fi
if ! grep -Fxq -- '--tag=Smoke' "$TMP_DIR/gotestsum-args" || \
   ! grep -Fxq -- '--test-profile=full' "$TMP_DIR/gotestsum-args" || \
   [ "$(tail -n 1 "$TMP_DIR/gotestsum-args")" != '--test-profile=core' ]; then
  echo "expected all user flags followed by the authoritative core profile: $(cat "$TMP_DIR/gotestsum-args")" >&2
  exit 1
fi

echo "runner failure-preservation, run ID, and profile precedence test passed"

rm -f "$TMP_DIR/verdict-args"
status=0
PATH="$TMP_DIR/bin:$PATH" \
FAKE_DAG_EXIT=0 \
FAKE_JQ_EXIT=0 \
FAKE_VERDICT_ARGS="$TMP_DIR/verdict-args" \
E2E_RESULTS_DIR="$RESULTS_DIR" \
E2E_RUN_ID=runner-dag-id \
E2E_DAG_REPORT_PATH="$RESULTS_DIR/dag-report-runner-dag-id.json" \
E2E_SUMMARY_PATH="$RESULTS_DIR/e2e-summary-runner-dag-id.json" \
E2E_TEST_WORKBENCHES_NAMESPACE=opendatahub \
USE_TEST_RETRY=false \
"$SCRIPT_DIR/run_e2e_tests.sh" dag || status=$?

if [ "$status" -ne 1 ]; then
  echo "expected fake DAG-only verdict exit 1, got $status" >&2
  exit 1
fi
if ! grep -q -- '--core-exit=-1' "$TMP_DIR/verdict-args" || \
   ! grep -q -- '--integration-exit=-1' "$TMP_DIR/verdict-args" || \
   ! grep -q -- '--dag-exit=0' "$TMP_DIR/verdict-args" || \
   ! grep -q -- '--dag-only' "$TMP_DIR/verdict-args"; then
  echo "unexpected DAG-only verdict arguments: $(cat "$TMP_DIR/verdict-args")" >&2
  exit 1
fi

echo "runner DAG-only verdict test passed"

rm -f "$TMP_DIR/bin/test-retry"
rm -rf "$RESULTS_DIR"
mkdir -p "$RESULTS_DIR"
status=0
PATH="$NO_TEST_RETRY_BIN" \
FAKE_CORE_EXIT=0 \
FAKE_TEST_EXIT=0 \
FAKE_DAG_EXIT=7 \
FAKE_JQ_EXIT=0 \
E2E_RESULTS_DIR="$RESULTS_DIR" \
E2E_RUN_ID=runner-all-id \
E2E_DAG_REPORT_PATH="$RESULTS_DIR/dag-report-runner-all-id.json" \
E2E_SUMMARY_PATH="$RESULTS_DIR/e2e-summary-runner-all-id.json" \
E2E_TEST_WORKBENCHES_NAMESPACE=opendatahub \
USE_TEST_RETRY=false \
"$SCRIPT_DIR/run_e2e_tests.sh" all || status=$?

if [ "$status" -ne 7 ]; then
  echo "expected missing-verdict fallback to preserve DAG exit 7, got $status" >&2
  exit 1
fi
if [ ! -s "$RESULTS_DIR/junit-core-runner-all-id.xml" ] || \
   [ ! -s "$RESULTS_DIR/junit-integration-runner-all-id.xml" ] || \
   [ ! -s "$RESULTS_DIR/junit-dag-runner-all-id.xml" ]; then
  echo "expected all run-specific JUnit reports before missing-verdict fallback" >&2
  exit 1
fi

echo "runner missing-verdict fallback test passed"

REPO_ROOT=$(cd "$SCRIPT_DIR/../../.." && pwd)
MAKE_ROOT="$TMP_DIR/repo root"
MAKE_RESULTS="$TMP_DIR/make results with spaces"
mkdir -p "$MAKE_ROOT" "$MAKE_RESULTS"
cp "$REPO_ROOT/Makefile" "$REPO_ROOT/go.mod" "$MAKE_ROOT/"

cat > "$TMP_DIR/bin/go" <<'EOF'
#!/bin/bash
set -eu
case "${1:-}" in
  env)
    case "${2:-}" in
      GOBIN) exit 0 ;;
      GOPATH) printf '%s\n' "${FAKE_GOPATH}"; exit 0 ;;
    esac
    ;;
  list)
    printf 'v0.31.1\n'
    exit 0
    ;;
  run)
    is_scope=false
    for arg in "$@"; do
      if [ "$arg" = "resolve-e2e-scope" ]; then
        is_scope=true
        break
      fi
    done
    if [ "$is_scope" = "true" ]; then
      printf '%s\n' "$@" > "${FAKE_SCOPE_ARGS}"
      printf 'COMPONENTS=\nSERVICES=dashboard\n'
    else
      printf '%s\n' "$@" > "${FAKE_MAKE_GO_ARGS}"
      printf 'E2E_RUN_ID=%s\n' "${E2E_RUN_ID:-}" > "${FAKE_MAKE_ENV}"
      printf 'E2E_REPO_ROOT=%s\n' "${E2E_REPO_ROOT:-}" >> "${FAKE_MAKE_ENV}"
      printf 'JUNIT_OUTPUT_PATH=%s\n' "${JUNIT_OUTPUT_PATH:-}" >> "${FAKE_MAKE_ENV}"
      printf 'E2E_DAG_REPORT_PATH=%s\n' "${E2E_DAG_REPORT_PATH:-}" >> "${FAKE_MAKE_ENV}"
    fi
    exit 0
    ;;
esac
exit 0
EOF
chmod +x "$TMP_DIR/bin/go"

PATH="$TMP_DIR/bin:$PATH" \
FAKE_GOPATH="$TMP_DIR/gopath" \
FAKE_SCOPE_ARGS="$TMP_DIR/scope-args" \
FAKE_MAKE_GO_ARGS="$TMP_DIR/make-core-go-args" \
FAKE_MAKE_ENV="$TMP_DIR/make-core-env" \
make -s -C "$MAKE_ROOT" e2e-test-core \
  SKIP_IMAGE_OVERRIDES=1 \
  USE_TEST_RETRY=false \
  LOCALBIN="$TMP_DIR/localbin" \
  E2E_RUN_ID=make-run-id \
  ARTIFACT_DIR="$MAKE_RESULTS" \
  E2E_DAG_REPORT_PATH="$MAKE_RESULTS/dag-report-make-run-id.json" \
  E2E_SUMMARY_PATH="$MAKE_RESULTS/e2e-summary-make-run-id.json" \
  E2E_TEST_FLAGS='--tag=Smoke --test-profile=full'

if ! grep -Fxq -- "$MAKE_ROOT/manifests-config.yaml" "$TMP_DIR/scope-args"; then
  echo "expected quoted manifests config path rooted at the exported repository path: $(cat "$TMP_DIR/scope-args")" >&2
  exit 1
fi
if ! grep -Fxq -- "--working-dir=$MAKE_ROOT" "$TMP_DIR/make-core-go-args" || \
   ! grep -Fxq -- "--junit-output=$MAKE_RESULTS/junit-core-make-run-id.xml" "$TMP_DIR/make-core-go-args"; then
  echo "expected space-safe core working and JUnit paths: $(cat "$TMP_DIR/make-core-go-args")" >&2
  exit 1
fi
if ! grep -Fxq -- '--tag=Smoke' "$TMP_DIR/make-core-go-args" || \
   ! grep -Fxq -- '--test-profile=full' "$TMP_DIR/make-core-go-args" || \
   [ "$(tail -n 1 "$TMP_DIR/make-core-go-args")" != '--test-profile=core' ]; then
  echo "expected all E2E_TEST_FLAGS followed by the authoritative core profile: $(cat "$TMP_DIR/make-core-go-args")" >&2
  exit 1
fi
if ! grep -Fxq -- 'E2E_RUN_ID=make-run-id' "$TMP_DIR/make-core-env" || \
   ! grep -Fxq -- "E2E_REPO_ROOT=$MAKE_ROOT" "$TMP_DIR/make-core-env" || \
   ! grep -Fxq -- "JUNIT_OUTPUT_PATH=$MAKE_RESULTS/junit-core-make-run-id.xml" "$TMP_DIR/make-core-env"; then
  echo "expected exported core run and path data: $(cat "$TMP_DIR/make-core-env")" >&2
  exit 1
fi

PATH="$TMP_DIR/bin:$PATH" \
FAKE_GOPATH="$TMP_DIR/gopath" \
FAKE_SCOPE_ARGS="$TMP_DIR/scope-args" \
FAKE_MAKE_GO_ARGS="$TMP_DIR/make-dag-go-args" \
FAKE_MAKE_ENV="$TMP_DIR/make-dag-env" \
make -s -C "$MAKE_ROOT" e2e-test-dag \
  SKIP_IMAGE_OVERRIDES=1 \
  USE_TEST_RETRY=false \
  LOCALBIN="$TMP_DIR/localbin" \
  E2E_RUN_ID=make-run-id \
  ARTIFACT_DIR="$MAKE_RESULTS" \
  E2E_DAG_REPORT_PATH="$MAKE_RESULTS/dag-report-make-run-id.json" \
  E2E_SUMMARY_PATH="$MAKE_RESULTS/e2e-summary-make-run-id.json" \
  E2E_TEST_FLAGS='--tag=Smoke --test-profile=full'

if ! grep -Fxq -- "--junit-output=$MAKE_RESULTS/junit-dag-make-run-id.xml" "$TMP_DIR/make-dag-go-args" || \
   [ "$(tail -n 1 "$TMP_DIR/make-dag-go-args")" != '--test-profile=dag' ]; then
  echo "expected run-specific DAG JUnit path and authoritative DAG profile: $(cat "$TMP_DIR/make-dag-go-args")" >&2
  exit 1
fi
if ! grep -Fxq -- "E2E_DAG_REPORT_PATH=$MAKE_RESULTS/dag-report-make-run-id.json" "$TMP_DIR/make-dag-env" || \
   ! grep -Fxq -- "JUNIT_OUTPUT_PATH=$MAKE_RESULTS/junit-dag-make-run-id.xml" "$TMP_DIR/make-dag-env"; then
  echo "expected exported DAG report and JUnit paths: $(cat "$TMP_DIR/make-dag-env")" >&2
  exit 1
fi

echo "Make E2E path rendering and profile precedence tests passed"
