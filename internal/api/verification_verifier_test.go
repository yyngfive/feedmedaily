package api

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yyngfive/scirssagent/internal/config"
	"github.com/yyngfive/scirssagent/internal/feeds"
)

func TestVerificationProfileHostUsesFeedHostname(t *testing.T) {
	host := verificationProfileHost("https://pubs.acs.org/action/showFeed?type=axatoc&feed=rss&jc=jacsat")
	if host != "pubs.acs.org" {
		t.Fatalf("host = %q", host)
	}
}

func TestVerificationProfileHostFallsBackToDefault(t *testing.T) {
	host := verificationProfileHost("not a url")
	if host != "default" {
		t.Fatalf("host = %q", host)
	}
}

func TestVerificationUserDataDirUsesHostScopedPersistentPath(t *testing.T) {
	root := t.TempDir()
	settings := config.Settings{
		DataDir: filepath.Join(root, "data"),
	}
	path, err := verificationUserDataDir(settings, "https://pubs.acs.org/action/showFeed?type=axatoc&feed=rss&jc=jacsat", verifierProxyModeSystem)
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(settings.DataDir, "verification-profiles", "pubs.acs.org")
	if path != expected {
		t.Fatalf("path = %q, want %q", path, expected)
	}
}

// WebView2 processes that share a user data folder share one browser process, so the direct
// fallback must not attach to the system-proxy browser that is still shutting down.
func TestVerificationUserDataDirGivesDirectModeItsOwnProfile(t *testing.T) {
	settings := config.Settings{
		DataDir: filepath.Join(t.TempDir(), "data"),
	}
	path, err := verificationUserDataDir(settings, "https://www.cell.com/star-protocols/current.rss", verifierProxyModeDirect)
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(settings.DataDir, "verification-profiles", "www.cell.com-direct")
	if path != expected {
		t.Fatalf("path = %q, want %q", path, expected)
	}
}

func TestGroupVerificationRequestsGroupsFeedsByHost(t *testing.T) {
	grouped := groupVerificationRequests([]feeds.VerificationRequest{
		{URL: "https://chemrxiv.org/action/showFeed?type=latest&format=rss"},
		{URL: "https://chemrxiv.org/action/showFeed?type=current&format=rss"},
		{URL: "https://example.com/feed.xml"},
	})
	if len(grouped) != 2 {
		t.Fatalf("len(grouped) = %d", len(grouped))
	}
}

func TestBeginVerifierProcessStartBlocksDuplicateActiveRequest(t *testing.T) {
	verifierProcesses = struct {
		mu    sync.Mutex
		items map[string]*verifierProcess
	}{
		items: map[string]*verifierProcess{},
	}

	started, existing := beginVerifierProcessStart("verify-1")
	if !started || existing != nil {
		t.Fatalf("first begin = %v %#v", started, existing)
	}
	finishVerifierProcessStart(&verifierProcess{VerificationID: "verify-1", PID: 42})

	started, existing = beginVerifierProcessStart("verify-1")
	if started || existing == nil || existing.PID != 42 {
		t.Fatalf("second begin = %v %#v", started, existing)
	}
}

func TestNewVerifierCommandKeepsWindowVisible(t *testing.T) {
	cmd := newVerifierCommand("FeedMeDailyProtectedVerifier.exe", []string{"--verification-id", "verify-1"})
	if cmd.SysProcAttr != nil {
		t.Fatalf("verifier command should not hide the visible verification window: %#v", cmd.SysProcAttr)
	}
}

// go-webview2 的纯 Go loader 会丢弃浏览器参数，direct 模式只有链接官方 WebView2Loader 的构建才生效。
func TestProtectedFeedVerificationBuildArgsUseGoNativeHelper(t *testing.T) {
	binaryPath := filepath.Join("build", "FeedMeDailyProtectedVerifier", "FeedMeDailyProtectedVerifier.exe")
	args := protectedFeedVerificationBuildArgs(binaryPath, "0.3.3")
	expected := []string{
		"build",
		"-tags", "production native_webview2loader",
		"-ldflags", "-H=windowsgui -X github.com/yyngfive/scirssagent/internal/runtime.buildVersion=0.3.3",
		"-o", binaryPath,
		".\\cmd\\feedmedaily-protected-verifier",
	}
	if !reflect.DeepEqual(args, expected) {
		t.Fatalf("args = %#v, want %#v", args, expected)
	}
}

func TestVerifierCommandArgsPassProxyModeAndProfile(t *testing.T) {
	settings := config.Settings{LogsDir: filepath.Join("logs")}
	pending := &pendingVerification{
		ID:       "verify-1",
		JobID:    "job-1",
		Host:     "www.cell.com",
		FeedURLs: []string{"https://www.cell.com/a.rss", "https://www.cell.com/b.rss"},
	}
	userDataDir := filepath.Join("data", "verification-profiles", "www.cell.com-direct")
	callbackURL := "http://127.0.0.1:8000/api/feeds/verification/callback"
	args := verifierCommandArgs(settings, pending, callbackURL, "0.7.3", userDataDir, verifierProxyModeDirect)
	expected := []string{
		"--verification-id", "verify-1",
		"--job-id", "job-1",
		"--verification-host", "www.cell.com",
		"--callback-url", callbackURL,
		"--logs-dir", "logs",
		"--app-version", "0.7.3",
		"--proxy-mode", "direct",
		"--user-data-dir", userDataDir,
		"--feed-url", "https://www.cell.com/a.rss",
		"--feed-url", "https://www.cell.com/b.rss",
	}
	if !reflect.DeepEqual(args, expected) {
		t.Fatalf("args = %#v, want %#v", args, expected)
	}
}

func TestClaimVerifierProxyFallbackAlternatesPathsAndStops(t *testing.T) {
	pending := &pendingVerification{}
	if got := claimVerifierProxyFallback(pending); got != verifierProxyModeDirect {
		t.Fatalf("first fallback = %q, want direct", got)
	}
	if got := claimVerifierProxyFallback(pending); got != verifierProxyModeSystem {
		t.Fatalf("second fallback = %q, want system", got)
	}
	if got := claimVerifierProxyFallback(pending); got != "" {
		t.Fatalf("fallbacks beyond %d must stop, got %q", maxVerifierProxyFallbacks, got)
	}
	if got := pendingVerifierProxyMode(pending); got != verifierProxyModeSystem {
		t.Fatalf("path after the last fallback = %q, want system", got)
	}
}

// 持久 profile 里的 Cloudflare 放行还有效时，验证窗口抓完 XML 就会退出，实测
// 500-600ms——比 900ms 的启动宽限期还短。这种"快速退出"是成功，不是启动失败。
func TestVerifierStartFailureAcceptsFastExitThatDeliveredXML(t *testing.T) {
	seedPendingVerificationDeliveryState(t, "verify-delivered", true, true)
	if err := verifierStartFailure("verify-delivered", 0, nil); err != nil {
		t.Fatalf("delivered XML must count as a successful start: %v", err)
	}
}

func TestVerifierStartFailureKeepsDeliveredXMLDespiteNonZeroExit(t *testing.T) {
	seedPendingVerificationDeliveryState(t, "verify-delivered-nonzero", false, true)
	if err := verifierStartFailure("verify-delivered-nonzero", 1, errors.New("exit status 1")); err != nil {
		t.Fatalf("a delivered body wins over a non-zero exit code: %v", err)
	}
}

// 没有投递 XML 才算启动失败，而且错误文案里不能出现 WebView2 的信息级日志。
func TestVerifierStartFailureReportsReadableReasonWithoutXML(t *testing.T) {
	seedPendingVerificationDeliveryState(t, "verify-empty", false, false)
	err := verifierStartFailure("verify-empty", 0, nil)
	if err == nil {
		t.Fatal("expected a start failure when no XML was delivered")
	}
	if !strings.Contains(err.Error(), "before RSS XML was captured") {
		t.Fatalf("unexpected message: %s", err.Error())
	}
	if strings.Contains(err.Error(), "WebView2") {
		t.Fatalf("WebView2 stderr must not become the user-facing reason: %s", err.Error())
	}
}

func TestVerifierEarlyExitFailureStillReportsRealStartFailures(t *testing.T) {
	seedPendingVerificationDeliveryState(t, "verify-early", false, false)
	pending := &pendingVerification{ID: "verify-early"}
	if err := verifierEarlyExitFailure(pending, 0, 1, errors.New("exit status 1")); err == nil {
		t.Fatal("a helper that exits inside the grace period without a hand-off is still a start failure")
	}
	pending.ProxyFallbacks = 1
	if err := verifierEarlyExitFailure(pending, 0, 1, errors.New("exit status 1")); err != nil {
		t.Fatalf("an exit caused by the proxy hand-off is not a failure: %v", err)
	}
}

// 代理快速失败（例如直接拒绝连接）时，helper 会在 900ms 启动宽限期内上报连接失败，后端随即为
// 交接终止它。这次退出不是启动失败：验证请求必须保留，继续等待继任者。
func TestVerifierProcessReplacedByProxyHandoffWithinGraceKeepsVerification(t *testing.T) {
	restore := stubAPIGlobals(t)
	defer restore()
	settings := testSettings(t.TempDir())
	pending := storePendingVerification("job-handoff", feeds.VerificationRequest{URL: "https://www.cell.com/rss", Target: "cloudflare"})
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		// 与 handleVerificationConnectionFailure 的顺序一致：先递增回退计数，再终止当前 helper。
		time.Sleep(300 * time.Millisecond)
		apiVerifications.mu.Lock()
		pending.ProxyFallbacks++
		apiVerifications.mu.Unlock()
		terminateVerifierProcess(settings, pending.ID)
	}()

	helperArgs := []string{"-test.run=^TestVerifierHelperProcess$", verifierHelperMarker}
	startErr := startVerifierProcess(settings, pending, helper, helperArgs, filepath.Join(settings.DataDir, "verification-profiles", "www.cell.com"), "Started the protected-feed verifier process.")
	if startErr != nil {
		t.Fatalf("a helper replaced by the proxy hand-off must not fail the start: %v", startErr)
	}
	if _, ok := pendingVerificationByID(pending.ID); !ok {
		t.Fatal("the verification request must survive the hand-off")
	}
}

const verifierHelperMarker = "feedmedaily-verifier-helper"

// TestVerifierHelperProcess 充当验证器 helper 子进程：只有带标记参数启动时才休眠。它是单个进程，
// 被终止后没有继续持有 stderr 管道的后代，启动方才能立刻观察到退出。
func TestVerifierHelperProcess(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != verifierHelperMarker {
		t.Skip("subprocess helper")
	}
	time.Sleep(time.Minute)
}

// 交接期间同一个验证 ID 先后对应两个 helper。首个 helper 越过启动宽限期后由后台协程等待退出，而
// 它的退出可能晚于继任者登记；旧 helper 的退出不能把正在运行的继任者标成已退出，否则后续清理会
// 跳过它，留下无人管理的验证窗口。
func TestVerifierProcessExitStaysWithReplacedHelper(t *testing.T) {
	restore := stubAPIGlobals(t)
	defer restore()
	settings := testSettings(t.TempDir())
	pending := storePendingVerification("job-handoff-late", feeds.VerificationRequest{URL: "https://www.cell.com/rss", Target: "cloudflare"})
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helperArgs := []string{"-test.run=^TestVerifierHelperProcess$", verifierHelperMarker}
	profile := filepath.Join(settings.DataDir, "verification-profiles", "www.cell.com")

	// The first helper keeps running past the startup grace period.
	if err := startVerifierProcess(settings, pending, helper, helperArgs, profile, "first"); err != nil {
		t.Fatalf("first helper start: %v", err)
	}

	// Hand off the way a relaunch does: claim, terminate, then register the successor.
	apiVerifications.mu.Lock()
	pending.ProxyFallbacks++
	apiVerifications.mu.Unlock()
	terminateVerifierProcess(settings, pending.ID)
	successor := &verifierProcess{VerificationID: pending.ID, PID: 42}
	if started, _ := beginVerifierProcessStart(pending.ID); !started {
		t.Fatal("successor must start once the replaced helper was terminated")
	}
	finishVerifierProcessStart(successor)

	// The background waiter reports the replaced helper's exit once cmd.Wait returns.
	time.Sleep(300 * time.Millisecond)
	current, ok := snapshotVerifierProcess(pending.ID)
	if !ok || current.PID != 42 || current.Exited {
		t.Fatalf("the running successor must not inherit the replaced helper's exit: %#v", current)
	}
}

func seedPendingVerificationDeliveryState(t *testing.T, id string, callbackReceived bool, delivered bool) {
	t.Helper()
	apiVerifications.mu.Lock()
	previous, existed := apiVerifications.items[id]
	apiVerifications.items[id] = &pendingVerification{
		ID:               id,
		JobID:            "job-" + id,
		CallbackReceived: callbackReceived,
		Delivered:        delivered,
	}
	apiVerifications.mu.Unlock()
	t.Cleanup(func() {
		apiVerifications.mu.Lock()
		defer apiVerifications.mu.Unlock()
		if existed {
			apiVerifications.items[id] = previous
			return
		}
		delete(apiVerifications.items, id)
	})
}
