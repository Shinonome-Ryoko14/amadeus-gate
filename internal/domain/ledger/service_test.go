package ledger

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/oklog/ulid/v2"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

type fakeLedgerRepo struct {
	wallet      *Wallet
	topUpAfter  int64
	topUpErr    error
	deductAfter int64
	deductErr   error
	deductCalls int
	lastEvent   *UsageEvent
	lastEntryNo string
	settleDup   bool
	settleErr   error
	entries     []*Entry
}

var _ Repository = (*fakeLedgerRepo)(nil)

func (f *fakeLedgerRepo) GetWallet(_ context.Context, _ uint64) (*Wallet, error) {
	if f.wallet == nil {
		return nil, ErrWalletNotFound
	}
	return f.wallet, nil
}

func (f *fakeLedgerRepo) TopUpTx(_ context.Context, _ uint64, _ int64, entryNo string) (int64, error) {
	f.lastEntryNo = entryNo
	return f.topUpAfter, f.topUpErr
}

func (f *fakeLedgerRepo) DeductDirectTx(_ context.Context, ev *UsageEvent, entryNo string) (int64, error) {
	f.deductCalls++
	f.lastEvent = ev
	f.lastEntryNo = entryNo
	return f.deductAfter, f.deductErr
}

func (f *fakeLedgerRepo) SettleEventTx(_ context.Context, ev *UsageEvent, entryNo string) (bool, error) {
	f.lastEvent = ev
	f.lastEntryNo = entryNo
	return f.settleDup, f.settleErr
}

func (f *fakeLedgerRepo) ListLedgerEntries(_ context.Context, _ uint64, _, _ int) ([]*Entry, error) {
	return f.entries, nil
}

type fakeSyncHook struct {
	calls int
	uid   uint64
	delta int64
	err   error
}

func (h *fakeSyncHook) OnWalletTopUp(_ context.Context, userID uint64, deltaMicros int64) error {
	h.calls++
	h.uid = userID
	h.delta = deltaMicros
	return h.err
}

func requireAppErr(t *testing.T, err error) *errs.AppError {
	t.Helper()
	var appErr *errs.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("err = %T %v, want *errs.AppError", err, err)
	}
	return appErr
}

func TestTopUpSuccessAndSyncHook(t *testing.T) {
	repo := &fakeLedgerRepo{topUpAfter: 10_000_000}
	hook := &fakeSyncHook{}
	svc := NewService(repo, hook)

	res, err := svc.TopUp(context.Background(), 7, 10_000_000)
	if err != nil {
		t.Fatalf("TopUp() error = %v", err)
	}
	if _, err := ulid.Parse(res.EntryNo); err != nil {
		t.Errorf("EntryNo %q is not a valid ULID: %v", res.EntryNo, err)
	}
	if res.BalanceAfterMicros != 10_000_000 || hook.calls != 1 || hook.delta != 10_000_000 {
		t.Errorf("unexpected result=%+v hook=%+v", res, hook)
	}
}

func TestDeductDirectSuccessAndErrorMapping(t *testing.T) {
	t.Run("success generates valid ulids", func(t *testing.T) {
		repo := &fakeLedgerRepo{deductAfter: 4_500_000}
		svc := NewService(repo, nil)

		res, err := svc.DeductDirect(context.Background(), DirectDeductInput{
			UserID:           1,
			KeyID:            2,
			ModelKey:         "mock-gpt",
			PromptTokens:     100,
			CompletionTokens: 200,
			CostMicros:       500_000,
			TraceID:          "trace-1",
		})
		if err != nil {
			t.Fatalf("DeductDirect() error = %v", err)
		}
		if _, err := ulid.Parse(res.EventID); err != nil {
			t.Errorf("invalid EventID %q: %v", res.EventID, err)
		}
		if _, err := ulid.Parse(res.ReservationID); err != nil {
			t.Errorf("invalid ReservationID %q: %v", res.ReservationID, err)
		}
		if res.BalanceAfterMicros != 4_500_000 || repo.deductCalls != 1 {
			t.Errorf("res=%+v calls=%d", res, repo.deductCalls)
		}
	})

	cases := []struct {
		name       string
		repoErr    error
		wantCode   errs.Code
		wantStatus int
	}{
		{"duplicate", ErrDuplicateEvent, errs.CodeDuplicateEvent, http.StatusConflict},
		{"insufficient wallet", ErrInsufficientBalance, errs.CodeInsufficientBalance, http.StatusPaymentRequired},
		{"key budget exceeded", ErrKeyBudgetExceeded, errs.CodeKeyBudgetExceeded, http.StatusPaymentRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeLedgerRepo{deductErr: tc.repoErr}
			svc := NewService(repo, nil)

			_, err := svc.DeductDirect(context.Background(), DirectDeductInput{
				UserID:     1,
				KeyID:      2,
				ModelKey:   "mock-gpt",
				CostMicros: 100,
			})
			appErr := requireAppErr(t, err)
			if appErr.Code != tc.wantCode || appErr.HTTPStatus != tc.wantStatus {
				t.Errorf("got (%d,%d), want (%d,%d)", appErr.Code, appErr.HTTPStatus, tc.wantCode, tc.wantStatus)
			}
			if !errors.Is(err, tc.repoErr) {
				t.Errorf("error %v does not wrap %v", err, tc.repoErr)
			}
		})
	}
}
