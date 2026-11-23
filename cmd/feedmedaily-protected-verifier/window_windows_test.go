//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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

func runWebViewFixture(t *testing.T, mode, liveURL, profile string) {
	t.Helper()
	var processID atomic.Uint32
	var approved atomic.Bool
	var sawVisible atomic.Bool
	var sawNeedsUser atomic.Bool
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
		if (mode == "quiet" || mode == "transient") && visible {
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
	deadline := time.NewTimer(55 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case payload := <-callbacks:
			callbackPayloads = append(callbackPayloads, payload)
		case <-ticker.C:
			if verifierWindowVisible(processID.Load()) {
				sawVisible.Store(true)
			}
		case <-deadline.C:
			t.Fatal("native verifier did not finish before deadline")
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
			if mode == "quiet" || mode == "transient" || mode == "live" {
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
