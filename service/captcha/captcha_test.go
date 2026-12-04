package captcha

import (
	"context"
	"errors"
	"testing"
)

func TestCaptchaInvalidAttemptInvalidatesCode(t *testing.T) {
	cfg := DefaultConfig()
	store := NewMemoryStore()
	mgr := &Manager{
		providers: make(map[string]Provider),
		store:     store,
		config:    cfg,
	}
	mgr.RegisterProvider(NewImageProvider(store, cfg))

	ctx := context.Background()
	res, err := mgr.Generate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(ctx, res.ID)
	if err != nil {
		t.Fatal(err)
	}
	answer := stored.Answer

	if err := mgr.Verify(ctx, res.ID, "wrong"); !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("wrong answer err = %v, want ErrCaptchaInvalid", err)
	}
	if err := mgr.Verify(ctx, res.ID, answer); !errors.Is(err, ErrCaptchaNotFound) {
		t.Fatalf("retry after failure err = %v, want ErrCaptchaNotFound", err)
	}
}
