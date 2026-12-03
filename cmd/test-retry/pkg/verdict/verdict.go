package verdict

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	statusPassed = "passed"
	statusFailed = "failed"

	domainPlatformOperator    = "platform-operator"
	domainModuleConfiguration = "module-configuration"
	domainTestInfrastructure  = "test-infrastructure"
	domainUnknown             = "unknown"
)

// Failure is an attributed production DAG failure.
type Failure struct {
	Module                 string `json:"module,omitempty"`
	PossibleModuleFailure  bool   `json:"possibleModuleFailure,omitempty"`
	Domain                 string `json:"domain"`
	Stage                  string `json:"stage,omitempty"`
	LastSuccessfulBoundary string `json:"lastSuccessfulBoundary,omitempty"`
	Message                string `json:"message,omitempty"`
}

// Report contains failures attributed by the DAG diagnostics.
type Report struct {
	Failures []Failure `json:"failures"`
}

// Result is the policy-aware aggregate result of core, integration, and DAG E2E phases.
type Result struct {
	Mode              string    `json:"mode"`
	CoreStatus        string    `json:"coreStatus"`
	IntegrationStatus string    `json:"integrationStatus"`
	DAGStatus         string    `json:"dagStatus"`
	OperatorVerdict   string    `json:"operatorVerdict"`
	Reason            string    `json:"reason"`
	Failures          []Failure `json:"failures,omitempty"`
}

// ReadReport reads an optional DAG attribution report. Missing or malformed
// reports are returned as nil so a failed DAG remains blocking.
func ReadReport(path string) *Report {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		return nil
	}
	return &report
}

// Evaluate applies the E2E policy to core, integration, and DAG process results.
func Evaluate(coreExit, integrationExit, dagExit int, report *Report, coreOnly, integrationOnly, dagOnly bool) (Result, int) {
	mode := "all"
	if coreOnly {
		mode = "core"
	}
	if integrationOnly {
		mode = "integration"
	}
	if dagOnly {
		mode = "dag"
	}

	result := Result{Mode: mode, CoreStatus: "not-run", IntegrationStatus: "not-run", DAGStatus: "not-run"}
	if coreOnly {
		result.CoreStatus = statusPassed
		result.OperatorVerdict = statusPassed
		result.Reason = "core and synthetic platform contracts passed"
		if coreExit != 0 {
			result.CoreStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "core or synthetic platform contract failed"
			return result, coreExit
		}
		return result, 0
	}
	if integrationOnly {
		result.IntegrationStatus = statusPassed
		result.OperatorVerdict = statusPassed
		result.Reason = "dependency-backed integration tests passed"
		if integrationExit != 0 {
			result.IntegrationStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "dependency-backed integration tests failed"
			return result, integrationExit
		}
		return result, 0
	}
	if dagOnly {
		result.DAGStatus = statusPassed
		result.OperatorVerdict = statusPassed
		result.Reason = "production DAG passed"
		if dagExit != 0 {
			if dagExit < 0 {
				dagExit = 1
			}
			result.DAGStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "production DAG failed"
			result.Failures = failuresFromReport(report)
			return result, dagExit
		}
		return result, 0
	}

	if coreExit != 0 {
		result.CoreStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "core or synthetic platform contract failed"
		return result, coreExit
	}
	result.CoreStatus = statusPassed
	if integrationExit != 0 {
		if integrationExit < 0 {
			integrationExit = 1
		}
		result.IntegrationStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "dependency-backed integration tests failed or did not run"
		return result, integrationExit
	}
	result.IntegrationStatus = statusPassed
	if dagExit == 0 {
		result.DAGStatus, result.OperatorVerdict, result.Reason = statusPassed, statusPassed, "core, integration, and production DAG passed"
		return result, 0
	}
	if dagExit < 0 {
		result.OperatorVerdict, result.Reason = statusFailed, "DAG was not run"
		return result, 1
	}

	if report == nil || len(report.Failures) == 0 {
		result.DAGStatus, result.OperatorVerdict, result.Reason = statusFailed, statusFailed, "DAG failure has no trustworthy attribution"
		return result, dagExit
	}

	allModuleConfiguration := true
	hasTentativeModuleAttribution := false
	for _, failure := range report.Failures {
		if failure.PossibleModuleFailure {
			hasTentativeModuleAttribution = true
		}
		if failure.Domain != domainModuleConfiguration ||
			strings.TrimSpace(failure.Module) == "" || strings.TrimSpace(failure.Stage) == "" ||
			strings.TrimSpace(failure.LastSuccessfulBoundary) == "" || strings.TrimSpace(failure.Message) == "" {
			allModuleConfiguration = false
		}
	}
	if hasTentativeModuleAttribution && (len(report.Failures) != 1 || !isTentativeModuleStage(report.Failures[0].Stage)) {
		allModuleConfiguration = false
	}
	if allModuleConfiguration {
		reason := "operator-owned contracts passed; DAG failures are attributed only to module configuration"
		if hasTentativeModuleAttribution {
			reason = "operator-owned contracts passed; a single unhealthy managed module was tentatively attributed as the DAG failure"
		}
		result.DAGStatus, result.OperatorVerdict, result.Reason, result.Failures = "failed-module-configuration", "passed-with-integration-warning", reason, report.Failures
		return result, 0
	}

	result.DAGStatus, result.OperatorVerdict = statusFailed, statusFailed
	result.Reason, result.Failures = "DAG contains platform, infrastructure, unknown, or invalidly attributed failures", report.Failures
	return result, dagExit
}

func failuresFromReport(report *Report) []Failure {
	if report == nil {
		return nil
	}
	return report.Failures
}

func isTentativeModuleStage(stage string) bool {
	switch strings.TrimSpace(stage) {
	case "module-status":
		return true
	default:
		return false
	}
}

// Print writes a human-readable E2E summary.
func Print(w io.Writer, result Result) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "E2E RESULT SUMMARY")
	fmt.Fprintf(w, "  MODE:             %s\n", result.Mode)
	fmt.Fprintf(w, "  CORE + SYNTHETIC: %s\n", result.CoreStatus)
	fmt.Fprintf(w, "  INTEGRATION:      %s\n", result.IntegrationStatus)
	fmt.Fprintf(w, "  PRODUCTION DAG:   %s\n", result.DAGStatus)
	fmt.Fprintf(w, "  OPERATOR VERDICT: %s\n", result.OperatorVerdict)
	fmt.Fprintf(w, "  REASON:           %s\n", result.Reason)
	for _, failure := range result.Failures {
		fmt.Fprintf(w, "  DAG FAILURE: module=%s possibleModuleFailure=%t domain=%s stage=%s boundary=%s message=%s\n",
			failure.Module, failure.PossibleModuleFailure, failure.Domain, failure.Stage, failure.LastSuccessfulBoundary, failure.Message)
	}
}

// WriteResult writes the machine-readable E2E summary.
func WriteResult(path string, result Result) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal summary: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
