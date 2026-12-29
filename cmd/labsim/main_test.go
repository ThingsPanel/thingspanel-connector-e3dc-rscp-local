package main

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func runCase(t *testing.T, phase, password, usage string, extra bool, want string) {
	t.Helper()
	server, client := net.Pipe()
	defer client.Close()
	events := make(chan string, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(server, func() (string, error) { return phase, nil }, func(s string) { events <- s })
	}()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	enc, dec := fixtureModes(fixtureKey)
	request := fxTLV(1, 14, append(fxTLV(2, 13, []byte(fixtureUser)), fxTLV(3, 13, []byte(password))...))
	if _, e := client.Write(fxFrame(request, enc, false)); e != nil {
		t.Fatal(e)
	}
	auth, e := fxRead(client, dec)
	if e != nil {
		t.Fatal(e)
	}
	if password != fixturePass || phase == "non_user" {
		role := byte(0)
		if phase == "non_user" {
			role = 20
		}
		if !bytes.Equal(auth, fxTLV(0x00800001, 3, []byte{role})) {
			t.Fatal("bad negative role")
		}
		if extra {
			if _, e := client.Write(fxFrame(fxTLV(0x0a000001, 0, nil), enc, false)); e != nil {
				t.Fatal(e)
			}
		}
	} else {
		if !bytes.Equal(auth, fxTLV(0x00800001, 3, []byte{10})) {
			t.Fatal("bad role")
		}
		if _, e := client.Write(fxFrame(fxTLV(0x0a000001, 0, nil), enc, false)); e != nil {
			t.Fatal(e)
		}
		id, e := fxRead(client, dec)
		if e != nil {
			t.Fatal(e)
		}
		serial := fixtureSerial
		if phase == "wrong_serial" {
			serial = "TP819-P011-DIFFERENT-SYNTHETIC"
		}
		if !bytes.Equal(id, fxTLV(0x0a800001, 13, []byte(serial))) {
			t.Fatal("bad identity")
		}
		var req []byte
		switch usage {
		case "grid":
			req = fxTLV(0x01000004, 0, nil)
		case "pv":
			req = append(fxTLV(0x01000001, 0, nil), fxTLV(0x01000005, 0, nil)...)
		case "battery":
			req = append(fxTLV(0x01000002, 0, nil), fxTLV(0x01000008, 0, nil)...)
		default:
			req = fxTLV(0xffffffff, 0, nil)
		}
		if _, e := client.Write(fxFrame(req, enc, false)); e != nil {
			t.Fatal(e)
		}
		msg, e := fxRead(client, dec)
		if phase == "bad_crc" || usage == "unknown" {
			if e == nil {
				t.Fatal("invalid fixture returned valid read")
			}
		} else {
			if e != nil {
				t.Fatal(e)
			}
			if phase == "recovery" && usage == "grid" && !bytes.Equal(msg, fxInt(0x01800004, 0)) {
				t.Fatal("zero not preserved")
			}
		}
	}
	client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture not closed")
	}
	if len(events) != 1 {
		t.Fatalf("unexpected event count %d", len(events))
	}
	if got := <-events; got != want {
		t.Fatalf("event %s want %s", got, want)
	}
}
func TestSyntheticOnlyPhases(t *testing.T) {
	for _, phase := range []string{"baseline", "bad_crc", "wrong_serial", "recovery"} {
		for _, usage := range []string{"grid", "pv", "battery"} {
			t.Run(phase+"_"+usage, func(t *testing.T) { runCase(t, phase, fixturePass, usage, false, phase+"_"+usage) })
		}
	}
	runCase(t, "baseline", "invalid", "grid", false, "denied_closed")
	runCase(t, "non_user", fixturePass, "grid", false, "non_user_closed")
	runCase(t, "non_user", fixturePass, "grid", true, "violation_post_role_read")
	runCase(t, "baseline", fixturePass, "unknown", false, "violation_unapproved_query")
}
