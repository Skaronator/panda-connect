package telemetry

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
)

const (
	x1cMaxAMSUnits    = 2
	x1cTraysPerUnit   = 4
	x1cMaxAMSSlots    = x1cMaxAMSUnits * x1cTraysPerUnit
	x1cTrayExternal   = 254
	x1cTrayNone       = 255
	x1cMaxMaterialLen = 64
	x1cMinChamberTemp = 0
	x1cMaxChamberTemp = 120

	x1cExternalSpoolBase = "/bambu/external_spool"
)

var (
	x1cMaterialMembers = [...]string{
		connectorapi.MaterialAbbreviation,
		connectorapi.MaterialType,
		connectorapi.MaterialColor,
	}
	x1cSlotMembers = [...]string{
		connectorapi.ToolEnabled,
		connectorapi.ToolType,
		connectorapi.ToolActive,
		connectorapi.MaterialAbbreviation,
		connectorapi.MaterialType,
		connectorapi.MaterialColor,
	}
)

// opt distinguishes omitted JSON fields from explicit null and typed values.
type opt[T any] struct {
	set   bool
	valid bool
	value T
}

func (o *opt[T]) UnmarshalJSON(raw []byte) error {
	o.set = true
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		o.valid = false
		return nil
	}
	if err := json.Unmarshal(raw, &o.value); err != nil {
		return err
	}
	o.valid = true
	return nil
}

type x1cRawTray struct {
	ID    opt[string] `json:"id"`
	Type  opt[string] `json:"tray_type"`
	Color opt[string] `json:"tray_color"`
}

type x1cRawUnit struct {
	ID    string            `json:"id"`
	Trays opt[[]x1cRawTray] `json:"tray"`
}

type x1cRawAMS struct {
	AMSExistBits  opt[string]       `json:"ams_exist_bits"`
	TrayExistBits opt[string]       `json:"tray_exist_bits"`
	TrayNow       opt[string]       `json:"tray_now"`
	Units         opt[[]x1cRawUnit] `json:"ams"`
}

type x1cTray struct {
	material *string
	color    *string
}

// x1cAMS projects X1 Carbon AMS units 0..1 (head 0 feeder slots 0.0..0.7 via
// 4*unit+local) and external spool metadata (vt_tray when tray_now is "254").
// Global tray_now values 1 (A2->0.1), 5 (B2->0.5), 6 (B3->0.6), and 255 (none)
// are confirmed from offline retest captures; 0, 2, 3, 4, and 7 remain unverified.
type x1cAMS struct {
	unitsKnown bool
	unitExists [x1cMaxAMSUnits]bool
	trayExists [x1cMaxAMSSlots]*bool
	trays      [x1cMaxAMSSlots]x1cTray
	trayNow    *int
	vtTray     x1cTray
	swept      bool
	previous   map[string]json.RawMessage
}

func (x *x1cAMS) resetAMS() {
	x.unitsKnown = false
	x.unitExists = [x1cMaxAMSUnits]bool{}
	x.trayExists = [x1cMaxAMSSlots]*bool{}
	x.trays = [x1cMaxAMSSlots]x1cTray{}
	x.trayNow = nil
}

func (x *x1cAMS) clearUnit(unit int) {
	base := unit * x1cTraysPerUnit
	for local := range x1cTraysPerUnit {
		x.trayExists[base+local] = nil
		x.trays[base+local] = x1cTray{}
	}
}

// parse updates retained X1C AMS and external-spool state. Malformed optional
// payloads fail closed to unknown/cleared state instead of terminating monitoring.
func (x *x1cAMS) parse(amsRaw, vtRaw json.RawMessage, full bool) []connectorapi.StatePatch {
	amsTrim := bytes.TrimSpace(amsRaw)
	vtTrim := bytes.TrimSpace(vtRaw)
	amsPresent := len(amsTrim) > 0
	vtPresent := len(vtTrim) > 0

	if full {
		x.resetAMS()
		x.vtTray = x1cTray{}
	} else if !amsPresent && !vtPresent {
		return nil
	}

	if amsPresent {
		x.applyAMS(amsTrim, full)
	}

	// Suppress stale or invalid selections for unknown, detached, or empty slots.
	if x.trayNow != nil && *x.trayNow < x1cMaxAMSSlots {
		slot := *x.trayNow
		if !x.unitsKnown || !x.unitExists[slot/x1cTraysPerUnit] || (x.trayExists[slot] != nil && !*x.trayExists[slot]) {
			x.trayNow = nil
		}
	}

	if vtPresent {
		x.applyVTTray(vtTrim)
	}

	return x.diff()
}

func (x *x1cAMS) applyAMS(amsTrim []byte, full bool) {
	if bytes.Equal(amsTrim, []byte("null")) {
		x.resetAMS()
		return
	}
	var raw x1cRawAMS
	if err := json.Unmarshal(amsTrim, &raw); err != nil {
		x.resetAMS()
		return
	}
	var amsBits, trayBits uint64
	if raw.AMSExistBits.set && raw.AMSExistBits.valid {
		var err error
		if amsBits, err = parseX1CHexBits(raw.AMSExistBits.value); err != nil {
			x.resetAMS()
			return
		}
	}
	if raw.TrayExistBits.set && raw.TrayExistBits.valid {
		var err error
		if trayBits, err = parseX1CHexBits(raw.TrayExistBits.value); err != nil {
			x.resetAMS()
			return
		}
	}

	if raw.AMSExistBits.set {
		if !raw.AMSExistBits.valid {
			x.unitsKnown = false
			x.unitExists = [x1cMaxAMSUnits]bool{}
			x.trayExists = [x1cMaxAMSSlots]*bool{}
			x.trays = [x1cMaxAMSSlots]x1cTray{}
		} else {
			low := [x1cMaxAMSUnits]bool{amsBits&1 != 0, amsBits&2 != 0}
			highBits := amsBits &^ ((1 << x1cMaxAMSUnits) - 1)
			if !low[0] && !low[1] && highBits != 0 {
				// Unsupported-only units leave A/B topology unknown, not "no feeder".
				x.unitsKnown = false
				x.unitExists = [x1cMaxAMSUnits]bool{}
				x.clearUnit(0)
				x.clearUnit(1)
			} else {
				x.unitsKnown = true
				for unit := range x1cMaxAMSUnits {
					if !low[unit] {
						x.clearUnit(unit)
					}
					x.unitExists[unit] = low[unit]
				}
			}
		}
	} else if full && raw.Units.set && raw.Units.valid {
		// Infer topology from the unit list only on full snapshots, never deltas.
		var listed [x1cMaxAMSUnits]bool
		for _, u := range raw.Units.value {
			if id, ok := parseX1CUnitID(u.ID); ok {
				listed[id] = true
			}
		}
		if len(raw.Units.value) == 0 || listed[0] || listed[1] {
			x.unitsKnown = true
			x.unitExists = listed
		}
	}

	if raw.TrayExistBits.set {
		if !raw.TrayExistBits.valid {
			x.trayExists = [x1cMaxAMSSlots]*bool{}
		} else if x.unitsKnown {
			for slot := range x1cMaxAMSSlots {
				if !x.unitExists[slot/x1cTraysPerUnit] {
					continue
				}
				exists := (trayBits>>slot)&1 != 0
				if !exists {
					x.trays[slot] = x1cTray{}
				}
				x.trayExists[slot] = &exists
			}
		}
	}

	if raw.Units.set && raw.Units.valid && x.unitsKnown {
		var unitCount [x1cMaxAMSUnits]int
		for _, u := range raw.Units.value {
			if id, ok := parseX1CUnitID(u.ID); ok {
				unitCount[id]++
			}
		}
		for unit, count := range unitCount {
			if count > 1 {
				x.clearUnit(unit)
			}
		}
		for _, u := range raw.Units.value {
			unitID, ok := parseX1CUnitID(u.ID)
			if !ok || unitCount[unitID] != 1 || !x.unitExists[unitID] || !u.Trays.set || !u.Trays.valid {
				continue
			}
			if len(u.Trays.value) == 0 {
				base := unitID * x1cTraysPerUnit
				for local := range x1cTraysPerUnit {
					x.trays[base+local] = x1cTray{}
				}
				continue
			}
			var trayCount [x1cTraysPerUnit]int
			for _, tr := range u.Trays.value {
				if tr.ID.set && tr.ID.valid {
					if local, ok := parseX1CTrayID(tr.ID.value); ok {
						trayCount[local]++
					}
				}
			}
			for local, count := range trayCount {
				if count > 1 {
					slot := unitID*x1cTraysPerUnit + local
					x.trayExists[slot] = nil
					x.trays[slot] = x1cTray{}
				}
			}
			for _, tr := range u.Trays.value {
				if !tr.ID.set || !tr.ID.valid {
					continue
				}
				local, ok := parseX1CTrayID(tr.ID.value)
				if !ok || trayCount[local] != 1 {
					continue
				}
				slot := unitID*x1cTraysPerUnit + local
				if x.trayExists[slot] != nil && !*x.trayExists[slot] {
					x.trays[slot] = x1cTray{}
					continue
				}
				applyX1CTray(&x.trays[slot], tr)
			}
		}
	}

	if raw.TrayNow.set {
		if !raw.TrayNow.valid {
			x.trayNow = nil
		} else if val, ok := parseX1CTrayNow(raw.TrayNow.value); ok {
			x.trayNow = &val
		} else {
			x.trayNow = nil
		}
	}
}

func (x *x1cAMS) applyVTTray(vtTrim []byte) {
	if bytes.Equal(vtTrim, []byte("null")) {
		x.vtTray = x1cTray{}
		return
	}
	var vt x1cRawTray
	if err := json.Unmarshal(vtTrim, &vt); err != nil {
		x.vtTray = x1cTray{}
		return
	}
	if vt.ID.set && (!vt.ID.valid || (vt.ID.value != "254" && vt.ID.value != "255")) {
		x.vtTray = x1cTray{}
		return
	}
	applyX1CTray(&x.vtTray, vt)
}

func (x *x1cAMS) diff() []connectorapi.StatePatch {
	head := connectorapi.HeadID(0)
	next := make(map[string]json.RawMessage)
	put := func(path string, value any) {
		raw, _ := json.Marshal(value)
		next[path] = raw
	}

	slotCount := 0
	if x.unitsKnown {
		if x.unitExists[1] {
			slotCount = x1cMaxAMSSlots
		} else if x.unitExists[0] {
			slotCount = x1cTraysPerUnit
		}
		put(connectorapi.ToolPath(head, connectorapi.FeederSlotCount), slotCount)
	}

	if x.trayNow != nil {
		externalActive := *x.trayNow == x1cTrayExternal
		put(x1cExternalSpoolBase+"/active", externalActive)
		if externalActive {
			putX1CTrayMaterial(x.vtTray, func(member string, value any) {
				put(x1cExternalSpoolBase+"/"+member, value)
			})
			// Only publish external material on head 0 when confirmed no feeder exists.
			if x.unitsKnown && slotCount == 0 {
				putX1CTrayMaterial(x.vtTray, func(member string, value any) {
					put(connectorapi.ToolPath(head, member), value)
				})
			}
		}
	}

	for slot := range x1cMaxAMSSlots {
		if !x.unitsKnown || slot >= slotCount {
			continue
		}
		child := head.Slot(slot)
		if !x.unitExists[slot/x1cTraysPerUnit] {
			// Unit 0 detached while unit 1 remains attached: keep stable 0.4..0.7 indices
			// and disable 0.0..0.3 without other members.
			put(connectorapi.ToolPath(child, connectorapi.ToolEnabled), false)
			continue
		}
		put(connectorapi.ToolPath(child, connectorapi.ToolEnabled), true)
		put(connectorapi.ToolPath(child, connectorapi.ToolType), connectorapi.ToolTypeFeederSlot)
		if x.trayNow != nil {
			put(connectorapi.ToolPath(child, connectorapi.ToolActive), *x.trayNow == slot)
		}
		if x.trayExists[slot] != nil && !*x.trayExists[slot] {
			put(connectorapi.ToolPath(child, connectorapi.MaterialAbbreviation), connectorapi.NoMaterial)
			continue
		}
		putX1CTrayMaterial(x.trays[slot], func(member string, value any) {
			put(connectorapi.ToolPath(child, member), value)
		})
	}

	var patches []connectorapi.StatePatch
	nulls := make(map[string]struct{})
	for path := range x.previous {
		if _, ok := next[path]; !ok {
			nulls[path] = struct{}{}
		}
	}
	if !x.swept {
		// On the first full frame of a session, sweep only the paths this driver owns
		// so host state retained across a reconnect is cleared without touching unrelated members.
		x.swept = true
		addNull := func(path string) {
			if _, ok := next[path]; !ok {
				nulls[path] = struct{}{}
			}
		}
		addNull(connectorapi.ToolPath(head, connectorapi.FeederSlotCount))
		addNull(x1cExternalSpoolBase + "/active")
		for _, member := range x1cMaterialMembers {
			addNull(connectorapi.ToolPath(head, member))
			addNull(x1cExternalSpoolBase + "/" + member)
		}
		for slot := range x1cMaxAMSSlots {
			child := head.Slot(slot)
			for _, member := range x1cSlotMembers {
				addNull(connectorapi.ToolPath(child, member))
			}
		}
	}

	for path := range nulls {
		patches = append(patches, connectorapi.StatePatch{Path: path, Value: json.RawMessage("null")})
	}
	for path, raw := range next {
		if string(x.previous[path]) != string(raw) {
			patches = append(patches, connectorapi.StatePatch{Path: path, Value: raw})
		}
	}
	sort.Slice(patches, func(i, j int) bool { return patches[i].Path < patches[j].Path })
	x.previous = next
	return patches
}

func putX1CTrayMaterial(tray x1cTray, put func(member string, value any)) {
	if tray.material == nil {
		return
	}
	put(connectorapi.MaterialAbbreviation, *tray.material)
	put(connectorapi.MaterialType, *tray.material)
	if tray.color != nil {
		put(connectorapi.MaterialColor, *tray.color)
	}
}

func applyX1CTray(dst *x1cTray, src x1cRawTray) {
	if src.Type.set {
		if !src.Type.valid {
			*dst = x1cTray{}
			return
		}
		mat, ok := cleanX1CMaterial(src.Type.value)
		if !ok {
			*dst = x1cTray{}
			return
		}
		if dst.material == nil || *dst.material != mat {
			*dst = x1cTray{}
		}
		dst.material = &mat
	}
	if src.Color.set {
		if dst.material == nil || !src.Color.valid {
			dst.color = nil
			return
		}
		if color, ok := cleanX1CColor(src.Color.value); ok {
			dst.color = &color
		} else {
			dst.color = nil
		}
	}
}

// parseX1CChamberTemp decodes unpacked print.device.ctc.info.temp.
// Malformed, packed, sentinel, or out-of-range readings clear to unknown instead of erroring.
func parseX1CChamberTemp(deviceRaw json.RawMessage) (present bool, temp *numeric) {
	deviceTrim := bytes.TrimSpace(deviceRaw)
	if len(deviceTrim) == 0 || bytes.Equal(deviceTrim, []byte("null")) {
		return false, nil
	}
	var device struct {
		CTC *struct {
			Info *struct {
				Temp opt[numeric] `json:"temp"`
			} `json:"info"`
		} `json:"ctc"`
	}
	if err := json.Unmarshal(deviceTrim, &device); err != nil {
		return true, nil
	}
	if device.CTC == nil || device.CTC.Info == nil || !device.CTC.Info.Temp.set {
		return false, nil
	}
	if !device.CTC.Info.Temp.valid {
		return true, nil
	}
	value := device.CTC.Info.Temp.value
	if value < x1cMinChamberTemp || value > x1cMaxChamberTemp {
		// Reject packed values, sentinels (0xffff), and implausible temperatures.
		return true, nil
	}
	return true, &value
}

func parseX1CHexBits(s string) (uint64, error) {
	if s == "" || len(s) > 16 {
		return 0, errInvalidReport
	}
	value, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, errInvalidReport
	}
	return value, nil
}

func parseX1CUnitID(s string) (int, bool) {
	switch s {
	case "0":
		return 0, true
	case "1":
		return 1, true
	default:
		return 0, false
	}
}

func parseX1CTrayID(s string) (int, bool) {
	switch s {
	case "0", "1", "2", "3":
		return int(s[0] - '0'), true
	default:
		return 0, false
	}
}

func parseX1CTrayNow(s string) (int, bool) {
	switch s {
	case "0", "1", "2", "3", "4", "5", "6", "7":
		return int(s[0] - '0'), true
	case "254":
		return x1cTrayExternal, true
	case "255":
		return x1cTrayNone, true
	default:
		return 0, false
	}
}

func cleanX1CMaterial(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "---" || len(s) > x1cMaxMaterialLen {
		return "", false
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", false
	}
	return s, true
}

func cleanX1CColor(s string) (string, bool) {
	color := "#" + strings.TrimPrefix(s, "#")
	if !connectorapi.ValidColor(color) || (len(color) == 9 && strings.HasSuffix(color, "00")) {
		return "", false
	}
	return color, true
}
