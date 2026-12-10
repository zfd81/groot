package monitoring

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strconv"
	"time"
)

const localRequestTimestampWindow = 30 * time.Second

// SignLocalRequest signs the fixed local-monitoring request with the current
// shared secret. Empty keys are never used to produce an authenticator.
func SignLocalRequest(regID string, timestamp time.Time, secret string) string {
	if secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(regID + "\n" + strconv.FormatInt(timestamp.Unix(), 10) + "\nGET\n/web/monitoring/local"))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyLocalRequest validates the supplied Unix-second timestamp and HMAC.
// The requester ID is the remote peer's identity, not the receiving instance's
// ID. Any nonempty candidate secret may authenticate, but empty keys cannot.
func VerifyLocalRequest(regID, timestamp, signature string, now time.Time, secrets ...string) bool {
	if regID == "" || timestamp == "" || signature == "" {
		return false
	}
	unixSeconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	// The request wire format has whole-second precision. Compare at that
	// precision so the inclusive 30-second window is not shortened by the
	// receiver clock's sub-second component.
	delta := time.Unix(now.Unix(), 0).Sub(time.Unix(unixSeconds, 0))
	if delta < -localRequestTimestampWindow || delta > localRequestTimestampWindow {
		return false
	}
	got, err := hex.DecodeString(signature)
	if err != nil || len(got) != sha256.Size {
		return false
	}

	valid := 0
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		expected, err := hex.DecodeString(SignLocalRequest(regID, time.Unix(unixSeconds, 0), secret))
		if err != nil {
			continue
		}
		valid |= subtle.ConstantTimeCompare(got, expected)
	}
	return valid == 1
}
