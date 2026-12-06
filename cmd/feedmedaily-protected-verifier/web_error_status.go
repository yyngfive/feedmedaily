package main

import "fmt"

// webErrorStatus mirrors COREWEBVIEW2_WEB_ERROR_STATUS from WebView2.h. The numeric values
// are part of the callback contract, so they follow the SDK enum order rather than grouping.
type webErrorStatus int32

const (
	webErrorStatusUnknown                          webErrorStatus = 0
	webErrorStatusServerUnreachable                webErrorStatus = 6
	webErrorStatusTimeout                          webErrorStatus = 7
	webErrorStatusConnectionAborted                webErrorStatus = 9
	webErrorStatusConnectionReset                  webErrorStatus = 10
	webErrorStatusDisconnected                     webErrorStatus = 11
	webErrorStatusCannotConnect                    webErrorStatus = 12
	webErrorStatusHostNameNotResolved              webErrorStatus = 13
	webErrorStatusOperationCanceled                webErrorStatus = 14
	webErrorStatusValidProxyAuthenticationRequired webErrorStatus = 18
)

// isConnectionFailure reports whether the request never reached the site, which means another
// connection path may succeed. Certificate, redirect, and HTTP errors are site answers, and a
// canceled navigation was superseded rather than failed.
func (s webErrorStatus) isConnectionFailure() bool {
	switch s {
	case webErrorStatusServerUnreachable,
		webErrorStatusTimeout,
		webErrorStatusConnectionAborted,
		webErrorStatusConnectionReset,
		webErrorStatusDisconnected,
		webErrorStatusCannotConnect,
		webErrorStatusHostNameNotResolved,
		webErrorStatusValidProxyAuthenticationRequired:
		return true
	}
	return false
}

// label is the stable snake_case name sent with callbacks and written to logs.
func (s webErrorStatus) label() string {
	switch s {
	case webErrorStatusUnknown:
		return "unknown"
	case webErrorStatusServerUnreachable:
		return "server_unreachable"
	case webErrorStatusTimeout:
		return "timeout"
	case webErrorStatusConnectionAborted:
		return "connection_aborted"
	case webErrorStatusConnectionReset:
		return "connection_reset"
	case webErrorStatusDisconnected:
		return "disconnected"
	case webErrorStatusCannotConnect:
		return "cannot_connect"
	case webErrorStatusHostNameNotResolved:
		return "host_name_not_resolved"
	case webErrorStatusOperationCanceled:
		return "operation_canceled"
	case webErrorStatusValidProxyAuthenticationRequired:
		return "proxy_authentication_required"
	}
	return fmt.Sprintf("status_%d", int32(s))
}

// reason is the user-readable phrase for the window status and job messages.
func (s webErrorStatus) reason() string {
	switch s {
	case webErrorStatusServerUnreachable:
		return "server unreachable"
	case webErrorStatusTimeout:
		return "connection timed out"
	case webErrorStatusConnectionAborted:
		return "connection aborted"
	case webErrorStatusConnectionReset:
		return "connection reset"
	case webErrorStatusDisconnected:
		return "network disconnected"
	case webErrorStatusCannotConnect:
		return "cannot connect"
	case webErrorStatusHostNameNotResolved:
		return "host name not resolved"
	case webErrorStatusValidProxyAuthenticationRequired:
		return "proxy authentication required"
	}
	return "network error"
}
