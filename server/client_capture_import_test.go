package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

func TestCaptureTaskImportRuntimeCatalogAndBindings(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	s.m.mu.Lock()
	s.m.trafficOn = true
	s.m.mu.Unlock()
	var tool actool.CoreTool
	for _, candidate := range s.m.HostTools() {
		if candidate.Name() == "import_client_capture" {
			tool = candidate
		}
	}
	if tool == nil {
		t.Fatal("task capture import is missing from runtime host tools")
	}
	row, err := s.m.pg.GetTool(tool.Name())
	if err != nil || row == nil || !contains(row.Agents, "worker") {
		t.Fatal("task capture import is not bindable in tool catalog", err)
	}
	caps := catalogCapabilities([]*db.Tool{row})
	if len(caps) != 1 || caps[0].Runtime.Origin != "native" || caps[0].Runtime.Status != "provided" {
		t.Fatalf("wrong native capability: %+v", caps)
	}
	oldResolve, oldBinding := agent.ToolResolve, agent.FindingTrafficBindingEnabled
	defer func() { agent.ToolResolve = oldResolve; agent.FindingTrafficBindingEnabled = oldBinding }()
	wireTools(s.m.pg, nil)
	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 42})
	hasImport := func(tools []actool.CoreTool) bool {
		for _, candidate := range tools {
			if candidate.Name() == tool.Name() {
				return true
			}
		}
		return false
	}
	if tools := agent.ToolResolve(ctx, "planner", []actool.CoreTool{tool}); hasImport(tools) {
		t.Fatal("worker import exposed to planner")
	}
	if tools := agent.ToolResolve(ctx, "worker", []actool.CoreTool{tool}); !hasImport(tools) {
		t.Fatal("worker import binding filtered")
	}
	bindings, _ := json.Marshal(row.Agents)
	defer s.m.pg.UpdateTool(row.Key, row.Description, row.Schema, bindings, row.Enabled)
	if err := s.m.pg.UpdateTool(row.Key, row.Description, row.Schema, bindings, false); err != nil {
		t.Fatal(err)
	}
	if tools := agent.ToolResolve(ctx, "worker", []actool.CoreTool{tool}); hasImport(tools) {
		t.Fatal("disabled importer exposed")
	}
	s.m.mu.Lock()
	s.m.trafficOn = false
	s.m.mu.Unlock()
	if tools := s.m.HostTools(); len(tools) != 0 {
		t.Fatal("capture-off exposes import tools")
	}
}
