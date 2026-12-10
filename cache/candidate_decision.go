package cache

import (
	"mime"
	"net/http"
	"strings"
)

// candidateState is the three-way classification for one response.
type candidateState uint8

const (
	candidateStateCandidate candidateState = iota
	candidateStateNonCandidate
	candidateStateUndecidable
)

// candidateReasons records each independent diagnostic. A response may set
// several reasons; the final state is chosen separately.
type candidateReasons struct {
	NoView            int64
	Method            int64
	Upgrade           int64
	Status            int64
	SetCookie         int64
	CacheControl      int64
	CacheControlParse int64
	VaryStar          int64
	VaryInvalid       int64
	BudgetOver        int64
	BudgetUnknown     int64
	CLUnknown         int64
	CLInvalid         int64
	CLOver            int64
	CLConfig          int64
	ContentTypeSSE    int64
	ContentTypeParse  int64
	ContentTypeMulti  int64
	TrailerPresent    int64
	TrailerUnknown    int64
	BodyNil           int64
}

type candidateConfig struct {
	MaxObjectSize int64
	VaryNameMax   int
	BudgetMax     int64
}

type candidateVerdict struct {
	State   candidateState
	Reasons candidateReasons
}

// evaluateCandidate classifies one response without touching any counters and
// without consuming the body.
//
// Priority: any definite exclusion -> non-candidate; otherwise any
// undecidable condition -> undecidable; otherwise candidate. All independent
// conditions are evaluated so that diagnostics are not short-circuited.
func evaluateCandidate(v *requestView, resp *http.Response, cfg candidateConfig) candidateVerdict {
	var r candidateReasons
	definite := false
	unknown := false
	setDefinite := func(p *int64) { *p = 1; definite = true }
	setUnknown := func(p *int64) { *p = 1; unknown = true }

	if v == nil || resp == nil {
		r.NoView = 1
		return candidateVerdict{State: candidateStateNonCandidate, Reasons: r}
	}
	if resp.Body == nil {
		r.BodyNil = 1 // diagnostic only; zero-length responses are not excluded
	}
	if v.upgrade {
		setDefinite(&r.Upgrade)
	}
	if v.method != http.MethodGet {
		setDefinite(&r.Method)
	}
	if resp.StatusCode != http.StatusOK {
		setDefinite(&r.Status)
	}
	if headerHasKey(resp.Header, "Set-Cookie") {
		setDefinite(&r.SetCookie)
	}

	cc, ccOK := classifyCacheControl(resp.Header.Values("Cache-Control"))
	if !ccOK {
		setUnknown(&r.CacheControlParse)
	} else if cc.NoStore || cc.Private {
		setDefinite(&r.CacheControl)
	}

	star, invalid := scanVary(resp.Header.Values("Vary"), cfg.VaryNameMax)
	if star {
		setDefinite(&r.VaryStar)
	}
	if invalid {
		setDefinite(&r.VaryInvalid)
	}
	if budget, ok := varyBudget(v, resp, cfg.VaryNameMax); !ok {
		setUnknown(&r.BudgetUnknown)
	} else if budget > cfg.BudgetMax {
		setDefinite(&r.BudgetOver)
	}

	switch {
	case cfg.MaxObjectSize <= 0:
		setUnknown(&r.CLConfig)
	case resp.ContentLength == -1:
		setDefinite(&r.CLUnknown)
	case resp.ContentLength < -1:
		setUnknown(&r.CLInvalid)
	case resp.ContentLength > cfg.MaxObjectSize:
		setDefinite(&r.CLOver)
	}

	switch classifyContentType(resp.Header.Values("Content-Type")) {
	case contentTypeSSE:
		setDefinite(&r.ContentTypeSSE)
	case contentTypeInvalid:
		setUnknown(&r.ContentTypeParse)
	case contentTypeMulti:
		setUnknown(&r.ContentTypeMulti)
	}

	switch observeTrailer(resp) {
	case trailerPresent:
		setDefinite(&r.TrailerPresent)
	case trailerUnknown:
		setUnknown(&r.TrailerUnknown)
	}

	switch {
	case definite:
		return candidateVerdict{State: candidateStateNonCandidate, Reasons: r}
	case unknown:
		return candidateVerdict{State: candidateStateUndecidable, Reasons: r}
	default:
		return candidateVerdict{State: candidateStateCandidate, Reasons: r}
	}
}

func classifyCacheControl(values []string) (cacheControl, bool) {
	cc, err := parseCacheControl(values)
	if err != nil {
		return cacheControl{}, false
	}
	return cc, true
}

func scanVary(values []string, nameMax int) (star, invalid bool) {
	for _, line := range values {
		for _, member := range strings.Split(line, ",") {
			member = trimOWS(member)
			if member == "" {
				continue
			}
			if member == "*" {
				star = true
				continue
			}
			if !validVaryName(member, nameMax) {
				invalid = true
			}
		}
	}
	return star, invalid
}

type contentTypeClass uint8

const (
	contentTypeMissing contentTypeClass = iota
	contentTypeOther
	contentTypeSSE
	contentTypeInvalid
	contentTypeMulti
)

func classifyContentType(values []string) contentTypeClass {
	if len(values) > 1 {
		return contentTypeMulti
	}
	if len(values) == 0 {
		return contentTypeMissing
	}
	raw := strings.TrimSpace(values[0])
	if raw == "" {
		return contentTypeMissing
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return contentTypeInvalid
	}
	if strings.EqualFold(mediaType, "text/event-stream") {
		return contentTypeSSE
	}
	return contentTypeOther
}

// varyBudget computes the T2 variant budget for a response. ok=false means the
// budget cannot be determined (shape overflow or undecodable Accept-Encoding).
func varyBudget(v *requestView, resp *http.Response, nameMax int) (int64, bool) {
	total := int64(0)
	seen := map[string]struct{}{}
	for _, line := range resp.Header.Values("Vary") {
		for _, member := range strings.Split(line, ",") {
			member = trimOWS(member)
			if member == "" || member == "*" || !validVaryName(member, nameMax) {
				continue
			}
			name := strings.ToLower(member)
			if name == acceptEncodingHeaderName {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			obs, ok := v.shapes[name]
			if !ok {
				if v.shapeOverflow {
					return 0, false
				}
				obs = fieldObservation{presence: "missing", bucket: "0"}
			}
			total += int64(len(name)) + 1
			if obs.lineCount > 1 {
				total += int64(obs.lineCount - 1)
			}
			total += int64(obs.valueBytes)
		}
	}
	if !v.aeOK {
		return 0, false
	}
	total += int64(v.aeLen)
	return total, true
}
