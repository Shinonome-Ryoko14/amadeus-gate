package errs

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestNewCarriesBusinessContract(t *testing.T) {
	err := New(CodeInvalidParam, "bad param", http.StatusBadRequest)

	if err == nil {
		t.Fatal("New returned nil")
		return
	}
	if err.Code != CodeInvalidParam {
		t.Errorf("Code = %d, want %d", err.Code, CodeInvalidParam)
	}
	if err.Message != "bad param" {
		t.Errorf("Message = %q, want %q", err.Message, "bad param")
	}
	if err.HTTPStatus != http.StatusBadRequest {
		t.Errorf("HTTPStatus = %d, want %d", err.HTTPStatus, http.StatusBadRequest)
	}
	if err.Unwrap() != nil {
		t.Errorf("New should have no cause, got %v", err.Unwrap())
	}
}

func TestErrorIncludesCauseForLogs(t *testing.T) {
	base := errors.New("dial tcp 127.0.0.1:3306: connection refused")
	err := Wrap(base, CodeInternal, "query failed", http.StatusInternalServerError)

	if !strings.Contains(err.Error(), "query failed") {
		t.Errorf("Error() = %q, want it to contain the message", err.Error())
	}
	if !strings.Contains(err.Error(), "dial tcp 127.0.0.1:3306") {
		t.Errorf("Error() = %q, want it to contain the cause for logs", err.Error())
	}
}

func TestWrapKeepsCauseChain(t *testing.T) {
	base := errors.New("boom")
	err := Wrap(base, CodeInternal, "wrap", http.StatusInternalServerError)

	if err.Unwrap() != base {
		t.Errorf("Unwrap() = %v, want the original cause", err.Unwrap())
	}
	if !errors.Is(err, base) {
		t.Error("errors.Is(wrapped, base) = false, want true")
	}
}

func TestFromPassesThroughAppError(t *testing.T) {
	orig := New(CodeAPIKeyNotFound, "no such api key", http.StatusNotFound)

	got := From(orig)
	if got == nil {
		t.Fatal("From(AppError) returned nil")
		return
	}
	if got.Code != orig.Code || got.Message != orig.Message || got.HTTPStatus != orig.HTTPStatus {
		t.Errorf("From(AppError) = %+v, want to preserve %+v", got, orig)
	}
}

func TestFromWrapsUnknownAsInternal(t *testing.T) {
	base := errors.New("sql: SELECT password FROM users")
	got := From(base)

	if got == nil {
		t.Fatal("From(plain error) returned nil")
		return
	}
	if got.Code != CodeInternal {
		t.Errorf("Code = %d, want %d", got.Code, CodeInternal)
	}
	if got.HTTPStatus != http.StatusInternalServerError {
		t.Errorf("HTTPStatus = %d, want %d", got.HTTPStatus, http.StatusInternalServerError)
	}
	if got.Message != "internal server error" {
		t.Errorf("Message = %q, want %q", got.Message, "internal server error")
	}
	if !errors.Is(got, base) {
		t.Error("From should keep the original cause reachable via errors.Is")
	}
}

func TestFromNilIsNil(t *testing.T) {
	if got := From(nil); got != nil {
		t.Errorf("From(nil) = %v, want nil", got)
	}
}

// TestDomainCodeRanges 守住各领域错误码号段与唯一性。
func TestDomainCodeRanges(t *testing.T) {
	cases := []struct {
		name string
		code Code
		min  Code
		max  Code
	}{
		{"CodeInvalidParam", CodeInvalidParam, 10000, 19999},
		{"CodeUserExists", CodeUserExists, 10000, 19999},
		{"CodeLoginFailed", CodeLoginFailed, 10000, 19999},
		{"CodeAPIKeyNotFound", CodeAPIKeyNotFound, 10000, 19999},
		{"CodeAPIKeyRevoked", CodeAPIKeyRevoked, 10000, 19999},
		{"CodeAPIKeyInvalid", CodeAPIKeyInvalid, 10000, 19999},
		{"CodeModelNotFound", CodeModelNotFound, 20000, 29999},
		{"CodeModelInvalid", CodeModelInvalid, 20000, 29999},
		{"CodeModelExists", CodeModelExists, 20000, 29999},
		{"CodeModelDisabled", CodeModelDisabled, 20000, 29999},
		{"CodeLedgerInvalid", CodeLedgerInvalid, 30000, 39999},
		{"CodeWalletNotFound", CodeWalletNotFound, 30000, 39999},
		{"CodeInsufficientBalance", CodeInsufficientBalance, 30000, 39999},
		{"CodeKeyBudgetExceeded", CodeKeyBudgetExceeded, 30000, 39999},
		{"CodeDuplicateEvent", CodeDuplicateEvent, 30000, 39999},
		{"CodeQuotaInvalid", CodeQuotaInvalid, 40000, 49999},
		{"CodeQuotaInsufficient", CodeQuotaInsufficient, 40000, 49999},
		{"CodeQuotaKeyBudgetExceeded", CodeQuotaKeyBudgetExceeded, 40000, 49999},
		{"CodeRateLimited", CodeRateLimited, 40000, 49999},
		{"CodeReservationNotFound", CodeReservationNotFound, 40000, 49999},
		{"CodeUpstreamUnavailable", CodeUpstreamUnavailable, 40000, 49999},
		{"CodeInternal", CodeInternal, 50000, 59999},
		{"CodeUnauthorized", CodeUnauthorized, 50000, 59999},
	}

	seen := make(map[Code]string, len(cases))
	for _, tc := range cases {
		if tc.code < tc.min || tc.code > tc.max {
			t.Errorf("%s = %d, want in [%d, %d]", tc.name, tc.code, tc.min, tc.max)
		}
		if other, ok := seen[tc.code]; ok {
			t.Errorf("%s and %s share code %d", tc.name, other, tc.code)
		}
		seen[tc.code] = tc.name
	}
}
