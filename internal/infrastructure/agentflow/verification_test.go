package agentflow

import (
	"strings"
	"testing"
)

func TestAnalyzeVerificationExtractsStableGoFailures(t *testing.T) {
	before := AnalyzeVerification("go test ./...", "--- FAIL: TestAlpha (0.01s)\n--- FAIL: TestBeta (0.02s)\nFAIL\n", "", 1)
	after := AnalyzeVerification("go test ./...", "--- FAIL: TestBeta (0.04s)\n--- FAIL: TestGamma (0.01s)\nFAIL\n", "", 1)
	if before.Class != FailureCode || len(before.Keys) != 2 || after.Class != FailureCode {
		t.Fatalf("failure analysis = %#v %#v", before, after)
	}
	progress := CompareFailureEvidence("go test ./...", RunResult{Command: "go test ./...", Failure: before}, RunResult{Command: "go test ./...", Failure: after})
	if !progress.Comparable || progress.Reduction != 0 || strings.Join(progress.Resolved, "|") != "go:test:TestAlpha" || strings.Join(progress.New, "|") != "go:test:TestGamma" {
		t.Fatalf("progress = %#v", progress)
	}
}

func TestCompareFailureEvidenceRecognizesReduction(t *testing.T) {
	before := AnalyzeVerification("go test ./...", "--- FAIL: TestAlpha (0.01s)\n--- FAIL: TestBeta (0.02s)\n", "", 1)
	after := AnalyzeVerification("go test ./...", "--- FAIL: TestBeta (0.02s)\n", "", 1)
	progress := CompareFailureEvidence("go test ./...", RunResult{Command: "go test ./...", Failure: before}, RunResult{Command: "go test ./...", Failure: after})
	if !progress.Comparable || progress.Reduction != 1 || progress.Reason != "失败项减少" {
		t.Fatalf("progress = %#v", progress)
	}
}

func TestAnalyzeVerificationStopsOnEnvironmentFailure(t *testing.T) {
	result := AnalyzeVerification("go test ./...", "connection refused while downloading dependency", "验证超时", 1)
	if result.Class != FailureEnvironment && result.Class != FailureMixed {
		t.Fatalf("environment result = %#v", result)
	}
	unknown := AnalyzeVerification("custom-check", "something went wrong", "", 1)
	if unknown.Class != FailureUnknown {
		t.Fatalf("unknown result = %#v", unknown)
	}
}
