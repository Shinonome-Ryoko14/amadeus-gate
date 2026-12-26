// Package errs 定义业务错误码与可携带 HTTP 状态的 AppError。
// 1xxxx 账号与 API Key 域，2xxxx 模型目录域，3xxxx 钱包与账本域，4xxxx 配额闸门与代理域，5xxxx 系统域。
package errs

import (
	"errors"
	"fmt"
	"net/http"
)

// Code 是业务错误码。0 表示成功，1xxxx~5xxxx 按领域分段。
type Code int

// 业务错误码定义。
const (
	CodeOK Code = 0

	// 账号与 API Key 域: 1xxxx
	CodeInvalidParam Code = 10001
	CodeUserExists   Code = 10002
	// CodeUserNotFound 已停用：登录不再返回，避免用户名枚举；号段保留，勿复用。
	// Deprecated: 使用 CodeLoginFailed。
	CodeUserNotFound Code = 10003
	// CodePasswordWrong 已停用：登录不再返回，避免用户名枚举；号段保留，勿复用。
	// Deprecated: 使用 CodeLoginFailed。
	CodePasswordWrong Code = 10004
	// CodeLoginFailed 表示登录失败，不区分用户不存在与密码错误。
	CodeLoginFailed    Code = 10005
	CodeAPIKeyNotFound Code = 10006
	CodeAPIKeyRevoked  Code = 10007
	CodeAPIKeyInvalid  Code = 10008

	// 模型目录域: 2xxxx
	CodeModelNotFound Code = 20001
	CodeModelInvalid  Code = 20002
	CodeModelExists   Code = 20003
	CodeModelDisabled Code = 20004

	// 钱包与账本域: 3xxxx
	CodeLedgerInvalid       Code = 30001
	CodeWalletNotFound      Code = 30002
	CodeInsufficientBalance Code = 30003
	CodeKeyBudgetExceeded   Code = 30004
	CodeDuplicateEvent      Code = 30005

	// 配额闸门与代理域: 4xxxx
	CodeQuotaInvalid           Code = 40001
	CodeQuotaInsufficient      Code = 40002
	CodeQuotaKeyBudgetExceeded Code = 40003
	CodeRateLimited            Code = 40004
	CodeReservationNotFound    Code = 40005
	CodeUpstreamUnavailable    Code = 40006

	// 系统域: 5xxxx
	CodeInternal     Code = 50000
	CodeUnauthorized Code = 50001
)

// AppError 是携带业务码与 HTTP 状态的错误，用于 handler 层统一转换为响应。
type AppError struct {
	Code       Code
	Message    string
	HTTPStatus int
	cause      error
}

func (e *AppError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.cause)
	}
	return e.Message
}

func (e *AppError) Unwrap() error { return e.cause }

// New 构造一个业务错误。
func New(code Code, message string, httpStatus int) *AppError {
	return &AppError{Code: code, Message: message, HTTPStatus: httpStatus}
}

// Wrap 在业务错误上保留底层 cause，便于日志排查。
func Wrap(cause error, code Code, message string, httpStatus int) *AppError {
	return &AppError{Code: code, Message: message, HTTPStatus: httpStatus, cause: cause}
}

// From 将任意 error 归一化为 *AppError：未知错误统一按内部错误（500）处理。
func From(err error) *AppError {
	if err == nil {
		return nil
	}
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return Wrap(err, CodeInternal, "internal server error", http.StatusInternalServerError)
}
