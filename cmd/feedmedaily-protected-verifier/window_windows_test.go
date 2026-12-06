//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/yyngfive/scirssagent/internal/feeds"
	"golang.org/x/sys/windows"
)

// Opt in because these tests launch the real installed WebView2 runtime and show challenge windows.
func TestVerifierWebView(t *testing.T) {
	if os.Getenv("FEEDMEDAILY_WEBVIEW_TEST") != "1" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST=1 to exercise native windows")
	}
	for _, mode := range []string{"quiet", "transient", "interactive", "later", "watchdog", "manual", "close"} {
		t.Run(mode, func(t *testing.T) { runWebViewFixture(t, mode, "", "") })
	}
}

func TestVerifierWebViewLiveFeed(t *testing.T) {
	profile := os.Getenv("FEEDMEDAILY_WEBVIEW_TEST_PROFILE")
	if profile == "" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST_PROFILE to explicitly reuse an existing host profile")
	}
	runWebViewFixture(t, "live", "https://www.cell.com/star-protocols/current.rss", profile)
}

// Opt in like TestVerifierWebView: a host that closes every connection must be reported as a
// connection failure before the watchdog reveals the window.
func TestVerifierWebViewConnectionFailure(t *testing.T) {
	if os.Getenv("FEEDMEDAILY_WEBVIEW_TEST") != "1" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST=1 to exercise native windows")
	}
	runWebViewFixture(t, "network", "", "")
}

// Opt in like TestVerifierWebView: the feed URL can redirect, which leaves the requested URL
// without feed content. The XML the window displays must still be captured from the document,
// without showing the window. Chromium shows application/rss+xml as plain text and application/xml
// through its XML viewer.
func TestVerifierWebViewDocumentFallback(t *testing.T) {
	if os.Getenv("FEEDMEDAILY_WEBVIEW_TEST") != "1" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST=1 to exercise native windows")
	}
	for _, mode := range []string{"redirect", "viewer"} {
		t.Run(mode, func(t *testing.T) { runWebViewFixture(t, mode, "", "") })
	}
}

// Opt in like TestVerifierWebView: a challenge page replaces its own navigation when it reloads,
// which WebView2 reports as a failed navigation. That report must not start a retry: the retry
// cancels the challenge's navigation in flight, and that cancellation is reported as a connection
// failure.
func TestVerifierWebViewChallengeReload(t *testing.T) {
	if os.Getenv("FEEDMEDAILY_WEBVIEW_TEST") != "1" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST=1 to exercise native windows")
	}
	runWebViewFixture(t, "reload", "", "")
}

// Opt in like TestVerifierWebView: Chromium does not display application/rdf+xml and drops the
// navigation, which WebView2 reports as "connection aborted" after the host answered. The backend
// must not be asked to switch proxy paths over it.
func TestVerifierWebViewUndisplayableResponse(t *testing.T) {
	if os.Getenv("FEEDMEDAILY_WEBVIEW_TEST") != "1" {
		t.Skip("set FEEDMEDAILY_WEBVIEW_TEST=1 to exercise native windows")
	}
	runWebViewFixture(t, "download", "", "")
}

// hiddenFixtureModes must capture their feeds without ever showing the native window.
func hiddenFixtureMode(mode string) bool {
	switch mode {
	case "quiet", "transient", "live", "redirect", "viewer", "reload":
		return true
	}
	return false
}

// fixtureRDF mirrors an RSS 1.0 feed such as STAR Protocols: namespaced root and elements,
// attributes, CDATA, and non-ASCII text.
const fixtureRDF = `<?xml version="1.0" encoding="UTF-8"?>
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:prism="http://prismstandard.org/namespaces/1.2/basic/">
  <channel rdf:about="https://www.cell.com/star-protocols/current?rss=yes">
    <title>STAR Protocols</title>
    <link>https://www.cell.com/star-protocols/current</link>
    <items>
      <rdf:Seq>
        <rdf:li rdf:resource="https://www.cell.com/x/fulltext/S1"/>
      </rdf:Seq>
    </items>
  </channel>
  <item rdf:about="https://www.cell.com/x/fulltext/S1">
    <title>Protocol S1: café &amp; CRISPR</title>
    <link>https://www.cell.com/x/fulltext/S1</link>
    <description><![CDATA[ a <i>raw</i> &amp; thing ]]></description>
    <dc:publisher>Elsevier Inc.</dc:publisher>
    <prism:publicationDate>2026-12-08</prism:publicationDate>
  </item>
</rdf:RDF>`

// serveChallengeReload serves a challenge page that replaces its own navigation: it submits a form
// while a slow image still keeps the page loading. The approval lands on an interstitial that only
// points at the feed five seconds later, which is longer than the verifier's retry delay.
func serveChallengeReload(w http.ResponseWriter, r *http.Request, approved *atomic.Bool) {
	switch {
	case r.URL.Path == "/slow":
		select {
		case <-time.After(8 * time.Second):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "image/gif")
		fmt.Fprint(w, "GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x00\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x00;")
	case r.Method == http.MethodPost && r.URL.Path == "/challenge":
		approved.Store(true)
		http.Redirect(w, r, "/rss", http.StatusFound)
	case !approved.Load():
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body>Just a moment __cf_chl_<img src="/slow"><form id="f" method="POST" action="/challenge"></form><script>setTimeout(()=>document.getElementById('f').submit(),300)</script></body></html>`)
	case r.URL.Path == "/feed.rss":
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, fixtureRDF)
	default:
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body>Preparing the feed<script>setTimeout(()=>location.href='/feed.rss',5000)</script></body></html>`)
	}
}

func runWebViewFixture(t *testing.T, mode, liveURL, profile string) {
	t.Helper()
	var processID atomic.Uint32
	var approved atomic.Bool
	var sawVisible atomic.Bool
	var sawNeedsUser atomic.Bool
	var closeListener func()
	var callbackPayloads []callbackPayload
	callbacks := make(chan callbackPayload, 8)
	fixtureErrors := make(chan string, 16)
	reportError := func(message string) {
		select {
		case fixtureErrors <- message:
		default:
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/callback" {
			var payload callbackPayload
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				reportError(err.Error())
			}
			if payload.Status == "needs_user" {
				sawNeedsUser.Store(true)
				if !verifierWindowVisible(processID.Load()) {
					reportError("needs_user was posted while the native window was invisible")
				}
			}
			callbacks <- payload
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
			return
		}
		if r.URL.Path == "/approve" {
			approved.Store(true)
			fmt.Fprint(w, "ok")
			return
		}
		visible := verifierWindowVisible(processID.Load())
		if hiddenFixtureMode(mode) && visible {
			reportError("background fetch displayed the native window")
		}
		if mode == "manual" && !visible {
			reportError("explicit reopen did not show the native window before navigating")
		}
		if r.URL.Path == "/cookie" {
			if cookie, err := r.Cookie("fixture-session"); err != nil || cookie.Value != "verified" {
				reportError("the next feed did not reuse the WebView2 session cookie")
			}
		}
		if (mode == "redirect" || mode == "viewer") && r.URL.Path == "/rss" {
			http.Redirect(w, r, "/final.rss", http.StatusFound)
			return
		}
		if mode == "redirect" || mode == "viewer" {
			if mode == "viewer" {
				w.Header().Set("Content-Type", "application/xml")
			} else {
				w.Header().Set("Content-Type", "application/rss+xml")
			}
			fmt.Fprint(w, fixtureRDF)
			return
		}
		if mode == "download" {
			w.Header().Set("Content-Type", "application/rdf+xml")
			fmt.Fprint(w, fixtureRDF)
			return
		}
		if mode == "reload" {
			serveChallengeReload(w, r, &approved)
			return
		}
		if (mode == "watchdog" && r.URL.Path != "/rss") || ((mode == "transient" || mode == "interactive" || mode == "manual" || mode == "close" || (mode == "later" && r.URL.Path != "/rss")) && !approved.Load()) {
			w.Header().Set("Content-Type", "text/html")
			if mode == "watchdog" {
				fmt.Fprint(w, `<html><body>Unexpected publisher page</body></html>`)
			} else if mode == "transient" {
				fmt.Fprint(w, `<html><body>Just a moment __cf_chl_<script>setTimeout(async()=>{await fetch('/approve');location.reload()},200)</script></body></html>`)
			} else {
				fmt.Fprint(w, `<html><body>Just a moment __cf_chl_<button onclick="fetch('/approve').then(()=>location.reload())">Approve</button></body></html>`)
			}
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "fixture-session", Value: "verified", Path: "/"})
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<rss version="2.0"><channel><title>Fixture</title><item><title>Paper</title><link>https://example.com/paper</link></item></channel></rss>`)
	}))
	defer server.Close()
	root := t.TempDir()
	if profile == "" {
		profile = filepath.Join(root, "profile")
	}
	feedURL := server.URL + "/rss"
	if liveURL != "" {
		feedURL = liveURL
	}
	if mode == "network" {
		var addr string
		addr, closeListener = newClosingListener(t)
		defer closeListener()
		feedURL = "https://" + addr + "/rss"
	}
	opts := cliOptions{VerificationID: mode, VerificationHost: "fixture", CallbackURL: server.URL + "/callback", UserDataDir: profile, LogsDir: root, FeedURLs: []string{feedURL}, ShowWindow: mode == "manual"}
	if mode == "quiet" {
		opts.FeedURLs = append(opts.FeedURLs, server.URL+"/cookie")
	}
	if mode == "later" || mode == "watchdog" {
		opts.FeedURLs = append(opts.FeedURLs, server.URL+"/later")
	}
	optsJSON, err := json.Marshal(opts)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestVerifierWebViewProcess$")
	if binary := os.Getenv("FEEDMEDAILY_VERIFIER_TEST_BINARY"); mode == "live" && binary != "" {
		command = exec.Command(binary, "--verification-id", opts.VerificationID, "--verification-host", "www.cell.com", "--callback-url", opts.CallbackURL, "--user-data-dir", opts.UserDataDir, "--logs-dir", opts.LogsDir, "--feed-url", feedURL)
	}
	command.Env = append(os.Environ(), "FEEDMEDAILY_VERIFIER_PROCESS="+string(optsJSON), "FEEDMEDAILY_VERIFIER_MODE="+mode)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	processID.Store(uint32(command.Process.Pid))
	defer command.Process.Kill()
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	// An undisplayable response never completes; what matters is what is not reported meanwhile.
	observe := 55 * time.Second
	if mode == "download" {
		observe = 6 * time.Second
	}
	deadline := time.NewTimer(observe)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case payload := <-callbacks:
			callbackPayloads = append(callbackPayloads, payload)
			if mode == "network" {
				assertConnectionFailureCallback(t, payload, processID.Load(), root)
				return
			}
		case <-ticker.C:
			if verifierWindowVisible(processID.Load()) {
				sawVisible.Store(true)
			}
		case <-deadline.C:
			logBytes, _ := os.ReadFile(buildLogPath(root))
			for len(callbacks) > 0 {
				callbackPayloads = append(callbackPayloads, <-callbacks)
			}
			if mode != "download" {
				t.Fatalf("native verifier did not finish before deadline:\n%s", logBytes)
			}
			assertNoConnectionFailure(t, callbackPayloads, string(logBytes))
			if !strings.Contains(string(logBytes), "navigation failed") {
				t.Fatalf("the fixture did not reach the navigation the host answered:\n%s", logBytes)
			}
			t.Logf("mode=download: a dropped navigation was not reported as a connection failure\n%s", logBytes)
			return
		case err := <-done:
			if err != nil {
				t.Fatalf("native verifier failed: %v\n%s", err, output.String())
			}
			for len(callbacks) > 0 {
				callbackPayloads = append(callbackPayloads, <-callbacks)
			}
			for len(fixtureErrors) > 0 {
				t.Error(<-fixtureErrors)
			}
			logBytes, err := os.ReadFile(buildLogPath(root))
			if err != nil {
				t.Fatal(err)
			}
			logText := string(logBytes)
			if hiddenFixtureMode(mode) {
				if sawVisible.Load() || sawNeedsUser.Load() || strings.Contains(logText, "window shown") {
					t.Fatalf("quiet recovery required a window or interaction:\n%s", logText)
				}
			} else if !sawVisible.Load() || !strings.Contains(logText, "window shown") {
				t.Fatalf("interactive fallback never became visible:\n%s", logText)
			}
			if len(callbackPayloads) == 0 {
				t.Fatal("missing terminal callback")
			}
			terminal := callbackPayloads[len(callbackPayloads)-1]
			if mode == "watchdog" || mode == "close" {
				if terminal.Status != "aborted" || !sawNeedsUser.Load() {
					t.Fatalf("close result = %#v", terminal)
				}
				if mode == "watchdog" && len(terminal.CapturedFeeds) != 1 {
					t.Fatal("closing a later stalled feed must preserve the first capture")
				}
			} else if terminal.Status != "success" || len(terminal.CapturedFeeds) != len(opts.FeedURLs) || !looksLikeXML(terminal.CapturedFeeds[0].ContentType, terminal.CapturedFeeds[0].FeedXML) {
				t.Fatalf("unexpected capture: status=%s feeds=%d", terminal.Status, len(terminal.CapturedFeeds))
			}
			if mode == "redirect" || mode == "viewer" || mode == "reload" {
				assertDocumentFallbackCapture(t, terminal, logText)
				assertNoConnectionFailure(t, callbackPayloads, logText)
			}
			if mode == "reload" {
				if !strings.Contains(logText, "navigation replaced by challenge reload") || strings.Contains(logText, "retry navigation") {
					t.Fatalf("the challenge reload must be left alone instead of retried:\n%s", logText)
				}
			}
			t.Logf("mode=%s visible=%t needs_user=%t status=%s feeds=%d\n%s", mode, sawVisible.Load(), sawNeedsUser.Load(), terminal.Status, len(terminal.CapturedFeeds), logText)
			return
		}
	}
}

type windowVisibility struct {
	processID uint32
	visible   bool
}

var enumVerifierWindows = windows.NewCallback(func(hwnd windows.HWND, param uintptr) uintptr {
	query := (*windowVisibility)(unsafe.Pointer(param))
	var owner uint32
	_, _ = windows.GetWindowThreadProcessId(hwnd, &owner)
	if owner == query.processID && windows.IsWindowVisible(hwnd) {
		query.visible = true
	}
	return 1
})

func verifierWindowVisible(processID uint32) bool {
	query := windowVisibility{processID: processID}
	_ = windows.EnumWindows(enumVerifierWindows, unsafe.Pointer(&query))
	return query.visible
}

// A host that closes every connection must be reported as a connection failure long before the
// watchdog would reveal the window, so the backend can switch the proxy path unattended.
func assertConnectionFailureCallback(t *testing.T, payload callbackPayload, processID uint32, root string) {
	t.Helper()
	if payload.Status != "network_error" || !webErrorStatus(payload.WebErrorStatus).isConnectionFailure() || payload.ProxyMode != verifierProxyModeSystem {
		t.Fatalf("connection failure callback = %#v", payload)
	}
	if payload.FeedURL == "" || payload.WebErrorStatusLabel == "" || payload.SessionVerified || len(payload.CapturedFeeds) != 0 {
		t.Fatalf("connection failure callback = %#v", payload)
	}
	if verifierWindowVisible(processID) {
		t.Error("a connection failure must not force the window open before the watchdog")
	}
	logBytes, err := os.ReadFile(buildLogPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logBytes), "web_error_status=") {
		t.Fatalf("the verifier log must record the WebView2 error status:\n%s", logBytes)
	}
	t.Logf("connection failure reported: status=%d (%s)\n%s", payload.WebErrorStatus, payload.WebErrorStatusLabel, logBytes)
}

// The document read has to be what captured the feed, and what it read must survive the backend
// parser: XMLSerializer drops the XML declaration and rewrites namespaces and CDATA on the way out.
func assertDocumentFallbackCapture(t *testing.T, terminal callbackPayload, logText string) {
	t.Helper()
	if len(terminal.CapturedFeeds) == 0 {
		t.Fatal("missing captured feed")
	}
	for _, captured := range terminal.CapturedFeeds {
		if !strings.Contains(logText, "document xml feed="+captured.FeedURL) {
			t.Fatalf("the feed was not read from the document:\n%s", logText)
		}
		if _, err := feeds.ValidateFeedXML(captured.FeedURL, []byte(captured.FeedXML)); err != nil {
			t.Fatalf("the document read is not a feed the backend accepts: %v\n%s", err, captured.FeedXML)
		}
	}
}

// assertNoConnectionFailure guards the proxy fallback: a page the host answered says nothing
// about the proxy path, so the verifier must not have asked the backend to switch it.
func assertNoConnectionFailure(t *testing.T, payloads []callbackPayload, logText string) {
	t.Helper()
	for _, payload := range payloads {
		if payload.Status == "network_error" {
			t.Fatalf("a navigation the host answered must not be reported as a connection failure: status=%d (%s)\n%s", payload.WebErrorStatus, payload.WebErrorStatusLabel, logText)
		}
	}
}

// newClosingListener accepts TLS connections the way a dead local proxy does: it closes each one
// immediately, so the browser never receives a handshake response.
func newClosingListener(t *testing.T) (addr string, closeFn func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	return listener.Addr().String(), func() { listener.Close() }
}

func TestVerifierWebViewProcess(t *testing.T) {
	encoded := os.Getenv("FEEDMEDAILY_VERIFIER_PROCESS")
	if encoded == "" {
		t.Skip("subprocess helper")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	var opts cliOptions
	if err := json.Unmarshal([]byte(encoded), &opts); err != nil {
		t.Fatal(err)
	}
	app := newVerifierApp(opts)
	mode := os.Getenv("FEEDMEDAILY_VERIFIER_MODE")
	if mode == "interactive" || mode == "later" || mode == "manual" || mode == "watchdog" || mode == "close" {
		go func() {
			for range time.NewTicker(100 * time.Millisecond).C {
				app.enqueue(func() {
					if !app.windowShown || app.completionPosted || (mode != "manual" && !app.needsUserPosted) {
						return
					}
					if mode == "watchdog" || mode == "close" {
						app.onClose()
					} else {
						// Simulate approving the fixture only after its actual native window is visible.
						app.chromium.Eval(`document.querySelector('button')?.click()`)
					}
				})
			}
		}()
	}
	if err := app.run(); err != nil {
		t.Fatal(err)
	}
}
