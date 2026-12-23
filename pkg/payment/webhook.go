package payment

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderSignature = "X-NetFlow-Signature"
	HeaderTimestamp = "X-NetFlow-Timestamp"
	MaxWebhookSkew  = 5 * time.Minute
)

// SignWebhook produces an HMAC-SHA256 hex signature over "<timestamp>.<body>".
func SignWebhook(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", timestamp)
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyWebhook verifies timestamp freshness and HMAC-SHA256 signature.
func VerifyWebhook(secret, timestampHeader, signatureHeader string, body []byte, now time.Time) error {
	if secret == "" {
		return errors.New("webhook secret is not configured")
	}
	tsStr := strings.TrimSpace(timestampHeader)
	sig := strings.TrimSpace(strings.TrimPrefix(signatureHeader, "sha256="))
	if tsStr == "" || sig == "" {
		return errors.New("missing webhook signature headers")
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return errors.New("invalid webhook timestamp")
	}
	diff := now.UTC().Sub(time.Unix(ts, 0).UTC())
	if diff < 0 {
		diff = -diff
	}
	if diff > MaxWebhookSkew {
		return errors.New("webhook timestamp outside allowed skew")
	}
	want := SignWebhook(secret, ts, body)
	if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(want)) {
		return errors.New("invalid webhook signature")
	}
	return nil
}
