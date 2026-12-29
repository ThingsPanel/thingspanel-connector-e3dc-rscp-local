package main

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	rijndael "github.com/azihsoyn/rijndael256"
)

type endpointConfig struct {
	host, addr, user, pass, key, usage string
	external                           bool
	timeout, interval                  time.Duration
}
type sample struct {
	remoteID, name string
	values         map[string]any
	observed       time.Time
}

func secret(v map[string]any, k string) string { x, _ := v[k].(string); return x }
func parseConfig(v map[string]any) (endpointConfig, error) {
	c := endpointConfig{host: strings.ToLower(strings.Trim(value(v, "host"), "[]")), user: secret(v, "username"), pass: secret(v, "password"), key: secret(v, "rscp_key"), usage: value(v, "usage"), external: true}
	if c.host == "" || strings.ContainsAny(c.host, "/\\@?#% \r\n\t") || (strings.Contains(c.host, ":") && net.ParseIP(c.host) == nil) {
		return c, errors.New("authorized E3/DC host required")
	}
	if len(c.user) < 1 || len(c.user) > 256 || len(c.pass) < 1 || len(c.pass) > 256 || !utf8.ValidString(c.key) || utf8.RuneCountInString(c.key) < 6 || len(c.key) > 32 || strings.ContainsAny(c.user+c.pass+c.key, "\x00\r\n") {
		return c, errors.New("valid owner credentials and RSCP key (at least 6 characters, max 32 bytes) required")
	}
	if c.usage != "grid" && c.usage != "pv" && c.usage != "battery" {
		return c, errors.New("usage must be grid/pv/battery")
	}
	if val, ok := v["external_power"]; ok && val != nil {
		var valid bool
		c.external, valid = val.(bool)
		if !valid {
			return c, errors.New("external_power must be boolean")
		}
	}
	for _, k := range []string{"tags", "tag", "command", "write", "battery_mode", "discharge_limit", "power_settings", "charger", "auth_level"} {
		if raw, ok := v[k]; ok && raw != nil {
			return c, errors.New("unsupported control or arbitrary tag option")
		}
	}
	port, e := numeric(v, "port", 5033, 1, 65535)
	if e != nil {
		return c, e
	}
	// The manufacturer documents single-device RSCP on 5033. Only a literal loopback fixture may use another port.
	if port != 5033 && !net.ParseIP(c.host).IsLoopback() {
		return c, errors.New("RSCP single-device port 5033 required")
	}
	c.addr = net.JoinHostPort(c.host, strconv.Itoa(port))
	t, e := numeric(v, "timeout_seconds", 10, 2, 30)
	if e != nil {
		return c, e
	}
	c.timeout = time.Duration(t) * time.Second
	i, e := numeric(v, "interval_seconds", 30, 10, 3600)
	if e != nil {
		return c, e
	}
	c.interval = time.Duration(i) * time.Second
	return c, nil
}

// RSCP facts pinned to public MIT go-rscp v0.2.3, new bounded codec for exact local meter tags.
const (
	magic         uint16 = 0xdce3
	controlCRC    uint16 = 0x1100
	blockSize            = 32
	headerSize           = 18
	maxData              = 4096
	authReq       uint32 = 0x00000001
	authUser      uint32 = 0x00000002
	authPass      uint32 = 0x00000003
	authResp      uint32 = 0x00800001
	serialReq     uint32 = 0x0a000001
	serialResp    uint32 = 0x0a800001
	gridReq       uint32 = 0x01000004
	gridResp      uint32 = 0x01800004
	pvReq         uint32 = 0x01000001
	pvResp        uint32 = 0x01800001
	addReq        uint32 = 0x01000005
	addResp       uint32 = 0x01800005
	batReq        uint32 = 0x01000002
	batResp       uint32 = 0x01800002
	socReq        uint32 = 0x01000008
	socResp       uint32 = 0x01800008
	typeNone      byte   = 0
	typeUChar     byte   = 3
	typeInt32     byte   = 6
	typeString    byte   = 0x0d
	typeContainer byte   = 0x0e
)

type message struct {
	tag  uint32
	typ  byte
	data []byte
}

func encodeMessage(m message) []byte {
	b := make([]byte, 7)
	binary.LittleEndian.PutUint32(b, m.tag)
	b[4] = m.typ
	binary.LittleEndian.PutUint16(b[5:], uint16(len(m.data)))
	return append(b, m.data...)
}
func decodeMessages(raw []byte) ([]message, error) {
	var out []message
	for len(raw) > 0 {
		if len(raw) < 7 || len(out) >= 16 {
			return nil, errors.New("invalid RSCP message list")
		}
		n := int(binary.LittleEndian.Uint16(raw[5:7]))
		if n > len(raw)-7 {
			return nil, errors.New("truncated RSCP message")
		}
		out = append(out, message{binary.LittleEndian.Uint32(raw), raw[4], append([]byte(nil), raw[7:7+n]...)})
		raw = raw[7+n:]
	}
	if len(out) == 0 {
		return nil, errors.New("empty RSCP message list")
	}
	return out, nil
}
func modes(password string) (cipher.BlockMode, cipher.BlockMode, error) {
	if len(password) < 1 || len(password) > 32 {
		return nil, nil, errors.New("invalid RSCP encryption key length")
	}
	key := bytes.Repeat([]byte{0xff}, blockSize)
	copy(key, []byte(password))
	iv := bytes.Repeat([]byte{0xff}, blockSize)
	b, e := rijndael.NewCipher(key)
	if e != nil {
		return nil, nil, errors.New("RSCP cipher initialization failed")
	}
	if b.BlockSize() != blockSize {
		return nil, nil, errors.New("unexpected RSCP cipher block size")
	}
	return cipher.NewCBCEncrypter(b, iv), cipher.NewCBCDecrypter(b, iv), nil
}
func makeFrame(messages []message, now time.Time) ([]byte, error) {
	data := []byte{}
	for _, m := range messages {
		if len(m.data) > maxData {
			return nil, errors.New("RSCP field too large")
		}
		data = append(data, encodeMessage(m)...)
	}
	if len(data) < 1 || len(data) > maxData {
		return nil, errors.New("RSCP payload limit")
	}
	b := make([]byte, headerSize)
	binary.LittleEndian.PutUint16(b, magic)
	binary.LittleEndian.PutUint16(b[2:], controlCRC)
	binary.LittleEndian.PutUint64(b[4:], uint64(now.Unix()))
	binary.LittleEndian.PutUint32(b[12:], uint32(now.Nanosecond()))
	binary.LittleEndian.PutUint16(b[16:], uint16(len(data)))
	b = append(b, data...)
	b = binary.LittleEndian.AppendUint32(b, crc32.ChecksumIEEE(b))
	if n := len(b) % blockSize; n != 0 {
		b = append(b, make([]byte, blockSize-n)...)
	}
	return b, nil
}
func readFrame(r io.Reader, mode cipher.BlockMode) ([]message, error) {
	b := make([]byte, blockSize)
	if _, e := io.ReadFull(r, b); e != nil {
		return nil, errors.New("RSCP encrypted response unavailable")
	}
	mode.CryptBlocks(b, b)
	if binary.LittleEndian.Uint16(b) != magic || binary.LittleEndian.Uint16(b[2:]) != controlCRC {
		return nil, errors.New("RSCP magic/version/CRC flag invalid")
	}
	n := int(binary.LittleEndian.Uint16(b[16:18]))
	if n < 1 || n > maxData || binary.LittleEndian.Uint32(b[12:16]) >= 1e9 {
		return nil, errors.New("RSCP frame bounds invalid")
	}
	actual := headerSize + n + 4
	padded := (actual + blockSize - 1) / blockSize * blockSize
	if padded > blockSize {
		rest := make([]byte, padded-blockSize)
		if _, e := io.ReadFull(r, rest); e != nil {
			return nil, errors.New("truncated RSCP frame")
		}
		mode.CryptBlocks(rest, rest)
		b = append(b, rest...)
	}
	for _, v := range b[actual:] {
		if v != 0 {
			return nil, errors.New("invalid RSCP padding")
		}
	}
	if binary.LittleEndian.Uint32(b[actual-4:actual]) != crc32.ChecksumIEEE(b[:actual-4]) {
		return nil, errors.New("invalid RSCP CRC")
	}
	return decodeMessages(b[headerSize : headerSize+n])
}

type session struct {
	conn          net.Conn
	enc, dec      cipher.BlockMode
	authenticated bool
}

func (s *session) exchange(req []message) ([]message, error) {
	// Auth allowed only once and only internal fixed credentials container; telemetry requests strictly bounded read-only.
	if !s.authenticated {
		if len(req) != 1 || req[0].tag != authReq || req[0].typ != typeContainer {
			return nil, errors.New("RSCP authentication required")
		}
		fields, e := decodeMessages(req[0].data)
		if e != nil || len(fields) != 2 || fields[0].tag != authUser || fields[1].tag != authPass || fields[0].typ != typeString || fields[1].typ != typeString || len(fields[0].data) < 1 || len(fields[1].data) < 1 {
			return nil, errors.New("invalid RSCP authentication payload")
		}

	} else {
		for _, m := range req {
			switch m.tag {
			case serialReq, gridReq, pvReq, addReq, batReq, socReq:
			default:
				return nil, errors.New("non-read tag rejected")
			}
			if m.typ != typeNone || len(m.data) != 0 {
				return nil, errors.New("read tag payload rejected")
			}
		}
	}
	b, e := makeFrame(req, time.Now().UTC())
	if e != nil {
		return nil, e
	}
	s.enc.CryptBlocks(b, b)
	n, e := s.conn.Write(b)
	if e != nil || n != len(b) {
		return nil, errors.New("RSCP request send failed")
	}
	return readFrame(s.conn, s.dec)
}
func (s *session) auth(c endpointConfig) error {
	payload := append(encodeMessage(message{authUser, typeString, []byte(c.user)}), encodeMessage(message{authPass, typeString, []byte(c.pass)})...)
	msg, e := s.exchange([]message{{authReq, typeContainer, payload}})
	if e != nil {
		return e
	}
	if len(msg) != 1 || msg[0].tag != authResp || msg[0].typ != typeUChar || len(msg[0].data) != 1 {
		return errors.New("RSCP authentication rejected")
	}
	switch msg[0].data[0] {
	case 10: // AUTH_LEVEL_USER in pinned MIT go-rscp v0.2.3; reject installer/service/admin even when authenticated.
		s.authenticated = true
		return nil
	default:
		return errors.New("RSCP authentication rejected")
	}
}
func (s *session) read(tags ...uint32) (map[uint32]message, error) {
	q := make([]message, len(tags))
	expected := map[uint32]bool{}
	for i, t := range tags {
		q[i] = message{tag: t, typ: typeNone}
		expected[t|0x00800000] = true
	}
	replies, e := s.exchange(q)
	if e != nil {
		return nil, e
	}
	if len(replies) != len(tags) {
		return nil, errors.New("RSCP missing or extra response tag")
	}
	m := map[uint32]message{}
	for _, r := range replies {
		if !expected[r.tag] {
			return nil, errors.New("RSCP unexpected response tag")
		}
		if _, ok := m[r.tag]; ok {
			return nil, errors.New("RSCP duplicate response tag")
		}
		m[r.tag] = r
	}
	return m, nil
}
func intPower(m message) (float64, error) {
	if m.typ != typeInt32 || len(m.data) != 4 {
		return 0, errors.New("RSCP power datatype invalid")
	}
	return float64(int32(binary.LittleEndian.Uint32(m.data))), nil
}
func stableSerial(serial, usage string) string {
	sum := sha256.Sum256([]byte("e3dc-rscp:" + serial + "\x00" + usage))
	return "rscp-" + hex.EncodeToString(sum[:16])
}
func collect(ctx context.Context, c endpointConfig, allow []*net.IPNet) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	conn, e := dialAllowed(ctx, "tcp", c.addr, allow)
	if e != nil {
		return sample{}, e
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if e = conn.SetDeadline(deadline); e != nil {
		return sample{}, errors.New("RSCP deadline unavailable")
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	enc, dec, e := modes(c.key)
	if e != nil {
		return sample{}, e
	}
	s := session{conn: conn, enc: enc, dec: dec}
	if e = s.auth(c); e != nil {
		return sample{}, e
	}
	ident, e := s.read(serialReq)
	if e != nil {
		return sample{}, e
	}
	v := ident[serialResp]
	serial := string(v.data)
	if v.typ != typeString || len(serial) < 1 || len(serial) > 128 || strings.ContainsAny(serial, "\x00\r\n\t") || strings.TrimSpace(serial) != serial {
		return sample{}, errors.New("invalid authenticated RSCP serial")
	}
	vals := map[string]any{}
	switch c.usage {
	case "grid":
		m, e := s.read(gridReq)
		if e != nil {
			return sample{}, e
		}
		p, e := intPower(m[gridResp])
		if e != nil {
			return sample{}, e
		}
		vals["grid_power_w"] = p
	case "pv":
		m, e := s.read(pvReq, addReq)
		if e != nil {
			return sample{}, e
		}
		pv, e := intPower(m[pvResp])
		if e != nil {
			return sample{}, e
		}
		add, e := intPower(m[addResp])
		if e != nil {
			return sample{}, e
		}
		vals["pv_raw_power_w"] = pv
		vals["external_raw_power_w"] = add
		vals["pv_power_w"] = pv
		if c.external {
			vals["pv_power_w"] = pv - add
		}
	case "battery":
		m, e := s.read(batReq, socReq)
		if e != nil {
			return sample{}, e
		}
		p, e := intPower(m[batResp])
		if e != nil {
			return sample{}, e
		}
		soc := m[socResp]
		if soc.typ != typeUChar || len(soc.data) != 1 || soc.data[0] > 100 {
			return sample{}, errors.New("RSCP SOC datatype/range invalid")
		}
		vals["battery_power_w"] = -p
		vals["battery_soc_pct"] = float64(soc.data[0])
	}
	return sample{remoteID: stableSerial(serial, c.usage), name: "E3/DC RSCP " + c.usage, values: vals, observed: time.Now().UTC()}, nil
}
