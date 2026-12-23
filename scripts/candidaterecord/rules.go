package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"regexp"
	"strings"
	"time"
)

var (
	projectVersionRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	goVersionRe      = regexp.MustCompile(`^go(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	uuidV4Re         = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	imageRepoPartRe  = regexp.MustCompile(`^[a-z0-9]+(?:(?:__|[._]|-+)[a-z0-9]+)*$`)
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

func isSHA(s string) bool    { return len(s) == 64 && isLowerHex(s) }
func isCommit(s string) bool { return (len(s) == 40 || len(s) == 64) && isLowerHex(s) }

func isDigest(s string) bool {
	return strings.HasPrefix(s, "sha256:") && isSHA(strings.TrimPrefix(s, "sha256:"))
}

func validProjectVersion(s string) bool {
	return len(s) <= 64 && projectVersionRe.MatchString(s)
}

func validCandidateVersion(projectVersion, candidate string) bool {
	if len(candidate) > 127 {
		return false
	}
	prefix := projectVersion + "-rc."
	if !strings.HasPrefix(candidate, prefix) {
		return false
	}
	n := candidate[len(prefix):]
	if n == "" || n[0] < '1' || n[0] > '9' {
		return false
	}
	for i := 1; i < len(n); i++ {
		if n[i] < '0' || n[i] > '9' {
			return false
		}
	}
	return true
}

func validStableTag(s string) bool {
	return len(s) <= 64 && projectVersionRe.MatchString(s)
}

func validGoVersion(s string) bool {
	return len(s) <= 64 && goVersionRe.MatchString(s)
}

func validFormalTag(s string) bool {
	return len(s) > 1 && s[0] == 'v' && validProjectVersion(s[1:])
}

func validFormalTagReference(ref, tag string) bool {
	if !validFormalTag(tag) {
		return false
	}
	suffix := ":" + tag
	if !strings.HasSuffix(ref, suffix) {
		return false
	}
	return validImageRepository(strings.TrimSuffix(ref, suffix))
}

func validLatestReference(s string) bool {
	const suffix = ":latest"
	if !strings.HasSuffix(s, suffix) {
		return false
	}
	return validImageRepository(strings.TrimSuffix(s, suffix))
}

func repoFromImageReference(ref string) string {
	repo, _, _ := strings.Cut(ref, "@")
	return repo
}

// expectedProjectImageRepository binds a GitHub project repository to the only
// GHCR image repository permitted for this project. GitHub repository names are
// case-insensitive while GHCR image paths are lowercase, so owner and
// repository must both match exactly after canonical lowercasing.
func expectedProjectImageRepository(projectRepo string) (string, bool) {
	if !validRepo(projectRepo) || len(strings.Split(projectRepo, "/")) != 2 {
		return "", false
	}
	expected := "ghcr.io/" + strings.ToLower(projectRepo)
	if !validImageRepository(expected) {
		return "", false
	}
	return expected, true
}

func derivedFormalTag(projectVersion string) string {
	return "v" + projectVersion
}

func derivedLatestReference(imageRef string) string {
	return repoFromImageReference(imageRef) + ":latest"
}

func validRunID(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// validSpaceText matches the evidence text rules: printable ASCII including
// spaces, bounded length, and at least one non-space character.
func validSpaceText(s string, max int) bool {
	if len(s) < 1 || len(s) > max {
		return false
	}
	nonSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			return false
		}
		if c != 0x20 {
			nonSpace = true
		}
	}
	return nonSpace
}

func validBinaryFile(s string) bool {
	if s == "" || len(s) > 255 || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x21 || c > 0x7e || c == '/' || c == '\\' {
			return false
		}
	}
	return true
}

func parseRFC3339UTC(s string) (time.Time, bool) {
	if !strings.HasSuffix(s, "Z") {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func formatRFC3339UTC(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func validUUIDv4(s string) bool {
	return uuidV4Re.MatchString(s)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func isAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isLowerAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

// validRepo validates GitHub repository identifiers used by project/release
// metadata. OCI image references use validImageRepository instead.
func validRepo(s string) bool {
	if s == "" || len(s) > 256 || strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") ||
		strings.Contains(s, "//") || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isAlnum(c) && c != '.' && c != '_' && c != '/' && c != '-' {
			return false
		}
	}
	return true
}

func validRegistryPort(port string) bool {
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	portNum := 0
	for i := 0; i < len(port); i++ {
		c := port[i]
		if c < '0' || c > '9' {
			return false
		}
		portNum = portNum*10 + int(c-'0')
	}
	return portNum >= 1 && portNum <= 65535
}

func validRegistryHost(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	if strings.HasPrefix(host, "[") {
		end := strings.Index(host, "]")
		if end <= 1 {
			return false
		}
		ipText := host[1:end]
		if !strings.Contains(ipText, ":") || net.ParseIP(ipText) == nil {
			return false
		}
		rest := host[end+1:]
		if rest == "" {
			return true
		}
		if !strings.HasPrefix(rest, ":") {
			return false
		}
		return validRegistryPort(rest[1:])
	}
	name := host
	if idx := strings.LastIndex(host, ":"); idx != -1 {
		if strings.Contains(host[:idx], ":") {
			return false
		}
		name = host[:idx]
		if !validRegistryPort(host[idx+1:]) {
			return false
		}
	}
	if name == "" {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if !isLowerAlnum(label[0]) || !isLowerAlnum(label[len(label)-1]) {
			return false
		}
		for i := 1; i < len(label)-1; i++ {
			c := label[i]
			if !isLowerAlnum(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

// validImageRepository validates an OCI/Docker distribution repository name,
// optionally prefixed with a registry host. Empty or leading/trailing path
// separators, uppercase characters, invalid separators and malformed registry
// or port forms are rejected. GHCR requires at least namespace/repository.
func validImageRepository(s string) bool {
	if s == "" || len(s) > 255 || strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") || strings.Contains(s, "//") {
		return false
	}
	parts := strings.Split(s, "/")
	pathParts := parts
	registryHost := ""
	if len(parts) == 1 {
		if strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost" {
			return false
		}
	} else if strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") || parts[0] == "localhost" {
		registryHost = parts[0]
		if !validRegistryHost(registryHost) {
			return false
		}
		pathParts = parts[1:]
	}
	if len(pathParts) == 0 {
		return false
	}
	if registryHost == "ghcr.io" && len(pathParts) < 2 {
		return false
	}
	for _, part := range pathParts {
		if !imageRepoPartRe.MatchString(part) {
			return false
		}
	}
	return true
}

func printable(s string) bool {
	if s == "" || len(s) > 512 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func validSource(s string) bool {
	if len(s) > 512 || !printable(s) || strings.ContainsAny(s, " \t") {
		return false
	}
	if strings.HasPrefix(s, "https://") {
		return len(s) > len("https://")
	}
	if strings.HasPrefix(s, "http://") {
		return len(s) > len("http://")
	}
	return false
}

func validDockerTag(t string) bool {
	if t == "" || len(t) > 128 || !(isAlnum(t[0]) || t[0] == '_') {
		return false
	}
	for i := 1; i < len(t); i++ {
		c := t[i]
		if !isAlnum(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func validTagRef(tag string) bool {
	if len(tag) < 3 || len(tag) > 512 || !printable(tag) || strings.ContainsAny(tag, " \t@") {
		return false
	}
	idx := strings.LastIndex(tag, ":")
	if idx <= 0 || idx == len(tag)-1 {
		return false
	}
	return validImageRepository(tag[:idx]) && validDockerTag(tag[idx+1:])
}

func validImageReference(ref string) bool {
	if strings.Count(ref, "@") != 1 {
		return false
	}
	repo, dig, _ := strings.Cut(ref, "@")
	return validImageRepository(repo) && isDigest(dig)
}

func isCleanRel(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || len(p) >= 2 && p[1] == ':' {
		return false
	}
	parts := strings.Split(p, "/")
	if p == "." || p == ".." {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func isValidSeriesName(s string) bool {
	return s != "" && len(s) <= 128 && strings.HasSuffix(s, ".patch") && !strings.HasPrefix(s, "-") &&
		!strings.Contains(s, "..") && !strings.ContainsAny(s, "/\\*?[]{}") && printable(s)
}
