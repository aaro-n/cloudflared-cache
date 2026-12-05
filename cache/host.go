package cache

import (
	"net"
	"strconv"
	"strings"
)

func validRuleHost(host string) bool {
	if host == "*" {
		return true
	}
	if host == "" || strings.TrimSpace(host) != host || strings.ContainsAny(host, "/?#@ \t\r\n") {
		return false
	}

	hostname := host
	port := ""
	hasPort := false
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return false
		}
		hostname = host[1:end]
		suffix := host[end+1:]
		if suffix != "" {
			if !strings.HasPrefix(suffix, ":") {
				return false
			}
			port, hasPort = suffix[1:], true
		}
		if net.ParseIP(hostname) == nil || !strings.Contains(hostname, ":") {
			return false
		}
	} else {
		if strings.ContainsAny(host, "[]") || strings.Count(host, ":") > 1 {
			return false
		}
		if colon := strings.LastIndexByte(host, ':'); colon >= 0 {
			hostname, port, hasPort = host[:colon], host[colon+1:], true
		}
	}

	if hasPort {
		if port == "" {
			return false
		}
		for i := 0; i < len(port); i++ {
			if port[i] < '0' || port[i] > '9' {
				return false
			}
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if net.ParseIP(hostname) != nil {
		return true
	}
	if hostname == "" || strings.Contains(hostname, "*") {
		return false
	}
	if strings.HasSuffix(hostname, ".") {
		hostname = strings.TrimSuffix(hostname, ".")
	}
	if len(hostname) == 0 || len(hostname) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.ToLower(hostname), ".") {
		if len(label) == 0 || len(label) > 63 || !isASCIIAlphaNumeric(label[0]) || !isASCIIAlphaNumeric(label[len(label)-1]) {
			return false
		}
		for i := 1; i < len(label)-1; i++ {
			c := label[i]
			if !isASCIIAlphaNumeric(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

func isASCIIAlphaNumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
