package tunnelproto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestMutualAuthSuccessAndCommand(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	done := make(chan error, 1)
	go func() {
		info, conn, err := ServerHandshake(c2, "node-1", func(id string) (TunnelAuthInfo, bool) {
			if id == "tun-1" {
				return TunnelAuthInfo{TunnelID: "tun-1", TenantID: "tenant-a", Secret: "super-secret"}, true
			}
			return TunnelAuthInfo{}, false
		})
		if err != nil {
			done <- err
			return
		}
		if info.TenantID != "tenant-a" {
			done <- &AuthError{Reason: "unexpected_tenant", Msg: info.TenantID}
			return
		}
		done <- WriteCommand(conn, CmdStartUDPSession)
	}()

	conn, err := ClientHandshake(c1, "tun-1", "tenant-a", "node-1", "super-secret")
	if err != nil {
		t.Fatalf("client handshake failed: %v", err)
	}
	cmd, err := ReadCommand(bufio.NewReader(conn))
	if err != nil || cmd != CmdStartUDPSession {
		t.Fatalf("expected %s, got %q err=%v", CmdStartUDPSession, cmd, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("server handshake failed: %v", err)
	}
}

func TestMutualAuthRejectsBadSecretAndTenantMismatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tenant   string
		secret   string
		nodeWant string
	}{
		{name: "wrong secret", tenant: "tenant-a", secret: "wrong", nodeWant: "node-1"},
		{name: "tenant mismatch", tenant: "tenant-b", secret: "super-secret", nodeWant: "node-1"},
		{name: "spoofed node id", tenant: "tenant-a", secret: "super-secret", nodeWant: "node-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c1, c2 := net.Pipe()
			defer c1.Close()
			defer c2.Close()
			go func() {
				_, _, _ = ServerHandshake(c2, "node-1", func(id string) (TunnelAuthInfo, bool) {
					return TunnelAuthInfo{TunnelID: id, TenantID: "tenant-a", Secret: "super-secret"}, true
				})
			}()
			if _, err := ClientHandshake(c1, "tun-1", tc.tenant, tc.nodeWant, tc.secret); err == nil {
				t.Fatalf("expected auth failure for %s", tc.name)
			}
		})
	}
}

func TestServerHandshakeRejectsExpiredTimestamp(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	go func() {
		ts := time.Now().UTC().Add(-5 * time.Minute).Unix()
		hello := ClientHello{
			Version:     ProtocolVersion,
			TunnelID:    "tun-1",
			TenantID:    "default",
			ClientNonce: "abc",
			Timestamp:   ts,
			ClientSig:   SignClientHello("secret", "tun-1", "default", "node-1", "abc", ts),
		}
		raw, _ := json.Marshal(hello)
		_, _ = c1.Write(append(raw, '\n'))
		_, _ = bufio.NewReader(c1).ReadBytes('\n')
	}()

	_, _, err := ServerHandshake(c2, "node-1", func(id string) (TunnelAuthInfo, bool) {
		return TunnelAuthInfo{TunnelID: id, TenantID: "default", Secret: "secret"}, true
	})
	if err == nil {
		t.Fatal("expected expired timestamp error")
	}
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	want := []byte("hello udp game packet")
	if err := WriteFrame(&buf, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFrame(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if err := WriteFrame(&buf, nil); err != nil {
		t.Fatal(err)
	}
	empty, err := ReadFrame(&buf)
	if err != nil || empty != nil {
		t.Fatalf("expected empty frame, got %v err=%v", empty, err)
	}
}
