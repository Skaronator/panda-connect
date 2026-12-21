package telemetry

import (
	"encoding/json"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

func x1cOptions() StandardOptions {
	return StandardOptions{
		SingleNozzle:          true,
		AllowUnmarkedSnapshot: true,
		X1CAMS:                true,
		UnpackedChamberTemp:   true,
	}
}

func applyState(state map[string]json.RawMessage, patches []connectorapi.StatePatch) {
	for _, patch := range patches {
		if string(patch.Value) == "null" {
			delete(state, patch.Path)
			continue
		}
		state[patch.Path] = patch.Value
	}
}

func x1cIdleFrame(gcodeState string, chamber int, trayNow string) []byte {
	return []byte(`{"print":{"command":"push_status","gcode_state":"` + gcodeState + `","nozzle_temper":42,"nozzle_target_temper":0,"bed_temper":28,"bed_target_temper":0,"nozzle_diameter":"0.4","device":{"ctc":{"info":{"temp":` + strconv.Itoa(chamber) + `}}},"ams":{"ams_exist_bits":"3","tray_exist_bits":"f2","tray_now":"` + trayNow + `","ams":[{"id":"0","tray":[{"id":"0"},{"id":"1","tray_type":"PLA","tray_color":"FFFFFFFF"},{"id":"2"},{"id":"3"}]},{"id":"1","tray":[{"id":"0","tray_type":"PLA","tray_color":"F9C1BDFF"},{"id":"1","tray_type":"PLA","tray_color":"3F5443FF"},{"id":"2","tray_type":"ABS","tray_color":"AF1685FF"},{"id":"3","tray_type":"PLA","tray_color":"B39B84FF"}]}]},"vt_tray":{"id":"255","tray_type":"PLA","tray_color":"0D6284FF"}}}`)
}

func x1cAllOccupiedFrame(trayNow string) []byte {
	return []byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":42,"nozzle_target_temper":0,"bed_temper":28,"bed_target_temper":0,"nozzle_diameter":"0.4","device":{"ctc":{"info":{"temp":30}}},"ams":{"ams_exist_bits":"3","tray_exist_bits":"ff","tray_now":"` + trayNow + `","ams":[{"id":"0","tray":[{"id":"0","tray_type":"PLA","tray_color":"111111FF"},{"id":"1","tray_type":"PLA","tray_color":"FFFFFFFF"},{"id":"2","tray_type":"PETG","tray_color":"222222FF"},{"id":"3","tray_type":"ASA","tray_color":"333333FF"}]},{"id":"1","tray":[{"id":"0","tray_type":"PLA","tray_color":"F9C1BDFF"},{"id":"1","tray_type":"PLA","tray_color":"3F5443FF"},{"id":"2","tray_type":"ABS","tray_color":"AF1685FF"},{"id":"3","tray_type":"PLA","tray_color":"B39B84FF"}]}]},"vt_tray":{"id":"255","tray_type":"PLA","tray_color":"0D6284FF"}}}`)
}

func x1cExternalRunningFrame() []byte {
	return []byte(`{"print":{"command":"push_status","gcode_state":"RUNNING","nozzle_temper":220,"nozzle_target_temper":220,"bed_temper":60,"bed_target_temper":60,"nozzle_diameter":"0.4","task_id":"3003","device":{"ctc":{"info":{"temp":31}}},"ams":{"ams_exist_bits":"0","tray_exist_bits":"0","tray_now":"254","ams":[]},"vt_tray":{"id":"255","tray_type":"PLA","tray_color":"0D6284FF"}}}`)
}

func assertNoForbiddenX1CPaths(t *testing.T, patches []connectorapi.StatePatch) {
	t.Helper()
	for _, patch := range patches {
		p := patch.Path
		if p == "/temperature/chamber_target" ||
			p == "/tools/0/feeder/type" ||
			p == "/tools/0/feeder/model" ||
			strings.Contains(p, "mmu_") ||
			strings.HasPrefix(p, "/tools/0.8/") ||
			strings.HasPrefix(p, "/tools/0.254/") ||
			strings.HasPrefix(p, "/tools/0.255/") ||
			strings.Contains(p, "consumed_weight") ||
			strings.Contains(p, "odometer_") ||
			strings.Contains(p, "full_weight") ||
			strings.Contains(p, "material_package_instance/uuid") ||
			strings.Contains(p, "package/uuid") ||
			strings.Contains(p, "material/uuid") ||
			strings.Contains(p, "material/properties/") ||
			p == "/bambu/inventory_known" ||
			strings.HasPrefix(p, "/bambu/ams") ||
			strings.HasPrefix(p, "/ams") ||
			p == "/bambu/err" ||
			p == "/bambu/ap_err" ||
			p == "/bambu/mc_err" ||
			p == "/bambu/mc_print_error_code" ||
			p == "/bambu/tray_tar" ||
			p == "/bambu/tray_pre" ||
			strings.HasSuffix(p, "/remain") {
			t.Errorf("unexpected forbidden X1C path %s = %s", p, patch.Value)
		}
	}
}

func countX1CAMSPaths(patches []connectorapi.StatePatch) int {
	n := 0
	for _, patch := range patches {
		p := patch.Path
		if p == connectorapi.ToolPath("0", connectorapi.FeederSlotCount) ||
			strings.HasPrefix(p, "/tools/0/material_package_instance/") ||
			strings.HasPrefix(p, "/tools/0.") ||
			strings.HasPrefix(p, x1cExternalSpoolBase+"/") {
			n++
		}
	}
	return n
}

func TestX1CVerifiedIdleAndFinishFrames(t *testing.T) {
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)

	for _, tc := range []struct {
		name    string
		state   string
		chamber int
	}{
		{"idle", "IDLE", 30},
		{"finish", "FINISH", 27},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patches, full, status, err := parser.Parse(x1cIdleFrame(tc.state, tc.chamber, "255"))
			if err != nil || !full || !status {
				t.Fatalf("parse failed: full=%v status=%v err=%v", full, status, err)
			}
			assertNoForbiddenX1CPaths(t, patches)
			values := patchValues(patches)
			if values["/temperature/chamber"] != strconv.Itoa(tc.chamber) {
				t.Fatalf("chamber = %q, want %d", values["/temperature/chamber"], tc.chamber)
			}
			if tc.name == "idle" {
				if values[x1cExternalSpoolBase+"/active"] != "false" {
					t.Fatalf("external active = %q, want false", values[x1cExternalSpoolBase+"/active"])
				}
				for _, member := range x1cMaterialMembers {
					if values[x1cExternalSpoolBase+"/"+member] != "null" {
						t.Errorf("unloaded vt_tray leaked to %s: %q", member, values[x1cExternalSpoolBase+"/"+member])
					}
					if values[connectorapi.ToolPath("0", member)] != "null" {
						t.Errorf("head 0 material leaked to %s: %q", member, values[connectorapi.ToolPath("0", member)])
					}
				}
			}

			applyState(state, patches)
			tree := connectorapi.ReadTools(state)
			if !tree.CountKnown || tree.Count != 1 || tree.Active != "0" {
				t.Fatalf("unexpected tree header: count=%d known=%v active=%q", tree.Count, tree.CountKnown, tree.Active)
			}
			head := tree.Tool("0")
			if head == nil || !head.HasFeeder() || !head.Feeder.SlotCountKnown || head.Feeder.SlotCount != 8 ||
				head.Feeder.Model != "" || head.Feeder.Type != "" || head.Feeder.MMUProgressCode != nil ||
				head.Feeder.MMUCommandInProgress != "" || head.Material != nil || head.Reported != nil {
				t.Fatalf("unexpected head 0: %+v feeder=%+v", head, head.Feeder)
			}
			wantSlots := []connectorapi.ToolID{"0.0", "0.1", "0.2", "0.3", "0.4", "0.5", "0.6", "0.7"}
			if got := tree.Slots("0"); !reflect.DeepEqual(got, wantSlots) {
				t.Fatalf("slots = %v, want %v", got, wantSlots)
			}
			if tree.Tool("0.8") != nil || tree.Live("0.8") {
				t.Fatal("created a 9th slot")
			}

			expected := []struct {
				id       connectorapi.ToolID
				empty    bool
				material string
				color    string
			}{
				{id: "0.0", empty: true},
				{id: "0.1", material: "PLA", color: "#FFFFFFFF"},
				{id: "0.2", empty: true},
				{id: "0.3", empty: true},
				{id: "0.4", material: "PLA", color: "#F9C1BDFF"},
				{id: "0.5", material: "PLA", color: "#3F5443FF"},
				{id: "0.6", material: "ABS", color: "#AF1685FF"},
				{id: "0.7", material: "PLA", color: "#B39B84FF"},
			}
			for _, want := range expected {
				slot := tree.Tool(want.id)
				if slot == nil || slot.Disabled || !tree.Live(want.id) || slot.Type != connectorapi.ToolTypeFeederSlot {
					t.Fatalf("slot %s unexpected metadata: %+v", want.id, slot)
				}
				if slot.Active == nil || *slot.Active {
					t.Fatalf("slot %s active = %v, want false", want.id, slot.Active)
				}
				if want.empty {
					if slot.Material == nil || *slot.Material != connectorapi.NoMaterial || slot.Reported != nil {
						t.Fatalf("slot %s want NoMaterial empty, got mat=%v reported=%+v", want.id, slot.Material, slot.Reported)
					}
				} else {
					if slot.Material == nil || *slot.Material != want.material {
						t.Fatalf("slot %s material = %v, want %q", want.id, slot.Material, want.material)
					}
					if slot.Reported == nil || slot.Reported.Type != want.material || slot.Reported.ColorRGBA != want.color {
						t.Fatalf("slot %s reported = %+v, want %s %s", want.id, slot.Reported, want.material, want.color)
					}
				}
			}

			encoded, err := json.Marshal(tree)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Tools map[string]map[string]any `json:"tools"`
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if val, present := decoded.Tools["0.0"]["material_package_instance"]; !present || val != nil {
				t.Fatalf("empty slot 0.0 material_package_instance = %v (present=%v), want null", val, present)
			}
			if _, present := decoded.Tools["0"]["material_package_instance"]; present {
				t.Fatal("head 0 with feeder must not marshal material_package_instance")
			}
		})
	}

	// Repeated identical full snapshot must not re-emit head init or unchanged AMS patches.
	patches, full, status, err := parser.Parse(x1cIdleFrame("FINISH", 27, "255"))
	if err != nil || !full || !status {
		t.Fatalf("repeat full failed: full=%v status=%v err=%v", full, status, err)
	}
	if got := countX1CAMSPaths(patches); got != 0 {
		t.Fatalf("repeated full emitted %d unchanged AMS patches: %v", got, patchValues(patches))
	}
	if _, exists := patchValues(patches)[connectorapi.ToolCountPath]; exists {
		t.Fatal("repeated full re-emitted /tool_count")
	}
}

func TestX1CRunningExternalFeedAndAttachedAMSExternal(t *testing.T) {
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)

	// Start with two AMS units populated, then switch to the verified external-feed frame.
	patches, _, _, err := parser.Parse(x1cIdleFrame("IDLE", 30, "255"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)

	patches, full, status, err := parser.Parse(x1cExternalRunningFrame())
	if err != nil || !full || !status {
		t.Fatalf("external running parse failed: full=%v status=%v err=%v", full, status, err)
	}
	assertNoForbiddenX1CPaths(t, patches)
	values := patchValues(patches)
	for path, want := range map[string]string{
		"/temperature/chamber": "31",
		connectorapi.ToolPath("0", connectorapi.FeederSlotCount):       "0",
		x1cExternalSpoolBase + "/active":                               "true",
		x1cExternalSpoolBase + "/" + connectorapi.MaterialAbbreviation: `"PLA"`,
		x1cExternalSpoolBase + "/" + connectorapi.MaterialType:         `"PLA"`,
		x1cExternalSpoolBase + "/" + connectorapi.MaterialColor:        `"#0D6284FF"`,
	} {
		if values[path] != want {
			t.Errorf("%s = %q, want %q", path, values[path], want)
		}
	}

	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	head := tree.Tool("0")
	if head == nil || head.HasFeeder() || head.Feeder == nil || !head.Feeder.SlotCountKnown || head.Feeder.SlotCount != 0 {
		t.Fatalf("expected confirmed no feeder on head 0, got %+v", head)
	}
	if head.Material == nil || *head.Material != "PLA" || head.Reported == nil || head.Reported.Type != "PLA" || head.Reported.ColorRGBA != "#0D6284FF" {
		t.Fatalf("expected external material on head 0 with no feeder, got mat=%v reported=%+v", head.Material, head.Reported)
	}
	if len(tree.Slots("0")) != 0 || len(tree.Tools) != 1 {
		t.Fatalf("expected all AMS slots cleared, got tools=%v", tree.Tools)
	}
	encoded, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Tools map[string]map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if val, present := decoded.Tools["0"]["feeder"]; !present || val != nil {
		t.Fatalf("head 0 feeder = %v (present=%v), want null", val, present)
	}
	if decoded.Tools["0"]["material_package_instance"] == nil {
		t.Fatalf("expected material_package_instance on head 0 with no feeder: %s", encoded)
	}

	// External active while AMS units are still attached: keep head 0 material empty,
	// publish external metadata only under /bambu/external_spool/....
	patches, _, _, err = parser.Parse(x1cIdleFrame("RUNNING", 31, "254"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	head = tree.Tool("0")
	if !head.HasFeeder() || head.Feeder.SlotCount != 8 || head.Material != nil || head.Reported != nil {
		t.Fatalf("head 0 with feeder must not carry material: %+v", head)
	}
	if string(state[x1cExternalSpoolBase+"/active"]) != "true" ||
		string(state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation]) != `"PLA"` ||
		string(state[x1cExternalSpoolBase+"/"+connectorapi.MaterialColor]) != `"#0D6284FF"` {
		t.Fatalf("external metadata missing when AMS attached: %s", state)
	}
	for _, id := range tree.Slots("0") {
		if slot := tree.Tool(id); slot.Active == nil || *slot.Active {
			t.Fatalf("AMS slot %s should be inactive while external is active: %+v", id, slot)
		}
	}

	// Repeated external full frame on a fresh parser sweeps only managed paths (56, never 300+),
	// and a second identical frame emits zero AMS patches.
	fresh := NewStandard(x1cOptions())
	first, full, _, err := fresh.Parse(x1cExternalRunningFrame())
	if err != nil || !full {
		t.Fatalf("fresh external parse failed: full=%v err=%v", full, err)
	}
	if got := countX1CAMSPaths(first); got != 56 {
		t.Fatalf("first external sweep emitted %d managed AMS patches, want 56", got)
	}
	second, full, _, err := fresh.Parse(x1cExternalRunningFrame())
	if err != nil || !full {
		t.Fatalf("second external parse failed: full=%v err=%v", full, err)
	}
	if got := countX1CAMSPaths(second); got != 0 {
		t.Fatalf("repeated external full emitted %d AMS patches, want 0", got)
	}
}

func TestX1CStableIndexingRegardlessOfArrayOrder(t *testing.T) {
	frame := []byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams_exist_bits":"3","tray_exist_bits":"ff","tray_now":"255","ams":[{"id":"1","tray":[{"id":"3","tray_type":"PLA","tray_color":"B39B84FF"},{"id":"2","tray_type":"ABS","tray_color":"AF1685FF"},{"id":"1","tray_type":"PLA","tray_color":"3F5443FF"},{"id":"0","tray_type":"PLA","tray_color":"F9C1BDFF"}]},{"id":"0","tray":[{"id":"3","tray_type":"TPU","tray_color":"000000FF"},{"id":"2","tray_type":"ASA","tray_color":"111111FF"},{"id":"1","tray_type":"PETG","tray_color":"222222FF"},{"id":"0","tray_type":"PA","tray_color":"333333FF"}]}]}}}`)
	parser := NewStandard(x1cOptions())
	patches, full, _, err := parser.Parse(frame)
	if err != nil || !full {
		t.Fatalf("parse failed: full=%v err=%v", full, err)
	}
	state := make(map[string]json.RawMessage)
	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	want := map[connectorapi.ToolID]string{
		"0.0": "PA", "0.1": "PETG", "0.2": "ASA", "0.3": "TPU",
		"0.4": "PLA", "0.5": "PLA", "0.6": "ABS", "0.7": "PLA",
	}
	for id, mat := range want {
		slot := tree.Tool(id)
		if slot == nil || slot.Material == nil || *slot.Material != mat {
			t.Fatalf("slot %s = %+v, want %s", id, slot, mat)
		}
	}
}

// TestX1CSyntheticTrayNowSelection exercises global tray_now values 0..7; offline
// retest captures confirm 1 (A2->0.1), 5 (B2->0.5), 6 (B3->0.6), and 255 (none),
// while 0, 2, 3, 4, and 7 remain unverified on hardware.
func TestX1CSyntheticTrayNowSelection(t *testing.T) {
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)
	patches, _, _, err := parser.Parse(x1cAllOccupiedFrame("255"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)

	for selected := range 8 {
		delta := []byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"` + strconv.Itoa(selected) + `"}}}`)
		patches, full, status, err := parser.Parse(delta)
		if err != nil || full || !status {
			t.Fatalf("tray_now=%d failed: full=%v status=%v err=%v", selected, full, status, err)
		}
		applyState(state, patches)
		tree := connectorapi.ReadTools(state)
		wantID := connectorapi.HeadID(0).Slot(selected)
		if tree.Active != wantID {
			t.Fatalf("tray_now=%d tree.Active = %q, want %q", selected, tree.Active, wantID)
		}
		for slot := range 8 {
			id := connectorapi.HeadID(0).Slot(slot)
			if got := tree.IsActive(id); got != (slot == selected) {
				t.Fatalf("tray_now=%d slot %s active = %v, want %v", selected, id, got, slot == selected)
			}
		}
		if string(state[x1cExternalSpoolBase+"/active"]) != "false" {
			t.Fatalf("tray_now=%d left external active", selected)
		}
		if _, exists := state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation]; exists {
			t.Fatalf("tray_now=%d leaked external material", selected)
		}
	}

	// Clearing occupancy of the currently selected slot (bit 7 -> 0) invalidates the stale selection.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_exist_bits":"7f"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	if tree.Active != "0" || tree.Tool("0.7").Active != nil || *tree.Tool("0.7").Material != connectorapi.NoMaterial {
		t.Fatalf("emptied selected slot stayed active: active=%q 0.7=%+v", tree.Active, tree.Tool("0.7"))
	}

	// Explicitly selecting a known-empty slot is suppressed.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"7"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if tree = connectorapi.ReadTools(state); tree.Active != "0" || tree.Tool("0.7").Active != nil {
		t.Fatalf("empty slot selection was not suppressed: active=%q 0.7=%+v", tree.Active, tree.Tool("0.7"))
	}

	// Switch to external (254) using preserved vt_tray from initial snapshot, then back to none (255).
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"254"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Active != "0" || string(state[x1cExternalSpoolBase+"/active"]) != "true" ||
		string(state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation]) != `"PLA"` ||
		tree.Tool("0").Material != nil {
		t.Fatalf("unexpected external transition with attached AMS: active=%q state=%s", tree.Active, state)
	}

	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"255"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Active != "0" || string(state[x1cExternalSpoolBase+"/active"]) != "false" ||
		state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation] != nil {
		t.Fatalf("unexpected none transition: active=%q state=%s", tree.Active, state)
	}
}

func TestX1CDetachedAndReducedTopology(t *testing.T) {
	// Unit 0 detached while unit 1 stays attached: preserve 0.4..0.7 indices and disable 0.0..0.3.
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)
	unit1Only := []byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams_exist_bits":"2","tray_exist_bits":"f0","tray_now":"5","ams":[{"id":"1","tray":[{"id":"0","tray_type":"PLA","tray_color":"F9C1BDFF"},{"id":"1","tray_type":"PLA","tray_color":"3F5443FF"},{"id":"2","tray_type":"ABS","tray_color":"AF1685FF"},{"id":"3","tray_type":"PLA","tray_color":"B39B84FF"}]}]}}}`)
	patches, _, _, err := parser.Parse(unit1Only)
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	if tree.Tool("0").Feeder.SlotCount != 8 || tree.Active != "0.5" {
		t.Fatalf("unit1-only header: slot_count=%d active=%q", tree.Tool("0").Feeder.SlotCount, tree.Active)
	}
	for slot := range 4 {
		id := connectorapi.HeadID(0).Slot(slot)
		tool := tree.Tool(id)
		if tool == nil || !tool.Disabled || tree.Live(id) {
			t.Fatalf("detached slot %s should be disabled and not live: %+v", id, tool)
		}
	}
	for slot := 4; slot < 8; slot++ {
		id := connectorapi.HeadID(0).Slot(slot)
		if !tree.Live(id) {
			t.Fatalf("attached unit 1 slot %s should be live", id)
		}
	}
	encoded, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Tools map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if val, present := decoded.Tools["0.0"]; !present || val != nil {
		t.Fatalf("detached slot 0.0 marshaled as %v (present=%v), want null", val, present)
	}

	// Selection pointing at detached unit 0 must be suppressed.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Active != "0" || tree.Tool("0.5").Active != nil || state[x1cExternalSpoolBase+"/active"] != nil {
		t.Fatalf("stale detached selection was not suppressed: active=%q slot0.5=%+v state=%s", tree.Active, tree.Tool("0.5"), state)
	}

	// Both units -> reduce to unit 0 only while unit 1 slot 5 was selected.
	patches, _, _, err = parser.Parse(x1cIdleFrame("IDLE", 30, "5"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"ams_exist_bits":"1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Tool("0").Feeder.SlotCount != 4 || tree.Active != "0" {
		t.Fatalf("reduced topology: slot_count=%d active=%q", tree.Tool("0").Feeder.SlotCount, tree.Active)
	}
	for slot := 4; slot < 8; slot++ {
		if tree.Tool(connectorapi.HeadID(0).Slot(slot)) != nil {
			t.Fatalf("removed slot 0.%d still in tree", slot)
		}
	}
	if tree.Tool("0.0").Active != nil || state[x1cExternalSpoolBase+"/active"] != nil {
		t.Fatalf("stale selection from removed unit was not cleared: %s", state)
	}

	// Reattach unit 1 without tray_exist_bits or tray_now: old occupancy, colors, and selection stay cleared.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"ams_exist_bits":"3","ams":[{"id":"1","tray":[{"id":"0","tray_type":"PETG"}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Active != "0" || tree.Tool("0.4").Material == nil || *tree.Tool("0.4").Material != "PETG" ||
		tree.Tool("0.4").Reported.ColorRGBA != "" || tree.Tool("0.5").Material != nil || tree.Tool("0.5").Reported != nil {
		t.Fatalf("reattached unit resurrected stale state: active=%q 0.4=%+v 0.5=%+v", tree.Active, tree.Tool("0.4"), tree.Tool("0.5"))
	}

	// Deltas must never infer topology from a partial or empty unit list when ams_exist_bits is omitted.
	deltaParser := NewStandard(x1cOptions())
	deltaState := make(map[string]json.RawMessage)
	patches, _, _, err = deltaParser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(deltaState, patches)
	for _, partial := range []string{
		`{"print":{"command":"push_status","msg":1,"ams":{"ams":[{"id":"1","tray":[{"id":"0","tray_type":"PLA"}]}]}}}`,
		`{"print":{"command":"push_status","msg":1,"ams":{"ams":[],"tray_now":"254"},"vt_tray":{"id":"255","tray_type":"PLA","tray_color":"0D6284FF"}}}`,
	} {
		patches, _, _, err = deltaParser.Parse([]byte(partial))
		if err != nil {
			t.Fatal(err)
		}
		applyState(deltaState, patches)
		tree = connectorapi.ReadTools(deltaState)
		if tree.Tool("0").Feeder != nil || len(tree.Slots("0")) != 0 || tree.Tool("0").Material != nil {
			t.Fatalf("delta %s inferred topology: head=%+v tools=%v", partial, tree.Tool("0"), tree.Tools)
		}
	}

	// Reconnect with a fresh parser receiving a reduced external-feed snapshot clears retained state.
	reconnected := NewStandard(x1cOptions())
	patches, full, _, err := reconnected.Parse(x1cExternalRunningFrame())
	if err != nil || !full {
		t.Fatalf("reconnect parse failed: full=%v err=%v", full, err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Tool("0").Feeder.SlotCount != 0 || len(tree.Slots("0")) != 0 || len(tree.Tools) != 1 {
		t.Fatalf("reconnect reduced snapshot left stale slots: %+v", tree.Tools)
	}
}

func TestX1CConservativeDeltasAndUnknownOccupancy(t *testing.T) {
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)

	// Unknown occupancy: empty tray entries must not invent NoMaterial.
	// Colors without a valid material and placeholder colors are rejected.
	initial := []byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams":[{"id":"0","tray":[{"id":"0"},{"id":"1","tray_type":"PLA","tray_color":"BAD"},{"id":"2","tray_color":"112233"},{"id":"3","tray_type":"---","tray_color":"00000000"}]}]}}}`)
	patches, _, _, err := parser.Parse(initial)
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	if tree.Tool("0.0").Material != nil || tree.Tool("0.0").Reported != nil {
		t.Fatalf("omitted tray_exist_bits invented occupancy on 0.0: %+v", tree.Tool("0.0"))
	}
	if *tree.Tool("0.1").Material != "PLA" || tree.Tool("0.1").Reported.ColorRGBA != "" {
		t.Fatalf("0.1 invalid color handling wrong: %+v %+v", tree.Tool("0.1"), tree.Tool("0.1").Reported)
	}
	if tree.Tool("0.2").Material != nil || tree.Tool("0.2").Reported != nil {
		t.Fatalf("0.2 color without material leaked: %+v %+v", tree.Tool("0.2"), tree.Tool("0.2").Reported)
	}
	if tree.Tool("0.3").Material != nil || tree.Tool("0.3").Reported != nil {
		t.Fatalf("0.3 placeholder material/color leaked: %+v %+v", tree.Tool("0.3"), tree.Tool("0.3").Reported)
	}

	// Transparent placeholder color 00000000 must be rejected even with a valid material.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"ams":[{"id":"0","tray":[{"id":"1","tray_type":"PLA","tray_color":"00000000"}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if slot := connectorapi.ReadTools(state).Tool("0.1"); *slot.Material != "PLA" || slot.Reported.ColorRGBA != "" {
		t.Fatalf("placeholder color 00000000 was published: %+v", slot.Reported)
	}

	// Invalid vt_tray material with placeholder color must not populate head 0 or external metadata.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"RUNNING","nozzle_temper":220,"bed_temper":60,"ams":{"ams_exist_bits":"0","tray_exist_bits":"0","ams":[],"tray_now":"254"},"vt_tray":{"id":"254","tray_type":"","tray_color":"00000000"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if tree = connectorapi.ReadTools(state); tree.Tool("0").Material != nil || tree.Tool("0").Reported != nil {
		t.Fatalf("placeholder vt_tray leaked to head 0: %+v", tree.Tool("0"))
	}
	if state[x1cExternalSpoolBase+"/"+connectorapi.MaterialColor] != nil {
		t.Fatalf("placeholder vt_tray color leaked: %s", state)
	}

	// Sparse unmarked frame must be ignored.
	if _, full, status, err := parser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"RUNNING","mc_percent":10}}`)); err != nil || full || status {
		t.Fatalf("sparse unmarked frame was accepted: full=%v status=%v err=%v", full, status, err)
	}

	// Confirmed idle frame with known occupancy and materials.
	patches, _, _, err = parser.Parse(x1cIdleFrame("IDLE", 30, "255"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)

	// Delta omitting ams/vt_tray/device preserves prior state.
	before := maps.Clone(state)
	patches, full, status, err := parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"nozzle_temper":31}}`))
	if err != nil || full || !status {
		t.Fatalf("delta parse failed: full=%v status=%v err=%v", full, status, err)
	}
	applyState(state, patches)
	if string(state["/tools/0/nozzle_temp"]) != "31" || string(state[connectorapi.ToolPath("0.1", connectorapi.MaterialAbbreviation)]) != string(before[connectorapi.ToolPath("0.1", connectorapi.MaterialAbbreviation)]) {
		t.Fatalf("delta did not preserve omitted fields: %s", state)
	}

	// Delta: tray_exist_bits bit=0 overrides leftover tray fields -> NoMaterial.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_exist_bits":"f0","ams":[{"id":"0","tray":[{"id":"1","tray_type":"PLA","tray_color":"FFFFFFFF"}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if slot := connectorapi.ReadTools(state).Tool("0.1"); slot.Material == nil || *slot.Material != connectorapi.NoMaterial || slot.Reported != nil {
		t.Fatalf("empty bit did not override tray fields: %+v", slot)
	}

	// Delta: flip bit 1 back to occupied without tray fields -> unknown, never resurrect old PLA/color.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_exist_bits":"f2"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if slot := connectorapi.ReadTools(state).Tool("0.1"); slot.Material != nil || slot.Reported != nil {
		t.Fatalf("re-occupied slot resurrected stale spool: %+v", slot)
	}

	// Delta: material change clears old color; invalid color clears prior valid color; explicit null/empty clears material.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"ams":[{"id":"1","tray":[{"id":"0","tray_type":"ABS"},{"id":"1","tray_color":"NOTHEX"},{"id":"2","tray_type":null,"tray_color":"112233FF"},{"id":"3","tray_type":"","tray_color":"112233FF"}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if *tree.Tool("0.4").Material != "ABS" || tree.Tool("0.4").Reported.ColorRGBA != "" {
		t.Fatalf("material change kept stale color: %+v %+v", tree.Tool("0.4"), tree.Tool("0.4").Reported)
	}
	if *tree.Tool("0.5").Material != "PLA" || tree.Tool("0.5").Reported.ColorRGBA != "" {
		t.Fatalf("invalid color kept stale color: %+v %+v", tree.Tool("0.5"), tree.Tool("0.5").Reported)
	}
	if tree.Tool("0.6").Material != nil || tree.Tool("0.6").Reported != nil {
		t.Fatalf("null material leaked color or retained slot 0.6: %+v %+v", tree.Tool("0.6"), tree.Tool("0.6").Reported)
	}
	if tree.Tool("0.7").Material != nil || tree.Tool("0.7").Reported != nil {
		t.Fatalf("empty material leaked color or retained slot 0.7: %+v %+v", tree.Tool("0.7"), tree.Tool("0.7").Reported)
	}

	// Delta: explicit vt_tray: null clears external spool when active.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":"254"},"vt_tray":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	if string(state[x1cExternalSpoolBase+"/active"]) != "true" ||
		state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation] != nil {
		t.Fatalf("vt_tray null did not clear external material: %s", state)
	}

	// Full snapshot omitting ams, vt_tray, and device.ctc.info.temp clears everything to unknown (null).
	patches, full, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":25,"bed_temper":24}}`))
	if err != nil || !full {
		t.Fatalf("clearing full snapshot failed: full=%v err=%v", full, err)
	}
	values := patchValues(patches)
	for _, cleared := range []string{
		"/temperature/chamber",
		connectorapi.ToolPath("0", connectorapi.FeederSlotCount),
		x1cExternalSpoolBase + "/active",
		connectorapi.ToolPath("0.0", connectorapi.ToolEnabled),
		connectorapi.ToolPath("0.5", connectorapi.MaterialAbbreviation),
	} {
		if values[cleared] != "null" {
			t.Errorf("full snapshot did not clear %s: got %q", cleared, values[cleared])
		}
	}
	applyState(state, patches)
	if tree = connectorapi.ReadTools(state); tree.Tool("0").Feeder != nil || len(tree.Tools) != 1 {
		t.Fatalf("clearing snapshot left feeder or slots: %+v", tree.Tools)
	}
}

func TestX1CInvalidDataBoundsAndChamberTemp(t *testing.T) {
	// Malformed optional AMS / vt_tray / chamber payloads must fail closed without ending monitoring.
	for _, bad := range []struct {
		name      string
		delta     string
		clearAMS  bool
		clearTemp bool
	}{
		{"ams_exist_bad_hex", `"ams":{"ams_exist_bits":"xyz"}`, true, false},
		{"tray_exist_bad_hex", `"ams":{"tray_exist_bits":"not-hex"}`, true, false},
		{"ams_exist_empty", `"ams":{"ams_exist_bits":""}`, true, false},
		{"ams_exist_num", `"ams":{"ams_exist_bits":3}`, true, false},
		{"tray_now_num", `"ams":{"tray_now":254}`, true, false},
		{"ams_units_obj", `"ams":{"ams":{}}`, true, false},
		{"tray_type_num", `"ams":{"ams":[{"id":"0","tray":[{"id":"1","tray_type":123}]}]}`, true, false},
		{"chamber_obj", `"device":{"ctc":{"info":{"temp":{}}}}`, false, true},
		{"chamber_nan", `"device":{"ctc":{"info":{"temp":"NaN"}}}`, false, true},
	} {
		t.Run(bad.name, func(t *testing.T) {
			parser := NewStandard(x1cOptions())
			state := make(map[string]json.RawMessage)
			patches, _, _, err := parser.Parse(x1cIdleFrame("IDLE", 30, "1"))
			if err != nil {
				t.Fatal(err)
			}
			applyState(state, patches)

			patches, full, status, err := parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"nozzle_temper":45,` + bad.delta + `}}`))
			if err != nil || full || !status {
				t.Fatalf("malformed optional frame broke monitoring: full=%v status=%v err=%v", full, status, err)
			}
			applyState(state, patches)
			if string(state["/tools/0/nozzle_temp"]) != "45" {
				t.Fatalf("core nozzle_temp lost: %s", state["/tools/0/nozzle_temp"])
			}
			tree := connectorapi.ReadTools(state)
			if bad.clearAMS {
				if tree.Tool("0").Feeder != nil || len(tree.Slots("0")) != 0 || tree.Active != "0" || state[x1cExternalSpoolBase+"/active"] != nil {
					t.Fatalf("malformed AMS did not fail closed: head=%+v active=%q state=%s", tree.Tool("0"), tree.Active, state)
				}
			}
			if bad.clearTemp {
				if _, exists := state["/temperature/chamber"]; exists {
					t.Fatalf("malformed chamber did not clear: %s", state["/temperature/chamber"])
				}
			}
		})
	}

	// Malformed vt_tray clears stale external material without killing monitoring or AMS slots.
	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)
	for _, bad := range []string{
		`{"id":"255","tray_color":42}`, `{"id":"0","tray_type":"ABS"}`, `{"id":null}`,
	} {
		initial, _, _, err := parser.Parse(x1cIdleFrame("RUNNING", 31, "254"))
		if err != nil {
			t.Fatal(err)
		}
		applyState(state, initial)
		frame := `{"print":{"command":"push_status","msg":1,"nozzle_temper":50,"vt_tray":` + bad + `}}`
		updates, _, status, err := parser.Parse([]byte(frame))
		if err != nil || !status {
			t.Fatalf("malformed vt_tray broke monitoring: status=%v err=%v", status, err)
		}
		applyState(state, updates)
		if string(state["/tools/0/nozzle_temp"]) != "50" || len(connectorapi.ReadTools(state).Slots("0")) != 8 ||
			state[x1cExternalSpoolBase+"/"+connectorapi.MaterialAbbreviation] != nil {
			t.Fatalf("malformed vt_tray %s left inconsistent state: %s", bad, state)
		}
	}

	// Invalid / out-of-range tray_now suppresses stale selection without crashing.
	patches, _, _, err := parser.Parse(x1cIdleFrame("IDLE", 30, "1"))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	for _, trayNow := range []string{`"8"`, `"253"`, `"01"`, `"-1"`, `"bad"`, `null`} {
		patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","msg":1,"ams":{"tray_now":` + trayNow + `}}}`))
		if err != nil {
			t.Fatalf("tray_now=%s returned error: %v", trayNow, err)
		}
		applyState(state, patches)
		if tree := connectorapi.ReadTools(state); tree.Active != "0" || tree.Tool("0.1").Active != nil {
			t.Fatalf("tray_now=%s did not suppress stale selection: active=%q slot=%+v", trayNow, tree.Active, tree.Tool("0.1"))
		}
	}

	// High bits and non-canonical/out-of-range IDs are bounded; duplicates (including 3x) clear ambiguous slots.
	bounded := []byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams_exist_bits":"7","tray_exist_bits":"ff03","tray_now":"255","ams":[{"id":"0","tray":[{"id":"0","tray_type":"PLA"},{"id":"0","tray_type":"ABS"},{"id":"0","tray_type":"PETG"},{"id":"1","tray_type":"` + strings.Repeat("X", 65) + `"},{"id":"2","tray_type":"PLA\u0000"},{"id":"4","tray_type":"PETG"},{"id":"00","tray_type":"PETG"}]},{"id":"1","tray":[{"id":"0","tray_type":"PLA"}]},{"id":"1","tray":[{"id":"0","tray_type":"ABS"}]},{"id":"1","tray":[{"id":"0","tray_type":"PETG"}]},{"id":"2","tray":[{"id":"0","tray_type":"PLA"}]},{"id":"00","tray":[{"id":"0","tray_type":"PLA"}]}]},"vt_tray":{"id":"0","tray_type":"TPU","tray_color":"112233FF"}}}`)
	patches, _, _, err = parser.Parse(bounded)
	if err != nil {
		t.Fatal(err)
	}
	assertNoForbiddenX1CPaths(t, patches)
	applyState(state, patches)
	tree := connectorapi.ReadTools(state)
	if tree.Tool("0").Feeder.SlotCount != 8 || len(tree.Slots("0")) != 8 {
		t.Fatalf("expected bounded 8 slots, got %v", tree.Slots("0"))
	}
	for _, id := range []connectorapi.ToolID{"0.0", "0.1", "0.4", "0.5", "0.6", "0.7"} {
		if slot := tree.Tool(id); slot.Material != nil || slot.Reported != nil {
			t.Fatalf("ambiguous/invalid slot %s retained data: %+v %+v", id, slot, slot.Reported)
		}
	}
	if slot := tree.Tool("0.2"); slot.Material == nil || *slot.Material != connectorapi.NoMaterial || slot.Reported != nil {
		t.Fatalf("empty slot 0.2 with control-char material should be NoMaterial with no reported data: %+v %+v", slot, slot.Reported)
	}

	// Unsupported-only unit bit (unit 2 only) leaves A/B topology unknown, not slot_count 0,
	// and must not publish external material onto head 0.
	patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams_exist_bits":"4","tray_now":"254"},"vt_tray":{"id":"255","tray_type":"PLA","tray_color":"0D6284FF"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	applyState(state, patches)
	tree = connectorapi.ReadTools(state)
	if tree.Tool("0").Feeder != nil || tree.Tool("0").Material != nil || len(tree.Slots("0")) != 0 {
		t.Fatalf("ams_exist_bits=4 should leave topology unknown with no head material: head=%+v tools=%v", tree.Tool("0"), tree.Tools)
	}

	// Fresh parser receiving only an out-of-range unit id without ams_exist_bits must not claim slot_count 0.
	fresh := NewStandard(x1cOptions())
	patches, _, _, err = fresh.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,"ams":{"ams":[{"id":"2","tray":[{"id":"0","tray_type":"PLA"}]}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := patchValues(patches)[connectorapi.ToolPath("0", connectorapi.FeederSlotCount)]; got != "null" {
		t.Fatalf("out-of-range unit without bitmask set slot_count=%q, want null", got)
	}

	// Chamber temp accepts plausible unpacked values, rejects packed/sentinel/out-of-range, and ignores chamber_temper/ctt.
	for _, tc := range []struct {
		body string
		want string
	}{
		{`"chamber_temper":45,"ctt":55`, "null"},
		{`"device":{"ctc":{"info":{"temp":0}}}`, "0"},
		{`"device":{"ctc":{"info":{"temp":30}}}`, "30"},
		{`"device":{"ctc":{"info":{"temp":120}}}`, "120"},
		{`"device":{"ctc":{"info":{"temp":3932207}}}`, "null"},
		{`"device":{"ctc":{"info":{"temp":65535}}}`, "null"},
		{`"device":{"ctc":{"info":{"temp":-1}}}`, "null"},
		{`"device":{"ctc":{"info":{"temp":121}}}`, "null"},
		{`"device":{"ctc":{"info":{"temp":null}}}`, "null"},
	} {
		patches, _, _, err = parser.Parse([]byte(`{"print":{"command":"push_status","gcode_state":"IDLE","nozzle_temper":30,"bed_temper":25,` + tc.body + `}}`))
		if err != nil {
			t.Fatalf("%s failed: %v", tc.body, err)
		}
		values := patchValues(patches)
		if values["/temperature/chamber"] != tc.want {
			t.Errorf("%s: /temperature/chamber = %q, want %q", tc.body, values["/temperature/chamber"], tc.want)
		}
		if _, exists := values["/temperature/chamber_target"]; exists {
			t.Errorf("%s: unexpectedly emitted /temperature/chamber_target", tc.body)
		}
	}
}

func TestX1CIsolationFromOtherModels(t *testing.T) {
	for name, opts := range map[string]StandardOptions{
		"a1_mini": {SingleNozzle: true},
		"p2s":     {SingleNozzle: true, AllowUnmarkedSnapshot: true, PackedTemps: true},
		"x1":      {SingleNozzle: true, AllowUnmarkedSnapshot: true},
	} {
		t.Run(name, func(t *testing.T) {
			parser := NewStandard(opts)
			for _, frame := range [][]byte{x1cIdleFrame("IDLE", 30, "255"), x1cExternalRunningFrame()} {
				if !opts.AllowUnmarkedSnapshot {
					frame = []byte(strings.Replace(string(frame), `"command":"push_status",`, `"command":"push_status","msg":0,`, 1))
				}
				patches, full, status, err := parser.Parse(frame)
				if err != nil || !full || !status {
					t.Fatalf("parse failed: full=%v status=%v err=%v", full, status, err)
				}
				for _, patch := range patches {
					if patch.Path == "/temperature/chamber" ||
						strings.HasPrefix(patch.Path, "/bambu/external_spool") ||
						strings.HasPrefix(patch.Path, "/tools/0/feeder/") ||
						strings.HasPrefix(patch.Path, "/tools/0/material_package_instance/") ||
						strings.HasPrefix(patch.Path, "/tools/0.") {
						t.Errorf("non-X1C profile emitted X1C path %s = %s", patch.Path, patch.Value)
					}
				}
			}
		})
	}
}

func mutateX1CFrame(t *testing.T, base []byte, fn func(p, ams map[string]any)) []byte {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(base, &env); err != nil {
		t.Fatal(err)
	}
	p := env["print"].(map[string]any)
	ams := p["ams"].(map[string]any)
	fn(p, ams)
	out, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestX1CAMSRetestA2ToB2RetryPauseResumeFinish(t *testing.T) {
	a2Frame := fixture(t, "x1c-ams-a2-running.synthetic.json")
	pauseFrame := fixture(t, "x1c-ams-b2-pause-hms.synthetic.json")
	resumedFrame := fixture(t, "x1c-ams-b2-resumed.synthetic.json")
	finishFrame := fixture(t, "x1c-ams-finish.synthetic.json")
	wantHMS := `[{"attr":117534720,"code":131074}]`
	transientHMS := `[{"attr":201327360,"code":196619}]`

	checkTree := func(t *testing.T, state map[string]json.RawMessage, wantActive connectorapi.ToolID) {
		t.Helper()
		if got := string(state[x1cExternalSpoolBase+"/active"]); got != "false" {
			t.Fatalf("external_spool/active = %q, want false", got)
		}
		for _, member := range x1cMaterialMembers {
			if _, exists := state[x1cExternalSpoolBase+"/"+member]; exists {
				t.Fatalf("unloaded vt_tray leaked to external_spool/%s: %s", member, state[x1cExternalSpoolBase+"/"+member])
			}
			if _, exists := state[connectorapi.ToolPath("0", member)]; exists {
				t.Fatalf("unloaded vt_tray leaked to head 0 %s: %s", member, state[connectorapi.ToolPath("0", member)])
			}
		}
		tree := connectorapi.ReadTools(state)
		head := tree.Tool("0")
		if head == nil || !head.HasFeeder() || head.Feeder.SlotCount != 8 ||
			head.Feeder.Model != "" || head.Feeder.Type != "" || head.Material != nil || head.Reported != nil {
			t.Fatalf("unexpected head 0: %+v feeder=%+v", head, head.Feeder)
		}
		if tree.Active != wantActive {
			t.Fatalf("tree.Active = %q, want %q", tree.Active, wantActive)
		}
		occupied := map[connectorapi.ToolID]struct{ mat, color string }{
			"0.1": {"PLA", "#112233FF"},
			"0.5": {"PETG", "#445566FF"},
			"0.6": {"ABS", "#778899FF"},
		}
		for slot := range 8 {
			id := connectorapi.HeadID(0).Slot(slot)
			tool := tree.Tool(id)
			if tool == nil || tool.Disabled || !tree.Live(id) || tool.Type != connectorapi.ToolTypeFeederSlot {
				t.Fatalf("slot %s unexpected metadata: %+v", id, tool)
			}
			wantSlotActive := wantActive == id
			if tool.Active == nil || *tool.Active != wantSlotActive {
				t.Fatalf("slot %s active = %v, want %v", id, tool.Active, wantSlotActive)
			}
			if want, ok := occupied[id]; ok {
				if tool.Material == nil || *tool.Material != want.mat ||
					tool.Reported == nil || tool.Reported.Type != want.mat || tool.Reported.ColorRGBA != want.color ||
					tool.Reported.InstanceUUID != "" || tool.Reported.PackageUUID != "" || tool.Reported.MaterialUUID != "" ||
					tool.Reported.FullWeight != nil || tool.Reported.NominalFullWeight != nil || len(tool.Reported.Properties) != 0 {
					t.Fatalf("slot %s unexpected material/reported: mat=%v reported=%+v", id, tool.Material, tool.Reported)
				}
			} else if tool.Material == nil || *tool.Material != connectorapi.NoMaterial || tool.Reported != nil {
				t.Fatalf("empty slot %s unexpected state: mat=%v reported=%+v", id, tool.Material, tool.Reported)
			}
			if tool.ConsumedWeight != nil || tool.OdometerID != nil || tool.OdometerE != nil || tool.OdometerWeight != nil {
				t.Fatalf("slot %s unexpectedly wrote odometer/consumed_weight: %+v", id, tool)
			}
		}
	}

	parser := NewStandard(x1cOptions())
	state := make(map[string]json.RawMessage)
	apply := func(t *testing.T, p *Standard, frame []byte, wantState, wantJobState, wantOutcome, wantJobID, wantPE, wantHMSJSON string, wantActive connectorapi.ToolID) {
		t.Helper()
		patches, full, status, err := p.Parse(frame)
		if err != nil || !full || !status {
			t.Fatalf("parse failed: full=%v status=%v err=%v", full, status, err)
		}
		assertNoForbiddenX1CPaths(t, patches)
		applyState(state, patches)
		if got := string(state["/state"]); got != `"`+wantState+`"` {
			t.Fatalf("/state = %q, want %q", got, wantState)
		}
		if got := string(state[connectorapi.JobStatePath]); got != `"`+wantJobState+`"` {
			t.Fatalf("/job/state = %q, want %q", got, wantJobState)
		}
		if got := string(state[connectorapi.JobOutcomePath]); got != wantOutcome {
			t.Fatalf("/job/outcome = %q, want %q", got, wantOutcome)
		}
		if got := string(state[connectorapi.JobIDPath]); got != `"`+wantJobID+`"` {
			t.Fatalf("/job/id = %q, want %q", got, wantJobID)
		}
		if got := string(state["/bambu/print_error"]); got != wantPE {
			t.Fatalf("/bambu/print_error = %q, want %q", got, wantPE)
		}
		if got := string(state["/bambu/hms"]); got != wantHMSJSON {
			t.Fatalf("/bambu/hms = %q, want %q", got, wantHMSJSON)
		}
		checkTree(t, state, wantActive)
	}

	// Prior FINISH job toggles B2/B3/none without changing job identity or outcome.
	for _, step := range []struct {
		trayNow string
		active  connectorapi.ToolID
	}{
		{"255", "0"},
		{"5", "0.5"},
		{"255", "0"},
		{"6", "0.6"},
		{"255", "0"},
	} {
		frame := mutateX1CFrame(t, finishFrame, func(p, ams map[string]any) {
			p["task_id"] = "3003"
			ams["tray_now"] = step.trayNow
			ams["tray_tar"] = "255"
			ams["tray_pre"] = step.trayNow
		})
		apply(t, parser, frame, "FINISHED", "FINISHED", `"finished"`, "task:3003", "0", "[]", step.active)
	}

	// Non-status command replies interleaved before job start are ignored cleanly.
	for _, nonStatus := range []string{
		`{"print":{"command":"project_file","result":"success","task_id":"0","subtask_id":"0"}}`,
		`{"print":{"command":"gcode_line","result":"success"}}`,
		`{"system":{"command":"get_access_code","result":"success"}}`,
	} {
		if _, full, status, err := parser.Parse([]byte(nonStatus)); err != nil || full || status {
			t.Fatalf("non-status frame %s was not ignored: full=%v status=%v err=%v", nonStatus, full, status, err)
		}
	}

	// New job starts with tray_now=255, targets A2 (1), then loads A2 (0.1).
	startNone := mutateX1CFrame(t, a2Frame, func(p, ams map[string]any) {
		p["mc_percent"] = 0
		p["mc_remaining_time"] = 0
		p["layer_num"] = 0
		ams["tray_now"] = "255"
		ams["tray_tar"] = "1"
		ams["tray_pre"] = "255"
		p["ams_status"] = 258
	})
	apply(t, parser, startNone, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0")
	apply(t, parser, a2Frame, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.1")

	// Restart mid-print on A2 preserves task:4004 and 0.1.
	parser = NewStandard(x1cOptions())
	apply(t, parser, a2Frame, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.1")

	// Transient HMS while RUNNING keeps PRINTING and clears cleanly back to [].
	hmsRunning := mutateX1CFrame(t, a2Frame, func(p, _ map[string]any) {
		p["hms"] = []map[string]int{{"attr": 201327360, "code": 196619}}
	})
	apply(t, parser, hmsRunning, "PRINTING", "PRINTING", "", "task:4004", "0", transientHMS, "0.1")
	apply(t, parser, a2Frame, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.1")

	// Setting tray_tar=5 while tray_now=1 stays on A2 (0.1) instead of jumping early.
	targetingB2 := mutateX1CFrame(t, a2Frame, func(p, ams map[string]any) {
		ams["tray_now"] = "1"
		ams["tray_tar"] = "5"
		ams["tray_pre"] = "1"
		p["ams_status"] = 258
		p["mc_percent"] = 82
		p["layer_num"] = 9
		p["mc_remaining_time"] = 2
	})
	apply(t, parser, targetingB2, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.1")

	// Six retry cycles toggling tray_now 255 <-> 5 while tray_tar remains 5.
	for range 6 {
		retryUnload := mutateX1CFrame(t, targetingB2, func(p, ams map[string]any) {
			ams["tray_now"] = "255"
			p["ams_status"] = 261
		})
		retryLoad := mutateX1CFrame(t, targetingB2, func(p, ams map[string]any) {
			ams["tray_now"] = "5"
			p["ams_status"] = 261
		})
		apply(t, parser, retryUnload, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0")
		apply(t, parser, retryLoad, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.5")
	}

	// Pre-pause RUNNING frame carries HMS feed failure before gcode_state flips to PAUSE.
	prePause := mutateX1CFrame(t, pauseFrame, func(p, _ map[string]any) {
		p["gcode_state"] = "RUNNING"
		p["print_error"] = 0
		p["err"] = "0"
		p["ap_err"] = 0
		p["mc_print_stage"] = "2"
	})
	apply(t, parser, prePause, "PRINTING", "PRINTING", "", "task:4004", "0", wantHMS, "0.5")

	// PAUSE frame maps to PAUSED with print_error and HMS preserved and no terminal outcome.
	apply(t, parser, pauseFrame, "PAUSED", "PAUSED", "", "task:4004", "117538822", wantHMS, "0.5")
	if got := string(state["/bambu/gcode_state"]); got != `"PAUSE"` {
		t.Fatalf("/bambu/gcode_state = %q, want PAUSE", got)
	}

	// Restart while still paused preserves PAUSED, error/HMS, 0.5, and job identity.
	parser = NewStandard(x1cOptions())
	apply(t, parser, pauseFrame, "PAUSED", "PAUSED", "", "task:4004", "117538822", wantHMS, "0.5")

	// Full RUNNING frame omitting print_error and hms clears stale error/HMS to null.
	clearedOmitted := mutateX1CFrame(t, resumedFrame, func(p, _ map[string]any) {
		delete(p, "print_error")
		delete(p, "hms")
	})
	apply(t, parser, clearedOmitted, "PRINTING", "PRINTING", "", "task:4004", "", "", "0.5")

	// Restart after resuming on B2 preserves job identity and clears error/HMS to 0/[].
	parser = NewStandard(x1cOptions())
	apply(t, parser, resumedFrame, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0.5")
	if string(state[connectorapi.JobProgressPath]) != "98" || string(state[connectorapi.JobTimeRemainingPath]) != "0" {
		t.Fatalf("unexpected resumed progress/eta: progress=%s remaining=%s",
			state[connectorapi.JobProgressPath], state[connectorapi.JobTimeRemainingPath])
	}

	// Final unload to 255 while RUNNING, then FINISH with same job identity.
	finalUnload := mutateX1CFrame(t, resumedFrame, func(p, ams map[string]any) {
		ams["tray_now"] = "255"
		ams["tray_tar"] = "255"
		ams["tray_pre"] = "255"
		p["ams_status"] = 0
	})
	apply(t, parser, finalUnload, "PRINTING", "PRINTING", "", "task:4004", "0", "[]", "0")
	apply(t, parser, finishFrame, "FINISHED", "FINISHED", `"finished"`, "task:4004", "0", "[]", "0")
	if string(state[connectorapi.JobProgressPath]) != "100" || string(state[connectorapi.JobTimeRemainingPath]) != "0" ||
		string(state["/temperature/chamber"]) != "35" {
		t.Fatalf("unexpected finish readings: progress=%s remaining=%s chamber=%s",
			state[connectorapi.JobProgressPath], state[connectorapi.JobTimeRemainingPath], state["/temperature/chamber"])
	}
}
