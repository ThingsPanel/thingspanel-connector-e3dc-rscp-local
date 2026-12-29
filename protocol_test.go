package main

import (
	"bytes"
	"context"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	rijndael "github.com/azihsoyn/rijndael256"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureUser = "fixture-e3dc-user"
const fixturePass = "fixture-e3dc-password"
const fixtureKey = "fixture-rscp-key"
const fixtureSerial = "TP819-P011-ONLY-SYNTHETIC"

func allowLoop(t *testing.T) []*net.IPNet {
	t.Helper()
	a, e := parseCIDRs("127.0.0.1/32", true)
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func fixtureModes(k string) (cipher.BlockMode, cipher.BlockMode) {
	key := bytes.Repeat([]byte{255}, 32)
	copy(key, []byte(k))
	b, _ := rijndael.NewCipher(key)
	iv := bytes.Repeat([]byte{255}, 32)
	return cipher.NewCBCEncrypter(b, iv), cipher.NewCBCDecrypter(b, iv)
}

// Independent synthetic fixture producer/parser, never calls real devices.
func fxTLV(tag uint32, typ byte, value []byte) []byte {
	b := binary.LittleEndian.AppendUint32(nil, tag)
	b = append(b, typ)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(value)))
	return append(b, value...)
}
func fxFrame(payload []byte, mode cipher.BlockMode, corrupt bool) []byte {
	b := []byte{0xe3, 0xdc, 0x00, 0x11}
	b = binary.LittleEndian.AppendUint64(b, 1700000000)
	b = binary.LittleEndian.AppendUint32(b, 0)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(payload)))
	b = append(b, payload...)
	crc := crc32.ChecksumIEEE(b)
	if corrupt {
		crc ^= 1
	}
	b = binary.LittleEndian.AppendUint32(b, crc)
	for len(b)%32 != 0 {
		b = append(b, 0)
	}
	mode.CryptBlocks(b, b)
	return b
}
func fxRead(r io.Reader, mode cipher.BlockMode) ([]byte, error) {
	first := make([]byte, 32)
	if _, e := io.ReadFull(r, first); e != nil {
		return nil, e
	}
	mode.CryptBlocks(first, first)
	if !bytes.Equal(first[:4], []byte{0xe3, 0xdc, 0, 0x11}) {
		return nil, fmt.Errorf("bad fixture header")
	}
	size := int(binary.LittleEndian.Uint16(first[16:18]))
	if size < 1 || size > 4096 {
		return nil, fmt.Errorf("bad fixture length")
	}
	total := 18 + size + 4
	pad := (total + 31) / 32 * 32
	if pad > 32 {
		more := make([]byte, pad-32)
		if _, e := io.ReadFull(r, more); e != nil {
			return nil, e
		}
		mode.CryptBlocks(more, more)
		first = append(first, more...)
	}
	if binary.LittleEndian.Uint32(first[total-4:total]) != crc32.ChecksumIEEE(first[:total-4]) {
		return nil, fmt.Errorf("bad fixture crc")
	}
	return first[18 : 18+size], nil
}
func fxInt(tag uint32, v int32) []byte {
	return fxTLV(tag, 6, binary.LittleEndian.AppendUint32(nil, uint32(v)))
}

type fixtureState struct {
	mode     atomic.Int32
	authed   atomic.Int32
	reads    atomic.Int32
	authRole atomic.Int32 // 0 means default user role; -1 simulates no authorization
}

func fixture(t *testing.T, st *fixtureState, serial string) (string, int, func()) {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, e := l.Accept()
			if e != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				enc, dec := fixtureModes(fixtureKey)
				auth, e := fxRead(c, dec)
				if e != nil {
					return
				}
				expected := fxTLV(1, 14, append(fxTLV(2, 13, []byte(fixtureUser)), fxTLV(3, 13, []byte(fixturePass))...))
				if !bytes.Equal(auth, expected) {
					c.Write(fxFrame(fxInt(0x00800001, 0), enc, false))
					return
				}
				st.authed.Add(1)
				role := st.authRole.Load()
				if role == 0 {
					role = 10
				}
				if role == -1 {
					role = 0
				}
				authReply := fxFrame(fxTLV(0x00800001, 3, []byte{byte(role)}), enc, false)
				c.Write(authReply[:9])
				c.Write(authReply[9:])
				req, e := fxRead(c, dec)
				if e != nil {
					return
				}
				if !bytes.Equal(req, fxTLV(0x0a000001, 0, nil)) {
					t.Error("nonidentity read after auth")
					return
				}
				st.reads.Add(1)
				c.Write(fxFrame(fxTLV(0x0a800001, 13, []byte(serial)), enc, false))
				req, e = fxRead(c, dec)
				if e != nil {
					return
				}
				st.reads.Add(1)
				mode := st.mode.Load()
				if mode == 1 {
					return
				}
				var payload []byte
				switch {
				case bytes.Equal(req, fxTLV(0x01000004, 0, nil)):
					payload = fxInt(0x01800004, -320)
					if mode == 2 {
						payload = fxInt(0x01800004, 0)
					}
				case bytes.Equal(req, append(fxTLV(0x01000001, 0, nil), fxTLV(0x01000005, 0, nil)...)):
					payload = append(fxInt(0x01800005, -200), fxInt(0x01800001, 1500)...)
					if mode == 2 {
						payload = append(fxInt(0x01800005, 0), fxInt(0x01800001, 0)...)
					}
				case bytes.Equal(req, append(fxTLV(0x01000002, 0, nil), fxTLV(0x01000008, 0, nil)...)):
					payload = append(fxInt(0x01800002, -350), fxTLV(0x01800008, 3, []byte{37})...)
					if mode == 2 {
						payload = append(fxInt(0x01800002, 0), fxTLV(0x01800008, 3, []byte{0})...)
					}
					if mode == 3 {
						payload = append(fxInt(0x01800002, -350), fxTLV(0x01800008, 3, []byte{101})...)
					}
					if mode == 4 {
						payload = fxInt(0x01800002, -350)
					}
				default:
					t.Error("unapproved read/write tag received")
					return
				}
				if mode == 5 {
					payload = fxTLV(0x01800004, 255, []byte{1, 0, 0, 0})
				}
				frame := fxFrame(payload, enc, mode == 6)
				c.Write(frame[:11])
				c.Write(frame[11:])
			}(conn)
		}
	}()
	return "127.0.0.1", l.Addr().(*net.TCPAddr).Port, func() { l.Close(); wg.Wait() }
}
func configFor(host string, port int, usage string) map[string]any {
	return map[string]any{"host": host, "port": port, "username": fixtureUser, "password": fixturePass, "rscp_key": fixtureKey, "usage": usage, "interval_seconds": 10, "timeout_seconds": 2}
}
func TestPinnedGoldenFrameAndEncryption(t *testing.T) {
	// MIT go-rscp v0.2.3 writer_test.go, exact auth success synthetic vector, fixed timestamp.
	plain, _ := hex.DecodeString("e3dc0011d9744698faffffff00ca5b070800010080000301000a7fb3efc30000")
	got, e := makeFrame([]message{{authResp, typeUChar, []byte{10}}}, time.Date(1234, 5, 6, 7, 8, 9, 123456000, time.UTC))
	if e != nil || !bytes.Equal(got, plain) {
		t.Fatal("pinned plaintext framing vector mismatch", e, hex.EncodeToString(got))
	}
	enc, dec, e := modes("testkey")
	if e != nil {
		t.Fatal(e)
	}
	enc.CryptBlocks(got, got)
	want, _ := hex.DecodeString("a52858a12680c2b712bbc9cb8ce0f0406f01f5d10ca06e9bda41fb46b311c226")
	if !bytes.Equal(got, want) {
		t.Fatal("pinned cipher vector mismatch")
	}
	m, e := readFrame(bytes.NewReader(want), dec)
	if e != nil || len(m) != 1 || m[0].tag != authResp || len(m[0].data) != 1 || m[0].data[0] != 10 {
		t.Fatal("golden decode failed", e)
	}
}
func TestFreeMeterProfiles(t *testing.T) {
	for _, usage := range []string{"grid", "pv", "battery"} {
		t.Run(usage, func(t *testing.T) {
			st := &fixtureState{}
			host, port, close := fixture(t, st, fixtureSerial)
			defer close()
			cfg := configFor(host, port, usage)
			c, e := parseConfig(cfg)
			if e != nil {
				t.Fatal(e)
			}
			s, e := collect(context.Background(), c, allowLoop(t))
			if e != nil {
				t.Fatal(e)
			}
			exp := map[string]map[string]float64{"grid": {"grid_power_w": -320}, "pv": {"pv_raw_power_w": 1500, "external_raw_power_w": -200, "pv_power_w": 1700}, "battery": {"battery_power_w": 350, "battery_soc_pct": 37}}
			for k, v := range exp[usage] {
				if s.values[k] != v {
					t.Fatal("field mismatch", k, s.values)
				}
			}
			if s.remoteID != stableSerial(fixtureSerial, usage) || s.name == fixtureSerial || strings.Contains(marshal(s.values), fixtureSerial) || strings.Contains(marshal(s.values), fixturePass) {
				t.Fatal("identity/sensitive fields")
			}
			if st.authed.Load() != 1 || st.reads.Load() != 2 {
				t.Fatal("unexpected request count")
			}
			if usage == "pv" {
				cfg["external_power"] = false
				c, _ = parseConfig(cfg)
				s, e = collect(context.Background(), c, allowLoop(t))
				if e != nil || s.values["pv_power_w"] != float64(1500) {
					t.Fatal("external exclusion", e)
				}
			}
			st.mode.Store(2)
			s, e = collect(context.Background(), c, allowLoop(t))
			if e != nil {
				t.Fatal(e)
			}
			for _, v := range s.values {
				if v != float64(0) {
					t.Fatal("zero mapping lost", s.values)
				}
			}
			st.mode.Store(1)
			if s, e = collect(context.Background(), c, allowLoop(t)); e == nil || s.values != nil {
				t.Fatal("partial snapshot accepted")
			}
		})
	}
}
func TestBadAuthAndMalformedFrames(t *testing.T) {
	st := &fixtureState{}
	host, port, close := fixture(t, st, fixtureSerial)
	defer close()
	cfg := configFor(host, port, "battery")
	for _, field := range []string{"password", "rscp_key"} {
		v := cfg[field]
		cfg[field] = "incorrect"
		c, _ := parseConfig(cfg)
		if s, e := collect(context.Background(), c, allowLoop(t)); e == nil || s.values != nil {
			t.Fatal("bad credentials accepted")
		}
		cfg[field] = v
	}
	if st.reads.Load() != 0 {
		t.Fatal("telemetry attempted after auth failure")
	}
	c, _ := parseConfig(cfg)
	for _, mode := range []int32{3, 4, 5, 6} {
		st.mode.Store(mode)
		if s, e := collect(context.Background(), c, allowLoop(t)); e == nil || s.values != nil {
			t.Fatal("malformed payload accepted", mode)
		}
	}
	enc, dec := fixtureModes(fixtureKey)
	p := fxFrame(fxInt(gridResp, 1), enc, false)
	if _, e := readFrame(bytes.NewReader(p[:10]), dec); e == nil {
		t.Fatal("truncated cipher accepted")
	}
	enc, dec = fixtureModes(fixtureKey)
	p = make([]byte, 32)
	p[0] = 0xe3
	p[1] = 0xdc
	p[3] = 0x11
	p[16] = 0xff
	p[17] = 0xff
	enc.CryptBlocks(p, p)
	if _, e := readFrame(bytes.NewReader(p), dec); e == nil {
		t.Fatal("oversize accepted")
	}
	if _, e := decodeMessages([]byte{1, 0, 0, 0, 6, 255, 255}); e == nil {
		t.Fatal("truncated TLV accepted")
	}
}
func TestGuardAndConfig(t *testing.T) {
	for _, v := range []map[string]any{{"host": "127.0.0.1"}, {"host": "http://127.0.0.1", "username": "u", "password": "p", "rscp_key": "k", "usage": "grid"}, {"host": "127.0.0.1", "username": "u", "password": "p", "rscp_key": strings.Repeat("x", 33), "usage": "grid"}, {"host": "127.0.0.1", "username": "u", "password": "p", "rscp_key": "k", "usage": "charger"}, {"host": "127.0.0.1", "username": "u", "password": "p", "rscp_key": "k", "usage": "battery", "command": "x"}} {
		if _, e := parseConfig(v); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
	// No socket needed: non-whitelisted read rejected before crypt or network.
	s := session{authenticated: true}
	if _, e := s.exchange([]message{{tag: 0xffffffff, typ: typeNone}}); e == nil {
		t.Fatal("arbitrary tag accepted")
	}
	if _, e := s.exchange([]message{{tag: gridReq, typ: typeInt32, data: []byte{1, 2, 3, 4}}}); e == nil {
		t.Fatal("read tag write payload accepted")
	}
	st := &fixtureState{}
	h, p, close := fixture(t, st, fixtureSerial)
	defer close()
	c, _ := parseConfig(configFor(h, p, "grid"))
	forbid, _ := parseCIDRs("192.0.2.1/32", true)
	if _, e := collect(context.Background(), c, forbid); e == nil || st.authed.Load() != 0 {
		t.Fatal("allowlist bypass")
	}
}
func TestSDKDiscoveryAndReadonly(t *testing.T) {
	host, port, close := fixture(t, &fixtureState{}, fixtureSerial)
	defer close()
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	server := httptest.NewServer(sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "e3dc-rscp-local", InstanceID: "test"}, h))
	defer server.Close()
	get := func(path string) string {
		r, e := http.Get(server.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	if !strings.Contains(get("/health"), "ok") || !strings.Contains(get("/api/v1/form/config"), "rscp_key") || !strings.Contains(get("/api/v1/form/config?form_type=CFG"), "remote_id") {
		t.Fatal("SDK form")
	}
	cfg := configFor(host, port, "grid")
	v := marshal(cfg)
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: v, Page: 1})
	if e != nil || len(d.List) != 1 {
		t.Fatal(e)
	}
	x := d.List[0]
	var p map[string]string
	json.Unmarshal([]byte(x.ProtocolConfig), &p)
	if p["device_number"] != x.DeviceNumber || p["remote_id"] != x.DeviceNumber || x.DeviceNumber != stableSerial(fixtureSerial, "grid") {
		t.Fatal("original identity")
	}
	out := get("/api/v1/plugin/device/list?voucher=" + url.QueryEscape(v) + "&page=1")
	if !strings.Contains(out, x.DeviceNumber) || strings.Contains(out, fixturePass) || strings.Contains(out, fixtureKey) || strings.Contains(out, fixtureSerial) {
		t.Fatal("SDK disclosure")
	}
	r, e := http.Post(server.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"test","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	if r.StatusCode < 300 {
		t.Fatal("write command accepted")
	}
}

type lifeEvent struct {
	id, token string
	online    bool
}

func TestMockPlatformLifecycle(t *testing.T) {
	st := &fixtureState{}
	host, port, close := fixture(t, st, fixtureSerial)
	defer close()
	cfg := configFor(host, port, "grid")
	id := stableSerial(fixtureSerial, "grid")
	var mu sync.Mutex
	token := "token-A"
	present := true
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime-only" || r.URL.Path != "/api/v1/plugin/service/access/list" {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		devices := []map[string]any{}
		if present {
			devices = append(devices, map[string]any{"id": "bound", "device_number": "namespaced", "protocol_config": map[string]any{"remote_id": id, "device_number": id, "host": "169.254.169.254", "password": "malicious"}, "voucher": map[string]any{"username": token}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"voucher": cfg, "devices": devices}}})
	}))
	defer platform.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "e3dc-rscp-local", RuntimeToken: "runtime-only", BackendURL: platform.URL}
	h := newHandler(info, allowLoop(t))
	defer h.clearBindings()
	cl := sdk.NewPlatformClient(info, nil)
	got := make(chan lifeEvent, 20)
	h.sink = func(id, token string, s *sample) error { got <- lifeEvent{id, token, s != nil}; return nil }
	expect := func(token string, online bool) {
		select {
		case v := <-got:
			if v.id != "bound" || v.token != token || v.online != online {
				t.Fatal(v)
			}
		case <-time.After(13 * time.Second):
			t.Fatal("missing lifecycle event")
		}
	}
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	b, _ := h.snapshot()
	if value(b["bound"], "device_number") != id || value(b["bound"], "host") != host || secret(b["bound"], "password") != fixturePass {
		t.Fatal("identity/voucher precedence")
	}
	expect("token-A", true)
	st.mode.Store(1)
	expect("token-A", false)
	st.mode.Store(0)
	expect("token-A", true)
	mu.Lock()
	token = "token-B"
	mu.Unlock()
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	expect("token-B", true)
	mu.Lock()
	present = false
	mu.Unlock()
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	if b, _ := h.snapshot(); len(b) != 0 {
		t.Fatal("unbind left worker")
	}
	select {
	case <-got:
		t.Fatal("publish after unbind")
	case <-time.After(10200 * time.Millisecond):
	}
}

var _ = strconv.Itoa

func TestIdentityReplacementFailsClosed(t *testing.T) {
	host, port, close := fixture(t, &fixtureState{}, "TP819-OTHER-SYNTHETIC")
	defer close()
	cfg := configFor(host, port, "grid")
	wrong := stableSerial(fixtureSerial, "grid")
	cfg["remote_id"] = wrong
	cfg["device_number"] = wrong
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	got := make(chan bool, 1)
	h.sink = func(_ string, _ string, s *sample) error { got <- s != nil; return nil }
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "fixture-binding", AccessToken: "synthetic-token", DeviceConfig: cfg}); e != nil {
		t.Fatal(e)
	}
	select {
	case online := <-got:
		if online {
			t.Fatal("replacement device published as prior serial")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("offline status not reported")
	}
}

func TestOwnerRoleOnlyAndPortKey(t *testing.T) {
	st := &fixtureState{}
	host, port, close := fixture(t, st, fixtureSerial)
	defer close()
	c, err := parseConfig(configFor(host, port, "grid"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []int32{-1, 20, 30, 40, 50, 60, 99} {
		st.authRole.Store(role)
		if result, err := collect(context.Background(), c, allowLoop(t)); err == nil || result.values != nil {
			t.Fatalf("unapproved auth response accepted: %d", role)
		}
		if st.reads.Load() != 0 {
			t.Fatal("identity or measurement read after non-user authentication")
		}
	}
	st.authRole.Store(10)
	if result, err := collect(context.Background(), c, allowLoop(t)); err != nil || result.values["grid_power_w"] != float64(-320) {
		t.Fatalf("ordinary authorized user read failed: %v", err)
	}
	for _, h := range []string{"192.0.2.10", "example.invalid", "::ffff:192.0.2.10"} {
		if _, err := parseConfig(configFor(h, 5034, "grid")); err == nil {
			t.Fatal("non-loopback alternative port accepted")
		}
		if _, err := parseConfig(configFor(h, 5033, "grid")); err != nil {
			t.Fatal("documented single device port rejected", err)
		}
	}
	for _, key := range []string{"short", "€€€€€", strings.Repeat("界", 11), "a\x00bcdef"} {
		v := configFor("192.0.2.10", 5033, "grid")
		v["rscp_key"] = key
		if _, err := parseConfig(v); err == nil {
			t.Fatal("invalid operator key accepted")
		}
	}
}
