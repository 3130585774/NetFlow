package payment

import (
	"strconv"
	"testing"
	"time"
)

func TestWebhookSignAndVerify(t *testing.T) {
	now := time.Now().UTC()
	ts := now.Unix()
	body := []byte(`{"event_id":"evt_1","event_type":"payment.succeeded","order_id":"ord_1"}`)
	sig := SignWebhook("secret-key", ts, body)

	if err := VerifyWebhook("secret-key", strconv.FormatInt(ts, 10), sig, body, now); err != nil {
		t.Fatalf("expected valid signature, got %v", err)
	}
	if err := VerifyWebhook("secret-key", strconv.FormatInt(ts, 10), "sha256="+sig, body, now); err != nil {
		t.Fatalf("expected sha256= prefixed signature to pass, got %v", err)
	}
	if err := VerifyWebhook("wrong-key", strconv.FormatInt(ts, 10), sig, body, now); err == nil {
		t.Fatal("expected wrong secret to fail")
	}
	if err := VerifyWebhook("secret-key", strconv.FormatInt(ts, 10), sig, []byte(`tampered`), now); err == nil {
		t.Fatal("expected tampered body to fail")
	}
	if err := VerifyWebhook("secret-key", strconv.FormatInt(now.Add(-10*time.Minute).Unix(), 10), sig, body, now); err == nil {
		t.Fatal("expected stale timestamp to fail")
	}
}
