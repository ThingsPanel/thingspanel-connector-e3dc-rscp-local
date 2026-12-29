// Test-only RSCP simulator, extracted from this repository's independent synthetic fixture.
// Never built into /app; no actual device requests.
package main

import (
	"bytes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"fmt"
	rijndael "github.com/azihsoyn/rijndael256"
	"hash/crc32"
	"io"
	"net"
	"os"
	"time"
)

const fixtureUser = "fixture-e3dc-user"
const fixturePass = "fixture-e3dc-password"
const fixtureKey = "fixture-rscp-key"
const fixtureSerial = "TP819-P011-ONLY-SYNTHETIC"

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

type phaseSource func() (string, error)
type eventSink func(string)

func phaseFromFile() (string, error) {
	b, e := os.ReadFile("/fixture/state.json")
	if e != nil || len(b) > 256 {
		return "", fmt.Errorf("fixture state unavailable")
	}
	var p struct {
		Phase string `json:"phase"`
	}
	if json.Unmarshal(b, &p) != nil {
		return "", fmt.Errorf("bad fixture state")
	}
	switch p.Phase {
	case "baseline", "non_user", "bad_crc", "wrong_serial", "recovery":
		return p.Phase, nil
	default:
		return "", fmt.Errorf("bad fixture phase")
	}
}
func sendFragment(c net.Conn, b []byte) error {
	if _, e := c.Write(b[:9]); e != nil {
		return e
	}
	_, e := c.Write(b[9:])
	return e
}
func serve(c net.Conn, phase phaseSource, event eventSink) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	enc, dec := fixtureModes(fixtureKey)
	p, e := phase()
	if e != nil {
		event("fixture_state_failure")
		return
	}
	auth, e := fxRead(c, dec)
	if e != nil {
		return
	}
	expected := fxTLV(1, 14, append(fxTLV(2, 13, []byte(fixtureUser)), fxTLV(3, 13, []byte(fixturePass))...))
	if !bytes.Equal(auth, expected) {
		_ = sendFragment(c, fxFrame(fxTLV(0x00800001, 3, []byte{0}), enc, false))
		// Negative discovery is expected; no identity/read may follow denied credentials.
		if _, e := fxRead(c, dec); e == nil {
			event("violation_post_denied_read")
		} else {
			event("denied_closed")
		}
		return
	}
	role := byte(10)
	if p == "non_user" {
		role = 20
	}
	if sendFragment(c, fxFrame(fxTLV(0x00800001, 3, []byte{role}), enc, false)) != nil {
		return
	}
	if role != 10 {
		if _, e := fxRead(c, dec); e == nil {
			event("violation_post_role_read")
		} else {
			event("non_user_closed")
		}
		return
	}
	req, e := fxRead(c, dec)
	if e != nil {
		return
	}
	if !bytes.Equal(req, fxTLV(0x0a000001, 0, nil)) {
		event("violation_identity_request")
		return
	}
	serial := fixtureSerial
	if p == "wrong_serial" {
		serial = "TP819-P011-DIFFERENT-SYNTHETIC"
	}
	if sendFragment(c, fxFrame(fxTLV(0x0a800001, 13, []byte(serial)), enc, false)) != nil {
		return
	}
	req, e = fxRead(c, dec)
	if e != nil {
		return
	}
	var usage string
	var payload []byte
	grid, pv, add, bat, soc := int32(-320), int32(1500), int32(-200), int32(-350), byte(37)
	if p == "recovery" {
		grid, pv, add, bat, soc = 0, 0, 0, 0, 0
	}
	if p == "bad_crc" || p == "wrong_serial" {
		grid, pv, add, bat, soc = 99999, 99999, 0, -99999, 99
	}
	switch {
	case bytes.Equal(req, fxTLV(0x01000004, 0, nil)):
		usage = "grid"
		payload = fxInt(0x01800004, grid)
	case bytes.Equal(req, append(fxTLV(0x01000001, 0, nil), fxTLV(0x01000005, 0, nil)...)):
		usage = "pv"
		payload = append(fxInt(0x01800005, add), fxInt(0x01800001, pv)...)
	case bytes.Equal(req, append(fxTLV(0x01000002, 0, nil), fxTLV(0x01000008, 0, nil)...)):
		usage = "battery"
		payload = append(fxInt(0x01800002, bat), fxTLV(0x01800008, 3, []byte{soc})...)
	default:
		event("violation_unapproved_query")
		return
	}
	if sendFragment(c, fxFrame(payload, enc, p == "bad_crc")) == nil {
		event(p + "_" + usage)
	}
	// Any extra command is outside fixture contract. Real client closes.
	if _, e := fxRead(c, dec); e == nil {
		event("violation_extra_request")
	}
}
func main() {
	// This is an isolated Docker fixture on the dedicated lab IP, never a workstation listener.
	if os.Getenv("P011_LAB_STATE") != "/fixture/state.json" {
		os.Exit(2)
	}
	l, e := net.Listen("tcp4", "172.31.219.240:5033")
	if e != nil {
		os.Exit(2)
	}
	defer l.Close()
	slots := make(chan struct{}, 16)
	fmt.Println("FIXTURE ready")
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				serve(c, phaseFromFile, func(s string) { fmt.Println("FIXTURE " + s) })
			}()
		default:
			c.Close()
			fmt.Println("FIXTURE fixture_capacity_failure")
		}
	}
}
