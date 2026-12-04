package email

import "testing"

func TestVerifyCodeInvalidatesAfterMaxFailures(t *testing.T) {
	mgr := &VerifyCodeManager{
		entries:       make(map[string]*codeEntry),
		ttl:           defaultVerifyCodeTTLSeconds * 1e9,
		resendGap:     defaultVerifyCodeResendIntervalSeconds * 1e9,
		dailyMaxSends: defaultVerifyCodeDailyMax,
	}

	const addr = "alice@example.com"
	reservedID, wait, err := mgr.ReserveSend(addr)
	if err != nil || wait != 0 {
		t.Fatalf("reserve send: id=%q wait=%v err=%v", reservedID, wait, err)
	}
	if !mgr.CommitSend(addr, reservedID, "123456") {
		t.Fatal("commit send failed")
	}

	for i := range 5 {
		if mgr.VerifyCode(addr, "000000") {
			t.Fatalf("attempt %d unexpectedly succeeded", i+1)
		}
	}
	if mgr.VerifyCode(addr, "123456") {
		t.Fatal("code must be invalidated after 5 failed attempts")
	}
}
