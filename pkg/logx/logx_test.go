package logx

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONLoggerAndStructuredFields(t *testing.T) {
	var buf bytes.Buffer
	l := NewWithOptions(Options{
		Component: "center",
		Format:    "json",
		Level:     "info",
		Output:    &buf,
	})
	l.Debug("ignored debug")
	l.With("tenant_id", "t1").Info("tunnel created", "tunnel_id", "tun_1", "port", 20000)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 log line (debug filtered), got %d: %s", len(lines), buf.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("invalid json log: %v (%s)", err, lines[0])
	}
	if rec["component"] != "center" || rec["tenant_id"] != "t1" || rec["tunnel_id"] != "tun_1" || rec["msg"] != "tunnel created" {
		t.Fatalf("unexpected log record: %+v", rec)
	}
}

func TestTextLoggerAndPrintf(t *testing.T) {
	var buf bytes.Buffer
	l := NewWithOptions(Options{
		Component: "node",
		Format:    "text",
		Level:     "debug",
		Output:    &buf,
	})
	l.Printf("hello %s %d", "world", 42)
	out := buf.String()
	if !strings.Contains(out, "component=node") || !strings.Contains(out, `msg="hello world 42"`) {
		t.Fatalf("unexpected text log output: %s", out)
	}
}
