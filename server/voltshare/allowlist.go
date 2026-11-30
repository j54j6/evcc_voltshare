package voltshare

import (
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Tier int

const (
	TierDenied Tier = iota
	TierRead
	TierControl
	TierConfig
)

const (
	maxPathLength  = 512
	maxQueryLength = 512
	minInterval    = 10
	maxInterval    = 300
	intervalPrefix = "/api/config/interval/"
)

var deniedPrefixes = []string{
	"/api/auth",
	"/api/db",
	"/api/system/log",
	"/api/system/cache",
	"/api/system/backup",
	"/api/system/restore",
	"/api/config/remote",
	"/api/config/voltshare",
	"/api/config/evcc.yaml",
	"/api/config/auth",
	"/api/config/network",
	"/api/config/mcp",
	"/api/config/service",
}

var deniedFragments = []string{"..", "//", "%", "\\"}

var allowedCharacters = regexp.MustCompile(`^[A-Za-z0-9/_.:?=&-]+$`)

type rule struct {
	tier    Tier
	methods []string
	pattern *regexp.Regexp
}

var (
	readMethods    = []string{http.MethodGet}
	controlMethods = []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch}
	postOnly       = []string{http.MethodPost}
	putOnly        = []string{http.MethodPut}
	putDelete      = []string{http.MethodPut, http.MethodDelete}
	postDelete     = []string{http.MethodPost, http.MethodDelete}
)

var rules = []rule{
	{TierRead, readMethods, regexp.MustCompile(`^/api/state$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/sessions$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/gridsessions$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/history/(energy|flow|tariffs)$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/tariff/[a-z]+$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/plan$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/plan/static/preview/[^/]+/[^/]+/[^/]+$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/config/(templates|products|devices)/[a-z]+$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/config/devices/[a-z]+/[0-9.]+$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/config/devices/[a-z]+/[a-zA-Z0-9_.:-]+/status$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/config/(dirty|site|loadpoints|tariff|circuits)$`)},
	{TierRead, readMethods, regexp.MustCompile(`^/api/config/loadpoints/[0-9.]+$`)},

	{TierControl, controlMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/(mode|alwayscharge|limitsoc|mintemp|limitenergy|mincurrent|maxcurrent|phases|priority|batteryboost|batteryboostlimit|solarshare|smartcostlimit|smartfeedinprioritylimit)(/[^/]+)?$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/plan/energy(/[^/]+){0,2}$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/plan/strategy$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/vehicle(/[^/]+)?$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/loadpoints/[0-9]+/(enable|disable)/(threshold|delay)/[^/]+$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/vehicles/[^/]+(/[^/]+){1,4}$`)},
	{TierControl, controlMethods, regexp.MustCompile(`^/api/(buffersoc|bufferstartsoc|batterydischargecontrol|batterygriddischarge|batterygridchargelimit|batterygriddischargelimit|batterymode|prioritysoc|residualpower|gridexportlimit|smartcostlimit|smartfeedinprioritylimit|solaradjusted|profilepercentile)(/[^/]+)?$`)},
	{TierControl, putDelete, regexp.MustCompile(`^/api/session/[0-9]+$`)},

	{TierConfig, postOnly, regexp.MustCompile(`^/api/config/devices/[a-z]+$`)},
	{TierConfig, putDelete, regexp.MustCompile(`^/api/config/devices/[a-z]+/[0-9.]+$`)},
	{TierConfig, postOnly, regexp.MustCompile(`^/api/config/test/[a-z]+(/merge/[0-9.]+)?$`)},
	{TierConfig, putOnly, regexp.MustCompile(`^/api/config/(site|country|gridconnection|tariff|currency)$`)},
	{TierConfig, postOnly, regexp.MustCompile(`^/api/config/loadpoints$`)},
	{TierConfig, putDelete, regexp.MustCompile(`^/api/config/loadpoints/[0-9.]+$`)},
	{TierConfig, postDelete, regexp.MustCompile(`^/api/config/circuits$`)},
	{TierConfig, postOnly, regexp.MustCompile(`^/api/config/interval/[0-9.]+$`)},
	{TierConfig, postDelete, regexp.MustCompile(`^/api/config/sponsortoken$`)},
	{TierConfig, postOnly, regexp.MustCompile(`^/api/system/shutdown$`)},
}

// Classify returns the tier of an evcc API call; target is the path with an optional query string.
func Classify(method, target string) Tier {
	if !allowedCharacters.MatchString(target) {
		return TierDenied
	}

	apiPath, query, hasQuery := strings.Cut(target, "?")
	if len(apiPath) > maxPathLength {
		return TierDenied
	}

	if hasQuery && (method != http.MethodGet || len(query) > maxQueryLength) {
		return TierDenied
	}

	if isDeniedPath(apiPath) {
		return TierDenied
	}

	if strings.HasPrefix(apiPath, intervalPrefix) && !intervalInRange(apiPath) {
		return TierDenied
	}

	for _, r := range rules {
		if slices.Contains(r.methods, method) && r.pattern.MatchString(apiPath) {
			return r.tier
		}
	}

	return TierDenied
}

func intervalInRange(apiPath string) bool {
	seconds, err := strconv.Atoi(strings.TrimPrefix(apiPath, intervalPrefix))
	if err != nil {
		return false
	}
	return seconds >= minInterval && seconds <= maxInterval
}

func isDeniedPath(apiPath string) bool {
	for _, fragment := range deniedFragments {
		if strings.Contains(apiPath, fragment) {
			return true
		}
	}

	for _, prefix := range deniedPrefixes {
		if strings.HasPrefix(apiPath, prefix) {
			return true
		}
	}

	return path.Clean(apiPath) != apiPath
}
