package main

import (
	"encoding/json"
	"testing"
)

func TestParseOptionsProxyMode(t *testing.T) {
	base := []string{
		"--verification-id", "verify-1",
		"--verification-host", "example.com",
		"--callback-url", "http://127.0.0.1/callback",
		"--user-data-dir", "profile",
		"--feed-url", "https://example.com/rss",
	}
	opts, err := parseOptions(base)
	if err != nil || opts.ProxyMode != verifierProxyModeSystem {
		t.Fatalf("default proxy mode = %q, %v", opts.ProxyMode, err)
	}
	direct := append(append([]string{}, base...), "--proxy-mode", " Direct ")
	opts, err = parseOptions(direct)
	if err != nil || opts.ProxyMode != verifierProxyModeDirect {
		t.Fatalf("direct proxy mode = %q, %v", opts.ProxyMode, err)
	}
	unknown := append(append([]string{}, base...), "--proxy-mode", "carrier-pigeon")
	if _, err := parseOptions(unknown); err == nil {
		t.Fatal("expected an unknown proxy mode to fail")
	}
}

func TestVerifierProxyModeArguments(t *testing.T) {
	if args := verifierProxyModeArguments(verifierProxyModeSystem); len(args) != 0 {
		t.Fatalf("system mode must leave the browser on the system proxy: %#v", args)
	}
	args := verifierProxyModeArguments(verifierProxyModeDirect)
	if len(args) != 1 || args[0] != "--proxy-server=direct://" {
		t.Fatalf("direct mode arguments = %#v", args)
	}
}

// The numeric values travel in callbacks, so they must match COREWEBVIEW2_WEB_ERROR_STATUS.
func TestWebErrorStatusMatchesWebView2Enum(t *testing.T) {
	cases := map[webErrorStatus]int32{
		webErrorStatusUnknown:                          0,
		webErrorStatusServerUnreachable:                6,
		webErrorStatusTimeout:                          7,
		webErrorStatusConnectionAborted:                9,
		webErrorStatusConnectionReset:                  10,
		webErrorStatusDisconnected:                     11,
		webErrorStatusCannotConnect:                    12,
		webErrorStatusHostNameNotResolved:              13,
		webErrorStatusOperationCanceled:                14,
		webErrorStatusValidProxyAuthenticationRequired: 18,
	}
	for status, want := range cases {
		if int32(status) != want {
			t.Fatalf("%s = %d, want %d", status.label(), int32(status), want)
		}
	}
}

func TestWebErrorStatusConnectionFailureClassification(t *testing.T) {
	for _, status := range []webErrorStatus{
		webErrorStatusServerUnreachable,
		webErrorStatusTimeout,
		webErrorStatusConnectionAborted,
		webErrorStatusConnectionReset,
		webErrorStatusDisconnected,
		webErrorStatusCannotConnect,
		webErrorStatusHostNameNotResolved,
		webErrorStatusValidProxyAuthenticationRequired,
	} {
		if !status.isConnectionFailure() {
			t.Fatalf("%s never reached the site and should switch connection paths", status.label())
		}
		if status.reason() == "network error" {
			t.Fatalf("%s needs a specific reason", status.label())
		}
	}
	for _, status := range []webErrorStatus{webErrorStatusUnknown, webErrorStatusOperationCanceled, webErrorStatus(5), webErrorStatus(8), webErrorStatus(15)} {
		if status.isConnectionFailure() {
			t.Fatalf("%s is a site answer or a superseded navigation and must stay on the current path", status.label())
		}
	}
	if webErrorStatusOperationCanceled.label() != "operation_canceled" {
		t.Fatal("canceled navigations need a stable label for logs")
	}
}

func TestNetworkErrorCallbackPayloadShape(t *testing.T) {
	data, err := json.Marshal(callbackPayload{
		VerificationID:      "verify-1",
		FeedURL:             "https://www.cell.com/star-protocols/current.rss",
		Status:              "network_error",
		ContentType:         "application/xml",
		CapturedFeeds:       []capturedFeed{},
		WebErrorStatus:      int(webErrorStatusConnectionAborted),
		WebErrorStatusLabel: webErrorStatusConnectionAborted.label(),
		ProxyMode:           verifierProxyModeSystem,
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["web_error_status"] != float64(webErrorStatusConnectionAborted) || decoded["web_error_status_label"] != "connection_aborted" || decoded["proxy_mode"] != verifierProxyModeSystem {
		t.Fatalf("unexpected network_error payload: %s", string(data))
	}

	plainData, err := json.Marshal(callbackPayload{Status: "success"})
	if err != nil {
		t.Fatal(err)
	}
	var plain map[string]any
	if err := json.Unmarshal(plainData, &plain); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"web_error_status", "web_error_status_label", "proxy_mode"} {
		if _, ok := plain[key]; ok {
			t.Fatalf("callbacks without a connection failure must omit %q: %s", key, plainData)
		}
	}
}
