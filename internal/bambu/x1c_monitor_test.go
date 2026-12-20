package bambu

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prusa3d/prusa-connect/sdk/connectorapi"
	"github.com/prusa3d/prusa-connect/sdk/connectorapi/connectorapitest"
	"github.com/prusa3d/prusa-connect/sdk/driverwire"
	"github.com/prusa3d/prusa-connect/sdk/fault"
	"github.com/prusa3d/prusa-connect/sdk/wirerpc"
)

func x1cFake(t *testing.T, report string) *fakePrinter {
	t.Helper()
	return startModelFake(t, "X1C-TEST-001", "x1c-version.synthetic.json", report)
}

func TestX1CMonitorContract(t *testing.T) {
	connectorapitest.RunDriverContract(t, func(t *testing.T) connectorapitest.Subject {
		p := x1cFake(t, "x1c-finish.synthetic.json")
		return connectorapitest.Subject{
			Driver:      NewX1CDriver(time.Second),
			Endpoint:    p.endpoint,
			Connectable: true,
			SafeVerb:    VerbSendStateInfo,
		}
	})
}

func TestX1CMonitorContractOverWire(t *testing.T) {
	connectorapitest.RunDriverContract(t, func(t *testing.T) connectorapitest.Subject {
		p := x1cFake(t, "x1c-finish.synthetic.json")
		wireDriver, _, _, _ := startX1CWire(t, NewX1CDriver(time.Second))
		return connectorapitest.Subject{
			Driver:      wireDriver,
			Endpoint:    p.endpoint,
			Connectable: true,
			SafeVerb:    VerbSendStateInfo,
		}
	})
}

func TestX1CMonitorBaselineAndDialect(t *testing.T) {
	base := X1CBaseline()
	if len(base) != 1 || !base.Has(VerbSendStateInfo) {
		t.Fatalf("unexpected X1C baseline: %v", base)
	}
	// Returned baseline must be a fresh copy.
	delete(base, VerbSendStateInfo)
	if !X1CBaseline().Has(VerbSendStateInfo) {
		t.Fatal("mutating X1CBaseline affected subsequent calls")
	}

	d := X1CDialect()
	if err := connectorapi.ValidateDialect(d); err != nil {
		t.Fatalf("invalid X1C dialect: %v", err)
	}
	if d.Needs != connectorapi.NeedsAddress {
		t.Fatalf("dialect needs = %q, want %q", d.Needs, connectorapi.NeedsAddress)
	}
	if len(d.Models) != 1 || d.Models[0].Model != "X1 Carbon" || d.Models[0].Vendor != "Bambu Lab" {
		t.Fatalf("unexpected dialect models: %+v", d.Models)
	}
	for _, state := range d.States.States {
		if !reflect.DeepEqual(state.Accepts, []connectorapi.Capability{VerbSendStateInfo}) {
			t.Fatalf("state %s accepts %v, want only %s", state.Name, state.Accepts, VerbSendStateInfo)
		}
	}
	for _, tr := range d.States.Transitions {
		if tr.Caused() {
			t.Fatalf("unexpected verb-caused transition: %+v", tr)
		}
	}
}

func TestX1CMonitorConfig(t *testing.T) {
	for _, raw := range []string{
		`{"timeout":"bad"}`,
		`{"timeout":"0s"}`,
		`{"stale_after":"-1s"}`,
		`{"timeout":12}`,
		`{"unknown":true}`,
		`{"timeout":"1s"}{}`,
		`[]`,
	} {
		if _, err := NewX1C(connectorapi.Spec{Config: json.RawMessage(raw)}); !fault.HasCode(err, InvalidConfig.Code()) {
			t.Fatalf("accepted %s: %v", raw, err)
		}
	}
	for _, raw := range []string{``, `null`, `{}`, `{"timeout":"1s","stale_after":"3s"}`} {
		d, err := NewX1C(connectorapi.Spec{Config: json.RawMessage(raw)})
		if err != nil {
			t.Fatalf("rejected %s: %v", raw, err)
		}
		if caps := d.(connectorapi.Outbound).Baseline(); len(caps) != 1 || !caps.Has(VerbSendStateInfo) {
			t.Fatalf("unexpected baseline for %s: %v", raw, caps)
		}
	}
}

func TestX1CMonitorRejectsHostileOptions(t *testing.T) {
	p := x1cFake(t, "x1c-finish.synthetic.json")
	d := NewX1CDriver(time.Second)

	cases := map[string]map[string]string{
		"allow_uploads true":  {"allow_uploads": "true"},
		"allow_uploads false": {"allow_uploads": "false"},
		"print_manifest_file": {"print_manifest_file": "/nonexistent/manifest"},
		"ftps_port":           {"ftps_port": "990"},
		"unknown option":      {"enable_controls": "true"},
		"empty key":           {"": "x"},
		"both pin and ca":     {"ca_file": "/nonexistent/ca.pem"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			opts := maps.Clone(p.endpoint.Options)
			maps.Copy(opts, extra)
			ep := connectorapi.Endpoint{Address: p.endpoint.Address, Options: opts}
			s, err := d.Connect(t.Context(), ep, d.Baseline())
			if s != nil {
				_ = s.Close()
			}
			if !fault.HasCode(err, InvalidConfig.Code()) {
				t.Fatalf("%s: got %v, want InvalidConfig", name, err)
			}
		})
	}
	if p.requests.Load() != 0 {
		t.Fatalf("hostile options contacted printer (%d requests)", p.requests.Load())
	}
}

func TestX1CMonitorRejectsUnexpectedModels(t *testing.T) {
	d := NewX1CDriver(time.Second)
	for name, product := range map[string]string{
		"H3C":          "Bambu Lab H3C",
		"A1 mini":      "Bambu Lab A1 mini",
		"P2S":          "Bambu Lab P2S",
		"unhyphenated": "Bambu Lab X1 Carbon",
		"unknown":      "Unknown Test Model",
	} {
		t.Run(name, func(t *testing.T) {
			p := x1cFake(t, "x1c-finish.synthetic.json")
			p.version = []byte(strings.ReplaceAll(string(p.version), X1CProductName, product))
			s, err := d.Connect(t.Context(), p.endpoint, d.Baseline())
			if s != nil {
				_ = s.Close()
			}
			if !fault.HasCode(err, DeviceUnreachable.Code()) {
				t.Fatalf("%s: got %v, want DeviceUnreachable", name, err)
			}
			if got := p.requests.Load(); got != 1 {
				t.Fatalf("%s: expected only get_version request, got %d", name, got)
			}
		})
	}
}

func TestX1CMonitorWireDeniesWriteAndFileInterfaces(t *testing.T) {
	p := x1cFake(t, "x1c-running.synthetic.json")
	wireDriver, host, _, _ := startX1CWire(t, NewX1CDriver(time.Second))

	// Even passing the full H3C profile must narrow to only send_state_info.
	h3cProfile := NewDriver(time.Second).Baseline()
	s, err := wireDriver.Connect(t.Context(), p.endpoint, h3cProfile)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	wantID := connectorapi.Identity{
		Vendor:   "Bambu Lab",
		Model:    "X1 Carbon",
		Serial:   "X1C-TEST-001",
		UnitUID:  "bambu:X1C-TEST-001",
		Firmware: connectorapi.NewFirmwareLabel("01.12.01.00"),
	}
	if s.Identity() != wantID {
		t.Fatalf("identity = %+v, want %+v", s.Identity(), wantID)
	}
	caps, epoch := s.Capabilities()
	if epoch != 1 || len(caps) != 1 || !caps.Has(VerbSendStateInfo) {
		t.Fatalf("unexpected wire capabilities: %v epoch=%d", caps, epoch)
	}
	if _, ok := s.(connectorapi.Filesystem); ok {
		t.Fatal("wire session exposes Filesystem")
	}
	if _, ok := s.(connectorapi.FileManager); ok {
		t.Fatal("wire session exposes FileManager")
	}
	if _, ok := s.(connectorapi.Transfers); ok {
		t.Fatal("wire session exposes Transfers")
	}

	// Verify state streaming and refresh over wire.
	state := readUntil(t, s.State(), "/state")
	if string(state["/state"]) != `"PRINTING"` || string(state[connectorapi.JobIDPath]) != `"task:2002"` {
		t.Fatalf("unexpected X1C state over wire: %s", state)
	}
	if result, err := s.Do(t.Context(), connectorapi.Command{Verb: VerbSendStateInfo}); err != nil || !result.OK {
		t.Fatalf("refresh failed over wire: %+v %v", result, err)
	}
	if result, err := s.Do(t.Context(), connectorapi.Command{Verb: VerbSendStateInfo, Args: map[string]string{"extra": "1"}}); !fault.HasCode(err, connectorapi.ArgumentUnknown.Code()) || result.OK {
		t.Fatalf("unexpected argument accepted: %+v %v", result, err)
	}
	for _, verb := range []connectorapi.Capability{
		VerbPausePrint, VerbResumePrint, VerbStopPrint, VerbNozzleTemperature, VerbBedTemperature,
		VerbStartPrint, connectorapi.VerbSendInfo, connectorapi.VerbSendFileInfo, connectorapi.VerbFileUpload,
	} {
		result, err := s.Do(t.Context(), connectorapi.Command{Verb: verb})
		if result.OK || !fault.HasCode(err, connectorapi.CapabilityNotSupported.Code()) {
			t.Fatalf("wire session accepted %s: %+v %v", verb, result, err)
		}
	}

	// Direct RPC calls to optional file/transfer methods must return CodeNotSupported.
	for _, call := range []struct {
		method wirerpc.Method
		params any
	}{
		{driverwire.MethodStorages, driverwire.SessionParams{Session: 1}},
		{driverwire.MethodList, driverwire.PathParams{Session: 1, Path: "sdcard"}},
		{driverwire.MethodCreateFolder, driverwire.PathParams{Session: 1, Path: "sdcard/dir"}},
		{driverwire.MethodDeleteFile, driverwire.PathParams{Session: 1, Path: "sdcard/a"}},
		{driverwire.MethodDeleteFolder, driverwire.PathParams{Session: 1, Path: "sdcard/dir"}},
		{driverwire.MethodSend, driverwire.SendParams{Session: 1, Upload: 1, Path: "sdcard/a", Size: 1}},
	} {
		_, err := host.Call(t.Context(), call.method, call.params)
		var wireErr *wirerpc.Error
		if !errors.As(err, &wireErr) || wireErr.Code != driverwire.CodeNotSupported {
			t.Fatalf("%s returned %v, want CodeNotSupported (%d)", call.method, err, driverwire.CodeNotSupported)
		}
	}

	// Empty profile removes even send_state_info.
	emptySession, err := wireDriver.Connect(t.Context(), p.endpoint, connectorapi.Set{})
	if err != nil {
		t.Fatal(err)
	}
	defer emptySession.Close()
	if emptyCaps, _ := emptySession.Capabilities(); len(emptyCaps) != 0 {
		t.Fatalf("expected empty capabilities for empty profile, got %v", emptyCaps)
	}
	if _, err := emptySession.Do(t.Context(), connectorapi.Command{Verb: VerbSendStateInfo}); !fault.HasCode(err, connectorapi.CapabilityNotSupported.Code()) {
		t.Fatalf("empty profile allowed send_state_info: %v", err)
	}
}

func TestX1CMonitorWireDisconnectAndReconnect(t *testing.T) {
	p := x1cFake(t, "x1c-running.synthetic.json")
	wireDriver, _, _, _ := startX1CWire(t, NewX1CDriver(time.Second))

	s1, err := wireDriver.Connect(t.Context(), p.endpoint, X1CBaseline())
	if err != nil {
		t.Fatal(err)
	}
	id := s1.Identity()
	state := readUntil(t, s1.State(), "/state")
	if string(state[connectorapi.JobIDPath]) != `"task:2002"` {
		t.Fatalf("unexpected initial job id: %s", state)
	}
	p.disconnect()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for {
		select {
		case _, open := <-s1.State():
			if !open {
				goto closed
			}
		case <-ctx.Done():
			t.Fatal("disconnect did not close wire session state channel")
		}
	}
closed:
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := wireDriver.Connect(t.Context(), p.endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s2.Identity() != id {
		t.Fatalf("identity changed after reconnect: %+v != %+v", s2.Identity(), id)
	}
	state = readUntil(t, s2.State(), "/state")
	if string(state[connectorapi.JobIDPath]) != `"task:2002"` {
		t.Fatalf("job id changed after reconnect: %s", state)
	}
}

type x1cWireRemote struct {
	baseline connectorapi.Set
	client   *driverwire.Client
	peer     driverwire.Peer
	gone     <-chan struct{}
}

func (r *x1cWireRemote) Baseline() connectorapi.Set { return r.baseline.Clone() }

func (r *x1cWireRemote) Connect(ctx context.Context, endpoint connectorapi.Endpoint, profile connectorapi.Set) (connectorapi.Session, error) {
	return r.client.Connect(ctx, r.peer, r.gone, endpoint, profile)
}

func startX1CWire(t *testing.T, driver connectorapi.Outbound) (*x1cWireRemote, *wirerpc.Conn, *driverwire.Client, *driverwire.Module) {
	t.Helper()
	hostEnd, childEnd := duplexPipes(t)
	client := driverwire.NewClient()
	hostMethods, childMethods := wirerpc.Methods{}, wirerpc.Methods{}
	host, err := wirerpc.NewConn(hostEnd, wirerpc.Options{Role: wirerpc.RoleHost, Methods: hostMethods})
	if err != nil {
		t.Fatal(err)
	}
	child, err := wirerpc.NewConn(childEnd, wirerpc.Options{Role: wirerpc.RoleChild, Methods: childMethods})
	if err != nil {
		t.Fatal(err)
	}
	module := driverwire.NewModule(child, nil)
	if err := module.Use(driver); err != nil {
		t.Fatal(err)
	}
	maps.Copy(hostMethods, client.Handlers())
	maps.Copy(childMethods, module.Handlers())

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		module.Close()
		cancel()
		_ = hostEnd.Close()
		_ = childEnd.Close()
	})
	go func() { _ = host.Serve(ctx) }()
	go func() { _ = child.Serve(ctx) }()
	return &x1cWireRemote{baseline: driver.Baseline(), client: client, peer: host, gone: host.Done()}, host, client, module
}

func duplexPipes(t *testing.T) (pipePair, pipePair) {
	t.Helper()
	hostReads, childWrites, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	childReads, hostWrites, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	return pipePair{hostReads, hostWrites}, pipePair{childReads, childWrites}
}

type pipePair struct{ r, w *os.File }

func (p pipePair) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p pipePair) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p pipePair) Close() error                { return errors.Join(p.r.Close(), p.w.Close()) }
