package tunnelproto

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const (
	ProtocolVersion    = 2
	CmdStartTCP        = "START"
	CmdStartUDP        = "START_UDP"
	CmdStartUDPSession = "START_UDP_SESSION"
	MaxFrameSize       = 64 * 1024
	MaxClockSkew       = 60 * time.Second
	HandshakeTimeout   = 5 * time.Second
)

type ClientHello struct {
	Version     int    `json:"version"`
	TunnelID    string `json:"tunnel_id"`
	TenantID    string `json:"tenant_id,omitempty"`
	ClientNonce string `json:"client_nonce"`
	Timestamp   int64  `json:"timestamp"`
	ClientSig   string `json:"client_sig"`
}

type NodeAck struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
	NodeNonce string `json:"node_nonce,omitempty"`
	NodeSig   string `json:"node_sig,omitempty"`
}

type TunnelAuthInfo struct {
	TunnelID string
	TenantID string
	Secret   string
}

type AuthError struct {
	Reason string
	Msg    string
}

func (e *AuthError) Error() string { return e.Msg }

type BufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func NewBufferedConn(conn net.Conn, r *bufio.Reader) net.Conn {
	if r == nil {
		return conn
	}
	return &BufferedConn{Conn: conn, r: r}
}

func (c *BufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func (c *BufferedConn) NetConn() net.Conn {
	return c.Conn
}

func (c *BufferedConn) CloseWrite() error {
	type closeWriter interface{ CloseWrite() error }
	if cw, ok := c.Conn.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return nil
}

func SignClientHello(secret, tunnelID, tenantID, nodeID, clientNonce string, ts int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "v2|client|%s|%s|%s|%s|%d", tunnelID, tenantID, nodeID, clientNonce, ts)
	return hex.EncodeToString(mac.Sum(nil))
}

func SignNodeAck(secret, tunnelID, nodeID, clientNonce, nodeNonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "v2|node|%s|%s|%s|%s", tunnelID, nodeID, clientNonce, nodeNonce)
	return hex.EncodeToString(mac.Sum(nil))
}

func NewNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		return hex.EncodeToString(sum[:16])
	}
	return hex.EncodeToString(b[:])
}

// ClientHandshake executes mutual HMAC-SHA256 authentication with the node.
// Neither side transmits the raw tunnel secret over the wire.
func ClientHandshake(conn net.Conn, tunnelID, tenantID, expectedNodeID, secret string) (net.Conn, error) {
	if tunnelID == "" || expectedNodeID == "" || secret == "" {
		return nil, &AuthError{Reason: "invalid_params", Msg: "tunnel_id, node_id, and secret are required"}
	}
	if tenantID == "" {
		tenantID = "default"
	}
	_ = conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	clientNonce := NewNonce()
	ts := time.Now().UTC().Unix()
	hello := ClientHello{
		Version:     ProtocolVersion,
		TunnelID:    tunnelID,
		TenantID:    tenantID,
		ClientNonce: clientNonce,
		Timestamp:   ts,
		ClientSig:   SignClientHello(secret, tunnelID, tenantID, expectedNodeID, clientNonce, ts),
	}
	raw, err := json.Marshal(hello)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return nil, err
	}

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("read node auth ack: %w", err)
	}
	var ack NodeAck
	if err := json.Unmarshal(line, &ack); err != nil {
		return nil, &AuthError{Reason: "bad_ack", Msg: "invalid node auth ack"}
	}
	if !ack.OK {
		msg := ack.Error
		if msg == "" {
			msg = "node rejected authentication"
		}
		return nil, &AuthError{Reason: "node_rejected", Msg: msg}
	}
	if ack.NodeID != expectedNodeID {
		return nil, &AuthError{Reason: "node_id_mismatch", Msg: fmt.Sprintf("node identity mismatch: got %q want %q", ack.NodeID, expectedNodeID)}
	}
	if ack.NodeNonce == "" {
		return nil, &AuthError{Reason: "missing_node_nonce", Msg: "missing node nonce"}
	}
	wantSig := SignNodeAck(secret, tunnelID, expectedNodeID, clientNonce, ack.NodeNonce)
	if !hmac.Equal([]byte(ack.NodeSig), []byte(wantSig)) {
		return nil, &AuthError{Reason: "invalid_node_sig", Msg: "node signature verification failed"}
	}
	return NewBufferedConn(conn, reader), nil
}

// ServerHandshake authenticates an incoming client tunnel connection and proves
// the node's own possession of the shared tunnel secret.
func ServerHandshake(conn net.Conn, nodeID string, lookup func(tunnelID string) (TunnelAuthInfo, bool)) (TunnelAuthInfo, net.Conn, error) {
	_ = conn.SetDeadline(time.Now().Add(HandshakeTimeout))
	defer conn.SetDeadline(time.Time{})

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "read_failed", Msg: err.Error()}
	}
	var hello ClientHello
	if err := json.Unmarshal(line, &hello); err != nil || hello.Version != ProtocolVersion || hello.TunnelID == "" || hello.ClientNonce == "" || hello.ClientSig == "" {
		writeNodeAck(conn, NodeAck{OK: false, Error: "invalid mutual auth handshake"})
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "invalid_hello", Msg: "invalid client hello"}
	}
	now := time.Now().UTC().Unix()
	skew := now - hello.Timestamp
	if skew < 0 {
		skew = -skew
	}
	if time.Duration(skew)*time.Second > MaxClockSkew {
		writeNodeAck(conn, NodeAck{OK: false, Error: "handshake timestamp expired"})
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "expired_timestamp", Msg: "client handshake timestamp outside skew window"}
	}
	info, ok := lookup(hello.TunnelID)
	if !ok || info.Secret == "" {
		writeNodeAck(conn, NodeAck{OK: false, Error: "unknown or inactive tunnel"})
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "unknown_tunnel", Msg: "unknown or inactive tunnel"}
	}
	expectedTenant := info.TenantID
	if expectedTenant == "" {
		expectedTenant = "default"
	}
	clientTenant := hello.TenantID
	if clientTenant == "" {
		clientTenant = "default"
	}
	if clientTenant != expectedTenant {
		writeNodeAck(conn, NodeAck{OK: false, Error: "tenant isolation mismatch"})
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "tenant_mismatch", Msg: "tenant mismatch"}
	}
	wantSig := SignClientHello(info.Secret, hello.TunnelID, clientTenant, nodeID, hello.ClientNonce, hello.Timestamp)
	if !hmac.Equal([]byte(hello.ClientSig), []byte(wantSig)) {
		writeNodeAck(conn, NodeAck{OK: false, Error: "invalid client signature"})
		return TunnelAuthInfo{}, nil, &AuthError{Reason: "invalid_signature", Msg: "client signature mismatch"}
	}
	nodeNonce := NewNonce()
	ack := NodeAck{
		OK:        true,
		NodeID:    nodeID,
		NodeNonce: nodeNonce,
		NodeSig:   SignNodeAck(info.Secret, hello.TunnelID, nodeID, hello.ClientNonce, nodeNonce),
	}
	if err := writeNodeAck(conn, ack); err != nil {
		return TunnelAuthInfo{}, nil, err
	}
	return info, NewBufferedConn(conn, reader), nil
}

func writeNodeAck(w io.Writer, ack NodeAck) error {
	raw, err := json.Marshal(ack)
	if err != nil {
		return err
	}
	_, err = w.Write(append(raw, '\n'))
	return err
}

func WriteCommand(w io.Writer, cmd string) error {
	_, err := io.WriteString(w, strings.TrimSpace(cmd)+"\n")
	return err
}

func ReadCommand(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func WriteFrame(w io.Writer, data []byte) error {
	if len(data) > MaxFrameSize {
		return fmt.Errorf("frame exceeds max size %d", MaxFrameSize)
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	_, err := w.Write(data)
	return err
}

func ReadFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return nil, nil
	}
	if n > MaxFrameSize {
		return nil, errors.New("frame exceeds max allowed size")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
