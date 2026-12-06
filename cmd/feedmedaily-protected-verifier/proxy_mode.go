package main

import (
	"fmt"
	"strings"
)

// The embedded browser follows the Windows system proxy by default. When that proxy cannot
// reach a publisher, the backend relaunches this helper with the direct mode instead.
const (
	verifierProxyModeSystem = "system"
	verifierProxyModeDirect = "direct"
)

func normalizeProxyMode(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", verifierProxyModeSystem:
		return verifierProxyModeSystem, nil
	case verifierProxyModeDirect:
		return verifierProxyModeDirect, nil
	default:
		return "", fmt.Errorf("--proxy-mode must be %q or %q", verifierProxyModeSystem, verifierProxyModeDirect)
	}
}

// verifierProxyModeArguments returns the browser switches that pin the connection path.
func verifierProxyModeArguments(proxyMode string) []string {
	if proxyMode == verifierProxyModeDirect {
		return []string{"--proxy-server=direct://"}
	}
	return nil
}
