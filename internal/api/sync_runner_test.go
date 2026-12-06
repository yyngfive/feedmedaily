package api

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yyngfive/scirssagent/internal/config"
	"github.com/yyngfive/scirssagent/internal/feeds"
)

// 验证窗口在启动宽限期内就抓完并投递 XML 时，startVerificationFlow 仍可能报错
// （见 verifierStartFailure 的快速退出路径）。此时必须按已投递的结果继续同步，
// 否则抓到的 XML 会被一起丢掉，该源在滚动窗口里就永久缺文章。
func TestVerifyFeedHostKeepsDeliveredXMLWhenStartReportsFailure(t *testing.T) {
	previousStart := startVerificationFlowFunc
	defer func() { startVerificationFlowFunc = previousStart }()

	settings := testSettings(t.TempDir())
	feedURL := "https://pubs.acs.org/action/showFeed?type=axatoc&feed=rss&jc=jacsat"
	feedXML := "<rss><channel><title>JACS</title><item><title>One</title><link>https://example.com/1</link></item></channel></rss>"
	startVerificationFlowFunc = func(_ config.Settings, pending *pendingVerification) error {
		if pending == nil {
			t.Fatal("expected a pending verification")
		}
		if _, err := processVerificationCallback(settings, verificationCallbackPayload{
			VerificationID:   pending.ID,
			VerificationHost: pending.Host,
			FeedURL:          feedURL,
			Status:           "success",
			ContentType:      "application/xml",
			FeedXML:          feedXML,
		}); err != nil {
			t.Fatal(err)
		}
		return errors.New("open verification browser: the verification window exited before RSS XML was captured")
	}

	result := verifyFeedHost(settings, "job-delivered", "http://127.0.0.1:8000/api/feeds/verification/callback", []feeds.VerificationRequest{{
		URL: feedURL, Target: "cloudflare", Reason: "challenge", Journal: "JACS",
	}}, verificationAwareSyncCallbacks{})

	if strings.TrimSpace(result.Warning) != "" {
		t.Fatalf("delivered XML must not be reported as a verification warning: %s", result.Warning)
	}
	if got := string(result.FeedBodies[feedURL]); got != feedXML {
		t.Fatalf("verified feed body was dropped: %#v", result.FeedBodies)
	}
}

// 代理不通时验证窗口连站点都到不了，后端应在 system 与 direct 之间自动交接；交接次数用完后
// 保留窗口并如实说明是连接问题，而不是让人去做根本不会出现的 Cloudflare 验证。
func TestVerifyFeedHostSwitchesConnectionPathWhenVerifierCannotConnect(t *testing.T) {
	restore := stubAPIGlobals(t)
	defer restore()
	previousStart := startVerificationFlowFunc
	defer func() { startVerificationFlowFunc = previousStart }()

	settings := testSettings(t.TempDir())
	feedURL := "https://www.cell.com/star-protocols/current.rss"
	const jobID = "job-network"
	var mu sync.Mutex
	var starts []string
	var pendingID string
	startVerificationFlowFunc = func(_ config.Settings, pending *pendingVerification) error {
		mode := pendingVerifierProxyMode(pending)
		mu.Lock()
		starts = append(starts, mode)
		pendingID = pending.ID
		mu.Unlock()
		return nil
	}

	done := make(chan feeds.VerificationResult, 1)
	go func() {
		done <- verifyFeedHost(settings, jobID, "", []feeds.VerificationRequest{{
			URL: feedURL, Target: "cloudflare", Reason: "challenge", Journal: "STAR Protocols",
		}}, verificationAwareSyncCallbacks{})
	}()

	assertStarts := func(want ...string) {
		t.Helper()
		mu.Lock()
		got := append([]string(nil), starts...)
		mu.Unlock()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("verifier starts = %v, want %v", got, want)
		}
	}
	post := func(payload verificationCallbackPayload) {
		t.Helper()
		mu.Lock()
		payload.VerificationID = pendingID
		mu.Unlock()
		if _, err := processVerificationCallback(settings, payload); err != nil {
			t.Fatalf("callback %s: %v", payload.Status, err)
		}
	}
	assertJob := func(wantMessage string) {
		t.Helper()
		job, ok := jobByID(jobID)
		if !ok || job.Status != "waiting_for_user" || !job.VerificationRequired {
			t.Fatalf("unexpected waiting job: %#v", job)
		}
		if job.Message != wantMessage || job.VerificationConnectionError != "connection aborted" {
			t.Fatalf("job message = %q, connection error = %q\nwant %q", job.Message, job.VerificationConnectionError, wantMessage)
		}
	}
	networkError := verificationCallbackPayload{
		VerificationHost:    "www.cell.com",
		FeedURL:             feedURL,
		Status:              "network_error",
		ContentType:         "application/xml",
		Error:               "connection aborted",
		WebErrorStatus:      9,
		WebErrorStatusLabel: "connection_aborted",
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(starts) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	assertStarts(verifierProxyModeSystem)

	networkError.ProxyMode = verifierProxyModeSystem
	post(networkError)
	assertStarts(verifierProxyModeSystem, verifierProxyModeDirect)
	assertJob("The verification window could not reach www.cell.com (connection aborted). Retrying with a direct connection.")

	networkError.ProxyMode = verifierProxyModeDirect
	post(networkError)
	assertStarts(verifierProxyModeSystem, verifierProxyModeDirect, verifierProxyModeSystem)
	assertJob("The verification window could not reach www.cell.com (connection aborted). Retrying with the system proxy.")

	networkError.ProxyMode = verifierProxyModeSystem
	post(networkError)
	assertStarts(verifierProxyModeSystem, verifierProxyModeDirect, verifierProxyModeSystem)
	assertJob("The verification window could not reach www.cell.com (connection aborted). Check the proxy or network, reopen the window, or paste the RSS XML.")

	// The watchdog's later needs_user must not relabel the connection problem as a Cloudflare check.
	post(verificationCallbackPayload{VerificationHost: "www.cell.com", FeedURL: feedURL, Status: "needs_user", ContentType: "application/xml"})
	job, ok := jobByID(jobID)
	if !ok || job.VerificationConnectionError != "connection aborted" {
		t.Fatalf("needs_user dropped the connection error: %#v", job)
	}

	feedXML := "<rss><channel><title>STAR Protocols</title></channel></rss>"
	post(verificationCallbackPayload{VerificationHost: "www.cell.com", FeedURL: feedURL, Status: "success", ContentType: "application/xml", FeedXML: feedXML})
	select {
	case result := <-done:
		if result.Warning != "" || string(result.FeedBodies[feedURL]) != feedXML {
			t.Fatalf("unexpected verification result: %#v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not resume after the direct connection captured XML")
	}
	assertStarts(verifierProxyModeSystem, verifierProxyModeDirect, verifierProxyModeSystem)
}

// 继任者在启动宽限期内就再次失败时，下一次连接报告会在上一次交接的处理还没返回时到达。只有最新
// 那次报告可以更新 job，否则"回退已用完、请检查代理或网络"的提示会被更早的"正在重试"覆盖。
func TestVerifyFeedHostLatestConnectionReportOwnsJobMessage(t *testing.T) {
	restore := stubAPIGlobals(t)
	defer restore()
	previousStart := startVerificationFlowFunc
	defer func() { startVerificationFlowFunc = previousStart }()

	settings := testSettings(t.TempDir())
	feedURL := "https://www.cell.com/star-protocols/current.rss"
	const jobID = "job-overlap"
	report := verificationCallbackPayload{
		VerificationHost:    "www.cell.com",
		FeedURL:             feedURL,
		Status:              "network_error",
		ContentType:         "application/xml",
		Error:               "connection aborted",
		WebErrorStatus:      9,
		WebErrorStatusLabel: "connection_aborted",
	}
	post := func(id string, proxyMode string) {
		t.Helper()
		report.ProxyMode = proxyMode
		report.VerificationID = id
		if _, err := processVerificationCallback(settings, report); err != nil {
			t.Fatalf("%s report: %v", proxyMode, err)
		}
	}
	var mu sync.Mutex
	var starts int
	var pendingID string
	startVerificationFlowFunc = func(_ config.Settings, pending *pendingVerification) error {
		mu.Lock()
		starts++
		count := starts
		pendingID = pending.ID
		mu.Unlock()
		if count == 2 {
			// The direct helper fails inside its startup grace period, before this relaunch returns.
			post(pending.ID, verifierProxyModeDirect)
		}
		if count == 3 {
			post(pending.ID, verifierProxyModeSystem)
		}
		return nil
	}

	done := make(chan feeds.VerificationResult, 1)
	go func() {
		done <- verifyFeedHost(settings, jobID, "", []feeds.VerificationRequest{{
			URL: feedURL, Target: "cloudflare", Reason: "challenge", Journal: "STAR Protocols",
		}}, verificationAwareSyncCallbacks{})
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		id, count := pendingID, starts
		mu.Unlock()
		if count > 0 {
			post(id, verifierProxyModeSystem)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("verifier was not started in time")
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	count := starts
	id := pendingID
	mu.Unlock()
	if count != 3 {
		t.Fatalf("verifier starts = %d, want 3", count)
	}
	job, ok := jobByID(jobID)
	if !ok || !strings.Contains(job.Message, "Check the proxy or network") || job.VerificationConnectionError != "connection aborted" {
		t.Fatalf("the latest connection report must describe the job: %#v", job)
	}

	post(id, verifierProxyModeSystem)
	mu.Lock()
	count = starts
	mu.Unlock()
	if count != 3 {
		t.Fatalf("fallbacks are used up, yet the verifier was relaunched %d times", count)
	}
	feedXML := "<rss><channel><title>STAR Protocols</title></channel></rss>"
	if _, err := processVerificationCallback(settings, verificationCallbackPayload{
		VerificationID: id, VerificationHost: "www.cell.com", FeedURL: feedURL, Status: "success", ContentType: "application/xml", FeedXML: feedXML,
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not resume after the XML arrived")
	}
}
