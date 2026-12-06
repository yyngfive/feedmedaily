//go:build windows

package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	windowWidth  = 1240
	windowHeight = 920
	statusHeight = 64

	wmDestroy         = 0x0002
	wmSize            = 0x0005
	wmClose           = 0x0010
	wmAppAction       = 0x8001
	wsCaption         = 0x00C00000
	wsSysMenu         = 0x00080000
	wsThickFrame      = 0x00040000
	wsMinimizeBox     = 0x00020000
	wsMaximizeBox     = 0x00010000
	wsVisible         = 0x10000000
	wsChild           = 0x40000000
	swRestore         = 9
	colorWindow       = 5
	cwUseDefault      = ^uintptr(0x7fffffff)
	maxNavRetries     = 3
	idcArrow          = 32512
	hwndTopmost       = ^uintptr(0)
	hwndNoTopmost     = ^uintptr(1)
	swpNoMove         = 0x0002
	swpNoSize         = 0x0001
	swpShowWindow     = 0x0040
	challengeGrace    = 8 * time.Second
	quietFeedTimeout  = 30 * time.Second
	documentReadDelay = 800 * time.Millisecond
)

// feedDocument is what feedDocumentScript reports about the page the verifier is displaying.
type feedDocument struct {
	URL string `json:"url"`
	XML string `json:"xml"`
}

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procSetForegroundWin = user32.NewProc("SetForegroundWindow")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procSetWindowTextW   = user32.NewProc("SetWindowTextW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

type point struct {
	X int32
	Y int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type verifierApp struct {
	opts     cliOptions
	log      verifierLogger
	hwnd     uintptr
	status   uintptr
	chromium *edge.Chromium

	responseHandler *webResourceResponseReceivedHandler
	contentHandlers []*responseContentHandler
	scriptHandlers  []*executeScriptCompletedHandler

	// navigationResponded and navigationChallenge describe the current navigation attempt. They
	// are only touched on the UI thread, like currentFeedURL.
	navigationResponded bool
	navigationChallenge bool

	mu                       sync.Mutex
	actions                  []func()
	remaining                []string
	currentFeedURL           string
	capturedFeeds            map[string]capturedFeed
	approvalRefresh          map[string]bool
	navigationRetries        map[string]int
	connectionFailuresPosted map[string]bool
	completionPosted         bool
	needsUserPosted          bool
	windowShown              bool
	challengeTimer           *time.Timer
	feedWatchdog             *time.Timer
	documentTimer            *time.Timer
}

var activeApp *verifierApp

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	app := newVerifierApp(opts)
	if err := app.run(); err != nil {
		app.log.Printf("startup failed: %s", err)
		_ = app.postTerminalResult("failed", false, err.Error())
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newVerifierApp(opts cliOptions) *verifierApp {
	return &verifierApp{
		opts:                     opts,
		log:                      newVerifierLogger(opts),
		remaining:                append([]string(nil), opts.FeedURLs...),
		capturedFeeds:            map[string]capturedFeed{},
		approvalRefresh:          map[string]bool{},
		navigationRetries:        map[string]int{},
		connectionFailuresPosted: map[string]bool{},
	}
}

func (a *verifierApp) run() error {
	activeApp = a
	a.opts.ProxyMode, _ = normalizeProxyMode(a.opts.ProxyMode)
	a.log.Printf("started verification_id=%s host=%s feeds=%d proxy_mode=%s", a.opts.VerificationID, a.opts.VerificationHost, len(a.opts.FeedURLs), a.opts.ProxyMode)
	if err := os.MkdirAll(a.opts.UserDataDir, 0o755); err != nil {
		return err
	}
	hwnd, err := a.createWindow()
	if err != nil {
		return err
	}
	a.hwnd = hwnd
	a.setStatus("FeedMeDaily is opening protected feeds in a persistent WebView2 profile. If Cloudflare asks for a human check, complete it here and leave the window open while the remaining feeds load.")

	chromium := edge.NewChromium()
	browserArgs := verifierProxyModeArguments(a.opts.ProxyMode)
	if len(browserArgs) > 0 {
		if !verifierBrowserArgumentsSupported {
			return fmt.Errorf("proxy mode %q needs a verifier built with the native_webview2loader tag", a.opts.ProxyMode)
		}
		chromium.AdditionalBrowserArgs = browserArgs
	}
	chromium.DataPath = a.opts.UserDataDir
	chromium.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		a.onNavigationCompleted(uintptr(unsafe.Pointer(args)))
	}
	chromium.SetErrorCallback(func(err error) {
		a.enqueue(func() { a.failAndClose(err.Error()) })
	})
	a.chromium = chromium

	if !chromium.Embed(hwnd) {
		return fmt.Errorf("embed WebView2")
	}
	chromium.SetPadding(edge.Rect{Top: statusHeight})
	if err := a.registerResponseHandler(); err != nil {
		return err
	}
	if a.opts.ShowWindow {
		a.showWindow("requested by user")
		if a.completionPosted {
			return nil
		}
	}
	a.navigateNextFeed()
	a.messageLoop()
	a.stopFeedTimers()
	return nil
}

func (a *verifierApp) showWindow(reason string) {
	if a.windowShown {
		return
	}
	if err := a.chromium.Show(); err != nil {
		a.failAndClose(fmt.Sprintf("show verification browser: %v", err))
		return
	}
	a.windowShown = true
	procShowWindow.Call(a.hwnd, swRestore)
	a.chromium.Resize()
	procSetForegroundWin.Call(a.hwnd)
	procSetWindowPos.Call(a.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow)
	a.chromium.Focus()
	a.log.Printf("window shown reason=%s", reason)
	time.AfterFunc(1200*time.Millisecond, func() {
		a.enqueue(func() {
			if !a.completionPosted {
				procSetWindowPos.Call(a.hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
			}
		})
	})
}

func (a *verifierApp) createWindow() (uintptr, error) {
	className, _ := windows.UTF16PtrFromString("FeedMeDailyProtectedVerifierWindow")
	title, _ := windows.UTF16PtrFromString("Protected Feed Verification")
	hinst, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassEx{
		Size:       uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:    windows.NewCallback(wndProc),
		Instance:   hinst,
		Cursor:     cursor,
		Background: colorWindow + 1,
		ClassName:  className,
	}
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return 0, fmt.Errorf("register verifier window class: %w", err)
	}
	// Keep a normal, sized WebView2 host; only its initial window visibility changes.
	style := uintptr(wsCaption | wsSysMenu | wsThickFrame | wsMinimizeBox | wsMaximizeBox)
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		style,
		cwUseDefault,
		cwUseDefault,
		windowWidth,
		windowHeight,
		0,
		0,
		hinst,
		0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("create verifier window: %w", err)
	}
	staticClass, _ := windows.UTF16PtrFromString("STATIC")
	statusText, _ := windows.UTF16PtrFromString("")
	a.status, _, _ = procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(staticClass)),
		uintptr(unsafe.Pointer(statusText)),
		wsChild|wsVisible,
		0,
		0,
		windowWidth,
		statusHeight,
		hwnd,
		0,
		hinst,
		0,
	)
	return hwnd, nil
}

func (a *verifierApp) messageLoop() {
	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *verifierApp) enqueue(fn func()) {
	a.mu.Lock()
	a.actions = append(a.actions, fn)
	a.mu.Unlock()
	if a.hwnd != 0 {
		procPostMessageW.Call(a.hwnd, wmAppAction, 0, 0)
	}
}

func (a *verifierApp) drainActions() {
	a.mu.Lock()
	actions := append([]func(){}, a.actions...)
	a.actions = nil
	a.mu.Unlock()
	for _, action := range actions {
		action()
	}
}

func (a *verifierApp) setStatus(text string) {
	if a.status == 0 {
		return
	}
	ptr, _ := windows.UTF16PtrFromString(text)
	procSetWindowTextW.Call(a.status, uintptr(unsafe.Pointer(ptr)))
}

func (a *verifierApp) navigateNextFeed() {
	a.stopFeedTimers()
	if len(a.remaining) == 0 {
		a.completeAndClose()
		return
	}
	a.currentFeedURL = a.remaining[0]
	a.remaining = a.remaining[1:]
	a.setStatus(fmt.Sprintf("Opening protected feed %d/%d. If Cloudflare appears, complete the check and keep this window open.", len(a.capturedFeeds)+1, len(a.opts.FeedURLs)))
	a.log.Printf("navigate feed=%s", a.currentFeedURL)
	a.feedWatchdog = a.revealAfter(a.currentFeedURL, quietFeedTimeout, "feed capture watchdog")
	a.navigate(a.currentFeedURL)
}

// navigate starts a navigation attempt for feedURL. The host has not answered it yet.
func (a *verifierApp) navigate(feedURL string) {
	a.navigationResponded = false
	a.navigationChallenge = false
	a.chromium.Navigate(feedURL)
}

func (a *verifierApp) stopFeedTimers() {
	if a.challengeTimer != nil {
		a.challengeTimer.Stop()
		a.challengeTimer = nil
	}
	if a.feedWatchdog != nil {
		a.feedWatchdog.Stop()
		a.feedWatchdog = nil
	}
	if a.documentTimer != nil {
		a.documentTimer.Stop()
		a.documentTimer = nil
	}
}

// scheduleDocumentRead covers a page that loaded the feed without a readable response body for
// the feed URL, such as a feed reached through a redirect. Once the page has settled, the document
// it displays is the only place the XML exists.
func (a *verifierApp) scheduleDocumentRead(feedURL string) {
	if a.documentTimer != nil {
		a.documentTimer.Stop()
	}
	a.documentTimer = time.AfterFunc(documentReadDelay, func() {
		a.enqueue(func() {
			a.mu.Lock()
			pending := !a.completionPosted && a.currentFeedURL == feedURL
			_, captured := a.capturedFeeds[feedURL]
			a.mu.Unlock()
			if pending && !captured {
				a.readFeedDocument(feedURL)
			}
		})
	})
}

func (a *verifierApp) readFeedDocument(feedURL string) {
	handler := newExecuteScriptCompletedHandler(a, feedURL)
	a.scriptHandlers = append(a.scriptHandlers, handler)
	if err := executeScript(a.chromium, feedDocumentScript, handler); err != nil {
		a.log.Printf("document read failed feed=%s error=%s", feedURL, err)
	}
}

func (a *verifierApp) onDocumentRead(feedURL string, document feedDocument) {
	if !looksLikeXML("", document.XML) {
		a.log.Printf("document is not xml feed=%s document_url=%s bytes=%d", feedURL, document.URL, len(document.XML))
		return
	}
	a.log.Printf("document xml feed=%s document_url=%s bytes=%d", feedURL, document.URL, len(document.XML))
	a.captureFeed(feedURL, "application/xml", document.XML)
}

func (a *verifierApp) revealAfter(feedURL string, delay time.Duration, reason string) *time.Timer {
	return time.AfterFunc(delay, func() {
		a.enqueue(func() {
			if a.completionPosted || a.currentFeedURL != feedURL {
				return
			}
			if _, captured := a.capturedFeeds[feedURL]; !captured {
				a.postNeedsUserIfNeeded(reason)
			}
		})
	})
}

func (a *verifierApp) registerResponseHandler() error {
	webview := chromiumWebView(a.chromium)
	if webview == 0 {
		return fmt.Errorf("WebView2 core was not initialized")
	}
	webview2v2 := queryInterface(webview, "{9E8F0CF8-E670-4B5E-B2BC-73E061E3184C}")
	if webview2v2 == 0 {
		return fmt.Errorf("WebView2 runtime does not expose WebResourceResponseReceived")
	}
	a.responseHandler = newWebResourceResponseReceivedHandler(a)
	var token eventRegistrationToken
	hr, _, _ := ((*iCoreWebView2_2)(unsafe.Pointer(webview2v2))).vtbl.AddWebResourceResponseReceived.Call(
		webview2v2,
		uintptr(unsafe.Pointer(a.responseHandler)),
		uintptr(unsafe.Pointer(&token)),
	)
	if windows.Handle(hr) != windows.S_OK {
		return syscall.Errno(hr)
	}
	return nil
}

func (a *verifierApp) onNavigationCompleted(args uintptr) {
	success := int32(0)
	navArgs := (*navigationCompletedEventArgs)(unsafe.Pointer(args))
	hr, _, _ := navArgs.vtbl.GetIsSuccess.Call(args, uintptr(unsafe.Pointer(&success)))
	if windows.Handle(hr) != windows.S_OK {
		a.log.Printf("navigation status unavailable feed=%s error=0x%x", a.currentFeedURL, hr)
		return
	}
	if success != 0 {
		a.log.Printf("navigation completed feed=%s", a.currentFeedURL)
		if a.needsUserPosted {
			a.setStatus("Cloudflare approval received. FeedMeDaily is now collecting the remaining protected-feed XML documents.")
			a.refreshAfterApproval(a.currentFeedURL)
		} else {
			a.setStatus("Checking whether this protected feed now resolves to XML.")
		}
		a.scheduleDocumentRead(a.currentFeedURL)
		return
	}
	status := a.navigationErrorStatus(args, navArgs)
	if status == webErrorStatusOperationCanceled {
		// A superseded navigation (our own Navigate, a reload, a user click) is not a failed attempt.
		a.log.Printf("navigation canceled feed=%s", a.currentFeedURL)
		return
	}
	if a.navigationChallenge {
		// A challenge page replaces its own navigation when it reloads after approval, and
		// WebView2 reports the replaced navigation as failed. Retrying here would cancel the
		// reload in flight, and its own failure report would look like a connection problem.
		a.navigationChallenge = false
		a.log.Printf("navigation replaced by challenge reload feed=%s web_error_status=%d (%s)", a.currentFeedURL, status, status.label())
		return
	}
	a.log.Printf("navigation failed feed=%s web_error_status=%d (%s)", a.currentFeedURL, status, status.label())
	// WebView2 also reports "connection aborted" when the host answered and the navigation was
	// then dropped, such as for a response Chromium will not display. Only a navigation that
	// heard nothing from the host says something about the proxy path.
	if status.isConnectionFailure() && !a.navigationResponded {
		a.setStatus(fmt.Sprintf("Cannot reach %s (%s). This is a proxy or network problem, not a Cloudflare check. Keep this window open.", a.connectionTarget(), status.reason()))
		a.postConnectionFailure(status)
	} else {
		a.setStatus("The page has not fully loaded yet. If Cloudflare appears, complete the human verification and keep the window open.")
	}
	a.retryNavigation(a.currentFeedURL)
}

func (a *verifierApp) navigationErrorStatus(args uintptr, navArgs *navigationCompletedEventArgs) webErrorStatus {
	var raw int32
	hr, _, _ := navArgs.vtbl.GetWebErrorStatus.Call(args, uintptr(unsafe.Pointer(&raw)))
	if windows.Handle(hr) != windows.S_OK {
		return webErrorStatusUnknown
	}
	return webErrorStatus(raw)
}

func (a *verifierApp) connectionTarget() string {
	if host := strings.TrimSpace(a.opts.VerificationHost); host != "" {
		return host
	}
	return a.currentFeedURL
}

// postConnectionFailure tells the backend the feed host is unreachable over the current proxy
// path, so it can hand the verification to the other path. It is sent once per feed: the backend
// either relaunches this helper or keeps the window while the network recovers.
func (a *verifierApp) postConnectionFailure(status webErrorStatus) {
	feedURL := a.currentFeedURL
	a.mu.Lock()
	if a.completionPosted || a.connectionFailuresPosted[feedURL] {
		a.mu.Unlock()
		return
	}
	a.connectionFailuresPosted[feedURL] = true
	a.mu.Unlock()

	a.log.Printf("post network_error feed=%s web_error_status=%d proxy_mode=%s", feedURL, status, a.opts.ProxyMode)
	payload := callbackPayload{
		VerificationID:      a.opts.VerificationID,
		VerificationHost:    a.opts.VerificationHost,
		FeedURL:             feedURL,
		Status:              "network_error",
		ContentType:         "application/xml",
		SessionVerified:     false,
		CapturedFeeds:       []capturedFeed{},
		WebErrorStatus:      int(status),
		WebErrorStatusLabel: status.label(),
		ProxyMode:           a.opts.ProxyMode,
		Error:               status.reason(),
	}
	statusCode, responseStatus, err := postPayload(a.opts.CallbackURL, payload)
	if err != nil {
		a.log.Printf("callback failed: %s", err)
		return
	}
	a.log.Printf("callback status=%d reason=%s", statusCode, responseStatus)
}

func (a *verifierApp) refreshAfterApproval(feedURL string) {
	if strings.TrimSpace(feedURL) == "" {
		return
	}
	a.mu.Lock()
	if a.completionPosted || a.approvalRefresh[feedURL] {
		a.mu.Unlock()
		return
	}
	if _, ok := a.capturedFeeds[feedURL]; ok {
		a.mu.Unlock()
		return
	}
	a.approvalRefresh[feedURL] = true
	a.mu.Unlock()

	time.AfterFunc(900*time.Millisecond, func() {
		a.enqueue(func() {
			a.mu.Lock()
			_, captured := a.capturedFeeds[feedURL]
			shouldRefresh := !a.completionPosted && !captured && a.currentFeedURL == feedURL
			a.mu.Unlock()
			if !shouldRefresh {
				return
			}
			a.log.Printf("refresh after approval feed=%s", feedURL)
			a.navigate(feedURL)
		})
	})
}

func (a *verifierApp) retryNavigation(feedURL string) {
	if strings.TrimSpace(feedURL) == "" {
		return
	}
	a.mu.Lock()
	if a.completionPosted {
		a.mu.Unlock()
		return
	}
	if _, ok := a.capturedFeeds[feedURL]; ok {
		a.mu.Unlock()
		return
	}
	a.navigationRetries[feedURL]++
	attempt := a.navigationRetries[feedURL]
	a.mu.Unlock()
	if attempt > maxNavRetries {
		a.log.Printf("navigation retry limit reached feed=%s attempts=%d", feedURL, attempt-1)
		return
	}
	time.AfterFunc(time.Duration(attempt*4)*time.Second, func() {
		a.enqueue(func() {
			a.mu.Lock()
			_, captured := a.capturedFeeds[feedURL]
			shouldRetry := !a.completionPosted && !captured && a.currentFeedURL == feedURL
			a.mu.Unlock()
			if !shouldRetry {
				return
			}
			a.log.Printf("retry navigation feed=%s attempt=%d/%d", feedURL, attempt, maxNavRetries)
			a.navigate(feedURL)
		})
	})
}

func (a *verifierApp) onResponseReceived(args uintptr) {
	a.mu.Lock()
	if a.completionPosted || a.currentFeedURL == "" {
		a.mu.Unlock()
		return
	}
	currentFeed := a.currentFeedURL
	if _, ok := a.capturedFeeds[currentFeed]; ok {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	eventArgs := (*webResourceResponseReceivedEventArgs)(unsafe.Pointer(args))
	var request *webResourceRequest
	hr, _, _ := eventArgs.vtbl.GetRequest.Call(args, uintptr(unsafe.Pointer(&request)))
	if windows.Handle(hr) != windows.S_OK || request == nil {
		return
	}
	requestURI := request.getURI()
	if !strings.EqualFold(strings.TrimSpace(requestURI), currentFeed) {
		return
	}
	a.navigationResponded = true
	var response *webResourceResponseView
	hr, _, _ = eventArgs.vtbl.GetResponse.Call(args, uintptr(unsafe.Pointer(&response)))
	if windows.Handle(hr) != windows.S_OK || response == nil {
		a.log.Printf("response unavailable feed=%s error=0x%x", currentFeed, hr)
		return
	}
	contentType := response.header("Content-Type")
	handler := newResponseContentHandler(a, currentFeed, contentType)
	a.mu.Lock()
	a.contentHandlers = append(a.contentHandlers, handler)
	a.mu.Unlock()
	hr, _, _ = response.vtbl.GetContent.Call(uintptr(unsafe.Pointer(response)), uintptr(unsafe.Pointer(handler)))
	if windows.Handle(hr) != windows.S_OK {
		a.log.Printf("response content unavailable feed=%s error=0x%x", currentFeed, hr)
	}
}

func (a *verifierApp) onResponseBody(feedURL, contentType, body string) {
	a.log.Printf("response feed=%s content_type=%s bytes=%d", feedURL, contentType, len(body))
	if looksLikeXML(contentType, body) {
		a.captureFeed(feedURL, contentType, body)
		return
	}
	if looksLikeChallenge(contentType, body) {
		a.log.Printf("challenge detected feed=%s", feedURL)
		a.navigationChallenge = true
		a.enqueue(func() {
			if a.currentFeedURL == feedURL && a.challengeTimer == nil {
				a.challengeTimer = a.revealAfter(feedURL, challengeGrace, "challenge persisted")
			}
		})
	}
}

func (a *verifierApp) captureFeed(feedURL, contentType, body string) {
	a.mu.Lock()
	if _, ok := a.capturedFeeds[feedURL]; !ok {
		a.capturedFeeds[feedURL] = capturedFeed{FeedURL: feedURL, ContentType: contentType, FeedXML: body}
	}
	count := len(a.capturedFeeds)
	a.mu.Unlock()
	a.log.Printf("captured xml feed=%s captured=%d/%d", feedURL, count, len(a.opts.FeedURLs))
	a.enqueue(func() {
		a.setStatus(fmt.Sprintf("Captured %d/%d protected-feed XML documents.", count, len(a.opts.FeedURLs)))
		a.navigateNextFeed()
	})
}

func (a *verifierApp) postNeedsUserIfNeeded(reason string) {
	a.mu.Lock()
	if a.completionPosted || a.needsUserPosted {
		a.mu.Unlock()
		return
	}
	a.needsUserPosted = true
	feedURL := a.currentFeedURL
	a.mu.Unlock()
	a.setStatus("This feed has not resolved to XML. Complete any browser check shown below and keep the window open while FeedMeDaily collects the feed.")
	a.showWindow(reason)
	if a.completionPosted {
		return
	}
	if reason != "" {
		a.log.Printf("needs_user %s feed=%s", reason, feedURL)
	}
	payload := callbackPayload{
		VerificationID:   a.opts.VerificationID,
		VerificationHost: a.opts.VerificationHost,
		FeedURL:          feedURL,
		Status:           "needs_user",
		ContentType:      "application/xml",
		SessionVerified:  false,
		CapturedFeeds:    []capturedFeed{},
	}
	a.log.Printf("post needs_user feed=%s", feedURL)
	statusCode, status, err := postPayload(a.opts.CallbackURL, payload)
	if err != nil {
		a.log.Printf("callback failed: %s", err)
		return
	}
	a.log.Printf("callback status=%d reason=%s", statusCode, status)
}

func (a *verifierApp) completeAndClose() {
	a.mu.Lock()
	capturedCount := len(a.capturedFeeds)
	a.mu.Unlock()
	if capturedCount == 0 {
		a.failAndClose("the protected-feed verifier did not capture any feed XML")
		return
	}
	a.log.Printf("complete captured=%d", capturedCount)
	_ = a.postTerminalResult("success", true, "")
	procDestroyWindow.Call(a.hwnd)
}

func (a *verifierApp) failAndClose(message string) {
	a.log.Printf("failed error=%s", message)
	_ = a.postTerminalResult("failed", len(a.capturedFeeds) > 0, message)
	procDestroyWindow.Call(a.hwnd)
}

func (a *verifierApp) onClose() {
	a.mu.Lock()
	alreadyDone := a.completionPosted
	captured := len(a.capturedFeeds) > 0
	a.mu.Unlock()
	if !alreadyDone {
		a.log.Printf("window closed before completion")
		_ = a.postTerminalResult("aborted", captured, "the protected-feed verification window was closed before all feed XML was captured")
	}
	procDestroyWindow.Call(a.hwnd)
}

func (a *verifierApp) postTerminalResult(status string, sessionVerified bool, errorMessage string) error {
	a.mu.Lock()
	if a.completionPosted {
		a.mu.Unlock()
		return nil
	}
	a.completionPosted = true
	feedURL := a.currentFeedURL
	captured := orderedCapturedFeeds(a.capturedFeeds)
	a.mu.Unlock()
	payload := callbackPayload{
		VerificationID:   a.opts.VerificationID,
		VerificationHost: a.opts.VerificationHost,
		FeedURL:          feedURL,
		Status:           status,
		ContentType:      "application/xml",
		Error:            errorMessage,
		SessionVerified:  sessionVerified,
		CapturedFeeds:    captured,
	}
	a.log.Printf("post terminal status=%s session_verified=%t captured=%d error=%s", status, sessionVerified, len(captured), errorMessage)
	statusCode, responseStatus, err := postPayload(a.opts.CallbackURL, payload)
	if err != nil {
		a.log.Printf("callback failed: %s", err)
		return err
	}
	a.log.Printf("callback status=%d reason=%s", statusCode, responseStatus)
	return nil
}

func wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if activeApp != nil {
		switch msg {
		case wmSize:
			if activeApp.chromium != nil {
				activeApp.chromium.Resize()
			}
			return 0
		case wmAppAction:
			activeApp.drainActions()
			return 0
		case wmClose:
			activeApp.onClose()
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
