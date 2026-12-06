//go:build windows && native_webview2loader

package main

// Only the official WebView2Loader delivers AdditionalBrowserArgs to the browser process.
// go-webview2's own loader registers a misaligned ICoreWebView2EnvironmentOptions vtable
// and silently drops them, so direct mode refuses to run on such a build.
const verifierBrowserArgumentsSupported = true
