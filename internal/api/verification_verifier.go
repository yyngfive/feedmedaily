package api

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yyngfive/scirssagent/internal/config"
	"github.com/yyngfive/scirssagent/internal/feeds"
	appruntime "github.com/yyngfive/scirssagent/internal/runtime"
)

const protectedFeedVerificationBinaryName = "FeedMeDailyProtectedVerifier.exe"

const (
	verifierProxyModeSystem = "system"
	verifierProxyModeDirect = "direct"

	// maxVerifierProxyFallbacks bounds the automatic hand-offs between the system proxy and a
	// direct connection for one verification request.
	maxVerifierProxyFallbacks = 2
)

type verifierProcess struct {
	VerificationID string
	JobID          string
	FeedURL        string
	Journal        string
	BinaryPath     string
	Command        []string
	PID            int
	StartedAt      time.Time
	Exited         bool
	ExitCode       int
	ExitError      string
}

var verifierProcesses = struct {
	mu    sync.Mutex
	items map[string]*verifierProcess
}{
	items: map[string]*verifierProcess{},
}

var ensureProtectedFeedVerificationBinaryFunc = ensureProtectedFeedVerificationBinary

func startVerificationWindowFlow(settings config.Settings, pending *pendingVerification) error {
	if pending == nil {
		return fmt.Errorf("verification request not found")
	}
	if verificationTargetForFeedURL(pending.FeedURL) != "cloudflare" {
		return fmt.Errorf("unsupported verification target")
	}
	if !isWindowsRuntime() {
		return fmt.Errorf("manual Cloudflare feed verification is only supported on Windows")
	}
	pending.VerifierKind = verificationVerifierKindNativeWebView
	binaryPath, err := protectedFeedVerificationBinaryPath(settings)
	if err != nil {
		return err
	}
	callbackURL := verificationCallbackURL(settings)
	if strings.TrimSpace(pending.CallbackURL) != "" {
		callbackURL = pending.CallbackURL
	}
	version := appruntime.PackageVersion(settings.RootDir)
	proxyMode := pendingVerifierProxyMode(pending)
	userDataDir, err := verificationUserDataDir(settings, pending.FeedURL, proxyMode)
	if err != nil {
		return err
	}
	commandArgs := verifierCommandArgs(settings, pending, callbackURL, version, userDataDir, proxyMode)
	return startVerifierProcess(settings, pending, binaryPath, commandArgs, userDataDir, "Started the protected-feed verifier process.")
}

func verifierCommandArgs(settings config.Settings, pending *pendingVerification, callbackURL string, version string, userDataDir string, proxyMode string) []string {
	commandArgs := []string{
		"--verification-id", pending.ID,
		"--job-id", pending.JobID,
		"--verification-host", pending.Host,
		"--callback-url", callbackURL,
		"--logs-dir", settings.LogsDir,
		"--app-version", version,
		"--proxy-mode", proxyMode,
		"--user-data-dir", userDataDir,
	}
	if pending.ShowWindow.Load() {
		commandArgs = append(commandArgs, "--show-window")
	}
	for _, feedURL := range pending.FeedURLs {
		commandArgs = append(commandArgs, "--feed-url", feedURL)
	}
	return commandArgs
}

// handleVerificationConnectionFailure reacts to a helper that could not reach the feed host over
// its current connection path. While fallbacks remain the helper is relaunched on the other path;
// afterwards its window keeps retrying and the job explains the connection problem instead of
// asking for a Cloudflare check that never appears.
func handleVerificationConnectionFailure(settings config.Settings, pending *pendingVerification, payload verificationCallbackPayload) verificationCallbackAck {
	reason := strings.TrimSpace(payload.Error)
	if reason == "" {
		reason = "network error"
	}
	logData := map[string]any{
		"verification_id":                     pending.ID,
		"verification_feed_url":               pending.FeedURL,
		"verification_journal":                pending.Journal,
		"verification_host":                   pending.Host,
		"verification_proxy_mode":             payload.ProxyMode,
		"verification_web_error_status":       payload.WebErrorStatus,
		"verification_web_error_status_label": payload.WebErrorStatusLabel,
	}
	// 只有最新一次连接报告能描述 job 的当前状态：更早的处理可能还阻塞在继任者的启动宽限期里，
	// 下一次报告就已经到达并接管了 job。
	event := nextPendingConnectionEvent(pending)
	logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "warning", "verification_network_error", "pipeline.feeds.verification_required", "", fmt.Sprintf("the verification window could not connect (%s)", reason), logData)
	recordVerificationConnectionError(pending, reason)
	message := fmt.Sprintf("The verification window could not reach %s (%s). Check the proxy or network, reopen the window, or paste the RSS XML.", pending.Host, reason)
	if proxyMode := claimVerifierProxyFallback(pending); proxyMode != "" {
		terminateVerifierProcess(settings, pending.ID)
		if err := startVerificationFlowFunc(settings, pending); err != nil {
			logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "warning", "verification_start_failed", "pipeline.feeds.verification_required", "", err.Error(), logData)
		} else {
			message = fmt.Sprintf("The verification window could not reach %s (%s). Retrying with %s.", pending.Host, reason, verifierProxyPathName(proxyMode))
			logData["verification_proxy_mode"] = proxyMode
			logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "info", "verification_proxy_switched", "pipeline.feeds.verification_required", message, "", logData)
		}
	}
	if pendingConnectionEvent(pending) != event {
		return verificationCallbackAck{
			OK:             true,
			VerificationID: pending.ID,
			Acknowledged:   true,
			CloseWindow:    false,
		}
	}
	connectionError := pendingConnectionError(pending)
	updateJob(pending.JobID, func(current *jobInfo) {
		current.Status = "waiting_for_user"
		current.MessageKey = "pipeline.feeds.verification_required"
		current.Message = message
		current.VerificationRequired = true
		current.VerificationTarget = pending.Target
		current.VerificationFeedURL = feeds.SafeFeedURL(pending.FeedURL)
		current.VerificationJournal = pending.Journal
		current.VerificationHost = pending.Host
		current.VerificationMethod = pending.Method
		current.VerificationSessionState = pending.SessionState
		current.VerificationConnectionError = connectionError
	})
	return verificationCallbackAck{
		OK:             true,
		VerificationID: pending.ID,
		Acknowledged:   true,
		CloseWindow:    false,
	}
}

func verifierProxyPathName(proxyMode string) string {
	if proxyMode == verifierProxyModeDirect {
		return "a direct connection"
	}
	return "the system proxy"
}

func pendingVerifierProxyMode(pending *pendingVerification) string {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	if strings.TrimSpace(pending.ProxyMode) == verifierProxyModeDirect {
		return verifierProxyModeDirect
	}
	return verifierProxyModeSystem
}

// claimVerifierProxyFallback moves the pending verification to its other connection path and
// returns that path, or an empty string once the automatic hand-offs are used up.
func claimVerifierProxyFallback(pending *pendingVerification) string {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	if pending.ProxyFallbacks >= maxVerifierProxyFallbacks {
		return ""
	}
	pending.ProxyFallbacks++
	if strings.TrimSpace(pending.ProxyMode) == verifierProxyModeDirect {
		pending.ProxyMode = verifierProxyModeSystem
	} else {
		pending.ProxyMode = verifierProxyModeDirect
	}
	return pending.ProxyMode
}

func pendingProxyFallbacks(pending *pendingVerification) int {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	return pending.ProxyFallbacks
}

func nextPendingConnectionEvent(pending *pendingVerification) int {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	pending.ConnectionEvents++
	return pending.ConnectionEvents
}

func pendingConnectionEvent(pending *pendingVerification) int {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	return pending.ConnectionEvents
}

func recordVerificationConnectionError(pending *pendingVerification, reason string) {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	pending.ConnectionError = reason
}

func pendingConnectionError(pending *pendingVerification) string {
	apiVerifications.mu.Lock()
	defer apiVerifications.mu.Unlock()
	return pending.ConnectionError
}

func startVerifierProcess(settings config.Settings, pending *pendingVerification, binaryPath string, commandArgs []string, userDataDir string, message string) error {
	// 代理路径交接会先递增回退计数再终止这个 helper，据此区分"被主动替换"和"启动失败"。
	generation := pendingProxyFallbacks(pending)
	cmd := newVerifierCommand(binaryPath, commandArgs)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if started, existing := beginVerifierProcessStart(pending.ID); !started {
		logData := map[string]any{
			"verification_id":       pending.ID,
			"verification_feed_url": pending.FeedURL,
			"verification_journal":  pending.Journal,
			"verification_host":     pending.Host,
		}
		if existing != nil {
			logData["verification_pid"] = existing.PID
			logData["verification_binary"] = existing.BinaryPath
		}
		logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "warning", "verification_process_duplicate_blocked", "pipeline.feeds.verification_required", "Skipped launching a duplicate verifier window for the same verification request.", "", logData)
		return nil
	}
	if err := cmd.Start(); err != nil {
		cancelVerifierProcessStart(pending.ID)
		return fmt.Errorf("open verification browser: %w", err)
	}
	process := &verifierProcess{
		VerificationID: pending.ID,
		JobID:          pending.JobID,
		FeedURL:        pending.FeedURL,
		Journal:        pending.Journal,
		BinaryPath:     binaryPath,
		Command:        append([]string{binaryPath}, commandArgs...),
		PID:            verifierPID(cmd),
		StartedAt:      time.Now(),
	}
	finishVerifierProcessStart(process)
	logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "info", "verification_process_started", "pipeline.feeds.verification_required", message, "", map[string]any{
		"verification_id":        pending.ID,
		"verification_feed_url":  pending.FeedURL,
		"verification_journal":   pending.Journal,
		"verification_binary":    binaryPath,
		"verification_pid":       process.PID,
		"verification_profile":   userDataDir,
		"verification_host":      pending.Host,
		"verification_feed_urls": pending.FeedURLs,
		"verification_command":   strings.Join(process.Command, " "),
	})

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		exitCode := verifierExitCode(cmd, err)
		replaced := pendingProxyFallbacks(pending) != generation
		markVerifierProcessObjectExited(process, exitCode, err)
		logVerificationProcessExit(settings, pending, process, exitCode, err, stderr.String(), replaced)
		return verifierEarlyExitFailure(pending, generation, exitCode, err)
	case <-time.After(verifierStartupGracePeriod):
		go func() {
			err := <-done
			exitCode := verifierExitCode(cmd, err)
			replaced := pendingProxyFallbacks(pending) != generation
			markVerifierProcessObjectExited(process, exitCode, err)
			logVerificationProcessExit(settings, pending, process, exitCode, err, stderr.String(), replaced)
		}()
		return nil
	}
}

// verifierEarlyExitFailure 判断宽限期内退出的 helper 要不要算启动失败。代理路径交接会在
// 继任者启动期间主动终止它，这次退出不是失败，验证流程要继续等待继任者。
func verifierEarlyExitFailure(pending *pendingVerification, generation int, exitCode int, waitErr error) error {
	if pendingProxyFallbacks(pending) != generation {
		return nil
	}
	return verifierStartFailure(pending.ID, exitCode, waitErr)
}

// verifierStartupGracePeriod 是"窗口已打开、正在等人处理"的宽限期，超过它仍在
// 运行就算启动成功。
const verifierStartupGracePeriod = 900 * time.Millisecond

// verifierStartFailure 判断验证窗口在宽限期内退出算不算启动失败。
// 只看退出快慢不行：持久 profile 里的 Cloudflare 放行仍然有效时，窗口不需要人工
// 介入，抓完 XML 就退出（实测 500-600ms），那是一次成功而不是失败。真正的判据是
// 交付状态——回调已经把 XML 投递进来，就说明这次验证拿到了内容。
func verifierStartFailure(verificationID string, exitCode int, waitErr error) error {
	callbackReceived, delivered := verificationDeliveryState(verificationID)
	if delivered || (callbackReceived && exitCode == 0 && waitErr == nil) {
		return nil
	}
	return fmt.Errorf("open verification browser: %s", verifierExitDetail(exitCode, waitErr))
}

// verifierExitDetail 给出窗口提前退出时对用户可读的原因。进程 stderr 里通常只有
// WebView2 的信息级日志，不能当成失败原因展示，它只进日志。
func verifierExitDetail(exitCode int, waitErr error) string {
	if waitErr != nil {
		return fmt.Sprintf("the verification window exited before RSS XML was captured (%v)", waitErr)
	}
	if exitCode != 0 {
		return fmt.Sprintf("the verification window exited before RSS XML was captured (exit code %d)", exitCode)
	}
	return "the verification window exited before RSS XML was captured"
}

func newVerifierCommand(binaryPath string, commandArgs []string) *exec.Cmd {
	return exec.Command(binaryPath, commandArgs...)
}

func protectedFeedVerificationBinaryPath(settings config.Settings) (string, error) {
	if settings.Mode == appruntime.ModeRelease {
		binaryPath := filepath.Join(settings.AppDir, "FeedMeDailyProtectedVerifier", protectedFeedVerificationBinaryName)
		if _, err := os.Stat(binaryPath); err == nil {
			return binaryPath, nil
		}
		return "", fmt.Errorf("protected feed verification helper not found: %s", binaryPath)
	}
	return ensureProtectedFeedVerificationBinaryFunc(settings.RootDir)
}

func verificationCallbackURL(settings config.Settings) string {
	host := verificationCallbackHost(settings.ServerHost)
	return (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(host, fmt.Sprintf("%d", settings.ServerPort)),
		Path:   "/api/feeds/verification/callback",
	}).String()
}

func verificationCallbackHost(host string) string {
	clean := strings.TrimSpace(host)
	switch clean {
	case "", "0.0.0.0", "::":
		clean = "127.0.0.1"
	}
	if parsedIP := net.ParseIP(clean); parsedIP != nil && parsedIP.IsUnspecified() {
		return "127.0.0.1"
	}
	return clean
}

// verificationUserDataDir returns the persistent profile for a feed host. A direct connection gets
// its own profile: WebView2 processes that share a user data folder share one browser process, so
// the fallback must not attach to the system-proxy browser that is still shutting down.
func verificationUserDataDir(settings config.Settings, feedURL string, proxyMode string) (string, error) {
	host := verificationProfileHost(feedURL)
	if strings.TrimSpace(proxyMode) == verifierProxyModeDirect {
		host += "-direct"
	}
	userDataDir := filepath.Join(settings.DataDir, "verification-profiles", host)
	if err := os.MkdirAll(userDataDir, 0o755); err != nil {
		return "", fmt.Errorf("create verification browser profile dir: %w", err)
	}
	return userDataDir, nil
}

func ensureProtectedFeedVerificationBinary(root string) (string, error) {
	goPath, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("go command not found; install Go to build the protected-feed verifier helper")
	}
	outputDir := filepath.Join(root, ".tmp", "runtime-bin", "FeedMeDailyProtectedVerifier")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", fmt.Errorf("create protected-feed verifier output dir: %w", err)
	}
	binaryPath := filepath.Join(outputDir, protectedFeedVerificationBinaryName)
	version := appruntime.PackageVersion(root)
	cmd := exec.Command(goPath, protectedFeedVerificationBuildArgs(binaryPath, version)...)
	cmd.Dir = root
	hideVerificationLauncherWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("build protected-feed verifier helper: %s", detail)
	}
	if _, err := os.Stat(binaryPath); err != nil {
		return "", fmt.Errorf("protected-feed verifier helper build did not produce %s", binaryPath)
	}
	return binaryPath, nil
}

func protectedFeedVerificationBuildArgs(binaryPath string, version string) []string {
	// The native WebView2Loader is what delivers --proxy-mode direct to the browser process;
	// the pure-Go loader in go-webview2 drops additional browser arguments.
	return []string{
		"build",
		"-tags", "production native_webview2loader",
		"-ldflags", fmt.Sprintf("-H=windowsgui -X github.com/yyngfive/scirssagent/internal/runtime.buildVersion=%s", version),
		"-o", binaryPath,
		".\\cmd\\feedmedaily-protected-verifier",
	}
}

func verificationProfileHost(feedURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(feedURL))
	if err != nil {
		return "default"
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "default"
	}
	var normalized strings.Builder
	for _, char := range strings.ToLower(host) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '.' || char == '-' {
			normalized.WriteRune(char)
			continue
		}
		normalized.WriteRune('_')
	}
	if normalized.Len() == 0 {
		return "default"
	}
	return normalized.String()
}

func verifierPID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}

func verifierExitCode(cmd *exec.Cmd, err error) int {
	if cmd != nil && cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode()
	}
	if err == nil {
		return 0
	}
	return -1
}

func beginVerifierProcessStart(verificationID string) (bool, *verifierProcess) {
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	process, ok := verifierProcesses.items[verificationID]
	if ok && !process.Exited {
		clone := *process
		clone.Command = append([]string(nil), process.Command...)
		return false, &clone
	}
	verifierProcesses.items[verificationID] = &verifierProcess{
		VerificationID: verificationID,
		StartedAt:      time.Now(),
	}
	return true, nil
}

func cancelVerifierProcessStart(verificationID string) {
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	delete(verifierProcesses.items, verificationID)
}

func finishVerifierProcessStart(process *verifierProcess) {
	if process == nil {
		return
	}
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	// 登记对象本身：交接期间同一个验证 ID 先后对应两个 helper，退出必须记在实际退出的那个上。
	verifierProcesses.items[process.VerificationID] = process
}

// markVerifierProcessObjectExited 把退出记在实际退出的 helper 上。如果它已被继任者替换，
// 就不能按验证 ID 更新，否则会把正在运行的继任者标成已退出。
func markVerifierProcessObjectExited(process *verifierProcess, exitCode int, err error) {
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	if current, ok := verifierProcesses.items[process.VerificationID]; ok && current != process {
		return
	}
	markVerifierProcessFieldsExited(process, exitCode, err)
}

func markVerifierProcessExited(verificationID string, exitCode int, err error) {
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	process, ok := verifierProcesses.items[verificationID]
	if !ok {
		return
	}
	markVerifierProcessFieldsExited(process, exitCode, err)
}

func markVerifierProcessFieldsExited(process *verifierProcess, exitCode int, err error) {
	process.Exited = true
	process.ExitCode = exitCode
	if err != nil {
		process.ExitError = err.Error()
	} else {
		process.ExitError = ""
	}
}

func snapshotVerifierProcess(verificationID string) (verifierProcess, bool) {
	verifierProcesses.mu.Lock()
	defer verifierProcesses.mu.Unlock()
	process, ok := verifierProcesses.items[verificationID]
	if !ok {
		return verifierProcess{}, false
	}
	clone := *process
	clone.Command = append([]string(nil), process.Command...)
	return clone, true
}

func terminateVerifierProcess(settings config.Settings, verificationID string) {
	process, ok := snapshotVerifierProcess(verificationID)
	if !ok || process.Exited || process.PID <= 0 {
		return
	}
	var killErr error
	osProcess, err := os.FindProcess(process.PID)
	if err == nil {
		killErr = osProcess.Kill()
	} else {
		killErr = err
	}
	markVerifierProcessExited(verificationID, -1, fmt.Errorf("verification process termination requested"))
	logData := map[string]any{
		"verification_id":       process.VerificationID,
		"verification_feed_url": process.FeedURL,
		"verification_journal":  process.Journal,
		"verification_pid":      process.PID,
	}
	if killErr != nil {
		logData["termination_error"] = killErr.Error()
	}
	logJobEvent(settings.LogsDir, &jobInfo{ID: process.JobID}, "warning", "verification_process_terminated", "pipeline.feeds.verification_required", "Verifier process was still running, so FeedMeDaily cleared it before continuing.", "", logData)
}

func logVerificationProcessExit(settings config.Settings, pending *pendingVerification, process *verifierProcess, exitCode int, err error, stderr string, replaced bool) {
	callbackReceived, delivered := verificationDeliveryState(pending.ID)
	data := map[string]any{
		"verification_id":        pending.ID,
		"verification_feed_url":  pending.FeedURL,
		"verification_journal":   pending.Journal,
		"verification_pid":       process.PID,
		"verification_exit_code": exitCode,
		"callback_received":      callbackReceived,
		"delivered":              delivered,
		"elapsed_ms":             time.Since(process.StartedAt).Milliseconds(),
	}
	if replaced {
		// 因连接路径交接被主动替换而退出是预期行为，不算失败。
		data["verification_replaced"] = true
		logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "info", "verification_process_replaced", "pipeline.feeds.verification_required", "Verifier helper was replaced to switch its connection path.", "", data)
		return
	}
	// 窗口 stderr 里多是 WebView2 的信息级日志，只留作诊断，不进用户可见的错误文案。
	if detail := truncateVerifierStderr(stderr); detail != "" {
		data["verification_stderr"] = detail
	}
	if err != nil {
		logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "warning", "verification_process_exited", "pipeline.feeds.verification_required", "", err.Error(), data)
		return
	}
	logJobEvent(settings.LogsDir, &jobInfo{ID: pending.JobID}, "info", "verification_process_exited", "pipeline.feeds.verification_required", "Verifier window process exited.", "", data)
}

const verifierStderrLogLimit = 2000

func truncateVerifierStderr(raw string) string {
	detail := strings.TrimSpace(raw)
	if len(detail) <= verifierStderrLogLimit {
		return detail
	}
	return detail[:verifierStderrLogLimit] + "…"
}
