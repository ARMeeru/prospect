package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

// rawStages reads the stage records of suite.json as written, keyed by stage
// name, so a test can tell a missing key from an empty value.
func rawStages(t *testing.T, root string) map[string]map[string]any {
	t.Helper()
	var m struct {
		Stages []map[string]any `json:"stages"`
	}
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(root, "suite.json"))), &m); err != nil {
		t.Fatal(err)
	}
	stages := map[string]map[string]any{}
	for _, s := range m.Stages {
		name, _ := s["name"].(string)
		stages[name] = s
	}
	return stages
}

// An older suite.json has no prospect_version. It must still load, and only
// the stage that runs again may get one: the other records were written by a
// build nobody knows.
func TestRecordStageKeepsOldRecordsUnversioned(t *testing.T) {
	root := t.TempDir()
	old := `{"schema":1,"repo_name":"r","public":false,"stages":[
		{"name":"mine","timestamp":"2026-01-02T03:04:05Z","status":"ok","counts":{"emitted":1}},
		{"name":"deleak","timestamp":"2026-01-02T03:04:06Z","status":"ok"}]}`
	if err := os.WriteFile(filepath.Join(root, "suite.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if m, err := loadManifest(root); err != nil || m == nil || m.stage("mine") == nil {
		t.Fatalf("old suite.json: %+v, %v", m, err)
	}

	recordStage(root, "deleak", "ok", "", nil)

	stages := rawStages(t, root)
	if got := stages["deleak"]["prospect_version"]; got != prospectVersion() {
		t.Errorf("rewritten stage prospect_version = %v, want %q", got, prospectVersion())
	}
	if v, ok := stages["mine"]["prospect_version"]; ok {
		t.Errorf("untouched stage got prospect_version %q", v)
	}
	if got := stages["mine"]["timestamp"]; got != "2026-01-02T03:04:05Z" {
		t.Errorf("untouched stage timestamp = %v", got)
	}
}

// A test binary reports only one kind of build, so each kind is stood in for.
func TestStageRecordProspectVersion(t *testing.T) {
	real := readBuildInfo
	t.Cleanup(func() { readBuildInfo = real })
	for _, tc := range []struct {
		name, version string
		noInfo        bool
		want          string
	}{
		{name: "tag", version: "v0.2.0", want: "v0.2.0"},
		{name: "dirty pseudo-version", version: "v0.1.4-0.20261223120000-aceb0c0aaaaa+dirty", want: "v0.1.4-0.20261223120000-aceb0c0aaaaa+dirty"},
		{name: "empty", version: "", want: "(devel)"},
		{name: "no build info", noInfo: true, want: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readBuildInfo = func() (*debug.BuildInfo, bool) {
				if tc.noInfo {
					return nil, false
				}
				return &debug.BuildInfo{Main: debug.Module{Version: tc.version}}, true
			}
			root := t.TempDir()
			if err := (&suiteManifest{Schema: manifestSchema}).save(root); err != nil {
				t.Fatal(err)
			}
			recordStage(root, "dedup", "ok", "", nil)
			if got := rawStages(t, root)["dedup"]["prospect_version"]; got != tc.want {
				t.Errorf("prospect_version = %v, want %q", got, tc.want)
			}
		})
	}
}
