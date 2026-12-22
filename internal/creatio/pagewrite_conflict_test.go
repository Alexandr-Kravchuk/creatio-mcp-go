package creatio

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pageWriteTestDidNotRun = "External-modification detection did not run for this save of 'UsrP': no .clio-pages baseline from get-page was " +
	"found for this page and workspace anchor. The write proceeds unchecked. To have it checked, run get-page for this page first (same " +
	"environment and output-directory), or pass the editable.checksum from that get-page as the checksum (MCP checksum, CLI --expected-checksum)."

func TestArmPageBaselineSaysWhenNothingChecksTheSave(t *testing.T) {
	dir := t.TempDir()
	request := &PageUpdateRequest{SchemaName: "UsrP", EnvironmentName: "dev"}
	if _, refresh, warning := (*Client)(nil).ArmPageBaseline(request, dir); refresh || warning != pageWriteTestDidNotRun {
		t.Fatalf("no baseline: %t %q", refresh, warning)
	}
	forced := &PageUpdateRequest{SchemaName: "UsrP", EnvironmentName: "dev", Force: true}
	if _, _, warning := (*Client)(nil).ArmPageBaseline(forced, dir); warning != "" {
		t.Fatalf("a forced save was told that nothing checks it: %q", warning)
	}
	pageWriteTestMeta(t, dir, "c1")
	other := &PageUpdateRequest{SchemaName: "UsrP", EnvironmentName: "prod"}
	if _, _, warning := (*Client)(nil).ArmPageBaseline(other, dir); !strings.Contains(warning, "was captured for another environment") {
		t.Fatalf("another environment: %q", warning)
	}
}

func TestPageBaselineWarningFollowsTheSaveOutcome(t *testing.T) {
	request := &PageUpdateRequest{SchemaName: "UsrP", detectionDidNotRun: "MISSING"}
	for _, tc := range []struct {
		warning        string
		saved, unknown bool
		want           string
	}{
		{"MISSING", true, false, "MISSING"},
		{"MISSING", false, false, ""},
		{"MISSING", false, true, "MISSING"},
		{"first MISSING", false, false, "first"},
		{"MISSING last", false, false, "last"},
		{"unrelated", false, false, "unrelated"},
	} {
		request.saveOutcomeUnknown = tc.unknown
		if got := PageBaselineWarning(tc.warning, request, tc.saved); got != tc.want {
			t.Errorf("%#v: %q", tc, got)
		}
	}
}

// The baseline of a page its design package does not own yet names that package; a save that passes the same
// package as target-package-uid redirects nothing and stays checked.
func TestUpdatePageKeepsTheCheckWhenTheSelectorNamesTheRecordedDesignPackage(t *testing.T) {
	const design = "11111111-2222-3333-4444-555555555555"
	dir := t.TempDir()
	metaPath := filepath.Join(dir, ".clio-pages", "UsrP", "meta.json")
	if err := os.MkdirAll(filepath.Dir(metaPath), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"page":{"designPackageUId":"` + design + `"},"baseline":{"schemaName":"UsrP","environmentName":"dev","editableSchemaExists":false}}`
	if err := os.WriteFile(metaPath, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	stand := &pageWriteStand{t: t, checksums: []string{"other"}, ownBody: pageWriteTestPage("[]")}
	server := groupCServer(t, func(path string, body map[string]any) (int, string) {
		status, answer := stand.handle(path, body)
		return status, strings.ReplaceAll(answer, `"uId":"design"`, `"uId":"`+design+`"`)
	})
	defer server.Close()
	client := newFormsTestClient(t, server.URL)
	request := &PageUpdateRequest{SchemaName: "UsrP", Body: pageWriteTestPage("[]"), Validate: true, EnvironmentName: "dev", TargetPackageUID: design}
	if _, _, warning := client.ArmPageBaseline(request, dir); !strings.Contains(warning, "the design package it was captured for ("+design) {
		t.Fatalf("arm: %q", warning)
	}
	response := client.UpdatePage(context.Background(), request)
	if response.Success || !response.Conflict || !request.ConditionalBaselineApplied() || stand.saved != nil {
		t.Fatalf("the page another session created was overwritten: %#v", response)
	}
}

func TestUpdatePageKeepsTheWarningWhenTheSaveAnswerIsLost(t *testing.T) {
	stand := &pageWriteStand{t: t, checksums: []string{"c1"}, ownBody: pageWriteTestPage("[]")}
	server := groupCServer(t, func(path string, body map[string]any) (int, string) {
		if strings.HasSuffix(path, "/SaveSchema") {
			return http.StatusOK, "<html>"
		}
		return stand.handle(path, body)
	})
	defer server.Close()
	client := newFormsTestClient(t, server.URL)
	request := &PageUpdateRequest{SchemaName: "UsrP", Body: pageWriteTestPage("[]"), Validate: true, EnvironmentName: "dev"}
	_, _, warning := client.ArmPageBaseline(request, t.TempDir())
	response := client.UpdatePage(context.Background(), request)
	if response.Success || PageBaselineWarning(warning, request, false) != pageWriteTestDidNotRun {
		t.Fatalf("%#v %q", response, PageBaselineWarning(warning, request, false))
	}
}

func TestSyncPagesReportsAnUncheckedSaveOnlyWhenItSaved(t *testing.T) {
	stand := &pageWriteStand{t: t, checksums: []string{"c1"}, ownBody: pageWriteTestPage("[]")}
	refuse := false
	server := groupCServer(t, func(path string, body map[string]any) (int, string) {
		if refuse && strings.HasSuffix(path, "/SaveSchema") {
			return http.StatusOK, `{"success":false,"errorInfo":{"message":"locked"}}`
		}
		return stand.handle(path, body)
	})
	defer server.Close()
	request := PageSyncRequest{EnvironmentName: "dev", OutputDirectory: t.TempDir(), Validate: true,
		Pages: []PageSyncPageInput{{SchemaName: "UsrP", Body: pageWriteTestPage("[]")}}}
	warned := func() bool {
		page := mustSyncBatch(t, PageWriteTarget{Client: newFormsTestClient(t, server.URL)}, request).Save(context.Background()).Pages[0]
		if page.Success == refuse {
			t.Fatalf("page %#v", page)
		}
		return page.Validation != nil && strings.Contains(strings.Join(page.Validation.Warnings, "\n"), pageWriteTestDidNotRun)
	}
	if !warned() {
		t.Error("a save that nothing checked was not reported")
	}
	if refuse = true; warned() {
		t.Error("a refused save was reported as proceeding unchecked")
	}
}

func TestPageOwnBodyStatsKeepAnEmptyOperationList(t *testing.T) {
	summary, err := ownBodySummary(pageLayer{Body: new(string)})
	if err != nil {
		t.Fatal(err)
	}
	full, _ := json.Marshal(summary)
	if !strings.Contains(string(full), `"viewConfigDiffOps":[]`) || strings.Contains(string(full), "viewConfigDiffOpCounts") {
		t.Fatalf("full %s", full)
	}
	summary.ViewConfigDiffOpCounts, summary.ViewConfigDiffOps = operationCounts(summary.ViewConfigDiffOps), nil
	compact, _ := json.Marshal(summary)
	if strings.Contains(string(compact), `"viewConfigDiffOps"`) || !strings.Contains(string(compact), `"viewConfigDiffOpCounts":{}`) {
		t.Fatalf("compact %s", compact)
	}
}
