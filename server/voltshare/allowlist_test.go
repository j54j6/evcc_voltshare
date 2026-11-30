package voltshare

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		method string
		target string
		tier   Tier
	}{
		// read tier
		{"GET", "/api/state", TierRead},
		{"GET", "/api/state?jq=.loadpoints", TierRead},
		{"GET", "/api/sessions", TierRead},
		{"GET", "/api/sessions?year=2026&month=11", TierRead},
		{"GET", "/api/gridsessions", TierRead},
		{"GET", "/api/history/energy", TierRead},
		{"GET", "/api/history/flow", TierRead},
		{"GET", "/api/history/tariffs", TierRead},
		{"GET", "/api/history/other", TierDenied},
		{"GET", "/api/tariff/grid", TierRead},
		{"GET", "/api/tariff/grid2", TierDenied},
		{"GET", "/api/loadpoints/1/plan", TierRead},
		{"GET", "/api/loadpoints/x/plan", TierDenied},
		{"GET", "/api/loadpoints/1/plan/static/preview/soc/80/2026-11-26T10:00:00Z", TierRead},
		{"GET", "/api/loadpoints/1/plan/static/preview/soc/80", TierDenied},
		{"GET", "/api/loadpoints/1/plan/static/preview/soc/80/2026-11-26T10:00:00Z/x", TierDenied},
		{"GET", "/api/config/templates/charger", TierRead},
		{"GET", "/api/config/products/meter", TierRead},
		{"GET", "/api/config/devices/charger", TierRead},
		{"GET", "/api/config/devices/charger/12", TierRead},
		{"GET", "/api/config/devices/charger/db:12/status", TierRead},
		{"GET", "/api/config/devices/Charger/12", TierDenied},
		{"GET", "/api/config/dirty", TierRead},
		{"GET", "/api/config/site", TierRead},
		{"GET", "/api/config/loadpoints", TierRead},
		{"GET", "/api/config/tariff", TierRead},
		{"GET", "/api/config/circuits", TierRead},
		{"GET", "/api/config/loadpoints/1", TierRead},
		{"GET", "/api/config/service/charger/ocpp/stations", TierDenied},
		{"GET", "/api/config/service/http/get?uri=http://127.0.0.1", TierDenied},
		{"GET", "/api/config/service/network/hosts", TierDenied},
		{"GET", "/api/config/service/", TierDenied},
		{"GET", "/api/config/service", TierDenied},
		{"POST", "/api/state", TierDenied},
		{"GET", "/api/loadpoints/1/mode", TierDenied},

		// control tier
		{"POST", "/api/loadpoints/1/mode/pv", TierControl},
		{"POST", "/api/loadpoints/12/limitsoc/80", TierControl},
		{"DELETE", "/api/loadpoints/1/smartcostlimit", TierControl},
		{"POST", "/api/loadpoints/1/batteryboost/true", TierControl},
		{"POST", "/api/loadpoints/1/unknown/1", TierDenied},
		{"POST", "/api/loadpoints/1/mode/pv/extra", TierDenied},
		{"POST", "/api/loadpoints/1/plan/energy/10/2026-11-26T10:00:00Z", TierControl},
		{"DELETE", "/api/loadpoints/1/plan/energy", TierControl},
		{"POST", "/api/loadpoints/1/plan/energy/1/2/3", TierDenied},
		{"POST", "/api/loadpoints/1/plan/strategy", TierControl},
		{"POST", "/api/loadpoints/1/vehicle/my_car", TierControl},
		{"DELETE", "/api/loadpoints/1/vehicle", TierControl},
		{"PATCH", "/api/loadpoints/1/vehicle", TierControl},
		{"POST", "/api/loadpoints/1/enable/threshold/-500", TierControl},
		{"POST", "/api/loadpoints/1/disable/delay/60", TierControl},
		{"POST", "/api/loadpoints/1/enable/delay", TierDenied},
		{"POST", "/api/vehicles/car/mode/pv", TierControl},
		{"DELETE", "/api/vehicles/car/mode", TierControl},
		{"POST", "/api/vehicles/car/plan/soc/80/2026-11-26T10:00:00Z", TierControl},
		{"POST", "/api/vehicles/car", TierDenied},
		{"POST", "/api/vehicles/car/a/b/c/d/e", TierDenied},
		{"POST", "/api/buffersoc/50", TierControl},
		{"DELETE", "/api/batterymode", TierControl},
		{"POST", "/api/residualpower/-100", TierControl},
		{"POST", "/api/profilepercentile/50", TierControl},
		{"POST", "/api/optimize", TierDenied},
		{"PUT", "/api/devicecolors", TierDenied},
		{"PUT", "/api/session/12", TierControl},
		{"DELETE", "/api/session/12", TierControl},
		{"POST", "/api/session/12", TierDenied},
		{"PATCH", "/api/session/12", TierDenied},

		// config tier
		{"POST", "/api/config/devices/charger", TierConfig},
		{"PUT", "/api/config/devices/charger", TierDenied},
		{"PUT", "/api/config/devices/charger/12", TierConfig},
		{"DELETE", "/api/config/devices/meter/3", TierConfig},
		{"POST", "/api/config/devices/meter/3", TierDenied},
		{"POST", "/api/config/test/charger", TierConfig},
		{"POST", "/api/config/test/charger/merge/12", TierConfig},
		{"PUT", "/api/config/site", TierConfig},
		{"PUT", "/api/config/country", TierConfig},
		{"PUT", "/api/config/gridconnection", TierConfig},
		{"PUT", "/api/config/tariff", TierConfig},
		{"PUT", "/api/config/currency", TierConfig},
		{"POST", "/api/config/site", TierDenied},
		{"POST", "/api/config/loadpoints", TierConfig},
		{"PUT", "/api/config/loadpoints/1", TierConfig},
		{"DELETE", "/api/config/loadpoints/1", TierConfig},
		{"POST", "/api/config/circuits", TierConfig},
		{"DELETE", "/api/config/circuits", TierConfig},
		{"POST", "/api/config/interval/30", TierConfig},
		{"POST", "/api/config/interval/10", TierConfig},
		{"POST", "/api/config/interval/300", TierConfig},
		{"POST", "/api/config/interval/9", TierDenied},
		{"POST", "/api/config/interval/0", TierDenied},
		{"POST", "/api/config/interval/301", TierDenied},
		{"POST", "/api/config/interval/30.5", TierDenied},
		{"POST", "/api/config/sponsortoken", TierConfig},
		{"DELETE", "/api/config/sponsortoken", TierConfig},
		{"POST", "/api/system/shutdown", TierConfig},
		{"GET", "/api/system/shutdown", TierDenied},
		{"POST", "/api/config/mqtt", TierDenied},
		{"POST", "/api/config/experimental/true", TierDenied},

		// always denied
		{"GET", "/api/auth/status", TierDenied},
		{"POST", "/api/auth/password", TierDenied},
		{"POST", "/api/auth/apikey", TierDenied},
		{"GET", "/api/db/backup", TierDenied},
		{"POST", "/api/db/reset", TierDenied},
		{"GET", "/api/system/log", TierDenied},
		{"GET", "/api/system/log/areas", TierDenied},
		{"DELETE", "/api/system/cache", TierDenied},
		{"GET", "/api/system/backup", TierDenied},
		{"POST", "/api/system/restore", TierDenied},
		{"POST", "/api/config/remote/true", TierDenied},
		{"GET", "/api/config/remote/clients", TierDenied},
		{"GET", "/api/config/voltshare", TierDenied},
		{"POST", "/api/config/voltshare/reset", TierDenied},
		{"GET", "/api/config/evcc.yaml", TierDenied},
		{"POST", "/api/config/auth", TierDenied},
		{"POST", "/api/config/network", TierDenied},
		{"POST", "/api/config/mcp", TierDenied},
		{"GET", "/api/config/service/../../auth/status", TierDenied},
		{"POST", "/api/vehicles/../db/reset", TierDenied},
		{"POST", "/api/vehicles/car/..", TierDenied},
		{"GET", "/api//state", TierDenied},
		{"GET", "/api/config/service//x", TierDenied},
		{"GET", "/api/state%2F", TierDenied},
		{"POST", "/api/vehicles/%2e%2e/db/reset", TierDenied},
		{"GET", "/api/config/service/a\\b", TierDenied},
		{"POST", "/api/vehicles/./mode/pv", TierDenied},
		{"GET", "/api/state/", TierDenied},
		{"GET", "api/state", TierDenied},
		{"GET", "", TierDenied},
		{"GET", "/api/state#x", TierDenied},
		{"GET", "/api/state ", TierDenied},
		{"POST", "/api/vehicles/car name/mode/pv", TierDenied},
		{"POST", "/api/vehicles/car\n/mode/pv", TierDenied},

		// methods
		{"get", "/api/state", TierDenied},
		{"HEAD", "/api/state", TierDenied},
		{"OPTIONS", "/api/loadpoints/1/mode/pv", TierDenied},
		{"CONNECT", "/api/state", TierDenied},

		// query rules
		{"POST", "/api/loadpoints/1/mode/pv?x=1", TierDenied},
		{"PUT", "/api/config/site?x=1", TierDenied},
		{"GET", "/api/auth/status?x=1", TierDenied},
		{"GET", "/api/db/backup?x=/api/state", TierDenied},
	}

	for _, tc := range tests {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			assert.Equal(t, tc.tier, Classify(tc.method, tc.target))
		})
	}
}

func TestClassifyQueryLength(t *testing.T) {
	query := "q=" + strings.Repeat("a", maxQueryLength-2)
	assert.Equal(t, TierRead, Classify("GET", "/api/state?"+query))

	tooLong := "q=" + strings.Repeat("a", maxQueryLength-1)
	assert.Equal(t, TierDenied, Classify("GET", "/api/state?"+tooLong))
}

func TestClassifyPathLength(t *testing.T) {
	name := strings.Repeat("a", maxPathLength)
	assert.Equal(t, TierDenied, Classify("GET", "/api/config/service/"+name))
}
